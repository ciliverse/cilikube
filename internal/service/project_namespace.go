package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

type AllocationInput struct {
	ClusterID  string       `json:"clusterId"`
	Namespace  string       `json:"namespace"`
	Adopt      bool         `json:"adopt"`
	Allocation store.Budget `json:"allocation"`
}
type AllocationPlan struct {
	AllocationInput
	ProjectID       string                   `json:"projectId"`
	Revision        int64                    `json:"revision"`
	NamespaceUID    string                   `json:"namespaceUid,omitempty"`
	ResourceVersion string                   `json:"resourceVersion,omitempty"`
	Quota           corev1.ResourceQuotaSpec `json:"quota"`
	LimitRange      corev1.LimitRangeSpec    `json:"limitRange"`
}
type AllocationPreview struct {
	Plan      AllocationPlan `json:"plan"`
	Ticket    string         `json:"ticket"`
	ExpiresAt time.Time      `json:"expiresAt"`
}

func allocationBinding(cl *k8s.Client, id, cluster string) string {
	return fmt.Sprintf("project\x00%s\x00%s\x00%s\x00%x", id, cluster, cl.Config.Host, sha256.Sum256(cl.Config.CAData))
}

func (s ProjectService) Preview(ctx context.Context, user uint, id string, in AllocationInput) (AllocationPreview, error) {
	var out AllocationPreview
	if uuid.Validate(id) != nil || in.ClusterID == "" || len(in.ClusterID) > 36 || !in.Allocation.Valid() ||
		len(validation.IsDNS1123Label(in.Namespace)) != 0 || strings.HasPrefix(in.Namespace, "kube-") ||
		strings.HasPrefix(in.Namespace, "ck-drill-") || in.Namespace == "default" {
		return out, ErrProjectInvalid
	}
	projects, err := s.List(ctx, user, true, id)
	if err != nil {
		return out, err
	}
	p := projects[0]
	if !p.Budget.Covers(p.Allocated.Add(in.Allocation)) {
		return out, ErrBudgetExceeded
	}
	var count int64
	if err = s.DB.WithContext(ctx).Model(&store.ProjectNamespace{}).Where("cluster_id=? AND namespace=?", in.ClusterID, in.Namespace).Count(&count).Error; err != nil {
		return out, err
	}
	if count != 0 {
		return out, ErrProjectChanged
	}
	cl, err := s.cluster(in.ClusterID)
	if err != nil {
		return out, err
	}
	plan := AllocationPlan{AllocationInput: in, ProjectID: id, Revision: p.Revision, Quota: quotaSpec(in.Allocation), LimitRange: limitSpec(in.Allocation)}
	api := cl.Clientset.CoreV1()
	ns, err := api.Namespaces().Get(ctx, in.Namespace, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return out, ErrProjectCluster
	}
	if in.Adopt {
		if err != nil || ns.UID == "" || ns.DeletionTimestamp != nil || ns.Labels[allocationLabel] != "" {
			return out, ErrProjectChanged
		}
		plan.NamespaceUID, plan.ResourceVersion = string(ns.UID), ns.ResourceVersion
		if _, err := api.ResourceQuotas(in.Namespace).Get(ctx, projectResource, metav1.GetOptions{}); err == nil {
			return out, ErrProjectChanged
		} else if !apierrors.IsNotFound(err) {
			return out, ErrProjectCluster
		}
		// A second LimitRange can conflict with an existing default.
		ranges, err := api.LimitRanges(in.Namespace).List(ctx, metav1.ListOptions{Limit: 1})
		if err != nil {
			return out, ErrProjectCluster
		}
		if len(ranges.Items) > 0 {
			return out, ErrProjectChanged
		}
	} else if err == nil {
		return out, ErrProjectChanged
	}
	out.Plan = plan
	out.Ticket, out.ExpiresAt, err = store.IssueConfirmation(ctx, s.DB, user, allocationBinding(cl, id, in.ClusterID), plan, time.Now())
	return out, err
}

