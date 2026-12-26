package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// DrillEvidence deliberately projects a closed set of fields. Do not attach
// raw Kubernetes objects, probe receipts, volume handles or storage settings.
type DrillEvidence struct {
	Schema            string        `json:"schema"`
	ClusterID         string        `json:"clusterId"`
	Namespace         string        `json:"namespace"`
	CollectedAt       time.Time     `json:"collectedAt"`
	Name              string        `json:"name"`
	UID               string        `json:"uid"`
	State             string        `json:"state"`
	Mode              string        `json:"mode"`
	Claim             string        `json:"claim"`
	ClaimUID          string        `json:"claimUid"`
	StorageClass      string        `json:"storageClass"`
	Velero            string        `json:"velero"`
	Backup            string        `json:"backup"`
	BackupUID         string        `json:"backupUid"`
	BackupCompletedAt *time.Time    `json:"backupCompletedAt,omitempty"`
	UploadUID         string        `json:"uploadUid,omitempty"`
	DownloadUID       string        `json:"downloadUid,omitempty"`
	Target            string        `json:"target"`
	SampleAt          time.Time     `json:"sampleAt"`
	CreatedAt         time.Time     `json:"createdAt"`
	RPOLimit          int64         `json:"rpoLimit"`
	RTOLimit          int64         `json:"rtoLimit"`
	Result            *DrillResult  `json:"result,omitempty"`
	ReclaimPolicy     string        `json:"reclaimPolicy,omitempty"`
	Inventory         []DrillObject `json:"inventory"`
	Unchecked         []string      `json:"unchecked"`
}

type DrillResult struct {
	VerifiedAt  time.Time `json:"verifiedAt"`
	ChecksumOK  bool      `json:"checksumOK"`
	ReadWriteOK bool      `json:"readWriteOK"`
	AppReady    bool      `json:"appReady"`
	RPOSeconds  int64     `json:"rpoSeconds"`
	RTOSeconds  int64     `json:"rtoSeconds"`
	// Only compare targets after a successful application check.
	RPOMet *bool `json:"rpoMet,omitempty"`
	RTOMet *bool `json:"rtoMet,omitempty"`
}

