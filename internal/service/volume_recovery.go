package service

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"gorm.io/gorm"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

const sampleLabel = "cilikube.io/recovery-sample"
const drillLabel = "cilikube.io/drill"
const backupUIDLabel = "velero.io/backup-uid"
const pvcUIDLabel = "velero.io/pvc-uid"

func veleroResource(plural string) schema.GroupVersionResource {
	version := "v1"
	if plural == "datauploads" || plural == "datadownloads" {
		version = "v2alpha1"
	}
	return schema.GroupVersionResource{Group: "velero.io", Version: version, Resource: plural}
}

type VolumeRecovery struct {
	DB        *gorm.DB
	CS        kubernetes.Interface
	Dynamic   dynamic.Interface
	ClusterID string
	Namespace string
	Velero    string
}
type RecoveryClaim struct {
	ObjectVersion
	StorageClass string `json:"storageClass"`
	Phase        string `json:"phase"`
	Sample       bool   `json:"sample"`
}
type StorageLocation struct {
	ObjectVersion
	Phase    string `json:"phase"`
	ReadOnly bool   `json:"readOnly"`
}
type RecoveryData struct {
	ObjectVersion
	Kind     string `json:"kind"`
	Claim    string `json:"claim"`
	ClaimUID string `json:"claimUid"`
	Phase    string `json:"phase"`
	Identity string `json:"identity"`
	HasData  bool   `json:"hasData"`
}
type RecoveryPoint struct {
	ObjectVersion
	Phase       string         `json:"phase"`
	Location    string         `json:"location"`
	StartedAt   *time.Time     `json:"startedAt,omitempty"`
	CompletedAt *time.Time     `json:"completedAt,omitempty"`
	ExpiresAt   *time.Time     `json:"expiresAt,omitempty"`
	Volumes     []RecoveryData `json:"volumes"`
	CanRestore  bool           `json:"canRestore"`
}
type RecoveryRun struct {
	store.VolumeOperation
	Phase    string `json:"phase"`
	Download string `json:"download,omitempty"`
}
type RecoveryReport struct {
	ClusterID   string            `json:"clusterId"`
	Namespace   string            `json:"namespace"`
	Velero      string            `json:"velero,omitempty"`
	CollectedAt time.Time         `json:"collectedAt"`
	Full        bool              `json:"full"`
	CanManage   bool              `json:"canManage"`
	Sources     map[string]string `json:"sources"`
	Claims      []RecoveryClaim   `json:"claims"`
	Classes     []string          `json:"classes"`
	Drivers     []string          `json:"drivers"`
	Snapshots   []RecoveryData    `json:"snapshots"`
	Locations   []StorageLocation `json:"locations"`
	Points      []RecoveryPoint   `json:"points"`
	Runs        []RecoveryRun     `json:"runs"`
}

func recoveryTime(item *unstructured.Unstructured, key string) *time.Time {
	ts, err := time.Parse(time.RFC3339Nano, reportField(item.Object, "status", key))
	if err != nil || ts.IsZero() {
		return nil
	}
	return &ts
}
func recoveryPhase(item *unstructured.Unstructured) string {
	if item.GetDeletionTimestamp() != nil {
		return "Deleting"
	}
	phase := reportField(item.Object, "status", "phase")
	switch phase {
	case "New", "Accepted", "Prepared", "InProgress", "WaitingForPluginOperations", "WaitingForPluginOperationsPartiallyFailed", "Finalizing", "FinalizingPartiallyFailed", "Completed", "Failed", "FailedValidation", "PartiallyFailed", "Deleting", "Canceled", "Canceling", "Available", "Unavailable":
		return phase
	default:
		return "Unknown"
	}
}
func backupIncludes(item *unstructured.Unstructured, ns string) bool {
	include, ok, err := unstructured.NestedStringSlice(item.Object, "spec", "includedNamespaces")
	exclude, _, excludeErr := unstructured.NestedStringSlice(item.Object, "spec", "excludedNamespaces")
	return err == nil && excludeErr == nil && (!ok || len(include) == 0 || slices.Contains(include, "*") || slices.Contains(include, ns)) && !slices.Contains(exclude, ns)
}
func (v VolumeRecovery) read(ctx context.Context, r *RecoveryReport, gvr schema.GroupVersionResource, ns string) []*unstructured.Unstructured {
	var items []*unstructured.Unstructured
	state := reportPages(ctx, v.Dynamic, gvr, ns, 50, 10, func(obj *unstructured.Unstructured) {
		if objectVersion(obj).valid() {
			items = append(items, obj)
		}
	})
	r.Sources[gvr.Resource] = state
	if !usablePage(state) {
		return nil
	}
	return items
}

