package service

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/volumetest"
	"github.com/google/uuid"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
)

var ErrRecoveryBlocked = errors.New("volume drill prerequisites not met")
var ErrRecoveryUnknown = errors.New("drill submission outcome unknown")
var ErrRecoveryChanged = errors.New("volume drill inputs changed")

type RecoveryRequest struct {
	Action   string              `json:"action"`
	Source   ObjectVersion       `json:"source"`
	Location ObjectVersion       `json:"location"`
	Sample   *volumetest.Receipt `json:"sample,omitempty"`
	Target   string              `json:"target,omitempty"`
	RPO      int64               `json:"rpo,omitempty"`
	RTO      int64               `json:"rto,omitempty"`
}

func (q RecoveryRequest) Valid() bool {
	if !q.Source.valid() || !q.Location.valid() {
		return false
	}
	switch q.Action {
	case "backup":
		return q.Sample != nil && q.Sample.Valid() && q.Sample.ReadWrite && q.Target == "" && q.RPO == 0 && q.RTO == 0
	case "restore":
		return q.Sample == nil && strings.HasPrefix(q.Target, "ck-drill-") && len(validation.IsDNS1123Label(q.Target)) == 0 && q.RPO > 0 && q.RTO > 0 && q.RPO <= 31536000 && q.RTO <= 31536000
	}
	return false
}

type RecoveryPlan struct {
	ID            string          `json:"id"`
	Request       RecoveryRequest `json:"request"`
	Namespace     string          `json:"namespace"`
	Velero        string          `json:"velero"`
	Claim         string          `json:"claim"`
	ClaimUID      string          `json:"claimUid"`
	StorageClass  ObjectVersion   `json:"storageClass"`
	Driver        string          `json:"driver"`
	SnapshotClass ObjectVersion   `json:"snapshotClass"`
	Volume        ObjectVersion   `json:"volume"`
	Upload        ObjectVersion   `json:"upload"`
}

func (p RecoveryPlan) object() *unstructured.Unstructured {
	q := p.Request
	kind := "Backup"
	spec := map[string]any{
		"includedNamespaces": []any{p.Namespace}, "includedResources": []any{"persistentvolumeclaims"},
		"labelSelector":   map[string]any{"matchLabels": map[string]any{sampleLabel: "true"}},
		"storageLocation": q.Location.Name, "snapshotVolumes": true, "snapshotMoveData": true, "defaultVolumesToFsBackup": false, "ttl": "168h0m0s",
	}
	if q.Action == "restore" {
		kind = "Restore"
		// DataUpload is consumed by Velero's retrieve action, never a restored workload.
		spec = map[string]any{
			"backupName": q.Source.Name, "includedNamespaces": []any{p.Namespace}, "includedResources": []any{"persistentvolumeclaims", "datauploads.velero.io"},
			"includeClusterResources": false, "restorePVs": true, "existingResourcePolicy": "none", "namespaceMapping": map[string]any{p.Namespace: q.Target},
		}
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "velero.io/v1", "kind": kind, "metadata": map[string]any{"name": p.ID, "namespace": p.Velero,
			"labels": map[string]any{drillLabel: p.ID}, "annotations": map[string]any{sourceClaimAnnotation: p.ClaimUID}}, "spec": spec,
	}}
}

