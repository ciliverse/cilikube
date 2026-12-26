package handlers

import (
	"context"
	"fmt"
	"time"

	"github.com/ciliverse/cilikube/internal/models"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/database"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

const deploymentApproval = "deployment_change"

func imagePlan(live, draft *appsv1.Deployment, target *revision) (*models.DeploymentChange, error) {
	if live.UID != draft.UID || live.ResourceVersion != draft.ResourceVersion {
		return nil, fmt.Errorf("deployment changed")
	}
	plan := &models.DeploymentChange{Name: live.Name, UID: string(live.UID), Version: live.ResourceVersion}
	if target != nil {
		plan.Revision, plan.ReplicaSet, plan.ReplicaUID, plan.ReplicaVersion = target.Number, target.Name, string(target.UID), target.Version
	}
	// Compare by name, including additions and removals. Never silently
	// discard another spec change when turning a YAML edit into an image plan.
	check := live.DeepCopy()
	compare := func(old, next []corev1.Container, init bool) {
		images := map[string]string{}
		for _, v := range next {
			images[v.Name] = v.Image
		}
		for i, c := range old {
			image, found := images[c.Name]
			if !found || c.Image != image {
				plan.Images = append(plan.Images, models.ImageChange{Container: c.Name, Init: init, From: c.Image, To: image})
				old[i].Image = image
			}
			delete(images, c.Name)
		}
		for name, image := range images {
			plan.Images = append(plan.Images, models.ImageChange{Container: name, Init: init, To: image})
		}
	}
	compare(check.Spec.Template.Spec.Containers, draft.Spec.Template.Spec.Containers, false)
	compare(check.Spec.Template.Spec.InitContainers, draft.Spec.Template.Spec.InitContainers, true)
	if target == nil {
		if len(plan.Images) == 0 {
			return nil, nil
		}
		check.ManagedFields = draft.ManagedFields
		if !equality.Semantic.DeepEqual(check.Spec, draft.Spec) || !equality.Semantic.DeepEqual(check.ObjectMeta, draft.ObjectMeta) {
			return nil, fmt.Errorf("submit production image changes separately from other edits")
		}
	}
	return plan, nil
}

// Return true when the request was fully handled, including any policy errors.
func protectDeployment(c *gin.Context, cm *k8s.ClusterManager, cs kubernetes.Interface, live, next *appsv1.Deployment, target *revision, dry bool) bool {
	id := k8s.RequestClusterID(c, cm)
	prod, err := cm.ProductionTarget(id, next.Namespace)
	if err != nil {
		utils.ApiError(c, 503, "cannot resolve production policy")
		return true
	}
	if !prod {
		return false
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()
	client := cs.AppsV1().Deployments(next.Namespace)
	if live == nil {
		live, err = client.Get(ctx, next.Name, metav1.GetOptions{})
		if err != nil {
			rejectChange(c, err)
			return true
		}
	}
	if live.UID != next.UID || live.ResourceVersion != next.ResourceVersion {
		utils.ApiError(c, 409, "deployment changed")
		return true
	}
	plan, err := imagePlan(live, next, target)
	if err != nil {
		utils.ApiError(c, 422, err.Error())
		return true
	}
	if plan == nil {
		return false
	}
	if usernameOf(c) == "" || c.Query("clusterId") == "" || k8s.IsShowcase() {
		utils.ApiError(c, 403, "explicit cluster and authenticated requester required")
		return true
	}
	admitted, err := client.Update(ctx, next, metav1.UpdateOptions{DryRun: []string{metav1.DryRunAll}, FieldValidation: metav1.FieldValidationStrict})
	if err != nil {
		rejectChange(c, err)
		return true
	}
	admitted.TypeMeta = next.TypeMeta
	preview := changePreview(live, next, admitted, false)
	preview.ApprovalRequired = true
	if dry {
		auditChanges(c, "preview", preview)
		utils.ApiSuccess(c, preview, "")
		return true
	}
	if preview.Truncated {
		utils.ApiError(c, 422, "change too large")
		return true
	}
	if target != nil {
		for _, field := range preview.Changes {
			plan.Diff = append(plan.Diff, models.ApprovalField(field))
		}
	}
	until := time.Now().Add(30 * time.Minute)
	row := models.ApprovalRequest{ID: uuid.NewString(), Kind: deploymentApproval, Title: "Deployment / " + next.Name, Status: "pending", ClusterID: id, Namespace: next.Namespace, RequestedBy: usernameOf(c), ExpiresAt: &until, Change: plan}
	if database.DB == nil || database.DB.Create(&row).Error != nil {
		utils.ApiError(c, 503, "could not save approval")
		return true
	}
	c.Set("approval_id", row.ID)
	auditChanges(c, "submitted", preview)
	utils.ApiSuccess(c, gin.H{"approvalId": row.ID, "status": row.Status}, "pending review")
	return true
}

func executeApproval(ctx context.Context, cs kubernetes.Interface, row *models.ApprovalRequest) (string, int64) {
	p := row.Change
	client := cs.AppsV1().Deployments(row.Namespace)
	d, err := client.Get(ctx, p.Name, metav1.GetOptions{})
	if err != nil || string(d.UID) != p.UID || d.ResourceVersion != p.Version || d.DeletionTimestamp != nil {
		return "stale", 0
	}
	next := d.DeepCopy()
	if p.Revision > 0 {
		rs, err := cs.AppsV1().ReplicaSets(row.Namespace).Get(ctx, p.ReplicaSet, metav1.GetOptions{})
		if err != nil {
			return "stale", 0
		}
		next = rollbackTemplate(d, rs, rollbackRequest{UID: d.UID, Version: p.Version, Target: revision{Name: p.ReplicaSet, Number: p.Revision, UID: types.UID(p.ReplicaUID), Version: p.ReplicaVersion}})
		if next == nil {
			return "stale", 0
		}
	} else {
		if len(p.Images) == 0 {
			return "stale", 0
		}
		for _, v := range p.Images {
			containers := next.Spec.Template.Spec.Containers
			if v.Init {
				containers = next.Spec.Template.Spec.InitContainers
			}
			matched := false
			for i, container := range containers {
				if container.Name == v.Container && container.Image == v.From && v.To != "" {
					containers[i].Image = v.To
					matched = true
					break
				}
			}
			if !matched {
				return "stale", 0
			}
		}
	}
	opts := metav1.UpdateOptions{FieldValidation: metav1.FieldValidationStrict, DryRun: []string{metav1.DryRunAll}}
	admitted, err := client.Update(ctx, next, opts)
	if err != nil || !equality.Semantic.DeepEqual(admitted.Spec.Template, next.Spec.Template) {
		return "admission", 0
	}
	opts.DryRun = nil
	result, err := client.Update(ctx, next, opts)
	if err != nil {
		return "unconfirmed", 0
	}
	observed, err := client.Get(ctx, p.Name, metav1.GetOptions{})
	if err != nil || observed.UID != d.UID || observed.Generation != result.Generation || !equality.Semantic.DeepEqual(observed.Spec.Template, next.Spec.Template) {
		return "unconfirmed", result.Generation
	}
	return "verified", result.Generation
}

func (h *BackupHandler) decideDeployment(c *gin.Context, row *models.ApprovalRequest, status, reason string) {
	if row.Change != nil {
		auth.SetAuditObject(c, row.Change.UID, row.Change.Name)
	}
	reviewer := usernameOf(c)
	if reviewer == "" || reviewer == row.RequestedBy {
		utils.ApiError(c, 403, "another administrator must review")
		return
	}
	if k8s.IsShowcase() || c.Query("clusterId") != row.ClusterID {
		utils.ApiError(c, 409, "explicit target cluster required")
		return
	}
	if (status != "approved" && status != "rejected") || row.Change == nil || row.ExpiresAt == nil || row.Status != "pending" {
		utils.ApiError(c, 409, "invalid decision")
		return
	}
	var cs kubernetes.Interface
	if status == "approved" {
		client, ok := k8s.GetClientFor(c, h.manager, row.ClusterID, row.Namespace)
		if !ok {
			return
		}
		cs = client.Clientset
		status = "running"
	}
	now := time.Now()
	claim := database.DB.Model(&models.ApprovalRequest{}).Where("id = ? AND kind = ? AND status = ? AND expires_at > ?", row.ID, deploymentApproval, "pending", now).Updates(map[string]any{"status": status, "decided_by": reviewer, "decided_at": now, "reason": reason})
	if claim.Error != nil || claim.RowsAffected != 1 {
		utils.ApiError(c, 409, "expired or already reviewed")
		return
	}
	if cs != nil {
		// Finish recording the outcome even when the reviewer closes the browser.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 25*time.Second)
		defer cancel()
		verification, generation := executeApproval(ctx, cs, row)
		c.Set("verification", verification)
		status = "failed"
		if verification == "verified" {
			status = "succeeded"
		}
		done := database.DB.Model(&models.ApprovalRequest{}).Where("id = ? AND status = ?", row.ID, "running").Updates(map[string]any{"status": status, "verification": verification, "generation": generation})
		if done.Error != nil || done.RowsAffected != 1 {
			utils.ApiError(c, 500, "check live deployment and approval status")
			return
		}
		if status == "failed" {
			utils.ApiError(c, 409, "deployment change: "+verification)
			return
		}
	}
	utils.ApiSuccess(c, gin.H{"id": row.ID, "status": status}, "decision recorded")
}