// Reserve before touching the cluster. The project row serializes competing
// reservations and budget edits; the unique cluster/namespace key spans teams.
func (s ProjectService) reserve(ctx context.Context, user uint, plan AllocationPlan) (store.ProjectNamespace, error) {
	row := store.ProjectNamespace{ID: uuid.NewString(), ProjectID: plan.ProjectID, ClusterID: plan.ClusterID, Namespace: plan.Namespace,
		Allocation: plan.Allocation, Adopted: plan.Adopt, NamespaceUID: plan.NamespaceUID, CreatedBy: user, State: "reserving"}
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		p, allocated, err := lockProject(tx, plan.ProjectID, plan.Revision)
		if err != nil {
			return err
		}
		if !row.Allocation.Valid() || !p.Budget.Covers(allocated.Add(row.Allocation)) {
			return ErrBudgetExceeded
		}
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id").First(&store.Cluster{}, "id=?", row.ClusterID).Error; err != nil {
			return ErrProjectCluster
		}
		q := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
		if q.Error != nil {
			return q.Error
		}
		if q.RowsAffected != 1 {
			return ErrProjectChanged
		}
		return nil
	})
	return row, err
}

func (s ProjectService) Confirm(ctx context.Context, user uint, project, cluster, ticket string) (store.ProjectNamespace, error) {
	var row store.ProjectNamespace
	cl, err := s.cluster(cluster)
	if err != nil {
		return row, err
	}
	var plan AllocationPlan
	if err := store.ConsumeConfirmation(ctx, s.DB, user, allocationBinding(cl, project, cluster), ticket, time.Now(), &plan); err != nil {
		return row, err
	}
	if plan.ClusterID != cluster || plan.ProjectID != project {
		return row, ErrProjectChanged
	}
	row, err = s.reserve(ctx, user, plan)
	if err != nil {
		return store.ProjectNamespace{}, err
	}
	work := namespaceWork{service: s, cl: cl, row: row}
	if err = work.initialize(ctx, plan); err != nil {
		// Do not tie cleanup to the caller's HTTP connection.
		return work.row, work.compensate(err)
	}
	// A failed database response after Kubernetes accepted both objects is
	// ambiguous. Keep the full reservation and reconcile by identity.
	if err = work.record(ctx, "active"); err != nil {
		return work.row, ErrReview
	}
	return work.row, nil
}

type namespaceWork struct {
	service ProjectService
	cl      *k8s.Client
	row     store.ProjectNamespace
	ns      *corev1.Namespace
	quota   *corev1.ResourceQuota
	limits  *corev1.LimitRange
}

func (w *namespaceWork) record(ctx context.Context, state string) error {
	q := w.service.DB.WithContext(ctx).Model(&store.ProjectNamespace{}).Where("id=? AND state='reserving'", w.row.ID).
		Updates(map[string]any{"state": state, "namespace_uid": w.row.NamespaceUID, "quota_uid": w.row.QuotaUID, "limit_uid": w.row.LimitUID})
	if q.Error != nil {
		return q.Error
	}
	if q.RowsAffected != 1 {
		return ErrProjectChanged
	}
	w.row.State = state
	return nil
}

