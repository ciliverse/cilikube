package service

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Never cascade-delete an adopted namespace. For a namespace we have just
// created, an incomplete discovery result, an inaccessible resource kind,
// an unexpected object or a changed namespace version all require review.
func (w *namespaceWork) empty(ctx context.Context) bool {
	if w.row.Adopted || w.ns == nil || w.cl.DiscoveryClient == nil || w.cl.DynamicClient == nil {
		return false
	}
	discovery := make(chan []*metav1.APIResourceList, 1)
	go func() {
		resources, err := w.cl.DiscoveryClient.ServerPreferredNamespacedResources()
		if err != nil {
			resources = nil
		}
		discovery <- resources
	}()
	var groups []*metav1.APIResourceList
	select {
	case <-ctx.Done():
		return false
	case groups = <-discovery:
	}
	seenPods := false
	for _, group := range groups {
		gv, err := schema.ParseGroupVersion(group.GroupVersion)
		if err != nil {
			return false
		}
		for _, r := range group.APIResources {
			if !r.Namespaced || strings.Contains(r.Name, "/") || !slices.Contains(r.Verbs, "list") {
				continue
			}
			if gv.Group == "" && r.Name == "pods" {
				seenPods = true
			}
			list, err := w.cl.DynamicClient.Resource(gv.WithResource(r.Name)).Namespace(w.row.Namespace).List(ctx, metav1.ListOptions{Limit: 2})
			if err != nil || list.GetContinue() != "" {
				return false
			}
			for _, item := range list.Items {
				if gv.Group == "" && ((r.Name == "serviceaccounts" && item.GetName() == "default") || (r.Name == "configmaps" && item.GetName() == "kube-root-ca.crt")) {
					continue
				}
				return false
			}
		}
	}
	return seenPods
}

// Reconcile is read-only on Kubernetes. Complete records that match every
// identity can be activated. A vanished namespace can free a reservation
// only through an explicit release request. A live namespace is never
// deleted or silently detached by this endpoint.
func (s ProjectService) Reconcile(ctx context.Context, project, id, namespace string, release bool) (store.ProjectNamespace, error) {
	var row store.ProjectNamespace
	db := s.DB.WithContext(ctx)
	if err := db.First(&row, "project_id=? AND id=?", project, id).Error; err != nil {
		return row, err
	}
	if row.Namespace != namespace {
		return row, ErrProjectChanged
	}
	now, err := store.DatabaseTime(db)
	if err != nil {
		return row, err
	}
	if row.State == "reserving" && now.Sub(row.UpdatedAt) < 2*time.Minute {
		return row, ErrProjectBusy
	}
	cl, err := s.cluster(row.ClusterID)
	if err != nil {
		return row, err
	}
	ns, err := cl.Clientset.CoreV1().Namespaces().Get(ctx, row.Namespace, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return row, ErrProjectCluster
	}
	match := db.Where("id=? AND project_id=? AND updated_at=? AND state=?", id, project, row.UpdatedAt, row.State)
	absent := apierrors.IsNotFound(err) || (row.NamespaceUID != "" && string(ns.UID) != row.NamespaceUID)
	if release {
		if !absent {
			return row, ErrProjectBusy
		}
		q := match.Delete(&store.ProjectNamespace{})
		if q.Error != nil {
			return row, q.Error
		}
		if q.RowsAffected != 1 {
			return row, ErrProjectChanged
		}
		row.State = "released"
		return row, nil
	}
	if absent {
		return row, ErrProjectChanged
	}
	if row.NamespaceUID == "" && !row.Adopted && hasAllocation(ns, row) {
		row.NamespaceUID = string(ns.UID)
	}
	observed := s.inspectNamespace(ctx, row)
	if observed.Health != "ready" && observed.Health != "pending" {
		return row, ErrReview
	}
	row.QuotaUID, row.LimitUID = observed.QuotaUID, observed.LimitUID
	q := match.Model(&store.ProjectNamespace{}).Updates(map[string]any{"state": "active", "namespace_uid": row.NamespaceUID, "quota_uid": row.QuotaUID, "limit_uid": row.LimitUID})
	if q.Error != nil {
		return row, q.Error
	}
	if q.RowsAffected != 1 {
		return row, ErrProjectChanged
	}
	row.State = "active"
	return row, nil
}

