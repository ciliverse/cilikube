package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	kt "k8s.io/client-go/testing"
)

func storageFixture(t *testing.T, allowed bool) (*fake.Clientset, *corev1.PersistentVolumeClaim, *corev1.PersistentVolume) {
	t.Helper()
	quantity := func() corev1.ResourceList {
		return corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")}
	}
	class, volume := "standard", "data-pv"
	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: "demo", UID: "uid1", ResourceVersion: "5"},
		Spec:       corev1.PersistentVolumeClaimSpec{VolumeName: volume, StorageClassName: &class, Resources: corev1.VolumeResourceRequirements{Requests: quantity()}},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound, Capacity: quantity()},
	}
	pv := &corev1.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: volume, UID: "uid2", ResourceVersion: "12"},
		Spec: corev1.PersistentVolumeSpec{ClaimRef: &corev1.ObjectReference{Namespace: "demo", Name: "data", UID: "uid1"},
			PersistentVolumeSource: corev1.PersistentVolumeSource{CSI: &corev1.CSIPersistentVolumeSource{Driver: "example.org", VolumeHandle: "sensitive-handle"}}},
		Status: corev1.PersistentVolumeStatus{Phase: corev1.VolumeBound}}
	csi := &storagev1.CSIDriver{ObjectMeta: metav1.ObjectMeta{Name: "example.org"}}
	mode := storagev1.VolumeBindingWaitForFirstConsumer
	sc := &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: class}, VolumeBindingMode: &mode}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "db-0", Namespace: "demo", UID: "uid3"}, Spec: corev1.PodSpec{
		NodeName: "work-1", Volumes: []corev1.Volume{{VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "data"}}}},
	}}
	att := &storagev1.VolumeAttachment{ObjectMeta: metav1.ObjectMeta{Name: "sensitive-internal-name"}, Spec: storagev1.VolumeAttachmentSpec{
		Attacher: csi.Name, NodeName: "work-1", Source: storagev1.VolumeAttachmentSource{PersistentVolumeName: &volume}},
		Status: storagev1.VolumeAttachmentStatus{AttachError: &storagev1.VolumeError{Message: "sensitive-error"}}}
	cs := fake.NewSimpleClientset(pvc, pv, csi, sc, pod, att)
	cs.PrependReactor("create", "selfsubjectaccessreviews", func(a kt.Action) (bool, runtime.Object, error) {
		review := a.(kt.CreateAction).GetObject().(*authorizationv1.SelfSubjectAccessReview)
		attr := review.Spec.ResourceAttributes
		require.Equal(t, "demo", attr.Namespace)
		require.Equal(t, "volumesnapshots", attr.Resource)
		require.Equal(t, "create", attr.Verb)
		review.Status.Allowed = allowed
		return true, review, nil
	})
	return cs, pvc, pv
}

const classJSON = `{"apiVersion":"snapshot.storage.k8s.io/v1","kind":"VolumeSnapshotClass","metadata":{"name":"retain","uid":"uid4","resourceVersion":"8"},"driver":"example.org","deletionPolicy":"Retain","parameters":{"secret":"sensitive"}}`

func TestClaimDiagnosisScopedProjection(t *testing.T) {
	for _, full := range []bool{false, true} {
		for _, allowed := range []bool{false, true} {
			cs, _, _ := storageFixture(t, allowed)
			dyn := testDynamic(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				var rows string
				if strings.HasSuffix(r.URL.Path, "/namespaces/demo/volumesnapshots") {
					rows = `{"metadata":{"name":"s1","namespace":"demo","annotations":{"cilikube.io/source-pvc-uid":"uid1"}},"spec":{"source":{"persistentVolumeClaimName":"data"}},"status":{"readyToUse":true}},
      {"metadata":{"name":"s2","namespace":"demo"},"spec":{"source":{"persistentVolumeClaimName":"data"}},"status":{"error":{"message":"sensitive"}}},
      {"metadata":{"name":"old","namespace":"demo","annotations":{"cilikube.io/source-pvc-uid":"different"}},"spec":{"source":{"persistentVolumeClaimName":"data"}}}`
				} else if full && strings.HasSuffix(r.URL.Path, "/volumesnapshotclasses") {
					rows = classJSON + "," + strings.Replace(classJSON, "example.org", "other.test", 1)
				} else {
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				fmt.Fprintf(w, `{"apiVersion":"v1","kind":"List","items":[%s]}`, rows)
			})
			r, err := DiagnoseClaim(t.Context(), cs, dyn, "a", "demo", "data", "uid1", full, true)
			require.NoError(t, err)
			require.Equal(t, "settled", r.Expansion)
			require.Len(t, r.Consumers, 1)
			require.Len(t, r.Snapshots, 2)
			require.Equal(t, "ready", r.Snapshots[0].State)
			require.True(t, r.Snapshots[0].UIDMatched)
			require.False(t, r.Snapshots[1].UIDMatched)
			require.Equal(t, "failed", r.Snapshots[1].State)
			require.Equal(t, full && allowed, r.CanCreate)
			output, _ := json.Marshal(r)
			require.NotContains(t, string(output), "sensitive")
			if full {
				require.Equal(t, "ready", r.SnapshotState)
				require.Len(t, r.Classes, 1)
				require.Contains(t, r.Checks, "attachError")
				require.Equal(t, "work-1", r.Consumers[0].Node)
			} else {
				for _, a := range cs.Actions() {
					require.Equal(t, "demo", a.GetNamespace())
				}
				require.Equal(t, "restricted", r.SnapshotState)
				require.NotContains(t, string(output), "work-1")
				require.NotContains(t, string(output), "data-pv")
				require.Nil(t, r.Volume)
			}
		}
	}
}

