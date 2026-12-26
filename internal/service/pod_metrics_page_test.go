package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/client-go/rest"
)

func TestPageMetricsUseExistingSpecs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/apis/metrics.k8s.io/v1beta1/pods" {
			t.Errorf("unexpected request for %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"apiVersion":"metrics.k8s.io/v1beta1","kind":"PodMetricsList","items":[{"metadata":{"namespace":"dev","name":"web"},"containers":[{"usage":{"cpu":"150m","memory":"4Mi"}}]},{"metadata":{"namespace":"other","name":"web"}}]}`)
	}))
	defer server.Close()
	metrics := NewPodMetricsService().ListForPage(context.Background(), &rest.Config{Host: server.URL}, "", map[string]bool{"dev/web": true})
	require.True(t, metrics.Available, metrics.Message)
	require.Len(t, metrics.Pods, 1)
	require.Equal(t, "dev", metrics.Pods[0].Namespace)
	require.Equal(t, int64(150), metrics.Pods[0].CPUMilli)
	c := corev1.Container{Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("250m"), corev1.ResourceMemory: resource.MustParse("32Mi")}}}
	b := BudgetForPod(&corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{c, c}}})
	require.Equal(t, int64(500), b.CPURequest)
	require.Equal(t, int64(64<<20), b.MemoryRequest)
}
