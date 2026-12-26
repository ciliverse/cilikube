package service

import (
	"context"
	"sync"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/k8s"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	projectResource = "cilikube-project"
	projectLabel    = "cilikube.io/project"
	allocationLabel = "cilikube.io/allocation"
)

type ProjectDetail struct {
	ProjectSummary
	Members     []MemberView   `json:"members,omitempty"`
	Namespaces  []ProjectUsage `json:"namespaces"`
	Observed    store.Budget   `json:"observed"`
	Samples     int            `json:"samples"`
	CollectedAt time.Time      `json:"collectedAt"`
}

type ProjectUsage struct {
	store.ProjectNamespace
	Health string        `json:"health"`
	Used   *store.Budget `json:"used,omitempty"`
}

func budgetResources(cpu, mem int64) corev1.ResourceList {
	return corev1.ResourceList{
		corev1.ResourceCPU:    *resource.NewMilliQuantity(cpu, resource.DecimalSI),
		corev1.ResourceMemory: *resource.NewQuantity(mem<<20, resource.BinarySI),
	}
}

func quotaSpec(b store.Budget) corev1.ResourceQuotaSpec {
	limits := budgetResources(b.CPUMilli, b.MemoryMi)
	return corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{
		corev1.ResourceRequestsCPU:     limits.Cpu().DeepCopy(),
		corev1.ResourceLimitsCPU:       limits.Cpu().DeepCopy(),
		corev1.ResourceRequestsMemory:  limits.Memory().DeepCopy(),
		corev1.ResourceLimitsMemory:    limits.Memory().DeepCopy(),
		corev1.ResourceRequestsStorage: *resource.NewQuantity(b.StorageGi<<30, resource.BinarySI),
		corev1.ResourcePods:            *resource.NewQuantity(b.Pods, resource.DecimalSI),
	}}
}

func limitSpec(b store.Budget) corev1.LimitRangeSpec {
	return corev1.LimitRangeSpec{Limits: []corev1.LimitRangeItem{{
		Type:           corev1.LimitTypeContainer,
		DefaultRequest: budgetResources(min(b.CPUMilli, 100), min(b.MemoryMi, 128)),
		Default:        budgetResources(min(b.CPUMilli, 500), min(b.MemoryMi, 512)),
		Max:            budgetResources(b.CPUMilli, b.MemoryMi),
	}}}
}

// A missing status is not a zero sample. Round positive partial units up.
func observedBudget(used corev1.ResourceList) *store.Budget {
	cpu, c := used[corev1.ResourceRequestsCPU]
	mem, m := used[corev1.ResourceRequestsMemory]
	storage, s := used[corev1.ResourceRequestsStorage]
	pods, p := used[corev1.ResourcePods]
	if !c || !m || !s || !p {
		return nil
	}
	ceil := func(bytes, unit int64) int64 {
		if bytes <= 0 {
			return 0
		}
		return 1 + (bytes-1)/unit
	}
	return &store.Budget{CPUMilli: cpu.MilliValue(), MemoryMi: ceil(mem.Value(), 1<<20), StorageGi: ceil(storage.Value(), 1<<30), Pods: pods.Value()}
}

func managedMeta(row store.ProjectNamespace) metav1.ObjectMeta {
	return metav1.ObjectMeta{Name: projectResource, Namespace: row.Namespace, Labels: map[string]string{projectLabel: row.ProjectID, allocationLabel: row.ID}}
}

func hasAllocation(o metav1.Object, row store.ProjectNamespace) bool {
	return o.GetLabels()[projectLabel] == row.ProjectID && o.GetLabels()[allocationLabel] == row.ID && o.GetUID() != "" && o.GetDeletionTimestamp() == nil
}

func (s ProjectService) cluster(id string) (*k8s.Client, error) {
	if s.Client == nil {
		return nil, ErrProjectCluster
	}
	cl, err := s.Client(id)
	if err != nil || cl == nil || cl.Clientset == nil || cl.Config == nil || k8s.IsShowcaseConfig(cl.Config) {
		return nil, ErrProjectCluster
	}
	return cl, nil
}

