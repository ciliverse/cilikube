package service

import (
	"context"
	"errors"
	"slices"
	"sort"
	"time"

	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

var (
	volumeSnapshots      = schema.GroupVersionResource{Group: "snapshot.storage.k8s.io", Version: "v1", Resource: "volumesnapshots"}
	snapshotClasses      = schema.GroupVersionResource{Group: "snapshot.storage.k8s.io", Version: "v1", Resource: "volumesnapshotclasses"}
	ErrClaimChanged      = errors.New("volume claim identity or binding changed")
	ErrSnapshotBlocked   = errors.New("snapshot prerequisites not met")
	ErrSnapshotAdmission = errors.New("unexpected snapshot admission result")
)

const sourceClaimAnnotation = "cilikube.io/source-pvc-uid"
const sourceVolumeAnnotation = "cilikube.io/source-pv-uid"

type ObjectVersion struct {
	Name    string `json:"name"`
	UID     string `json:"uid"`
	Version string `json:"version"`
}

func objectVersion(obj metav1.Object) ObjectVersion {
	return ObjectVersion{Name: obj.GetName(), UID: string(obj.GetUID()), Version: obj.GetResourceVersion()}
}
func (v ObjectVersion) valid() bool {
	return len(validation.IsDNS1123Subdomain(v.Name)) == 0 && reportID.MatchString(v.UID) && reportID.MatchString(v.Version)
}

type ClaimConsumer struct {
	Name     string `json:"name"`
	UID      string `json:"uid"`
	Node     string `json:"node,omitempty"`
	Phase    string `json:"phase"`
	Ready    bool   `json:"ready"`
	ReadOnly bool   `json:"readOnly"`
}
type ClaimAttachment struct {
	Node     string `json:"node"`
	Attached bool   `json:"attached"`
	Error    bool   `json:"error"`
}
type SnapshotClass struct {
	ObjectVersion
	DeletionPolicy string `json:"deletionPolicy"`
}
type ClaimSnapshot struct {
	Name       string     `json:"name"`
	Class      string     `json:"class"`
	State      string     `json:"state"`
	UIDMatched bool       `json:"uidMatched"`
	CreatedAt  *time.Time `json:"createdAt,omitempty"`
}
type ClaimDiagnosis struct {
	ObjectVersion
	ClusterID     string            `json:"clusterId"`
	Namespace     string            `json:"namespace"`
	CollectedAt   time.Time         `json:"collectedAt"`
	Sources       map[string]string `json:"sources"`
	Phase         string            `json:"phase"`
	Class         string            `json:"class"`
	BindingMode   string            `json:"bindingMode,omitempty"`
	Requested     string            `json:"requested"`
	Capacity      string            `json:"capacity"`
	Expansion     string            `json:"expansion"`
	Expandable    *bool             `json:"expandable,omitempty"`
	Volume        *ObjectVersion    `json:"volume,omitempty"`
	Driver        string            `json:"driver,omitempty"`
	Reclaim       string            `json:"reclaim,omitempty"`
	Consumers     []ClaimConsumer   `json:"consumers"`
	Attachments   []ClaimAttachment `json:"attachments"`
	Checks        []string          `json:"checks"`
	CanCreate     bool              `json:"canCreate"`
	SnapshotState string            `json:"snapshotState"`
	Classes       []SnapshotClass   `json:"classes"`
	Snapshots     []ClaimSnapshot   `json:"snapshots"`
}

func claimExpansion(claim *corev1.PersistentVolumeClaim) string {
	status := ""
	for _, c := range claim.Status.Conditions {
		if c.Status != corev1.ConditionTrue {
			continue
		}
		switch c.Type {
		case corev1.PersistentVolumeClaimControllerResizeError, corev1.PersistentVolumeClaimNodeResizeError:
			return "failed"
		case corev1.PersistentVolumeClaimFileSystemResizePending:
			status = "filesystem"
		case corev1.PersistentVolumeClaimResizing:
			if status == "" {
				status = "resizing"
			}
		}
	}
	// The control plane and kubelet can record progress in the allocation
	// status even after the reported capacity catches up to the request.
	switch claim.Status.AllocatedResourceStatuses[corev1.ResourceStorage] {
	case corev1.PersistentVolumeClaimControllerResizeInfeasible, corev1.PersistentVolumeClaimNodeResizeInfeasible,
		"ControllerResizeFailed", "NodeResizeFailed":
		return "failed"
	case corev1.PersistentVolumeClaimNodeResizePending:
		return "filesystem"
	case corev1.PersistentVolumeClaimNodeResizeInProgress, corev1.PersistentVolumeClaimControllerResizeInProgress:
		return "resizing"
	case "":
	default:
		return "unknown"
	}
	if status != "" {
		return status
	}
	if claim.Status.Phase != corev1.ClaimBound {
		return "unknown"
	}
	requested, ok := claim.Spec.Resources.Requests[corev1.ResourceStorage]
	current, have := claim.Status.Capacity[corev1.ResourceStorage]
	if !ok || !have || requested.Sign() <= 0 || current.Sign() <= 0 {
		return "unknown"
	}
	if requested.Cmp(current) > 0 {
		return "pending"
	}
	if allocated, ok := claim.Status.AllocatedResources[corev1.ResourceStorage]; ok && allocated.Cmp(current) > 0 {
		return "pending"
	}
	return "settled"
}

func (r *ClaimDiagnosis) consumers(ctx context.Context, cs kubernetes.Interface, claim *corev1.PersistentVolumeClaim, full bool) {
	rows := []ClaimConsumer{}
	limited := false
	state := scanActivePods(ctx, cs, r.Namespace, func(pod *corev1.Pod) {
		if pod.DeletionTimestamp != nil {
			return
		}
		found, ro := false, true
		for _, v := range pod.Spec.Volumes {
			if c := v.PersistentVolumeClaim; c != nil && c.ClaimName == r.Name {
				found = true
				ro = ro && c.ReadOnly
			}
			if v.Ephemeral != nil && pod.Name+"-"+v.Name == r.Name && metav1.IsControlledBy(claim, pod) {
				found = true
				ro = false
			}
		}
		if !found {
			return
		}
		if len(rows) >= 200 {
			limited = true
			return
		}
		row := ClaimConsumer{Name: pod.Name, UID: string(pod.UID), Phase: string(pod.Status.Phase), Ready: isPodReady(pod), ReadOnly: ro}
		if full {
			row.Node = pod.Spec.NodeName
		}
		rows = append(rows, row)
	})
	if usablePage(state) {
		r.Consumers = rows
		if limited {
			state = "truncated"
		}
	}
	r.Sources["pods"] = state
}

func (r *ClaimDiagnosis) attachments(ctx context.Context, cs kubernetes.Interface) {
	opts := metav1.ListOptions{Limit: 200}
	rows := []ClaimAttachment{}
	for range 10 {
		page, err := cs.StorageV1().VolumeAttachments().List(ctx, opts)
		if err != nil {
			r.Sources["attachments"] = capabilityState(err, false)
			return
		}
		for _, a := range page.Items {
			name := a.Spec.Source.PersistentVolumeName
			if name == nil || *name != r.Volume.Name || a.Spec.Attacher != r.Driver {
				continue
			}
			rows = append(rows, ClaimAttachment{Node: a.Spec.NodeName, Attached: a.Status.Attached, Error: a.Status.AttachError != nil || a.Status.DetachError != nil})
			if len(rows) >= 100 {
				r.Attachments = rows
				r.Sources["attachments"] = "truncated"
				return
			}
		}
		if page.Continue == "" {
			r.Attachments = rows
			r.Sources["attachments"] = "ready"
			return
		}
		if page.Continue == opts.Continue {
			break
		}
		opts.Continue = page.Continue
	}
	r.Attachments = rows
	r.Sources["attachments"] = "truncated"
}

func (r *ClaimDiagnosis) snapshots(ctx context.Context, dyn dynamic.Interface, volumeUID string) {
	rows := []ClaimSnapshot{}
	state := reportPages(ctx, dyn, volumeSnapshots, r.Namespace, 50, 10, func(item *unstructured.Unstructured) {
		if reportField(item.Object, "spec", "source", "persistentVolumeClaimName") != r.Name {
			return
		}
		annotations := item.GetAnnotations()
		if uid := annotations[sourceClaimAnnotation]; uid != "" && uid != r.UID {
			return
		}
		if uid := annotations[sourceVolumeAnnotation]; uid != "" && volumeUID != "" && uid != volumeUID {
			return
		}
		row := ClaimSnapshot{Name: item.GetName(), Class: reportField(item.Object, "spec", "volumeSnapshotClassName"), State: "pending", UIDMatched: annotations[sourceClaimAnnotation] == r.UID && r.UID != ""}
		if ts := item.GetCreationTimestamp().Time; !ts.IsZero() {
			row.CreatedAt = &ts
		}
		ready, _, _ := unstructured.NestedBool(item.Object, "status", "readyToUse")
		_, hasError, _ := unstructured.NestedMap(item.Object, "status", "error")
		switch {
		case item.GetDeletionTimestamp() != nil:
			row.State = "deleting"
		case hasError:
			row.State = "failed"
		case ready:
			row.State = "ready"
		}
		rows = append(rows, row)
	})
	r.Sources["snapshots"] = state
	if usablePage(state) {
		r.Snapshots = rows
	}
}

func boundVolume(claim *corev1.PersistentVolumeClaim, pv *corev1.PersistentVolume) bool {
	ref := pv.Spec.ClaimRef
	return claim.Status.Phase == corev1.ClaimBound && pv.Status.Phase == corev1.VolumeBound && claim.Spec.VolumeName == pv.Name && pv.Name != "" &&
		ref != nil && ref.Name == claim.Name && ref.Namespace == claim.Namespace && ref.UID == claim.UID && claim.UID != "" &&
		(ref.Kind == "" || ref.Kind == "PersistentVolumeClaim") && (ref.APIVersion == "" || ref.APIVersion == "v1")
}

func (r *ClaimDiagnosis) storage(ctx context.Context, cs kubernetes.Interface, claim *corev1.PersistentVolumeClaim) {
	if r.Class != "" {
		sc, err := cs.StorageV1().StorageClasses().Get(ctx, r.Class, metav1.GetOptions{})
		r.Sources["storageClass"] = capabilityState(err, true)
		if err == nil {
			r.BindingMode = string(storagev1.VolumeBindingImmediate)
			if sc.VolumeBindingMode != nil {
				r.BindingMode = string(*sc.VolumeBindingMode)
			}
			yes := sc.AllowVolumeExpansion != nil && *sc.AllowVolumeExpansion
			r.Expandable = &yes
		}
	} else if claim.Spec.StorageClassName == nil {
		r.Checks = append(r.Checks, "noClass")
	}
	if claim.Spec.VolumeName == "" {
		return
	}
	pv, err := cs.CoreV1().PersistentVolumes().Get(ctx, claim.Spec.VolumeName, metav1.GetOptions{})
	r.Sources["volume"] = capabilityState(err, true)
	if err != nil {
		return
	}
	if !boundVolume(claim, pv) {
		r.Checks = append(r.Checks, "bindingMismatch")
		r.SnapshotState = "binding"
		return
	}
	version := objectVersion(pv)
	r.Volume = &version
	r.Reclaim = string(pv.Spec.PersistentVolumeReclaimPolicy)
	if pv.DeletionTimestamp != nil || claim.DeletionTimestamp != nil {
		r.SnapshotState = "deleting"
		return
	}
	if pv.Spec.CSI == nil || len(validation.IsDNS1123Subdomain(pv.Spec.CSI.Driver)) > 0 {
		r.SnapshotState = "nonCSI"
		return
	}
	r.Driver = pv.Spec.CSI.Driver
	if r.Expansion != "settled" {
		r.SnapshotState = "expanding"
		return
	}
	driver, err := cs.StorageV1().CSIDrivers().Get(ctx, r.Driver, metav1.GetOptions{})
	r.Sources["csiDriver"] = capabilityState(err, true)
	if err != nil || driver.DeletionTimestamp != nil || driver.Name != r.Driver {
		r.SnapshotState = "driver"
		return
	}
	r.SnapshotState = "checkClasses"
}

func compatibleClass(obj *unstructured.Unstructured, driver string) (SnapshotClass, bool) {
	sc := SnapshotClass{objectVersion(obj), reportField(obj.Object, "deletionPolicy")}
	return sc, sc.valid() && obj.GetNamespace() == "" && obj.GetDeletionTimestamp() == nil && driver != "" &&
		reportField(obj.Object, "driver") == driver && (sc.DeletionPolicy == "Delete" || sc.DeletionPolicy == "Retain")
}

func (r *ClaimDiagnosis) matchClasses(ctx context.Context, dyn dynamic.Interface) {
	if r.SnapshotState != "checkClasses" {
		return
	}
	if !usablePage(r.Sources["snapshots"]) {
		r.SnapshotState = "api"
		return
	}
	rows := []SnapshotClass{}
	state := reportPages(ctx, dyn, snapshotClasses, "", 50, 4, func(item *unstructured.Unstructured) {
		if sc, ok := compatibleClass(item, r.Driver); ok {
			rows = append(rows, sc)
		}
	})
	r.Sources["snapshotClasses"] = state
	if !usablePage(state) {
		r.SnapshotState = "classes"
		return
	}
	r.Classes = rows
	sort.Slice(r.Classes, func(i, j int) bool { return r.Classes[i].Name < r.Classes[j].Name })
	if len(rows) > 0 {
		r.SnapshotState = "ready"
	} else if state == "truncated" {
		r.SnapshotState = "classes"
	} else {
		r.SnapshotState = "noMatch"
	}
}

// Review the configured Kubernetes identity. Application-level authorization
// is evaluated separately, both here and on each preview/confirmation.
func snapshotAccess(ctx context.Context, cs kubernetes.Interface, ns string) string {
	review, err := cs.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{
		Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authorizationv1.ResourceAttributes{
			Namespace: ns, Group: volumeSnapshots.Group, Version: volumeSnapshots.Version, Resource: volumeSnapshots.Resource, Verb: "create",
		}},
	}, metav1.CreateOptions{})
	if err != nil {
		return capabilityState(err, true)
	}
	if review.Status.Denied || !review.Status.Allowed {
		return "forbidden"
	}
	return "ready"
}

