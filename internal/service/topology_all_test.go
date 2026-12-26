package service

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestBuildGraphAllNamespaces(t *testing.T) {
	cs := fake.NewSimpleClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "zeta"}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "alpha"}},
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "alpha"}},
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "db", Namespace: "zeta"}},
	)
	graph, err := NewTopologyService(nil).BuildGraph(context.Background(), cs, TopologyBuildOpts{
		Namespace: "all",
		GroupBy:   "namespace",
	})
	if err != nil {
		t.Fatal(err)
	}
	if graph.Namespace != "all" {
		t.Fatalf("namespace = %q", graph.Namespace)
	}
	got := map[string]string{}
	for _, node := range graph.Nodes {
		if node.Kind == "pod" {
			got[node.Name] = node.Namespace
		}
	}
	if got["web"] != "alpha" || got["db"] != "zeta" {
		t.Fatalf("pods = %#v", got)
	}
}

func TestBuildGraphEmptyNamespaceMeansAll(t *testing.T) {
	cs := fake.NewSimpleClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns"}},
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: "ns"}},
	)
	graph, err := NewTopologyService(nil).BuildGraph(context.Background(), cs, TopologyBuildOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if graph.Namespace != "all" || len(graph.Nodes) != 1 {
		t.Fatalf("graph = %+v", graph)
	}
}
