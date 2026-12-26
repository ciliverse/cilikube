package service

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openAlertDB(t *testing.T, path, url string) *MonitoringService {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	require.NoError(t, err)
	sql, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { sql.Close() })
	svc := NewMonitoringService(nil, nil, nil)
	require.NoError(t, svc.ConfigureAlerts(db, url))
	return svc
}

func TestPersistentPlatformAlerts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "alerts.db")
	svc := openAlertDB(t, path, "")
	svc.createAlert(AlertLevelWarning, "one", "one", "first", nil)
	sql, _ := svc.db.DB()
	require.NoError(t, sql.Close())
	svc = openAlertDB(t, path, "")
	svc.createAlert(AlertLevelWarning, "one", "one", "second", nil)
	items, err := svc.QueryAlerts(t.Context(), "", "warning", "active", 200)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "first", items[0].Description)
	require.NoError(t, svc.ChangeAlert(t.Context(), "", items[0].ID, 1, "resolved", "admin"))
	items, err = svc.QueryAlerts(t.Context(), "", "", "resolved", 200)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.NotNil(t, items[0].ResolvedAt)
	require.Equal(t, "skipped", items[0].EmailStatus)
}

func TestAlertmanagerStateAndScopes(t *testing.T) {
	svc := openAlertDB(t, filepath.Join(t.TempDir(), "alerts.db"), "")
	ctx := t.Context()
	start := time.Now().UTC().Add(-time.Minute)
	in := IncomingAlert{Fingerprint: "same", Status: "firing", StartsAt: start, Labels: map[string]string{"alertname": "NodeDown", "severity": "critical", "cluster": "wrong"}}
	in.Labels["namespace"], in.Labels["pod"], in.Labels["container"] = "shop", "api-4", "worker"
	require.ErrorIs(t, svc.ReceiveAlerts(ctx, "blue", []IncomingAlert{in, {}}), ErrAlertInvalid)
	query := func(cluster, state string) []Alert {
		items, err := svc.QueryAlerts(ctx, cluster, "", state, 10)
		require.NoError(t, err)
		return items
	}
	require.Empty(t, query("blue", ""))
	for _, cluster := range []string{"blue", "green", "blue"} {
		require.NoError(t, svc.ReceiveAlerts(ctx, cluster, []IncomingAlert{in}))
	}
	require.Empty(t, query("", ""))
	items := query("blue", "")
	require.Len(t, items, 1)
	a := items[0]
	require.Equal(t, []string{"blue", "shop", "api-4", "worker"}, []string{a.ClusterID, a.Namespace, a.Pod, a.Container})
	require.Equal(t, AlertLevelCritical, a.Level)
	require.NotEqual(t, a.ID, query("green", "")[0].ID)
	require.ErrorIs(t, svc.ChangeAlert(ctx, "green", a.ID, 1, "acknowledge", "admin"), gorm.ErrRecordNotFound)
	require.NoError(t, svc.ChangeAlert(ctx, "blue", a.ID, 1, "acknowledge", "admin"))
	require.ErrorIs(t, svc.ChangeAlert(ctx, "blue", a.ID, 1, "silence", "admin"), ErrAlertConflict)
	require.NoError(t, svc.ChangeAlert(ctx, "blue", a.ID, 2, "silence", "admin"))
	require.Equal(t, "admin", query("blue", "silenced")[0].AcknowledgedBy)
	require.NoError(t, svc.ChangeAlert(ctx, "blue", a.ID, 3, "unsilence", "admin"))
	require.Empty(t, query("blue", "silenced"))
	require.ErrorIs(t, svc.ChangeAlert(ctx, "blue", a.ID, 4, "resolved", "admin"), ErrAlertInvalid)
	resolved := in
	resolved.Status = "resolved"
	resolved.EndsAt = start.Add(time.Second)
	require.NoError(t, svc.ReceiveAlerts(ctx, "blue", []IncomingAlert{resolved, in, resolved}))
	require.Len(t, query("blue", "resolved"), 1)
	in.StartsAt = start.Add(time.Second * 3)
	in.Labels["namespace"] = "invalid/space"
	require.NoError(t, svc.ReceiveAlerts(ctx, "blue", []IncomingAlert{in, resolved}))
	active := query("blue", "active")[0]
	require.Empty(t, active.Namespace)
	require.Empty(t, active.Pod)
	require.Empty(t, active.Container)
	require.Empty(t, active.AcknowledgedBy)
	require.Nil(t, active.ResolvedAt)
	require.EqualValues(t, 6, active.Version)
	history, err := svc.AlertHistory(ctx, "blue", a.ID)
	require.NoError(t, err)
	require.Len(t, history, 6)
	require.Equal(t, "firing", history[0].Action)
	require.Equal(t, "resolved", history[1].Action)
	other, err := svc.AlertHistory(ctx, "green", a.ID)
	require.NoError(t, err)
	require.Empty(t, other)
}