func (v VolumeRecovery) prepareBackup(ctx context.Context, p *RecoveryPlan) error {
	q := p.Request
	if q.Sample.SampleAt.After(time.Now()) || q.Sample.SampleAt.Before(time.Now().AddDate(-1, 0, 0)) {
		return ErrRecoveryBlocked
	}
	list, err := v.CS.CoreV1().PersistentVolumeClaims(v.Namespace).List(ctx, metav1.ListOptions{LabelSelector: sampleLabel + "=true", Limit: 2})
	if err != nil {
		return err
	}
	if len(list.Items) != 1 || list.Continue != "" || objectVersion(&list.Items[0]) != q.Source {
		return ErrRecoveryChanged
	}
	c := &list.Items[0]
	if c.Namespace != v.Namespace || c.Labels[sampleLabel] != "true" || c.Labels["velero.io/exclude-from-backup"] == "true" || c.Spec.StorageClassName == nil || c.Spec.VolumeName == "" || c.DeletionTimestamp != nil || claimExpansion(c) != "settled" || c.Spec.VolumeMode != nil && *c.Spec.VolumeMode == corev1.PersistentVolumeBlock {
		return ErrRecoveryBlocked
	}
	pv, err := v.CS.CoreV1().PersistentVolumes().Get(ctx, c.Spec.VolumeName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if !boundVolume(c, pv) || pv.Spec.CSI == nil || pv.DeletionTimestamp != nil {
		return ErrRecoveryBlocked
	}
	p.Claim, p.ClaimUID, p.Volume = c.Name, string(c.UID), objectVersion(pv)
	p.Driver = pv.Spec.CSI.Driver
	p.StorageClass.Name = *c.Spec.StorageClassName
	driver, err := v.CS.StorageV1().CSIDrivers().Get(ctx, p.Driver, metav1.GetOptions{})
	if err != nil || driver.DeletionTimestamp != nil {
		return ErrRecoveryBlocked
	}
	var matches []ObjectVersion
	state := reportPages(ctx, v.Dynamic, snapshotClasses, "", 50, 4, func(obj *unstructured.Unstructured) {
		if _, ok := compatibleClass(obj, p.Driver); ok {
			matches = append(matches, objectVersion(obj))
		}
	})
	if state != "ready" || len(matches) != 1 {
		return ErrRecoveryBlocked
	}
	p.SnapshotClass = matches[0]
	if override := c.Annotations["velero.io/csi-volumesnapshot-class"]; override != "" && override != p.SnapshotClass.Name {
		return ErrRecoveryBlocked
	}
	return nil
}

func (v VolumeRecovery) prepareRestore(ctx context.Context, p *RecoveryPlan, op *store.VolumeOperation) error {
	q := p.Request
	if q.Target == v.Namespace || q.Target == v.Velero {
		return ErrRecoveryBlocked
	}
	if _, err := v.CS.CoreV1().Namespaces().Get(ctx, q.Target, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		if err != nil {
			return err
		}
		return ErrRecoveryChanged
	}
	var src store.VolumeOperation
	result := v.DB.WithContext(ctx).Where("id = ? AND uid = ? AND cluster_id = ? AND namespace = ? AND velero = ? AND action = ? AND state = ?", q.Source.Name, q.Source.UID, v.ClusterID, v.Namespace, v.Velero, "backup", "submitted").Limit(1).Find(&src)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 || src.Location != q.Location.Name || src.LocationUID != q.Location.UID {
		return ErrRecoveryChanged
	}
	report := v.Report(ctx, true, true)
	i := slices.IndexFunc(report.Points, func(pt RecoveryPoint) bool { return pt.ObjectVersion == q.Source && pt.CanRestore })
	if i < 0 {
		return ErrRecoveryBlocked
	}
	p.Upload = report.Points[i].Volumes[0].ObjectVersion
	op.BackupCompletedAt = report.Points[i].CompletedAt
	op.UploadUID = p.Upload.UID
	p.Claim, p.ClaimUID, p.StorageClass.Name = src.Claim, src.ClaimUID, src.StorageClass
	op.SampleAt, op.SampleDigest = src.SampleAt, src.SampleDigest
	op.StorageClassUID = src.StorageClassUID
	op.Backup, op.BackupUID = src.ID, src.UID
	// A real NetworkPolicy cannot be dry-run in a namespace that does not yet
	// exist. Review access here, then verify the admitted policy before Restore.
	check, err := v.CS.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{
		Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authorizationv1.ResourceAttributes{
			Namespace: q.Target, Group: "networking.k8s.io", Version: "v1", Verb: "create", Resource: "networkpolicies",
		}},
	}, metav1.CreateOptions{})
	if err != nil || !check.Status.Allowed || check.Status.Denied {
		return ErrRecoveryBlocked
	}
	return nil
}

