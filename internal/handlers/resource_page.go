package handlers

import (
	"errors"
	"regexp"
	"strings"

	"github.com/ciliverse/cilikube/internal/service"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

type resourcePage struct {
	Metadata metav1.ListMeta              `json:"metadata"`
	Items    []any                        `json:"items"`
	Budgets  map[string]service.PodBudget `json:"budgets,omitempty"`
}

type pageFilter struct {
	needle    string
	namesOnly bool
	allow     func(string) bool
	uids      map[string]bool
}

var resourceUID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// A favorite is an object identity, never a grant or a name. Keep the query
// bounded and reject empty or ambiguous filters instead of listing everything.
func favoriteUIDs(view string, params []string) (map[string]bool, error) {
	if len(params) == 0 {
		return nil, nil
	}
	if view != "page" || len(params) != 1 || len(params[0]) > 25*65-1 {
		return nil, errors.New("matchUID requires a single list of 1 to 25 UIDs with view=page")
	}
	ids := strings.Split(params[0], ",")
	if len(ids) > 25 {
		return nil, errors.New("matchUID supports at most 25 UIDs")
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !resourceUID.MatchString(id) || wanted[id] {
			return nil, errors.New("invalid or repeated UID in matchUID")
		}
		wanted[id] = true
	}
	return wanted, nil
}

// Consume whole upstream pages. Never truncate a page and advance its opaque
// cursor: doing so would lose matches. Bound the work per HTTP request when
// the name filter or namespace grants eliminate many consecutive pages.
func readResourcePage(load func(string) (runtime.Object, error), token, kind string, filter pageFilter) (*resourcePage, error) {
	page := &resourcePage{Items: []any{}}
	for scanned := 0; scanned < 10; scanned++ {
		list, err := load(token)
		if err != nil {
			return nil, err
		}
		info, err := meta.ListAccessor(list)
		if err != nil {
			return nil, err
		}
		page.Metadata.ResourceVersion = info.GetResourceVersion()
		page.Metadata.Continue = info.GetContinue()
		if filter.allow == nil && filter.needle == "" && filter.uids == nil {
			page.Metadata.RemainingItemCount = info.GetRemainingItemCount()
		}
		err = meta.EachListItem(list, func(item runtime.Object) error {
			obj, err := meta.Accessor(item)
			if err != nil {
				return err
			}
			ns := obj.GetNamespace()
			if kind == "namespaces" {
				ns = obj.GetName()
			}
			if filter.allow != nil && (ns != "" || kind == "namespaces") && (ns == "" || !filter.allow(ns)) {
				return nil
			}
			if filter.uids != nil && !filter.uids[string(obj.GetUID())] {
				return nil
			}
			if filter.needle != "" && !strings.Contains(strings.ToLower(obj.GetName()), filter.needle) {
				return nil
			}
			if filter.namesOnly {
				page.Items = append(page.Items, map[string]any{"metadata": map[string]string{
					"name": obj.GetName(), "namespace": obj.GetNamespace(),
				}})
				return nil
			}
			page.Items = append(page.Items, item)
			if pod, ok := item.(*corev1.Pod); ok {
				if page.Budgets == nil {
					page.Budgets = make(map[string]service.PodBudget)
				}
				page.Budgets[pod.Namespace+"/"+pod.Name] = service.BudgetForPod(pod)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if page.Metadata.Continue == "" {
			break
		}
		if token == page.Metadata.Continue {
			return nil, errors.New("resource cursor did not advance")
		}
		if len(page.Items) > 0 {
			break
		}
		token = page.Metadata.Continue
	}
	return page, nil
}