// Name and UID come from the recorded operation, never a same-name replacement.
// This inventory is a read-only aid. It does not authorize cascading deletes.
type DrillObject struct {
	Kind      string `json:"kind"`
	Name      string `json:"name,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	UID       string `json:"uid,omitempty"`
	State     string `json:"state"`
}

var ErrEvidenceMissing = errors.New("recovery drill not found")

func (v VolumeRecovery) Evidence(ctx context.Context, id string) (DrillEvidence, error) {
	var op store.VolumeOperation
	if v.DB == nil || v.CS == nil || len(validation.IsDNS1123Label(id)) != 0 || v.ClusterID == "" || v.Namespace == "" {
		return DrillEvidence{}, ErrEvidenceMissing
	}
	q := v.DB.WithContext(ctx).Where("cluster_id = ? AND namespace = ? AND velero = ? AND id = ? AND action = ?",
		v.ClusterID, v.Namespace, v.Velero, id, "restore").Limit(1).Find(&op)
	if q.Error != nil {
		return DrillEvidence{}, q.Error
	}
	if q.RowsAffected != 1 || !strings.HasPrefix(op.Target, "ck-drill-") || len(validation.IsDNS1123Label(op.Target)) != 0 ||
		op.Target == op.Namespace || op.Target == op.Velero {
		return DrillEvidence{}, ErrEvidenceMissing
	}
	out := drillRecord(op)
	probe, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	out.Inventory = v.drillInventory(probe, op)
	out.CollectedAt = time.Now().UTC()
	return out, nil
}

func drillRecord(op store.VolumeOperation) DrillEvidence {
	out := DrillEvidence{
		Schema: "cilikube.volume-drill.v1", ClusterID: op.ClusterID, Namespace: op.Namespace, Name: op.ID, UID: op.UID,
		State: op.State, Mode: "unverified", Claim: op.Claim, ClaimUID: op.ClaimUID, StorageClass: op.StorageClass,
		Velero: op.Velero, Backup: op.Backup, BackupUID: op.BackupUID, BackupCompletedAt: op.BackupCompletedAt,
		UploadUID: op.UploadUID, DownloadUID: op.DownloadUID, Target: op.Target, ReclaimPolicy: op.ReclaimPolicy,
		SampleAt: op.SampleAt, CreatedAt: op.CreatedAt, RPOLimit: op.RPOLimit, RTOLimit: op.RTOLimit,
		Unchecked: []string{"applicationConsistency", "networkEnforcement", "otherNamespaceObjects", "physicalReclamation"},
	}
	if op.VerifiedAt != nil {
		out.Mode = "reported"
		if op.Simulated {
			out.Mode = "simulated"
		}
		out.Result = &DrillResult{
			VerifiedAt: *op.VerifiedAt, ChecksumOK: op.ChecksumOK, ReadWriteOK: op.ReadWriteOK, AppReady: op.AppReady,
			RPOSeconds: op.RPOSeconds, RTOSeconds: op.RTOSeconds,
		}
		if op.ChecksumOK && op.ReadWriteOK && op.AppReady && op.RPOLimit > 0 && op.RTOLimit > 0 {
			rpo, rto := op.RPOSeconds <= op.RPOLimit, op.RTOSeconds <= op.RTOLimit
			out.Result.RPOMet, out.Result.RTOMet = &rpo, &rto
		}
	}
	return out
}

func (o *DrillObject) check(obj metav1.Object, err error, same bool) {
	switch {
	case o.Name == "" || o.UID == "":
		o.State = "unrecorded"
	case apierrors.IsNotFound(err):
		o.State = "absent"
	case err != nil:
		o.State = "unknown"
	case !same || obj == nil || string(obj.GetUID()) != o.UID || obj.GetName() != o.Name || obj.GetNamespace() != o.Namespace:
		o.State = "changed"
	case obj.GetDeletionTimestamp() != nil:
		o.State = "terminating"
	default:
		o.State = "present"
	}
}

func (v VolumeRecovery) drillInventory(ctx context.Context, op store.VolumeOperation) []DrillObject {
	ns := DrillObject{Kind: "Namespace", Name: op.Target, UID: op.TargetUID, State: "unrecorded"}
	policy := DrillObject{Kind: "NetworkPolicy", Name: "ck-deny-all", Namespace: op.Target, UID: op.PolicyUID}
	probe := DrillObject{Kind: "Pod", Name: op.ProbeName, Namespace: op.Target, UID: op.ProbeUID}
	claim := DrillObject{Kind: "PersistentVolumeClaim", Name: op.Claim, Namespace: op.Target, UID: op.RestoredUID}
	pv := DrillObject{Kind: "PersistentVolume", Name: op.RestoredPV, UID: op.RestoredPVUID, State: "unrecorded"}
	core := v.CS.CoreV1()
	if ns.UID != "" {
		item, err := core.Namespaces().Get(ctx, ns.Name, metav1.GetOptions{})
		ns.check(item, err, err == nil && item.Labels[drillLabel] == op.ID && item.Labels["pod-security.kubernetes.io/enforce"] == "restricted")
	}
	for _, child := range []*DrillObject{&policy, &probe, &claim} {
		// Never inspect children in a replacement namespace. A vanished parent
		// alone cannot attest to deletion of every underlying object.
		switch {
		case child.UID == "" || child.Name == "":
			child.State = "unrecorded"
		case ns.State != "present":
			child.State = "unknown"
		case child == &policy:
			p, err := v.CS.NetworkingV1().NetworkPolicies(op.Target).Get(ctx, policy.Name, metav1.GetOptions{})
			policy.check(p, err, err == nil && isolated(p, op.ID))
		case child == &probe:
			p, err := core.Pods(op.Target).Get(ctx, probe.Name, metav1.GetOptions{})
			probe.check(p, err, err == nil && mountsSample(p, op.Claim))
		case child == &claim:
			p, err := core.PersistentVolumeClaims(op.Target).Get(ctx, claim.Name, metav1.GetOptions{})
			claim.check(p, err, err == nil && p.Labels[sampleLabel] == "true" && p.Labels["velero.io/restore-name"] == op.ID && p.Spec.VolumeName == op.RestoredPV)
		}
	}
	if pv.UID != "" && pv.Name != "" {
		p, err := core.PersistentVolumes().Get(ctx, pv.Name, metav1.GetOptions{})
		same := err == nil && p.Spec.ClaimRef != nil && string(p.Spec.ClaimRef.UID) == claim.UID &&
			p.Spec.ClaimRef.Namespace == op.Target && p.Spec.ClaimRef.Name == op.Claim && string(p.Spec.PersistentVolumeReclaimPolicy) == op.ReclaimPolicy
		pv.check(p, err, same)
	}
	return []DrillObject{ns, policy, probe, claim, pv}
}