func TestClaimBindingResizeAndRecreation(t *testing.T) {
	cs, claim, pv := storageFixture(t, true)
	_, err := DiagnoseClaim(t.Context(), cs, nil, "a", "demo", "data", "recreated", true, true)
	require.ErrorIs(t, err, ErrClaimChanged)
	pv.Spec.ClaimRef.UID = "other"
	_, err = cs.CoreV1().PersistentVolumes().Update(t.Context(), pv, metav1.UpdateOptions{})
	require.NoError(t, err)
	r, err := DiagnoseClaim(t.Context(), cs, nil, "a", "demo", "data", "", true, true)
	require.NoError(t, err)
	require.Contains(t, r.Checks, "bindingMismatch")
	require.Nil(t, r.Volume)
	claim.Spec.Resources.Requests[corev1.ResourceStorage] = resource.MustParse("20Gi")
	require.Equal(t, "pending", claimExpansion(claim))
	claim.Status.Conditions = []corev1.PersistentVolumeClaimCondition{{Type: corev1.PersistentVolumeClaimFileSystemResizePending, Status: corev1.ConditionTrue}}
	require.Equal(t, "filesystem", claimExpansion(claim))
	claim.Status.Conditions = append(claim.Status.Conditions, corev1.PersistentVolumeClaimCondition{Type: corev1.PersistentVolumeClaimControllerResizeError, Status: corev1.ConditionTrue})
	require.Equal(t, "failed", claimExpansion(claim))
	claim.Status.Phase = corev1.ClaimPending
	claim.Spec.VolumeName = ""
	_, err = cs.CoreV1().PersistentVolumeClaims("demo").Update(t.Context(), claim, metav1.UpdateOptions{})
	require.NoError(t, err)
	r, err = DiagnoseClaim(t.Context(), cs, nil, "a", "demo", "data", "", true, true)
	require.NoError(t, err)
	require.Contains(t, r.Checks, "delayedBinding")
	require.False(t, r.CanCreate)
	var n int
	cs.PrependReactor("get", "persistentvolumeclaims", func(kt.Action) (bool, runtime.Object, error) {
		n++
		clone := claim.DeepCopy()
		if n > 1 {
			clone.ResourceVersion = "newer"
		}
		return true, clone, nil
	})
	_, err = DiagnoseClaim(t.Context(), cs, nil, "a", "demo", "data", "", true, true)
	require.ErrorIs(t, err, ErrClaimChanged)
}

func TestClaimDeletionKeepsRestrictedView(t *testing.T) {
	cs, claim, _ := storageFixture(t, true)
	now := metav1.Now()
	claim.DeletionTimestamp = &now
	claim.Finalizers = []string{"kubernetes.io/pvc-protection"}
	_, err := cs.CoreV1().PersistentVolumeClaims("demo").Update(t.Context(), claim, metav1.UpdateOptions{})
	require.NoError(t, err)
	for _, full := range []bool{false, true} {
		r, err := DiagnoseClaim(t.Context(), cs, nil, "a", "demo", "data", "", full, true)
		require.NoError(t, err)
		require.Contains(t, r.Checks, "deleting")
		require.False(t, r.CanCreate)
		require.Equal(t, map[bool]string{false: "restricted", true: "deleting"}[full], r.SnapshotState)
	}
}

