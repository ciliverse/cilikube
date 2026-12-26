package handlers

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

var manualKey = regexp.MustCompile("^[a-f0-9]{16}$")

func manualJob(cron *batchv1.CronJob, key string) *batchv1.Job {
	tpl := cron.Spec.JobTemplate.DeepCopy()
	if tpl.Annotations == nil {
		tpl.Annotations = map[string]string{}
	}
	tpl.Annotations["cronjob.kubernetes.io/instantiate"] = "manual"
	prefix := strings.TrimRight(cron.Name[:min(38, len(cron.Name))], "-.")
	return &batchv1.Job{TypeMeta: metav1.TypeMeta{APIVersion: "batch/v1", Kind: "Job"}, ObjectMeta: metav1.ObjectMeta{
		Namespace: cron.Namespace, Name: prefix + "-manual-" + key, Annotations: tpl.Annotations, Labels: tpl.Labels,
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(cron, batchv1.SchemeGroupVersion.WithKind("CronJob"))},
	}, Spec: tpl.Spec}
}

// The preview and commit use the same action key. A replay can only collide
// with the existing Job, never create a second Job through generateName.
func RunCronJob(manager *k8s.ClusterManager, dry bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			UID     types.UID `json:"uid"`
			Version string    `json:"version"`
			Key     string    `json:"key"`
		}
		if k8s.IsShowcase() || strings.TrimSpace(c.Query("clusterId")) == "" || c.ShouldBindJSON(&req) != nil || !manualKey.MatchString(req.Key) {
			utils.ApiError(c, 400, "invalid manual job request")
			return
		}
		cs, ok := k8s.GetClientFromQuery(c, manager)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
		defer cancel()
		ns := c.Param("namespace")
		batch := cs.Clientset.BatchV1()
		cron, err := batch.CronJobs(ns).Get(ctx, c.Param("name"), metav1.GetOptions{})
		if err != nil {
			rejectChange(c, err)
			return
		}
		if cron.UID != req.UID || cron.ResourceVersion != req.Version || cron.DeletionTimestamp != nil {
			utils.ApiError(c, 409, "CronJob changed")
			return
		}
		job := manualJob(cron, req.Key)
		opts := metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict}
		if dry {
			opts.DryRun = []string{metav1.DryRunAll}
		}
		result, err := batch.Jobs(ns).Create(ctx, job, opts)
		if err != nil {
			rejectChange(c, err)
			return
		}
		if dry {
			result.TypeMeta = job.TypeMeta
			utils.ApiSuccess(c, changePreview(nil, job, result, false), "")
			return
		}
		utils.ApiSuccess(c, gin.H{"name": result.Name, "uid": result.UID}, "created")
	}
}