func (w *namespaceWork) checkNamespace(ctx context.Context) error {
	ns, err := w.cl.Clientset.CoreV1().Namespaces().Get(ctx, w.row.Namespace, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if ns.UID == "" || string(ns.UID) != w.row.NamespaceUID || ns.DeletionTimestamp != nil || (!w.row.Adopted && !hasAllocation(ns, w.row)) {
		return ErrProjectChanged
	}
	return nil
}

func (w *namespaceWork) initialize(ctx context.Context, plan AllocationPlan) error {
	api := w.cl.Clientset.CoreV1()
	ns := w.row.Namespace
	if plan.Adopt {
		live, err := api.Namespaces().Get(ctx, ns, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if string(live.UID) != plan.NamespaceUID || live.ResourceVersion != plan.ResourceVersion || live.DeletionTimestamp != nil {
			return ErrProjectChanged
		}
		ranges, err := api.LimitRanges(ns).List(ctx, metav1.ListOptions{Limit: 1})
		if err != nil {
			return err
		}
		if len(ranges.Items) != 0 {
			return ErrProjectChanged
		}
	} else {
		created, err := api.Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns, Labels: managedMeta(w.row).Labels}}, metav1.CreateOptions{})
		if err != nil {
			return err
		}
		w.ns = created
		w.row.NamespaceUID = string(created.UID)
		if err = w.record(ctx, "reserving"); err != nil {
			return err
		}
	}
	if err := w.checkNamespace(ctx); err != nil {
		return err
	}
	quota, err := api.ResourceQuotas(ns).Create(ctx, &corev1.ResourceQuota{ObjectMeta: managedMeta(w.row), Spec: quotaSpec(w.row.Allocation)}, metav1.CreateOptions{})
	if err != nil {
		return err
	}
	w.quota = quota
	w.row.QuotaUID = string(quota.UID)
	if err = w.record(ctx, "reserving"); err != nil {
		return err
	}
	if err = w.checkNamespace(ctx); err != nil {
		return err
	}
	limits, err := api.LimitRanges(ns).Create(ctx, &corev1.LimitRange{ObjectMeta: managedMeta(w.row), Spec: limitSpec(w.row.Allocation)}, metav1.CreateOptions{})
	if err != nil {
		return err
	}
	w.limits = limits
	w.row.LimitUID = string(limits.UID)
	observed := w.service.inspectNamespace(ctx, w.row)
	if observed.Health != "ready" && observed.Health != "pending" {
		return ErrReview
	}
	return nil
}

func projectDelete(object metav1.Object) metav1.DeleteOptions {
	uid, version := object.GetUID(), object.GetResourceVersion()
	return metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &version}}
}

func removed(err error) bool { return err == nil || apierrors.IsNotFound(err) }

// Only a definite API rejection is eligible for rollback. A timeout may
// follow a committed write, so unknown outcomes keep their reservation.
func (w *namespaceWork) compensate(cause error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	definite := apierrors.IsForbidden(cause) || apierrors.IsInvalid(cause) || apierrors.IsUnauthorized(cause) || apierrors.IsAlreadyExists(cause) || errors.Is(cause, ErrProjectChanged) || apierrors.IsNotFound(cause)
	api := w.cl.Clientset.CoreV1()
	ns := w.row.Namespace
	safe := definite
	if w.quota != nil || w.limits != nil || w.ns != nil {
		safe = safe && w.checkNamespace(ctx) == nil
	}
	if safe && w.limits != nil {
		safe = hasAllocation(w.limits, w.row) && removed(api.LimitRanges(ns).Delete(ctx, projectResource, projectDelete(w.limits)))
	}
	if safe && w.quota != nil {
		safe = hasAllocation(w.quota, w.row) && removed(api.ResourceQuotas(ns).Delete(ctx, projectResource, projectDelete(w.quota)))
	}
	if safe && w.ns != nil {
		safe = hasAllocation(w.ns, w.row) && w.empty(ctx) && removed(api.Namespaces().Delete(ctx, ns, projectDelete(w.ns)))
	}
	if safe {
		q := w.service.DB.WithContext(ctx).Delete(&store.ProjectNamespace{}, "id=? AND state='reserving'", w.row.ID)
		if q.Error == nil && q.RowsAffected == 1 {
			if errors.Is(cause, ErrProjectChanged) || apierrors.IsAlreadyExists(cause) {
				return ErrProjectChanged
			}
			return ErrInitialization
		}
	}
	fresh, finish := context.WithTimeout(context.Background(), 3*time.Second)
	defer finish()
	_ = w.record(fresh, "review")
	return ErrReview
}