func (s ProjectService) inspectNamespace(ctx context.Context, row store.ProjectNamespace) ProjectUsage {
	out := ProjectUsage{ProjectNamespace: row, Health: "unknown"}
	cl, err := s.cluster(row.ClusterID)
	if err != nil {
		return out
	}
	api := cl.Clientset.CoreV1()
	ns, err := api.Namespaces().Get(ctx, row.Namespace, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		out.Health = "missing"
		return out
	}
	if err != nil {
		return out
	}
	if string(ns.UID) != row.NamespaceUID || ns.DeletionTimestamp != nil {
		out.Health = "replaced"
		return out
	}
	if !row.Adopted && !hasAllocation(ns, row) {
		out.Health = "drift"
		return out
	}
	quota, err := api.ResourceQuotas(row.Namespace).Get(ctx, projectResource, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		out.Health = "drift"
		return out
	}
	if err != nil {
		return out
	}
	if !hasAllocation(quota, row) || (row.QuotaUID != "" && row.QuotaUID != string(quota.UID)) || !equality.Semantic.DeepEqual(quota.Spec, quotaSpec(row.Allocation)) {
		out.Health = "drift"
		return out
	}
	out.QuotaUID = string(quota.UID)
	lr, err := api.LimitRanges(row.Namespace).Get(ctx, projectResource, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		out.Health = "drift"
		return out
	}
	if err != nil {
		return out
	}
	if !hasAllocation(lr, row) || (row.LimitUID != "" && row.LimitUID != string(lr.UID)) || !equality.Semantic.DeepEqual(lr.Spec, limitSpec(row.Allocation)) {
		out.Health = "drift"
		return out
	}
	out.LimitUID = string(lr.UID)
	out.Health = "ready"
	out.Used = observedBudget(quota.Status.Used)
	if out.Used == nil {
		out.Health = "pending"
	}
	return out
}

func (s ProjectService) Detail(ctx context.Context, uid uint, admin bool, id string) (ProjectDetail, error) {
	var out ProjectDetail
	list, err := s.List(ctx, uid, admin, id)
	if err != nil {
		return out, err
	}
	if id == "" || len(list) != 1 {
		return out, ErrProjectInvalid
	}
	out.ProjectSummary = list[0]
	db := s.DB.WithContext(ctx)
	if admin {
		err = db.Raw(`SELECT m.user_id,u.username,m.role,'team' AS source FROM team_members m
            JOIN users u ON u.id=m.user_id AND u.deleted_at IS NULL WHERE m.team_id=?
            UNION ALL SELECT m.user_id,u.username,m.role,m.source FROM project_members m
            JOIN users u ON u.id=m.user_id AND u.deleted_at IS NULL WHERE m.project_id=? ORDER BY username,source`, out.TeamID, id).Scan(&out.Members).Error
		if err != nil {
			return out, err
		}
	}
	var rows []store.ProjectNamespace
	if err = db.Where("project_id=?", id).Order("cluster_id,namespace").Find(&rows).Error; err != nil {
		return out, err
	}
	out.Namespaces = make([]ProjectUsage, len(rows))
	out.Allocated = store.Budget{}
	out.Count, out.Pending = len(rows), 0
	// Bound both the number of concurrent clients and time spent on a
	// disconnected cluster. Preserve the recorded allocation on timeout.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	work := make(chan int, len(rows))
	for i, row := range rows {
		out.Allocated = out.Allocated.Add(row.Allocation)
		if row.State != "active" {
			out.Pending++
		}
		if !admin {
			rows[i].CreatedBy = 0
		}
		work <- i
	}
	close(work)
	var wg sync.WaitGroup
	for range min(len(rows), 6) {
		wg.Go(func() {
			for i := range work {
				deadline, finish := context.WithTimeout(ctx, 4*time.Second)
				out.Namespaces[i] = s.inspectNamespace(deadline, rows[i])
				finish()
			}
		})
	}
	wg.Wait()
	for _, ns := range out.Namespaces {
		if ns.Used != nil {
			out.Samples++
			out.Observed = out.Observed.Add(*ns.Used)
		}
	}
	out.CollectedAt = time.Now().UTC()
	return out, nil
}
