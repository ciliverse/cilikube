package handlers

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

const revisionAnnotation = "deployment.kubernetes.io/revision"

type ReleaseHandler struct{ manager *k8s.ClusterManager }

func NewReleaseHandler(m *k8s.ClusterManager) *ReleaseHandler { return &ReleaseHandler{m} }

type revision struct {
	Name    string      `json:"name"`
	UID     types.UID   `json:"uid"`
	Version string      `json:"version"`
	Number  int64       `json:"number"`
	Created metav1.Time `json:"created"`
	Images  []string    `json:"images"`
	Current bool        `json:"current"`
}
type rollbackRequest struct {
	UID     types.UID `json:"uid"`
	Version string    `json:"version"`
	Target  revision  `json:"target"`
}

func (h *ReleaseHandler) load(c *gin.Context, ctx context.Context) (kubernetes.Interface, *appsv1.Deployment) {
	if strings.TrimSpace(c.Query("clusterId")) == "" {
		utils.ApiError(c, 400, "clusterId required")
		return nil, nil
	}
	cs, ok := k8s.GetClientFromQuery(c, h.manager)
	if !ok {
		return nil, nil
	}
	dep, err := cs.Clientset.AppsV1().Deployments(c.Param("namespace")).Get(ctx, c.Param("name"), metav1.GetOptions{})
	if err != nil {
		rejectChange(c, err)
		return nil, nil
	}
	auditObject(c, dep)
	return cs.Clientset, dep
}

func deploymentRevision(d *appsv1.Deployment, rs *appsv1.ReplicaSet) (*corev1.PodTemplateSpec, revision) {
	ref := metav1.GetControllerOf(rs)
	if ref == nil || ref.Kind != "Deployment" || ref.Name != d.Name || ref.UID != d.UID || d.UID == "" || rs.Namespace != d.Namespace || rs.DeletionTimestamp != nil {
		return nil, revision{}
	}
	tpl := rs.Spec.Template.DeepCopy()
	delete(tpl.Labels, appsv1.DefaultDeploymentUniqueLabelKey)
	n, _ := strconv.ParseInt(rs.Annotations[revisionAnnotation], 10, 64)
	r := revision{Name: rs.Name, UID: rs.UID, Version: rs.ResourceVersion, Number: n, Created: rs.CreationTimestamp,
		Current: equality.Semantic.DeepEqual(d.Spec.Template, *tpl)}
	for _, container := range tpl.Spec.Containers {
		r.Images = append(r.Images, container.Image)
	}
	return tpl, r
}

// History returns only owned ReplicaSets. Optionally compare two retained templates
// (empty "from" means the current Deployment) without exposing literal env values.
func (h *ReleaseHandler) History(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()
	cs, d := h.load(c, ctx)
	if d == nil {
		return
	}
	selector, err := metav1.LabelSelectorAsSelector(d.Spec.Selector)
	if err != nil {
		utils.ApiError(c, 422, "invalid deployment selector")
		return
	}
	opts := metav1.ListOptions{LabelSelector: selector.String(), Limit: 200}
	rows := []revision{}
	var from, to *corev1.PodTemplateSpec
	if c.Query("from") == "" {
		from = &d.Spec.Template
	}
	for {
		page, err := cs.AppsV1().ReplicaSets(d.Namespace).List(ctx, opts)
		if err != nil {
			rejectChange(c, err)
			return
		}
		for i := range page.Items {
			tpl, r := deploymentRevision(d, &page.Items[i])
			if tpl == nil {
				continue
			}
			rows = append(rows, r)
			if string(r.UID) == c.Query("from") {
				from = tpl
			}
			if string(r.UID) == c.Query("to") {
				to = tpl
			}
		}
		opts.Continue = page.Continue
		if opts.Continue == "" {
			break
		}
		if ctx.Err() != nil {
			rejectChange(c, ctx.Err())
			return
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Number > rows[j].Number })
	data := gin.H{"uid": d.UID, "version": d.ResourceVersion, "revisions": rows}
	if c.Query("to") != "" {
		if from == nil || to == nil {
			utils.ApiError(c, 409, "history changed")
			return
		}
		diff := changePreview(from, to, to, false)
		data["changes"] = diff.Changes
		data["truncated"] = diff.Truncated
	}
	utils.ApiSuccess(c, data, "")
}

func (h *ReleaseHandler) Preview(c *gin.Context)  { h.rollback(c, true) }
func (h *ReleaseHandler) Rollback(c *gin.Context) { h.rollback(c, false) }

func rollbackTemplate(d *appsv1.Deployment, rs *appsv1.ReplicaSet, in rollbackRequest) *appsv1.Deployment {
	tpl, r := deploymentRevision(d, rs)
	if tpl == nil || r.Current || d.Spec.Paused || d.DeletionTimestamp != nil || r.Number <= 0 ||
		d.UID != in.UID || d.ResourceVersion != in.Version || r.UID != in.Target.UID || r.Version != in.Target.Version ||
		r.Number != in.Target.Number || r.Name != in.Target.Name {
		return nil
	}
	next := d.DeepCopy()
	next.Spec.Template = *tpl
	return next
}
func (h *ReleaseHandler) rollback(c *gin.Context, dry bool) {
	var in rollbackRequest
	if k8s.IsShowcase() || c.ShouldBindJSON(&in) != nil || len(validation.IsDNS1123Subdomain(in.Target.Name)) > 0 || in.Target.UID == "" || in.Target.Version == "" {
		utils.ApiError(c, 400, "invalid rollback target")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()
	cs, d := h.load(c, ctx)
	if d == nil {
		return
	}
	rs, err := cs.AppsV1().ReplicaSets(d.Namespace).Get(ctx, in.Target.Name, metav1.GetOptions{})
	if err != nil {
		rejectChange(c, err)
		return
	}
	next := rollbackTemplate(d, rs, in)
	if next == nil {
		utils.ApiError(c, http.StatusConflict, "deployment or revision changed, refresh history")
		return
	}
	if protectDeployment(c, h.manager, cs, d, next, &in.Target, dry) {
		return
	}
	opts := metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict}
	if dry {
		opts.DryRun = []string{metav1.DryRunAll}
	}
	result, err := cs.AppsV1().Deployments(d.Namespace).Update(ctx, next, opts)
	if err != nil {
		rejectChange(c, err)
		return
	}
	diff := changePreview(d, next, result, false)
	if dry {
		auditChanges(c, "preview", diff)
		utils.ApiSuccess(c, diff, "")
		return
	}
	auditChanges(c, "applied", diff)
	utils.ApiSuccess(c, gin.H{"uid": result.UID, "generation": result.Generation}, "")
}