func (v VolumeRecovery) build(ctx context.Context, user uint, q RecoveryRequest, id string) (RecoveryPlan, store.VolumeOperation, error) {
	p := RecoveryPlan{ID: id, Request: q, Namespace: v.Namespace, Velero: v.Velero}
	op := store.VolumeOperation{ID: id, Action: q.Action, ClusterID: v.ClusterID, Namespace: v.Namespace, Velero: v.Velero, Actor: user, Location: q.Location.Name, LocationUID: q.Location.UID, Target: q.Target, RPOLimit: q.RPO, RTOLimit: q.RTO, State: "pending"}
	if !q.Valid() || v.DB == nil || v.Dynamic == nil || user == 0 || v.Namespace == v.Velero || v.Namespace == "kube-system" || strings.HasPrefix(v.Namespace, "ck-drill-") {
		return p, op, ErrRecoveryBlocked
	}
	bsl, err := v.Dynamic.Resource(veleroResource("backupstoragelocations")).Namespace(v.Velero).Get(ctx, q.Location.Name, metav1.GetOptions{})
	if err != nil {
		return p, op, err
	}
	if objectVersion(bsl) != q.Location || recoveryPhase(bsl) != "Available" {
		return p, op, ErrRecoveryChanged
	}
	if q.Action == "backup" {
		if reportField(bsl.Object, "spec", "accessMode") == "ReadOnly" {
			return p, op, ErrRecoveryBlocked
		}
		if _, err := v.Dynamic.Resource(veleroResource("datauploads")).Namespace(v.Velero).List(ctx, metav1.ListOptions{Limit: 1}); err != nil {
			return p, op, err
		}
		if _, err := v.Dynamic.Resource(volumeSnapshots).Namespace(v.Namespace).List(ctx, metav1.ListOptions{Limit: 1}); err != nil {
			return p, op, err
		}
		if err = v.prepareBackup(ctx, &p); err != nil {
			return p, op, err
		}
		op.Backup = id
		op.SampleAt = q.Sample.SampleAt.UTC().Truncate(time.Microsecond)
		op.SampleDigest = strings.ToLower(q.Sample.SHA256)
	} else if err = v.prepareRestore(ctx, &p, &op); err != nil {
		return p, op, err
	}
	sc, err := v.CS.StorageV1().StorageClasses().Get(ctx, p.StorageClass.Name, metav1.GetOptions{})
	if err != nil {
		return p, op, err
	}
	if op.StorageClassUID != "" && op.StorageClassUID != string(sc.UID) {
		return p, op, ErrRecoveryChanged
	}
	op.StorageClassUID = string(sc.UID)
	if sc.DeletionTimestamp != nil || !objectVersion(sc).valid() || p.Driver != "" && sc.Provisioner != p.Driver {
		return p, op, ErrRecoveryBlocked
	}
	p.Driver, p.StorageClass = sc.Provisioner, objectVersion(sc)
	op.Claim, op.ClaimUID, op.StorageClass = p.Claim, p.ClaimUID, p.StorageClass.Name
	return p, op, nil
}

func (v VolumeRecovery) submit(ctx context.Context, p RecoveryPlan, dry bool) (string, error) {
	opts := metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict}
	if dry {
		opts.DryRun = []string{metav1.DryRunAll}
	}
	want := p.object()
	result, err := v.Dynamic.Resource(veleroResource(p.Request.Action+"s")).Namespace(v.Velero).Create(ctx, want.DeepCopy(), opts)
	if err != nil {
		return "", err
	}
	if result == nil || result.GetName() != p.ID || result.GetNamespace() != v.Velero || result.GetKind() != want.GetKind() || result.GetAPIVersion() != want.GetAPIVersion() || result.GetLabels()[drillLabel] != p.ID || result.GetAnnotations()[sourceClaimAnnotation] != p.ClaimUID ||
		!reflect.DeepEqual(result.Object["spec"], want.Object["spec"]) || !dry && !objectVersion(result).valid() {
		return "", ErrRecoveryUnknown
	}
	return string(result.GetUID()), nil
}

func (v VolumeRecovery) Preview(ctx context.Context, user uint, q RecoveryRequest) (RecoveryPlan, error) {
	p, _, err := v.build(ctx, user, q, "ck-"+q.Action+"-"+uuid.NewString())
	if err != nil {
		return p, err
	}
	if q.Action == "restore" {
		if _, err := v.createNamespace(ctx, p, true); err != nil {
			return p, err
		}
	}
	_, err = v.submit(ctx, p, true)
	return p, err
}

func (v VolumeRecovery) createNamespace(ctx context.Context, p RecoveryPlan, dry bool) (string, error) {
	opts := metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict}
	if dry {
		opts.DryRun = []string{metav1.DryRunAll}
	}
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: p.Request.Target, Labels: map[string]string{drillLabel: p.ID, "pod-security.kubernetes.io/enforce": "restricted"}}}
	out, err := v.CS.CoreV1().Namespaces().Create(ctx, ns, opts)
	if err != nil {
		return "", err
	}
	if out.Name != p.Request.Target || out.Labels[drillLabel] != p.ID || out.Labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		return string(out.UID), ErrRecoveryUnknown
	}
	return string(out.UID), nil
}