func TestVolumeSnapshotDryRunAndRevalidation(t *testing.T) {
	cs, claim, pv := storageFixture(t, true)
	req := VolumeSnapshotRequest{"snap-1", objectVersion(claim), objectVersion(pv), ObjectVersion{"retain", "uid4", "8"}}
	var calls atomic.Int32
	dyn := testDynamic(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis/snapshot.storage.k8s.io/v1/volumesnapshotclasses/retain":
			fmt.Fprint(w, classJSON)
		case "/apis/snapshot.storage.k8s.io/v1/namespaces/demo/volumesnapshots":
			count := calls.Add(1)
			if r.Method != "POST" || (count != 2) != (r.URL.Query().Get("dryRun") == "All") {
				t.Error("wrong create mode")
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if fmt.Sprint(body) != fmt.Sprint(req.manifest("demo").Object) {
				t.Error("unexpected snapshot")
			}
			if count == 3 {
				body["spec"] = map[string]any{"source": map[string]any{"persistentVolumeClaimName": "another"}}
			}
			_ = json.NewEncoder(w).Encode(body)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	})
	plan, err := SubmitVolumeSnapshot(t.Context(), cs, dyn, "demo", req, nil)
	require.NoError(t, err)
	require.Equal(t, "Retain", plan.DeletionPolicy)
	actual, err := SubmitVolumeSnapshot(t.Context(), cs, dyn, "demo", req, &plan)
	require.NoError(t, err)
	require.Equal(t, plan, actual)
	_, err = SubmitVolumeSnapshot(t.Context(), cs, dyn, "demo", req, nil)
	require.ErrorIs(t, err, ErrSnapshotAdmission)
	for _, field := range []string{"class", "claim", "volume", "driver"} {
		changed := req
		preview := plan
		switch field {
		case "class":
			changed.Class.UID = "another"
		case "claim":
			changed.Claim.Version = "another"
		case "volume":
			changed.Volume.UID = "another"
		case "driver":
			preview.Driver = "other"
		}
		_, err = SubmitVolumeSnapshot(t.Context(), cs, dyn, "demo", changed, &preview)
		require.ErrorIs(t, err, ErrClaimChanged)
	}
	deny, _, _ := storageFixture(t, false)
	_, err = SubmitVolumeSnapshot(t.Context(), deny, dyn, "demo", req, nil)
	require.ErrorIs(t, err, ErrSnapshotBlocked)
	require.EqualValues(t, 3, calls.Load())
}

func TestClaimAllocationBlocksSnapshotsUntilSettled(t *testing.T) {
	cs, claim, pv := storageFixture(t, true)
	claim.Status.AllocatedResourceStatuses = map[corev1.ResourceName]corev1.ClaimResourceStatus{}
	for state, want := range map[corev1.ClaimResourceStatus]string{
		corev1.PersistentVolumeClaimControllerResizeInProgress: "resizing",
		corev1.PersistentVolumeClaimControllerResizeInfeasible: "failed",
		corev1.PersistentVolumeClaimNodeResizePending:          "filesystem",
		corev1.PersistentVolumeClaimNodeResizeInProgress:       "resizing",
		corev1.PersistentVolumeClaimNodeResizeInfeasible:       "failed",
		"ControllerResizeFailed":                               "failed", "NodeResizeFailed": "failed", "Unrecognized": "unknown",
	} {
		claim.Status.AllocatedResourceStatuses[corev1.ResourceStorage] = state
		require.Equal(t, want, claimExpansion(claim), state)
	}
	claim.Status.AllocatedResourceStatuses = nil
	claim.Status.AllocatedResources = corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("25Gi")}
	require.Equal(t, "pending", claimExpansion(claim))
	claim.Status.AllocatedResources = nil
	claim.Status.AllocatedResourceStatuses = map[corev1.ResourceName]corev1.ClaimResourceStatus{
		corev1.ResourceStorage: corev1.PersistentVolumeClaimNodeResizeInProgress,
	}
	_, err := cs.CoreV1().PersistentVolumeClaims(claim.Namespace).UpdateStatus(t.Context(), claim, metav1.UpdateOptions{})
	require.NoError(t, err)
	r, err := DiagnoseClaim(t.Context(), cs, nil, "a", claim.Namespace, claim.Name, "", true, true)
	require.NoError(t, err)
	require.Equal(t, "expanding", r.SnapshotState)
	require.False(t, r.CanCreate)
	dyn := testDynamic(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/volumesnapshotclasses/retain") {
			t.Errorf("unexpected snapshot call %s %s", r.Method, r.URL.Path)
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, classJSON)
	})
	req := VolumeSnapshotRequest{"resolved", objectVersion(claim), objectVersion(pv), ObjectVersion{"retain", "uid4", "8"}}
	_, err = SubmitVolumeSnapshot(t.Context(), cs, dyn, claim.Namespace, req, nil)
	require.ErrorIs(t, err, ErrSnapshotBlocked)
}