func (r *ClaimDiagnosis) assess(claim *corev1.PersistentVolumeClaim) {
	if claim.DeletionTimestamp != nil {
		r.Checks = append(r.Checks, "deleting")
		if r.SnapshotState != "restricted" {
			r.SnapshotState = "deleting"
		}
	}
	switch claim.Status.Phase {
	case corev1.ClaimPending:
		if r.BindingMode == string(storagev1.VolumeBindingWaitForFirstConsumer) {
			r.Checks = append(r.Checks, "delayedBinding")
		} else {
			r.Checks = append(r.Checks, "pending")
		}
	case corev1.ClaimLost:
		r.Checks = append(r.Checks, "lost")
	case corev1.ClaimBound:
		if claim.Spec.VolumeName == "" {
			r.Checks = append(r.Checks, "bindingMismatch")
		}
	}
	if state := r.Sources["storageClass"]; state == "missing" {
		r.Checks = append(r.Checks, "missingClass")
	}
	if state := r.Sources["volume"]; state == "missing" {
		r.Checks = append(r.Checks, "missingVolume")
	}
	if r.Expansion == "pending" && r.Expandable != nil && !*r.Expandable {
		r.Checks = append(r.Checks, "cannotExpand")
	}
	if r.Sources["pods"] == "ready" && len(r.Consumers) == 0 {
		r.Checks = append(r.Checks, "unused")
	}
	if slices.ContainsFunc(r.Attachments, func(a ClaimAttachment) bool { return a.Error }) {
		r.Checks = append(r.Checks, "attachError")
	}
	if slices.ContainsFunc(r.Consumers, func(c ClaimConsumer) bool { return !c.Ready }) {
		r.Checks = append(r.Checks, "notReady")
	}
}

