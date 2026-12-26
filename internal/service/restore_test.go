package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/internal/models"
	"github.com/ciliverse/cilikube/pkg/database"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

func TestRestorePreview(t *testing.T) {
	cs := fake.NewSimpleClientset(
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "demo", Name: "settings"}, Data: map[string]string{"private": "confidential"}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "demo", Name: "auth"}, StringData: map[string]string{"token": "confidential"}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "demo", Name: "sa"}, Type: corev1.SecretTypeServiceAccountToken})
	manifest, count, err := snapshotNamespace(t.Context(), cs, "demo", false)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.NotContains(t, manifest, "kind: Secret")
	manifest, count, err = snapshotNamespace(t.Context(), cs, "demo", true)
	require.NoError(t, err)
	require.Equal(t, 2, count)
	row := &models.ResourceBackup{Namespace: "demo", ResourceCount: count, Manifest: manifest, IncludeSecrets: true}
	preview, err := RestorePreview(row)
	require.NoError(t, err)
	require.Equal(t, "Secret", preview[1].Kind)
	b, err := json.Marshal(preview)
	require.NoError(t, err)
	require.NotContains(t, string(b), "confidential")
	row.IncludeSecrets = false
	_, err = RestorePreview(row)
	require.Error(t, err)
	row.IncludeSecrets = true
	row.Namespace = "other"
	_, err = RestorePreview(row)
	require.Error(t, err)
}

func TestRestoreClaimAndRetry(t *testing.T) {
	old := database.DB
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "restore.db")), &gorm.Config{})
	require.NoError(t, err)
	database.DB = db
	t.Cleanup(func() { database.DB = old; sqlDB, _ := db.DB(); sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&models.ResourceBackup{}, &models.ApprovalRequest{}))
	svc := NewBackupService()
	cs := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "first"}}, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "second"}})
	row, err := svc.Create(t.Context(), cs, SnapshotOptions{ClusterID: "a", Namespace: "test"})
	require.NoError(t, err)
	req, err := svc.RequestRestore(row.ID, "editor")
	require.NoError(t, err)
	var first, second atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PATCH" || r.URL.Query().Get("force") == "true" || r.URL.Query().Get("fieldManager") != "cilikube-backup" {
			t.Errorf("unexpected apply %s %s", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces/test/configmaps/first":
			if first.Add(1) == 1 {
				close(entered)
				select {
				case <-release:
				case <-time.After(4 * time.Second):
				}
			}
		case "/api/v1/namespaces/test/configmaps/second":
			if second.Add(1) == 1 {
				w.WriteHeader(409)
				fmt.Fprint(w, `{"apiVersion":"v1","kind":"Status","status":"Failure","message":"private-data","reason":"Conflict","code":409}`)
				return
			}
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"apiVersion":"v1","kind":"ConfigMap"}`)
	}))
	defer srv.Close()
	dyn, err := dynamic.NewForConfig(&rest.Config{Host: srv.URL})
	require.NoError(t, err)
	decide := func(status string) error { return svc.Decide(t.Context(), req.ID, status, "admin", "", dyn) }
	done := make(chan error, 1)
	go func() { done <- decide("approved") }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("apply did not start: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("apply timeout")
	}
	require.Error(t, decide("approved"))
	require.Error(t, decide("retry"))
	require.Error(t, decide("rejected"))
	close(release)
	err = <-done
	require.ErrorContains(t, err, "Conflict")
	require.NotContains(t, err.Error(), "private-data")
	failed, err := svc.GetApproval(req.ID)
	require.NoError(t, err)
	require.Equal(t, "failed", failed.Status)
	require.Equal(t, "succeeded", failed.Results[0].Status)
	require.Equal(t, "Conflict", failed.Results[1].Reason)
	require.Error(t, decide("approved"))
	require.NoError(t, decide("retry"))
	require.Error(t, decide("retry"))
	require.EqualValues(t, 1, first.Load())
	require.EqualValues(t, 2, second.Load())
	complete, err := svc.GetApproval(req.ID)
	require.NoError(t, err)
	require.Equal(t, "approved", complete.Status)
	require.Equal(t, "succeeded", complete.Results[1].Status)

	// Simulate an interrupted process that persisted the first success but
	// stopped during the second object. Only a stale lease may be reclaimed.
	interrupted, err := svc.RequestRestore(row.ID, "editor")
	require.NoError(t, err)
	past := time.Now().UTC().Add(-time.Minute)
	interrupted.Status, interrupted.RunID, interrupted.LeaseUntil = "running", "lost-worker", &past
	interrupted.Results[0].Status = "succeeded"
	interrupted.Results[1].Status = "running"
	require.NoError(t, db.Save(interrupted).Error)
	require.NoError(t, svc.Decide(t.Context(), interrupted.ID, "retry", "admin", "", dyn))
	require.EqualValues(t, 1, first.Load())
	require.EqualValues(t, 3, second.Load())
	recovered, err := svc.GetApproval(interrupted.ID)
	require.NoError(t, err)
	require.Equal(t, "approved", recovered.Status)
	require.Nil(t, recovered.LeaseUntil)
	require.NotEqual(t, "lost-worker", recovered.RunID)
}