func (r *RecoveryReport) identity(name, uid string) string {
	if uid == "" {
		return "unknown"
	}
	for _, c := range r.Claims {
		if c.Name == name {
			if uid == c.UID {
				return "matched"
			}
			return "replaced"
		}
	}
	if r.Sources["persistentvolumeclaims"] == "ready" || r.Sources["persistentvolumeclaims"] == "noData" {
		return "missing"
	}
	return "unknown"
}
func (v VolumeRecovery) Report(ctx context.Context, full, manage bool) RecoveryReport {
	ctx, stop := context.WithTimeout(ctx, 12*time.Second)
	defer stop()
	r := RecoveryReport{ClusterID: v.ClusterID, Namespace: v.Namespace, Full: full, CanManage: full && manage && v.DB != nil && v.Dynamic != nil, CollectedAt: time.Now().UTC(),
		Sources: map[string]string{}, Claims: []RecoveryClaim{}, Classes: []string{}, Drivers: []string{}, Snapshots: []RecoveryData{}, Locations: []StorageLocation{}, Points: []RecoveryPoint{}, Runs: []RecoveryRun{}}
	claims, err := v.CS.CoreV1().PersistentVolumeClaims(v.Namespace).List(ctx, metav1.ListOptions{Limit: 500})
	state := capabilityState(err, true)
	if err == nil {
		if claims.Continue != "" {
			state = "truncated"
		} else if len(claims.Items) == 0 {
			state = "noData"
		}
		for i := range claims.Items {
			c := &claims.Items[i]
			if c.Namespace != v.Namespace || !objectVersion(c).valid() {
				continue
			}
			entry := RecoveryClaim{ObjectVersion: objectVersion(c), Phase: string(c.Status.Phase), Sample: c.Labels[sampleLabel] == "true" && c.DeletionTimestamp == nil}
			if c.Spec.StorageClassName != nil {
				entry.StorageClass = *c.Spec.StorageClassName
			}
			r.Claims = append(r.Claims, entry)
		}
	}
	r.Sources["persistentvolumeclaims"] = state
	for _, snap := range v.read(ctx, &r, volumeSnapshots, v.Namespace) {
		name := reportField(snap.Object, "spec", "source", "persistentVolumeClaimName")
		if len(validation.IsDNS1123Subdomain(name)) > 0 {
			continue
		}
		ready, _, _ := unstructured.NestedBool(snap.Object, "status", "readyToUse")
		_, failed, _ := unstructured.NestedMap(snap.Object, "status", "error")
		phase := "Pending"
		switch {
		case snap.GetDeletionTimestamp() != nil:
			phase = "Deleting"
		case failed:
			phase = "Failed"
		case ready:
			phase = "Ready"
		}
		uid := snap.GetAnnotations()[sourceClaimAnnotation]
		if !reportID.MatchString(uid) {
			uid = ""
		}
		r.Snapshots = append(r.Snapshots, RecoveryData{ObjectVersion: objectVersion(snap), Kind: "snapshot", Claim: name, ClaimUID: uid, Phase: phase, Identity: r.identity(name, uid)})
	}
	// A namespace grant must never be used to read the Velero system namespace.
	if !full {
		return r
	}
	r.Velero = v.Velero
	for _, c := range v.read(ctx, &r, snapshotClasses, "") {
		if driver := reportField(c.Object, "driver"); len(validation.IsDNS1123Subdomain(driver)) == 0 && c.GetDeletionTimestamp() == nil {
			r.Classes = append(r.Classes, c.GetName()+" / "+driver)
		}
	}
	for _, driver := range v.read(ctx, &r, schema.GroupVersionResource{Group: "storage.k8s.io", Version: "v1", Resource: "csidrivers"}, "") {
		if driver.GetDeletionTimestamp() == nil {
			r.Drivers = append(r.Drivers, driver.GetName())
		}
	}
	read := func(resource string) []*unstructured.Unstructured {
		return v.read(ctx, &r, veleroResource(resource), v.Velero)
	}
	for _, item := range read("backupstoragelocations") {
		r.Locations = append(r.Locations, StorageLocation{objectVersion(item), recoveryPhase(item), reportField(item.Object, "spec", "accessMode") == "ReadOnly"})
	}
	data := map[string][]RecoveryData{}
	for _, plural := range []string{"datauploads", "podvolumebackups"} {
		for _, item := range read(plural) {
			labels := item.GetLabels()
			namespace, name, kind := reportField(item.Object, "spec", "sourceNamespace"), reportField(item.Object, "spec", "sourcePVC"), "upload"
			if plural == "podvolumebackups" {
				namespace = reportField(item.Object, "spec", "pod", "namespace")
				name = item.GetAnnotations()["velero.io/pvc-name"]
				kind = "files"
			}
			if namespace != v.Namespace || len(validation.IsDNS1123Subdomain(name)) > 0 || !reportID.MatchString(labels[backupUIDLabel]) {
				continue
			}
			uid := labels[pvcUIDLabel]
			if !reportID.MatchString(uid) {
				uid = ""
			}
			phase := recoveryPhase(item)
			evidence := RecoveryData{ObjectVersion: objectVersion(item), Kind: kind, Claim: name, ClaimUID: uid, Identity: r.identity(name, uid), Phase: phase, HasData: phase == "Completed" && reportField(item.Object, "status", "snapshotID") != ""}
			data[labels[backupUIDLabel]] = append(data[labels[backupUIDLabel]], evidence)
		}
	}
	backups := map[string]string{}
	for _, item := range read("backups") {
		if !backupIncludes(item, v.Namespace) {
			continue
		}
		uid := string(item.GetUID())
		p := RecoveryPoint{ObjectVersion: objectVersion(item), Location: reportField(item.Object, "spec", "storageLocation"), Phase: recoveryPhase(item), StartedAt: recoveryTime(item, "startTimestamp"), CompletedAt: recoveryTime(item, "completionTimestamp"), ExpiresAt: recoveryTime(item, "expiration"), Volumes: append([]RecoveryData{}, data[uid]...)}
		if len(validation.IsDNS1123Subdomain(p.Location)) != 0 {
			p.Location = ""
		}
		backups[p.UID] = p.Phase
		r.Points = append(r.Points, p)
	}
	sort.SliceStable(r.Points, func(i, j int) bool {
		a, b := r.Points[i].StartedAt, r.Points[j].StartedAt
		return a != nil && (b == nil || a.After(*b))
	})
	if !r.CanManage {
		return r
	}
	restores, downloads := map[string]string{}, map[string]string{}
	for _, item := range read("restores") {
		restores[string(item.GetUID())] = recoveryPhase(item)
	}
	for _, item := range read("datadownloads") {
		downloads[item.GetLabels()["velero.io/restore-uid"]] = recoveryPhase(item)
	}
	var stored []store.VolumeOperation
	err = v.DB.WithContext(ctx).Where("cluster_id = ? AND namespace = ? AND velero = ?", v.ClusterID, v.Namespace, v.Velero).Order("created_at desc").Limit(100).Find(&stored).Error
	r.Sources["drills"] = capabilityState(err, true)
	if err != nil {
		r.CanManage = false
		return r
	}
	for _, op := range stored {
		row := RecoveryRun{VolumeOperation: op, Phase: backups[op.UID]}
		if op.Action == "restore" {
			row.Phase = restores[op.UID]
			row.Download = downloads[op.UID]
		}
		if row.Phase == "" {
			row.Phase = "Unknown"
		}
		r.Runs = append(r.Runs, row)
		if op.Action == "backup" && op.State == "submitted" {
			for i := range r.Points {
				point := &r.Points[i]
				if point.UID != op.UID || point.Name != op.ID || !point.eligible(op.Claim, op.ClaimUID, r.CollectedAt) {
					continue
				}
				point.CanRestore = slices.ContainsFunc(r.Locations, func(b StorageLocation) bool {
					return b.UID == op.LocationUID && b.Phase == "Available" && b.Name == point.Location
				}) && r.Sources["datauploads"] == "ready" && usablePage(r.Sources["restores"]) && usablePage(r.Sources["datadownloads"])
			}
		}
	}
	return r
}

func (p RecoveryPoint) eligible(name, uid string, now time.Time) bool {
	if p.Phase != "Completed" || p.CompletedAt == nil || p.CompletedAt.After(now) || p.ExpiresAt != nil && !p.ExpiresAt.After(now) || len(p.Volumes) != 1 {
		return false
	}
	d := p.Volumes[0]
	return d.Kind == "upload" && d.HasData && d.Claim == name && d.ClaimUID == uid && (d.Identity == "matched" || d.Identity == "missing")
}
