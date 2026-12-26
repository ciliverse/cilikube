package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestPreviewMasksAdmissionAndShowsDefaults(t *testing.T) {
	obj := &appsv1.Deployment{}
	if gvk := resourceKind(obj); gvk.Kind != "Deployment" || gvk.GroupVersion().String() != "apps/v1" {
		t.Fatalf("unexpected kind %v", gvk)
	}
	obj.Spec.Template.Spec.Containers = []corev1.Container{{Name: "api", Image: "web:1", Env: []corev1.EnvVar{{Name: "SECRET", Value: "private-string"}}}}
	admitted := obj.DeepCopy()
	admitted.Spec.Template.Spec.Containers[0].Env[0].Value = "injected-value"
	admitted.Spec.Template.Spec.Containers[0].ImagePullPolicy = corev1.PullAlways
	admitted.Annotations = map[string]string{"example.io/metadata": "sensitive-note"}
	res := changePreview(nil, obj, admitted, false)
	b, _ := json.Marshal(res)
	for _, v := range []string{"private-string", "injected-value", "sensitive-note"} {
		if strings.Contains(string(b), v) {
			t.Fatal("unexpected private value")
		}
	}
	if !strings.Contains(string(b), "Always") || !strings.Contains(string(b), "web:1") {
		t.Fatalf("missing default or image %s", b)
	}
	if len(changePreview(obj, obj, obj, false).Changes) != 0 {
		t.Fatal("identical objects should not change")
	}
}

func TestRollbackBoundToControllerAndBothVersions(t *testing.T) {
	controller := true
	replicas := int32(4)
	dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "prod", UID: "owner", ResourceVersion: "12"}}
	dep.Spec.Replicas = &replicas
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "web-old", Namespace: "prod", UID: "old", ResourceVersion: "8",
		OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", Name: "web", UID: "owner", Controller: &controller}},
		Annotations:     map[string]string{revisionAnnotation: "2"}}}
	rs.Spec.Template.Labels = map[string]string{appsv1.DefaultDeploymentUniqueLabelKey: "hash", "app": "web"}
	_, r := deploymentRevision(dep, rs)
	in := rollbackRequest{UID: "owner", Version: "12", Target: r}
	next := rollbackTemplate(dep, rs, in)
	if next == nil || *next.Spec.Replicas != 4 || next.Spec.Template.Labels["app"] != "web" ||
		next.Spec.Template.Labels[appsv1.DefaultDeploymentUniqueLabelKey] != "" || rs.Spec.Template.Labels[appsv1.DefaultDeploymentUniqueLabelKey] != "hash" {
		t.Fatal("rollback must only restore a clean template")
	}
	if rollbackTemplate(next, rs, in) != nil {
		t.Fatal("current template must be rejected")
	}
	for _, alter := range []func(*appsv1.Deployment, *appsv1.ReplicaSet){
		func(d *appsv1.Deployment, _ *appsv1.ReplicaSet) { d.ResourceVersion = "13" },
		func(d *appsv1.Deployment, _ *appsv1.ReplicaSet) { d.Spec.Paused = true },
		func(_ *appsv1.Deployment, r *appsv1.ReplicaSet) { r.ResourceVersion = "9" },
		func(_ *appsv1.Deployment, r *appsv1.ReplicaSet) { r.Namespace = "other" },
		func(_ *appsv1.Deployment, r *appsv1.ReplicaSet) { r.OwnerReferences[0].UID = "other" },
		func(_ *appsv1.Deployment, r *appsv1.ReplicaSet) { r.UID = "recreated" },
		func(_ *appsv1.Deployment, r *appsv1.ReplicaSet) { delete(r.Annotations, revisionAnnotation) },
	} {
		d, s := dep.DeepCopy(), rs.DeepCopy()
		alter(d, s)
		if rollbackTemplate(d, s, in) != nil {
			t.Fatal("stale or foreign revision was accepted")
		}
	}
}

func TestPodLogWindow(t *testing.T) {
	opts, err := buildLogOptions("api", true, "200", true, true, "300")
	if err != nil || opts.Follow || !opts.Previous || *opts.SinceSeconds != 300 || *opts.TailLines != 200 {
		t.Fatalf("invalid options %+v", opts)
	}
	for _, v := range []string{"-1", "0", "10001", "invalid"} {
		if _, err := buildLogOptions("api", true, v, true, false, ""); err == nil {
			t.Fatal("invalid tail accepted")
		}
	}
	if _, err := buildLogOptions("api", true, "200", true, false, "604801"); err == nil {
		t.Fatal("invalid time window")
	}
}
