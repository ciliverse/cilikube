package service

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/ciliverse/cilikube/pkg/k8s"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

type Capability struct {
	Key   string `json:"key"`
	State string `json:"state"`
}

var componentResources = []struct {
	key string
	gvr schema.GroupVersionResource
}{
	{"metrics", schema.GroupVersionResource{Group: "metrics.k8s.io", Version: "v1beta1", Resource: "nodes"}},
	{"ingress", schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "ingressclasses"}},
	{"gateway", schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gatewayclasses"}},
	{"storage", schema.GroupVersionResource{Group: "storage.k8s.io", Version: "v1", Resource: "storageclasses"}},
	{"csi", schema.GroupVersionResource{Group: "storage.k8s.io", Version: "v1", Resource: "csidrivers"}},
}

func capabilityState(err error, configured bool) string {
	switch {
	case apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err):
		return "forbidden"
	case apierrors.IsNotFound(err):
		return "missing"
	case err != nil:
		return "unavailable"
	case !configured:
		return "unconfigured"
	default:
		return "ready"
	}
}

// Fixed read-only checks. Never return objects, upstream errors or credentials.
func CheckCapabilities(ctx context.Context, client *k8s.Client, prom *PrometheusService) []Capability {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out := make([]Capability, len(componentResources)+1)
	var wg sync.WaitGroup
	for i, probe := range componentResources {
		// Showcase supplies synthetic metrics in process. Its dynamic client
		// has no metrics.k8s.io API and cannot list NodeMetrics.
		if probe.key == "metrics" && client != nil && k8s.IsShowcaseConfig(client.Config) {
			out[i] = Capability{probe.key, "demo"}
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			state := "unavailable"
			if client != nil && client.DynamicClient != nil {
				objects, err := client.DynamicClient.Resource(probe.gvr).List(ctx, metav1.ListOptions{Limit: 1})
				state = capabilityState(err, objects != nil && len(objects.Items) > 0)
				if probe.key == "metrics" && state == "unconfigured" {
					state = "noData"
				}
			}
			out[i] = Capability{probe.key, state}
		}()
	}
	state := "unconfigured"
	if prom != nil && prom.Enabled() {
		if prom.showcasePrometheusActive() {
			state = "demo"
		} else {
			state = "unavailable"
			result, err := prom.doGet(ctx, "/api/v1/status/buildinfo", nil)
			var status *prometheusHTTPError
			if errors.As(err, &status) && (status.code == http.StatusForbidden || status.code == http.StatusUnauthorized) {
				state = "forbidden"
			} else if err == nil && result.Status == "success" {
				state = "ready"
			}
		}
	}
	out[len(out)-1] = Capability{"prometheus", state}
	wg.Wait()
	return out
}
