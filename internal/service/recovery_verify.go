package service

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/volumetest"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

type RecoveryVerification struct {
	Pod       string             `json:"pod"`
	Sample    volumetest.Receipt `json:"sample"`
	Simulated *bool              `json:"simulated"`
}

func mountsSample(pod *corev1.Pod, claim string) bool {
	if pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken || pod.Spec.HostNetwork || pod.Spec.HostPID || pod.Spec.HostIPC {
		return false
	}
	for _, vol := range pod.Spec.Volumes {
		if vol.PersistentVolumeClaim == nil || vol.PersistentVolumeClaim.ClaimName != claim || vol.PersistentVolumeClaim.ReadOnly {
			continue
		}
		for _, container := range pod.Spec.Containers {
			for _, mount := range container.VolumeMounts {
				if mount.Name == vol.Name && !mount.ReadOnly {
					return true
				}
			}
		}
	}
	return false
}

// Only the external receipt attests to file contents. The API independently
// checks the restore, data movement, binding and sample workload. A receipt
// alone, a Ready snapshot or even a Completed Restore cannot pass the drill.
func (v VolumeRecovery) Verify(ctx context.Context, user uint, id string, q RecoveryVerification) (store.VolumeOperation, error) {
	var op store.VolumeOperation
	if q.Simulated == nil || v.DB == nil || v.Dynamic == nil || user == 0 || len(validation.IsDNS1123Label(id)) != 0 || len(validation.IsDNS1123Subdomain(q.Pod)) != 0 || !q.Sample.Valid() {
		return op, ErrRecoveryBlocked
	}
	row := v.DB.WithContext(ctx).Where("id = ? AND cluster_id = ? AND namespace = ? AND velero = ? AND action = ? AND state = ? AND verified_at IS NULL", id, v.ClusterID, v.Namespace, v.Velero, "restore", "submitted").Limit(1).Find(&op)
	if row.Error != nil {
		return op, row.Error
	}
	if row.RowsAffected != 1 || op.UID == "" || op.TargetUID == "" {
		return op, ErrRecoveryChanged
	}
	if err := v.checkTarget(ctx, &op); err != nil {
		return op, err
	}
	restore, err := v.Dynamic.Resource(veleroResource("restores")).Namespace(v.Velero).Get(ctx, id, metav1.GetOptions{})
	if err != nil || string(restore.GetUID()) != op.UID || recoveryPhase(restore) != "Completed" || reportField(restore.Object, "spec", "backupName") != op.Backup || reportField(restore.Object, "spec", "namespaceMapping", op.Namespace) != op.Target {
		return op, ErrRecoveryChanged
	}
	moves, err := v.Dynamic.Resource(veleroResource("datadownloads")).Namespace(v.Velero).List(ctx, metav1.ListOptions{LabelSelector: "velero.io/restore-uid=" + op.UID, Limit: 2})
	if err != nil || len(moves.Items) != 1 || moves.GetContinue() != "" {
		return op, ErrRecoveryBlocked
	}
	move := &moves.Items[0]
	if recoveryPhase(move) != "Completed" || move.GetLabels()["velero.io/restore-uid"] != op.UID || reportField(move.Object, "spec", "targetVolume", "pvc") != op.Claim || reportField(move.Object, "spec", "targetVolume", "namespace") != op.Target || reportField(move.Object, "spec", "sourceNamespace") != op.Namespace {
		return op, ErrRecoveryBlocked
	}
	claim, err := v.CS.CoreV1().PersistentVolumeClaims(op.Target).Get(ctx, op.Claim, metav1.GetOptions{})
	if err != nil || claim.DeletionTimestamp != nil || claim.Labels["velero.io/restore-name"] != op.ID || claim.Labels[sampleLabel] != "true" || claim.Spec.StorageClassName == nil || *claim.Spec.StorageClassName != op.StorageClass || string(claim.UID) == op.ClaimUID || claim.Spec.VolumeName == "" {
		return op, ErrRecoveryChanged
	}
	pv, err := v.CS.CoreV1().PersistentVolumes().Get(ctx, claim.Spec.VolumeName, metav1.GetOptions{})
	if err != nil || !boundVolume(claim, pv) || pv.DeletionTimestamp != nil {
		return op, ErrRecoveryBlocked
	}
	pod, err := v.CS.CoreV1().Pods(op.Target).Get(ctx, q.Pod, metav1.GetOptions{})
	if err != nil || pod.Namespace != op.Target || pod.DeletionTimestamp != nil || pod.UID == "" ||
		move.GetUID() == "" || move.GetDeletionTimestamp() != nil || pv.UID == "" || !mountsSample(pod, claim.Name) {
		return op, ErrRecoveryBlocked
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if op.SampleAt.After(op.CreatedAt) || op.CreatedAt.After(now) {
		return op, ErrRecoveryChanged
	}
	op.VerifiedAt = &now
	op.VerifiedBy = user
	op.RestoredUID = string(claim.UID)
	op.RestoredPV, op.RestoredPVUID = pv.Name, string(pv.UID)
	op.ReclaimPolicy = string(pv.Spec.PersistentVolumeReclaimPolicy)
	op.ProbeName, op.ProbeUID = pod.Name, string(pod.UID)
	op.DownloadUID = string(move.GetUID())
	op.Simulated = *q.Simulated
	op.AppReady = isPodReady(pod) && pod.Status.Phase == corev1.PodRunning
	op.ReadWriteOK = q.Sample.ReadWrite
	op.ChecksumOK = strings.EqualFold(q.Sample.SHA256, op.SampleDigest) && q.Sample.SampleAt.UTC().Truncate(time.Microsecond).Equal(op.SampleAt)
	op.RPOSeconds = int64(math.Ceil(op.CreatedAt.Sub(op.SampleAt).Seconds()))
	op.RTOSeconds = int64(math.Ceil(now.Sub(op.CreatedAt).Seconds()))
	op.State = "failed"
	if op.ChecksumOK && op.AppReady && op.ReadWriteOK {
		op.State = "missed"
		if op.RPOSeconds <= op.RPOLimit && op.RTOSeconds <= op.RTOLimit {
			op.State = "passed"
		}
	}
	update := v.DB.WithContext(ctx).Model(&store.VolumeOperation{}).Where("id = ? AND state = ? AND verified_at IS NULL", id, "submitted").Select("state", "verified_at", "verified_by", "restored_uid", "restored_pv", "restored_pv_uid", "reclaim_policy", "probe_name", "probe_uid", "download_uid", "simulated", "app_ready", "read_write_ok", "checksum_ok", "rpo_seconds", "rto_seconds").Updates(&op)
	if update.Error != nil {
		return op, update.Error
	}
	if update.RowsAffected != 1 {
		return op, ErrRecoveryChanged
	}
	return op, nil
}
