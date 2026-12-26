package service

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// Scan one consistent Kubernetes snapshot, discarding each page after use.
// Incomplete snapshots must never produce a green check or sizing advice.
func scanActivePods(ctx context.Context, cs kubernetes.Interface, ns string, visit func(*corev1.Pod)) string {
	opts := metav1.ListOptions{Limit: 250}
	for page := 0; page < 20; page++ {
		pods, err := cs.CoreV1().Pods(ns).List(ctx, opts)
		if err != nil {
			return capabilityState(err, false)
		}
		for i := range pods.Items {
			pod := &pods.Items[i]
			if ns != "" && ns != pod.Namespace {
				return "invalid"
			}
			if pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed {
				visit(pod)
			}
		}
		if pods.Continue == "" {
			return "ready"
		}
		if pods.Continue == opts.Continue {
			break
		}
		opts.Continue = pods.Continue
	}
	return "truncated"
}

func metricSource(prom *PrometheusService) string {
	switch {
	case prom == nil || !prom.Enabled():
		return "unconfigured"
	case prom.showcasePrometheusActive():
		return "demo"
	default:
		return "ready"
	}
}

type metricSeries struct {
	Metric map[string]string   `json:"metric"`
	Value  []json.RawMessage   `json:"value"`
	Values [][]json.RawMessage `json:"values"`
}

func metricData(result *PromQueryResult, kind string) ([]metricSeries, error) {
	var payload struct {
		Type  string         `json:"resultType"`
		Items []metricSeries `json:"result"`
	}
	if result == nil || result.Status != "success" || json.Unmarshal(result.Data, &payload) != nil || payload.Type != kind || payload.Items == nil {
		return nil, fmt.Errorf("unexpected metric response")
	}
	return payload.Items, nil
}

func metricPoint(pair []json.RawMessage) (int64, float64, bool) {
	var ts float64
	var raw string
	if len(pair) != 2 || json.Unmarshal(pair[0], &ts) != nil || ts <= 0 || json.Unmarshal(pair[1], &raw) != nil {
		return 0, 0, false
	}
	val, err := strconv.ParseFloat(raw, 64)
	return int64(ts), val, err == nil && val >= 0 && !math.IsNaN(val) && !math.IsInf(val, 0)
}