func DiagnoseClaim(ctx context.Context, cs kubernetes.Interface, dyn dynamic.Interface, id, ns, name, uid string, full, mayWrite bool) (ClaimDiagnosis, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	claims := cs.CoreV1().PersistentVolumeClaims(ns)
	claim, err := claims.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return ClaimDiagnosis{}, err
	}
	v := objectVersion(claim)
	if ns == "" || claim.Namespace != ns || v.Name != name || !v.valid() || uid != "" && uid != v.UID {
		return ClaimDiagnosis{}, ErrClaimChanged
	}
	r := ClaimDiagnosis{ObjectVersion: v, Namespace: ns, ClusterID: id, CollectedAt: time.Now().UTC(), Phase: string(claim.Status.Phase),
		Expansion: claimExpansion(claim), SnapshotState: "restricted", Sources: map[string]string{},
		Consumers: []ClaimConsumer{}, Attachments: []ClaimAttachment{}, Snapshots: []ClaimSnapshot{}, Classes: []SnapshotClass{}, Checks: []string{}}
	if claim.Spec.StorageClassName != nil {
		r.Class = *claim.Spec.StorageClassName
	}
	if q, ok := claim.Spec.Resources.Requests[corev1.ResourceStorage]; ok {
		r.Requested = q.String()
	}
	if q, ok := claim.Status.Capacity[corev1.ResourceStorage]; ok {
		r.Capacity = q.String()
	}
	// Leave time for the final identity check even when optional sources stall.
	optional, stop := context.WithTimeout(ctx, 9*time.Second)
	defer stop()
	var pvUID string
	if full {
		r.SnapshotState = "unbound"
		if claim.Status.Phase == corev1.ClaimBound {
			r.SnapshotState = "binding"
		}
		r.storage(optional, cs, claim)
		if r.Volume != nil {
			pvUID = r.Volume.UID
		}
	}
	r.snapshots(optional, dyn, pvUID)
	r.matchClasses(optional, dyn)
	if r.SnapshotState == "ready" && mayWrite {
		r.Sources["snapshotAccess"] = snapshotAccess(optional, cs, ns)
		r.CanCreate = r.Sources["snapshotAccess"] == "ready"
	}
	r.consumers(optional, cs, claim, full)
	if r.Driver != "" {
		r.attachments(optional, cs)
	}
	r.assess(claim)
	sort.SliceStable(r.Snapshots, func(i, j int) bool {
		a, b := r.Snapshots[i].CreatedAt, r.Snapshots[j].CreatedAt
		if a == nil {
			return false
		}
		return b == nil || a.After(*b)
	})
	current, err := claims.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return ClaimDiagnosis{}, err
	}
	if current.Namespace != ns || objectVersion(current) != v {
		return ClaimDiagnosis{}, ErrClaimChanged
	}
	return r, nil
}
