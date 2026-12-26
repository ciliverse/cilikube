package service

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestSnapshotClusterForRestore(t *testing.T) {
	id, err := SnapshotClusterForRestore("", "cluster-a")
	if err != nil || id != "cluster-a" {
		t.Fatalf("empty request: id=%q err=%v", id, err)
	}
	id, err = SnapshotClusterForRestore("cluster-a", "cluster-a")
	if err != nil || id != "cluster-a" {
		t.Fatalf("same cluster: id=%q err=%v", id, err)
	}
	if _, err := SnapshotClusterForRestore("cluster-b", "cluster-a"); err == nil {
		t.Fatal("expected mismatch error")
	}
	if _, err := SnapshotClusterForRestore("cluster-a", "  "); err == nil {
		t.Fatal("expected missing snapshot cluster")
	}
}

func TestEncodeResourceStripsRuntimeFields(t *testing.T) {
	replicas := int32(2)
	doc, err := encodeResource(&appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "shop", UID: "uid", ResourceVersion: "9"},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "web"}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "web"}},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "web", Image: "nginx"}}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(doc, "resourceVersion") || strings.Contains(doc, "uid:") {
		t.Fatalf("runtime fields leaked:\n%s", doc)
	}
	if !strings.Contains(doc, "name: web") || !strings.Contains(doc, "image: nginx") {
		t.Fatalf("manifest missing workload fields:\n%s", doc)
	}
}

func TestSplitManifest(t *testing.T) {
	parts := splitManifest("a: 1\n---\n\n---\nb: 2\n")
	if len(parts) != 2 {
		t.Fatalf("parts = %#v", parts)
	}
}