func isolated(policy *networkingv1.NetworkPolicy, id string) bool {
	s := policy.Spec
	return policy.DeletionTimestamp == nil && policy.Labels[drillLabel] == id && len(s.PodSelector.MatchLabels) == 0 && len(s.PodSelector.MatchExpressions) == 0 && len(s.Ingress) == 0 && len(s.Egress) == 0 && slices.Contains(s.PolicyTypes, networkingv1.PolicyTypeIngress) && slices.Contains(s.PolicyTypes, networkingv1.PolicyTypeEgress)
}

func (v VolumeRecovery) isolate(ctx context.Context, p RecoveryPlan, op *store.VolumeOperation) error {
	uid, err := v.createNamespace(ctx, p, false)
	op.TargetUID = uid
	if err != nil {
		return err
	}
	if uid == "" {
		return ErrRecoveryUnknown
	}
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "ck-deny-all", Namespace: op.Target, Labels: map[string]string{drillLabel: op.ID}},
		Spec: networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{}, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress}}}
	out, err := v.CS.NetworkingV1().NetworkPolicies(op.Target).Create(ctx, policy, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
	if err != nil {
		return err
	}
	op.PolicyUID = string(out.UID)
	if op.PolicyUID == "" || out.Name != policy.Name || !isolated(out, op.ID) {
		return ErrRecoveryUnknown
	}
	if err = v.checkTarget(ctx, op); err != nil {
		return err
	}
	list, err := v.CS.CoreV1().PersistentVolumeClaims(op.Target).List(ctx, metav1.ListOptions{Limit: 1})
	if err != nil || len(list.Items) != 0 {
		return ErrRecoveryChanged
	}
	// The Velero API takes a name only. Re-read the pinned generation immediately
	// before handing off, even though a cross-resource atomic write is impossible.
	source, err := v.Dynamic.Resource(veleroResource("backups")).Namespace(v.Velero).Get(ctx, op.Backup, metav1.GetOptions{})
	if err != nil || objectVersion(source) != p.Request.Source || recoveryPhase(source) != "Completed" {
		return ErrRecoveryChanged
	}
	return nil
}

func (v VolumeRecovery) checkTarget(ctx context.Context, op *store.VolumeOperation) error {
	ns, err := v.CS.CoreV1().Namespaces().Get(ctx, op.Target, metav1.GetOptions{})
	if err != nil || string(ns.UID) != op.TargetUID || ns.Labels[drillLabel] != op.ID || ns.DeletionTimestamp != nil || ns.Labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		return ErrRecoveryChanged
	}
	policies, err := v.CS.NetworkingV1().NetworkPolicies(op.Target).List(ctx, metav1.ListOptions{Limit: 2})
	if err != nil || len(policies.Items) != 1 || policies.Continue != "" || policies.Items[0].Name != "ck-deny-all" ||
		(op.PolicyUID != "" && string(policies.Items[0].UID) != op.PolicyUID) || !isolated(&policies.Items[0], op.ID) {
		return ErrRecoveryBlocked
	}
	return nil
}

func (v VolumeRecovery) Confirm(ctx context.Context, user uint, expected RecoveryPlan) (store.VolumeOperation, error) {
	p, op, err := v.build(ctx, user, expected.Request, expected.ID)
	if err != nil {
		return op, err
	}
	if !reflect.DeepEqual(p, expected) {
		return op, ErrRecoveryChanged
	}
	op.CreatedAt = time.Now().UTC().Truncate(time.Microsecond)
	if err = v.DB.WithContext(ctx).Create(&op).Error; err != nil {
		return op, err
	}
	if op.Action == "restore" {
		err = v.isolate(ctx, p, &op)
	}
	if err == nil {
		op.UID, err = v.submit(ctx, p, false)
	}
	op.State = "submitted"
	if err != nil {
		op.State = "inspect"
	}
	// If the browser closed during creation the operator still needs the
	// namespace UID and outcome. Never replay the external action.
	persist, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer stop()
	update := v.DB.WithContext(persist).Model(&store.VolumeOperation{}).Where("id = ? AND state = ?", op.ID, "pending").Updates(map[string]any{"state": op.State, "uid": op.UID, "target_uid": op.TargetUID, "policy_uid": op.PolicyUID})
	if update.Error != nil || update.RowsAffected != 1 || err != nil {
		return op, ErrRecoveryUnknown
	}
	return op, nil
}
