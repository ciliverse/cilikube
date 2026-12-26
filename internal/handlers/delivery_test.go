package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestImageApprovalBoundToDraft(t *testing.T) {
	live := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "api", UID: "u", ResourceVersion: "12"}}
	live.Spec.Template.Spec.Containers = []corev1.Container{{Name: "api", Image: "api:v1", Env: []corev1.EnvVar{{Name: "MODE", Value: "private-string"}}}}
	live.Spec.Template.Spec.InitContainers = []corev1.Container{{Name: "setup", Image: "setup:v1"}}
	draft := live.DeepCopy()
	draft.Spec.Template.Spec.Containers[0].Image = "api:v2"
	draft.Spec.Template.Spec.InitContainers[0].Image = "setup:v2"
	p, err := imagePlan(live, draft, nil)
	if err != nil || p.UID != "u" || p.Version != "12" || len(p.Images) != 2 || !p.Images[1].Init || p.Images[0].From != "api:v1" || p.Images[1].To != "setup:v2" {
		t.Fatalf("wrong image plan: %+v %v", p, err)
	}
	raw, _ := json.Marshal(p)
	if strings.Contains(string(raw), "private-string") {
		t.Fatal("approval stored env")
	}
	draft.Spec.Template.Spec.Containers[0].Env[0].Value = "changed"
	if _, err = imagePlan(live, draft, nil); err == nil {
		t.Fatal("mixed change silently accepted")
	}
	draft = live.DeepCopy()
	draft.Spec.Paused = true
	if plan, e := imagePlan(live, draft, nil); e != nil || plan != nil {
		t.Fatal("unrelated edit blocked")
	}
	draft.ResourceVersion = "13"
	if _, err = imagePlan(live, draft, nil); err == nil {
		t.Fatal("stale draft accepted")
	}
}
func TestManualJobIdentityAndTemplate(t *testing.T) {
	cron := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: strings.Repeat("a", 52), Namespace: "ops", UID: "controller"}}
	cron.Spec.JobTemplate.Annotations = map[string]string{"example": "value"}
	cron.Spec.JobTemplate.Spec.Template.Spec.Containers = []corev1.Container{{Name: "task", Image: "worker:v2"}}
	key := "0123456789abcdef"
	j := manualJob(cron, key)
	if j.Name != manualJob(cron, key).Name || j.Name == manualJob(cron, "1123456789abcdef").Name || len(j.Name) > 63 ||
		!metav1.IsControlledBy(j, cron) || j.Annotations["cronjob.kubernetes.io/instantiate"] != "manual" || j.Spec.Template.Spec.Containers[0].Image != "worker:v2" {
		t.Fatal("manual identity, owner or template mismatch")
	}
	if len(cron.Spec.JobTemplate.Annotations) != 1 {
		t.Fatal("source template modified")
	}
}
