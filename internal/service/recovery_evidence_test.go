package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestDrillEvidenceTimesAndPrivateFields(t *testing.T) {
	verified := time.Now().UTC()
	op := store.VolumeOperation{
		Action: "restore", Claim: "samples", SampleDigest: "never-export-this",
		Location: "internal-storage", LocationUID: "private", RPOLimit: 12, RTOLimit: 120,
		RPOSeconds: 12, RTOSeconds: 121, State: "submitted",
	}
	early := drillRecord(op)
	require.Equal(t, "unverified", early.Mode)
	require.Nil(t, early.Result)
	op.VerifiedAt, op.State = &verified, "failed"
	op.AppReady, op.ReadWriteOK = true, true
	failed := drillRecord(op)
	require.Nil(t, failed.Result.RPOMet)
	require.Nil(t, failed.Result.RTOMet)
	op.State, op.ChecksumOK = "missed", true
	record := drillRecord(op)
	require.Equal(t, "reported", record.Mode)
	require.True(t, *record.Result.RPOMet)
	require.False(t, *record.Result.RTOMet)
	raw, err := json.Marshal(record)
	require.NoError(t, err)
	for _, private := range []string{op.SampleDigest, op.Location, op.LocationUID, "sampleDigest", "receipt"} {
		require.NotContains(t, string(raw), private)
	}
}

func TestDrillInventoryDoesNotAdoptAnotherNamespace(t *testing.T) {
	c := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ck-drill-1", UID: "different", Labels: map[string]string{
		drillLabel: "test", "pod-security.kubernetes.io/enforce": "restricted",
	}}})
	v := VolumeRecovery{CS: c}
	op := store.VolumeOperation{ID: "test", Target: "ck-drill-1", TargetUID: "recorded", ProbeName: "sample", ProbeUID: "workload", Claim: "pvc", RestoredUID: "claim"}
	items := v.drillInventory(context.Background(), op)
	require.Equal(t, "changed", items[0].State)
	require.Equal(t, "recorded", items[0].UID)
	require.Equal(t, "unrecorded", items[1].State)
	require.Equal(t, "unknown", items[2].State)
	require.Equal(t, "unknown", items[3].State)
	require.Equal(t, "unrecorded", items[4].State)
	require.Len(t, c.Actions(), 1)
	// Legacy records and interrupted submissions do not prove ownership.
	op.TargetUID = ""
	c.ClearActions()
	require.Equal(t, "unrecorded", v.drillInventory(context.Background(), op)[0].State)
	require.Empty(t, c.Actions())
}