// Retry only completes missing objects after an interrupted initialization.
// It cannot overwrite an existing policy, replace the namespace or modify an
// active allocation. The conditional update is also a cross-replica lock.
func (s ProjectService) Retry(ctx context.Context, project, id, namespace string) (store.ProjectNamespace, error) {
	db := s.DB.WithContext(ctx)
	var row store.ProjectNamespace
	if err := db.First(&row, "project_id=? AND id=?", project, id).Error; err != nil {
		return row, err
	}
	now, err := store.DatabaseTime(db)
	if err != nil {
		return row, err
	}
	if row.Namespace != namespace || row.State == "active" || row.State == "reserving" && now.Sub(row.UpdatedAt) < 2*time.Minute {
		return row, ErrProjectBusy
	}
	cl, err := s.cluster(row.ClusterID)
	if err != nil {
		return row, err
	}
	api := cl.Clientset.CoreV1()
	ns, err := api.Namespaces().Get(ctx, row.Namespace, metav1.GetOptions{})
	if err != nil {
		return row, ErrProjectCluster
	}
	if row.NamespaceUID == "" && !row.Adopted && hasAllocation(ns, row) {
		row.NamespaceUID = string(ns.UID)
	}
	w := namespaceWork{service: s, row: row, cl: cl}
	if w.checkNamespace(ctx) != nil {
		return row, ErrProjectChanged
	}
	claim := db.Model(&store.ProjectNamespace{}).Where("id=? AND updated_at=? AND state=?", id, row.UpdatedAt, row.State).Updates(map[string]any{"state": "reserving", "namespace_uid": row.NamespaceUID})
	if claim.Error != nil {
		return row, claim.Error
	}
	if claim.RowsAffected != 1 {
		return row, ErrProjectChanged
	}
	w.row.State = "reserving"
	failed := func() (store.ProjectNamespace, error) {
		back, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		_ = w.record(back, "review")
		return w.row, ErrReview
	}
	quota, err := api.ResourceQuotas(namespace).Get(ctx, projectResource, metav1.GetOptions{})
	if apierrors.IsNotFound(err) && w.checkNamespace(ctx) == nil {
		quota, err = api.ResourceQuotas(namespace).Create(ctx, &corev1.ResourceQuota{ObjectMeta: managedMeta(row), Spec: quotaSpec(row.Allocation)}, metav1.CreateOptions{})
		if err == nil {
			w.row.QuotaUID = string(quota.UID)
		}
	}
	if err != nil || !hasAllocation(quota, row) || (w.row.QuotaUID != "" && w.row.QuotaUID != string(quota.UID)) || !equality.Semantic.DeepEqual(quota.Spec, quotaSpec(row.Allocation)) {
		return failed()
	}
	w.row.QuotaUID = string(quota.UID)
	if w.record(ctx, "reserving") != nil || w.checkNamespace(ctx) != nil {
		return failed()
	}
	_, err = api.LimitRanges(namespace).Get(ctx, projectResource, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		list, listErr := api.LimitRanges(namespace).List(ctx, metav1.ListOptions{Limit: 1})
		if listErr != nil || len(list.Items) > 0 {
			return failed()
		}
		lr, createErr := api.LimitRanges(namespace).Create(ctx, &corev1.LimitRange{ObjectMeta: managedMeta(row), Spec: limitSpec(row.Allocation)}, metav1.CreateOptions{})
		if createErr != nil {
			return failed()
		}
		w.row.LimitUID = string(lr.UID)
	} else if err != nil {
		return failed()
	}
	checked := s.inspectNamespace(ctx, w.row)
	if checked.Health != "ready" && checked.Health != "pending" {
		return failed()
	}
	w.row.LimitUID = checked.LimitUID
	if w.record(ctx, "active") != nil {
		return w.row, ErrReview
	}
	return w.row, nil
}
