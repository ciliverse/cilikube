package service

import (
	"context"
	"regexp"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

var reportID = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)

// Iterate a fixed Kubernetes collection in bounded pages. Callers discard all
// projected rows on an error, including a denial on a subsequent page.
func reportPages(ctx context.Context, client dynamic.Interface, gvr schema.GroupVersionResource, ns string, perPage, pages int, visit func(*unstructured.Unstructured)) string {
	if client == nil {
		return "missing"
	}
	resource := client.Resource(gvr).Namespace(ns)
	opts := metav1.ListOptions{Limit: int64(perPage)}
	seen := 0
	for range pages {
		list, err := resource.List(ctx, opts)
		if err != nil {
			state := capabilityState(err, false)
			// Only the first page can establish an absent API. Losing a
			// collection halfway through must not trigger version fallback.
			if state == "missing" && opts.Continue != "" {
				return "unavailable"
			}
			return state
		}
		if list == nil {
			return "invalid"
		}
		for i := range list.Items {
			if seen >= perPage*pages {
				return "truncated"
			}
			item := &list.Items[i]
			if ns != "" && item.GetNamespace() != ns {
				return "invalid"
			}
			visit(item)
			seen++
		}
		if list.GetContinue() == "" {
			if seen == 0 {
				return "noData"
			}
			return "ready"
		}
		if list.GetContinue() == opts.Continue {
			break
		}
		opts.Continue = list.GetContinue()
	}
	return "truncated"
}

func usablePage(state string) bool {
	return state == "ready" || state == "truncated" || state == "noData"
}

func reportField(obj map[string]any, fields ...string) string {
	value, _, _ := unstructured.NestedString(obj, fields...)
	if len(value) > 512 {
		return ""
	}
	return value
}
