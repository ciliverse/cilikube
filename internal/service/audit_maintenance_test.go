package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/database"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func testAuditMaintenance(t *testing.T) (*configs.Config, store.Store, *gorm.DB) {
	t.Helper()
	old := database.DB
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "audit.db")), &gorm.Config{})
	require.NoError(t, err)
	database.DB = db
	t.Cleanup(func() { database.DB = old; sqlDB, _ := db.DB(); _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&store.AuditLog{}, &store.AuditDelivery{}))
	cfg := &configs.Config{}
	cfg.Security.Audit.RetentionDays = 90
	repo, err := store.NewDatabaseStore(cfg)
	require.NoError(t, err)
	return cfg, repo, db
}

func TestAuditDeliveryTLSRedactionAndRetry(t *testing.T) {
	cfg, repo, db := testAuditMaintenance(t)
	var attempts, redirects atomic.Int32
	eventIDs := make(chan string, 10)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/events" {
			redirects.Add(1)
			return
		}
		key := r.Header.Get("Idempotency-Key")
		eventIDs <- key
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer fake-secret" || key == "" {
			t.Error("missing delivery headers")
		}
		body, _ := io.ReadAll(r.Body)
		var event auditEnvelope
		if err := json.Unmarshal(body, &event); err != nil {
			t.Error(err)
		}
		if event.EventID != key || event.Action != "api_request" || event.ClusterID != "cluster-a" || event.Status != 403 || event.Stage != "preview" || event.Method != "POST" {
			t.Error("invalid projection")
		}
		if string(body) == "" || containsPrivateBody(body) {
			t.Error("unsafe projection")
		}
		switch attempts.Add(1) {
		case 1:
			http.Redirect(w, r, "/must-not-follow", http.StatusTemporaryRedirect)
		case 6:
			w.WriteHeader(http.StatusAccepted)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, "private-response")
		}
	}))
	defer srv.Close()
	newWorker := func() *AuditMaintenance {
		current, err := store.NewDatabaseStore(cfg)
		require.NoError(t, err)
		m, err := NewAuditMaintenance(current, cfg, srv.URL+"/events", "fake-secret")
		require.NoError(t, err)
		m.client.Transport = srv.Client().Transport
		repo = current
		return m
	}
	w := newWorker()
	ctx := t.Context()
	row := &store.AuditLog{Action: "api_request", Resource: "storage", IPAddress: "private-ip", UserAgent: "private-agent", ResourceID: "private-key",
		Details:   `{"username":"private-name","method":"POST","status_code":403,"result":"failure","change_stage":"preview","cluster_id":"cluster-a","object_name":"private-object","query":"private-query","request_body":"private-body","object_uid":"private value","changes":[{"field":"private-field"}]}`,
		CreatedAt: time.Now().AddDate(0, 0, -100)}
	require.NoError(t, repo.CreateAuditLog(row))
	var first string
	for i := range store.DeliveryAttemptLimit {
		if i == 1 {
			w = newWorker()
		}
		before := time.Now()
		ok, err := w.dispatch(ctx)
		require.NoError(t, err)
		require.True(t, ok)
		key := <-eventIDs
		if i == 0 {
			first = key
		}
		require.Equal(t, first, key)
		var delivery store.AuditDelivery
		require.NoError(t, db.First(&delivery, row.ID).Error)
		require.Equal(t, i+1, delivery.Failures)
		if i == 0 {
			require.Equal(t, "redirect", delivery.Issue)
			require.GreaterOrEqual(t, delivery.NextMS, before.Add(5*time.Second).UnixMilli())
		}
		ok, err = w.dispatch(ctx)
		require.NoError(t, err)
		require.False(t, ok)
		require.NoError(t, db.Model(&store.AuditDelivery{}).Where("audit_id = ?", row.ID).Update("next_ms", 0).Error)
	}
	require.Zero(t, redirects.Load())
	stats, err := w.Status(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, stats.Failed)
	require.EqualValues(t, 5, stats.Failures)
	require.EqualValues(t, 1, stats.Protected)
	require.Equal(t, "http5xx", stats.Recent[0].Issue)
	body, err := json.Marshal(stats)
	require.NoError(t, err)
	require.NotContains(t, string(body), srv.URL)
	require.False(t, containsPrivateBody(body))
	ok, err := w.Retry(ctx, row.ID)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = w.dispatch(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, first, <-eventIDs)
	stats, err = w.Status(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, stats.Sent)
	require.EqualValues(t, 1, stats.Eligible)
	require.Zero(t, stats.Protected)
	w.prune(ctx, time.Now())
	var count int64
	require.NoError(t, db.Model(&store.AuditLog{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
	cfg.Security.Audit.AutoPrune = true
	w.prune(ctx, time.Now())
	stats, err = w.Status(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, stats.LastPruned)
	require.Zero(t, stats.Sent)
	require.Zero(t, stats.Eligible)
}

func containsPrivateBody(body []byte) bool {
	return bytes.Contains(body, []byte("private")) || bytes.Contains(body, []byte("fake-secret"))
}

func TestAuditMaintenanceOptions(t *testing.T) {
	cfg, repo, _ := testAuditMaintenance(t)
	for _, endpoint := range []string{
		"http://example.test", "https://user@example.test", "https://example.test?key=private", "https://example.test#private",
		"not a url", "https:///path", "", "https://example.test:65536", "https://example.test:0", "https://example.test:",
		"https://example.test/%0d", "https://example.test/\\private", "https://example.test#",
	} {
		_, err := NewAuditMaintenance(repo, cfg, endpoint, "fake-secret")
		require.ErrorIs(t, err, errAuditEndpoint)
		require.NotContains(t, err.Error(), "private")
	}
	_, err := NewAuditMaintenance(repo, cfg, "https://example.test", "fake\ntoken")
	require.Error(t, err)
	m, err := NewAuditMaintenance(store.NewMemoryStore(), cfg, "", "")
	require.NoError(t, err)
	status, err := m.Status(t.Context())
	require.NoError(t, err)
	require.False(t, status.Database)
	require.False(t, status.Enabled)
	require.False(t, status.AutoPrune)
	_, err = NewAuditMaintenance(store.NewMemoryStore(), cfg, "https://example.test", "")
	require.Error(t, err)
	cfg.Security.Audit.AutoPrune = true
	_, err = NewAuditMaintenance(store.NewMemoryStore(), cfg, "", "")
	require.Error(t, err)
	cfg.Security.Audit.RetentionDays = 0
	_, err = NewAuditMaintenance(repo, cfg, "", "")
	require.Error(t, err)
}

func TestAuditWorkerStopsWithApplication(t *testing.T) {
	cfg, repo, _ := testAuditMaintenance(t)
	cfg.Security.Audit.AutoPrune = true
	w, err := NewAuditMaintenance(repo, cfg, "https://example.invalid", "")
	require.NoError(t, err)
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	go func() { w.Run(ctx); close(done) }()
	require.Eventually(t, func() bool { return w.status(time.Now()).LastPrune != nil }, 2*time.Second, 10*time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop")
	}
}
