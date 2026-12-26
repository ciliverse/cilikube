package service

import (
	"context"
	"reflect"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

type VolumeSnapshotRequest struct {
	Name   string        `json:"name"`
	Claim  ObjectVersion `json:"claim"`
	Volume ObjectVersion `json:"volume"`
	Class  ObjectVersion `json:"class"`
}

func (s VolumeSnapshotRequest) ValidFor(claim string) bool {
	return len(validation.IsDNS1123Subdomain(s.Name)) == 0 && s.Claim.valid() && s.Claim.Name == claim && s.Volume.valid() && s.Class.valid()
}

type SnapshotPlan struct {
	VolumeSnapshotRequest
	Driver         string `json:"driver"`
	DeletionPolicy string `json:"deletionPolicy"`
}

// Build a fixed VolumeSnapshot from the verified source. The browser cannot
// supply a manifest, a VolumeSnapshotContent reference, or arbitrary metadata.
func (s VolumeSnapshotRequest) manifest(ns string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "snapshot.storage.k8s.io/v1", "kind": "VolumeSnapshot",
		"metadata": map[string]any{"namespace": ns, "name": s.Name, "annotations": map[string]any{
			sourceClaimAnnotation: s.Claim.UID, sourceVolumeAnnotation: s.Volume.UID,
		}},
		"spec": map[string]any{"volumeSnapshotClassName": s.Class.Name, "source": map[string]any{"persistentVolumeClaimName": s.Claim.Name}},
	}}
}

// Recheck every source at confirmation. Kubernetes refers to the PVC by name,
// so the three reads and the create cannot form one atomic transaction.
func SubmitVolumeSnapshot(ctx context.Context, cs kubernetes.Interface, dyn dynamic.Interface, ns string, request VolumeSnapshotRequest, expected *SnapshotPlan) (SnapshotPlan, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var empty SnapshotPlan
	if dyn == nil || len(validation.IsDNS1123Label(ns)) != 0 || !request.ValidFor(request.Claim.Name) {
		return empty, ErrSnapshotBlocked
	}
	if snapshotAccess(ctx, cs, ns) != "ready" {
		return empty, ErrSnapshotBlocked
	}
	class, err := dyn.Resource(snapshotClasses).Get(ctx, request.Class.Name, metav1.GetOptions{})
	if err != nil {
		return empty, err
	}
	if objectVersion(class) != request.Class {
		return empty, ErrClaimChanged
	}
	pv, err := cs.CoreV1().PersistentVolumes().Get(ctx, request.Volume.Name, metav1.GetOptions{})
	if err != nil {
		return empty, err
	}
	if objectVersion(pv) != request.Volume {
		return empty, ErrClaimChanged
	}
	if pv.DeletionTimestamp != nil || pv.Spec.CSI == nil || len(validation.IsDNS1123Subdomain(pv.Spec.CSI.Driver)) > 0 {
		return empty, ErrSnapshotBlocked
	}
	driver := pv.Spec.CSI.Driver
	matched, ok := compatibleClass(class, driver)
	if !ok {
		return empty, ErrSnapshotBlocked
	}
	csi, err := cs.StorageV1().CSIDrivers().Get(ctx, driver, metav1.GetOptions{})
	if err != nil {
		return empty, err
	}
	if csi.Name != driver || csi.DeletionTimestamp != nil {
		return empty, ErrSnapshotBlocked
	}
	claim, err := cs.CoreV1().PersistentVolumeClaims(ns).Get(ctx, request.Claim.Name, metav1.GetOptions{})
	if err != nil {
		return empty, err
	}
	if claim.Namespace != ns || objectVersion(claim) != request.Claim || !boundVolume(claim, pv) {
		return empty, ErrClaimChanged
	}
	if claim.DeletionTimestamp != nil || claimExpansion(claim) != "settled" {
		return empty, ErrSnapshotBlocked
	}
	plan := SnapshotPlan{request, driver, matched.DeletionPolicy}
	opts := metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict}
	if expected == nil {
		opts.DryRun = []string{metav1.DryRunAll}
	} else if plan != *expected {
		return empty, ErrClaimChanged
	}
	obj, err := dyn.Resource(volumeSnapshots).Namespace(ns).Create(ctx, request.manifest(ns), opts)
	if err != nil {
		return empty, err
	}
	if obj == nil || obj.GetAPIVersion() != "snapshot.storage.k8s.io/v1" || obj.GetKind() != "VolumeSnapshot" || obj.GetNamespace() != ns ||
		obj.GetName() != request.Name || obj.GetAnnotations()[sourceClaimAnnotation] != request.Claim.UID || obj.GetAnnotations()[sourceVolumeAnnotation] != request.Volume.UID ||
		!reflect.DeepEqual(obj.Object["spec"], request.manifest(ns).Object["spec"]) {
		return empty, ErrSnapshotAdmission
	}
	return plan, nil
}