func TestWebhookBackoffSilenceAndRestart(t *testing.T) {
	calls := make(chan string, 6)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- r.Header.Get("Idempotency-Key")
		if len(calls) == 1 {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "webhook.db")
	svc := openAlertDB(t, path, server.URL)
	svc.webhookClient.Transport = server.Client().Transport
	svc.createAlert(AlertLevelError, "test", "test", "msg", nil)
	ctx := t.Context()
	now := time.Now().UTC()
	require.NoError(t, svc.deliverWebhooks(ctx, now))
	require.NoError(t, svc.deliverWebhooks(ctx, now))
	require.Len(t, calls, 1)
	sql, _ := svc.db.DB()
	require.NoError(t, sql.Close())
	svc = openAlertDB(t, path, server.URL)
	svc.webhookClient.Transport = server.Client().Transport
	alerts, err := svc.QueryAlerts(ctx, "", "", "", 5)
	require.NoError(t, err)
	require.Equal(t, 1, alerts[0].Attempts)
	require.NoError(t, svc.ChangeAlert(ctx, "", alerts[0].ID, 1, "silence", "admin"))
	require.NoError(t, svc.deliverWebhooks(ctx, now.Add(time.Minute)))
	require.Len(t, calls, 1)
	require.NoError(t, svc.ChangeAlert(ctx, "", alerts[0].ID, 2, "unsilence", "admin"))
	require.NoError(t, svc.deliverWebhooks(ctx, now.Add(time.Minute)))
	require.Len(t, calls, 2)
	first := <-calls
	require.NotEmpty(t, first)
	require.Equal(t, first, <-calls)
	alerts, err = svc.QueryAlerts(ctx, "", "", "", 5)
	require.NoError(t, err)
	require.Equal(t, "sent", alerts[0].WebhookStatus)
	require.Equal(t, 2, alerts[0].Attempts)
	require.Error(t, svc.configureWebhook("http://example.invalid"))
}

func TestAlertPodIdentityDoesNotSurviveIncidentReplacement(t *testing.T) {
	svc := openAlertDB(t, filepath.Join(t.TempDir(), "alert-bind.db"), "")
	start := time.Now().UTC().Add(-time.Hour)
	for i, uid := range []string{"id-1", "id-2", "bad/uid", ""} {
		input := IncomingAlert{Fingerprint: "api-late", Status: "firing", StartsAt: start.Add(time.Duration(i) * time.Minute),
			Labels: map[string]string{"alertname": "Slow", "namespace": "shop", "pod": "orders", "pod_uid": uid, "container": "api"}}
		require.NoError(t, svc.ReceiveAlerts(t.Context(), "cluster", []IncomingAlert{input}))
		list, err := svc.QueryAlerts(t.Context(), "cluster", "", "", 5)
		require.NoError(t, err)
		require.Len(t, list, 1)
		if i >= 2 {
			uid = ""
		}
		require.Equal(t, uid, list[0].PodUID)
	}
}
