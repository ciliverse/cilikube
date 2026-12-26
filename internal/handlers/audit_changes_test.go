package handlers

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAuditViewsHideOldPayloadsWithoutChangingStoredDetails(t *testing.T) {
	raw := `{"method":"PUT","path":"/api/v1/proxy/hidden-route","status_code":403,"session_id":"hidden-session","cluster_id":"target","request_body":{"new_password":"hidden-password"},"query":"code=hidden-code"}`
	log := &store.AuditLog{Details: raw, Action: "api_request"}
	view := toAuditLogView(log)
	require.Equal(t, "/api/v1/proxy/*", view.Path)
	require.Equal(t, 403, view.StatusCode)
	require.Equal(t, "target", view.Details["cluster_id"])
	for _, v := range []any{view, publicAuditLog(log)} {
		data, err := json.Marshal(v)
		require.NoError(t, err)
		require.NotContains(t, string(data), "hidden")
	}
	require.Equal(t, raw, log.Details)
	session := &store.AuditLog{Resource: "session", ResourceID: "hidden-session", Action: "session_created",
		Details: `{"path":"/api/v1/auth/sessions/hidden-session"}`}
	require.Empty(t, toAuditLogView(session).ResourceID)
	require.Empty(t, publicAuditLog(session).ResourceID)
	require.NotContains(t, publicAuditLog(session).Details, "hidden")
	require.Equal(t, "hidden-session", session.ResourceID)
	for _, bad := range []string{"null", "invalid", `{"request_body":`} {
		require.JSONEq(t, "{}", publicAuditLog(&store.AuditLog{Details: bad}).Details)
	}
}

func TestAuditChangesBoundFieldsAndValues(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	preview := previewResult{Changes: []fieldChange{
		{Field: "metadata.annotations.private-name", Values: [3]string{"private-value"}},
		{Field: "spec.template.spec.containers.0.env.0.value", Values: [3]string{"private-value"}},
		{Field: "data.private-key", Values: [3]string{"private-value"}},
		{Field: "spec.replicas", Values: [3]string{"1", "4", "4"}},
		{Field: "spec.template.spec.containers.0.image", Values: [3]string{"example.org:5000/team/app:v1", "https://private:secret@host", strings.Repeat("x", 300)}},
	}}
	for i := 1; i < 40; i++ {
		preview.Changes = append(preview.Changes, fieldChange{Field: "spec.template.spec.containers." + strconv.Itoa(i) + ".image", Values: [3]string{"old", "new", "new"}})
	}
	auditChanges(c, "preview", preview)
	rows := c.MustGet("audit.changes").([]fieldChange)
	require.Len(t, rows, 24)
	require.True(t, c.GetBool("audit.limited"))
	require.Equal(t, "preview", c.GetString("audit.stage"))
	require.Equal(t, preview.Changes[3], rows[0])
	require.Equal(t, [3]string{"example.org:5000/team/app:v1", "•••", "•••"}, rows[1].Values)
	data, err := json.Marshal(rows)
	require.NoError(t, err)
	require.NotContains(t, string(data), "private")
	require.Equal(t, "https://private:secret@host", preview.Changes[4].Values[1])
}

func TestInvalidAuditQuery(t *testing.T) {
	for _, q := range []string{"denials_only=abc", "action=%00", "cluster_id=%00", "object_uid=%0A", "namespace=%20", "object_uid=" + strings.Repeat("a", 254), "page=9223372036854775807", "start_time=2026-12-20T01:00:00Z&end_time=2026-12-19T00:00:00Z"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/api/v1/audit/logs?"+q, nil)
		NewAuditHandler(nil).GetAuditLogs(c)
		require.Equal(t, 400, w.Code, q)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	}
}

func TestAuditReportSeparatesMatchedCountFromSampleAndHidesOldBodies(t *testing.T) {
	s := store.NewMemoryStore()
	handler := NewAuditHandler(service.NewAuditService(s, nil))
	start := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	for i := range 10001 {
		action := "login"
		if i == 0 {
			action = "login_failed"
		}
		require.NoError(t, s.CreateAuditLog(&store.AuditLog{
			Action: action, Details: `{"session_id":"hidden-session","query":"hidden-query","request_body":{"password":"hidden-field"},"result":"success"}`,
		}))
	}
	end := time.Now().UTC().Add(time.Minute).Format(time.RFC3339)
	query := func(params string, status int) service.AuditReport {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/api/v1/audit/report?start_time="+start+"&end_time="+end+params, nil)
		handler.GetAuditReport(c)
		require.Equal(t, status, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.NotContains(t, w.Body.String(), "hidden")
		var body struct {
			Data service.AuditReport `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		if status == 200 {
			require.NotNil(t, body.Data.Events)
		}
		return body.Data
	}
	report := query("&summary_only=true", 200)
	require.True(t, report.Truncated)
	require.EqualValues(t, 10001, report.MatchedEvents)
	require.Equal(t, 10000, report.TotalEvents)
	require.Equal(t, 10000, report.LoginAttempts)
	require.Zero(t, report.FailedLogins)
	require.Empty(t, report.Events)

	full := query("&action=login_failed", 200)
	require.False(t, full.Truncated)
	require.EqualValues(t, 1, full.MatchedEvents)
	require.Equal(t, 1, full.FailedLogins)
	require.Len(t, full.Events, 1)
	require.JSONEq(t, `{"result":"success"}`, full.Events[0].Details)
	query("&summary_only=maybe", 400)
}
