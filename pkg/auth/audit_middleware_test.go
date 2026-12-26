package auth

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestShouldLogEventIncludesAPIReads(t *testing.T) {
	cases := []struct {
		method string
		path   string
		status int
		want   bool
	}{
		{"GET", "/api/v1/namespaces/default/pods", 200, true},
		{"GET", "/api/v1/clusters", 200, true},
		{"GET", "/api/v1/ai/skills", 200, true},
		{"GET", "/api/v1/fleet/summary", 200, true},
		{"GET", "/api/v1/monitoring/nodes", 200, false}, // noisy
		{"GET", "/api/v1/audit/logs", 200, false},       // self
		{"GET", "/api/v1/namespaces/default/pods/x/watch", 200, false},
		{"GET", "/health", 200, false}, // skipped earlier in middleware; still false here
		{"POST", "/api/v1/namespaces/default/pods", 201, true},
		{"GET", "/api/v1/auth/oauth/providers", 200, true},
		{"GET", "/api/v1/pods", 500, true},
	}
	for _, tc := range cases {
		got := shouldLogEvent(tc.method, tc.path, tc.status)
		if got != tc.want {
			t.Fatalf("%s %s %d: got %v want %v", tc.method, tc.path, tc.status, got, tc.want)
		}
	}
}

func TestAuditReadOnlyAIPosts(t *testing.T) {
	action, resource := parsePathForAudit("POST", "/api/v1/logs/history")
	require.Equal(t, "read", action)
	require.Equal(t, "logs", resource)
	for _, path := range []string{"/api/v1/ai/chat", "/api/v1/ai/mcp"} {
		action, resource := parsePathForAudit("POST", path)
		require.Equal(t, "read", action)
		require.Equal(t, "ai", resource)
	}
	for _, path := range []string{"/api/v1/namespaces/default/pods", "/api/v1/ai/chat/config", "/api/v1/namespaces/ai/chat"} {
		action, _ := parsePathForAudit("POST", path)
		require.Equal(t, "create", action)
	}
}

func TestAuditReadWindow(t *testing.T) {
	w := readWindow{entries: make(map[auditRead]time.Time)}
	now := time.Now()
	key := auditRead{user: 1, path: "/api/v1/deployments", method: "GET", cluster: "a", namespace: "default", status: 200}
	var recorded atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if !w.seen(key, now) {
				recorded.Add(1)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 1, recorded.Load())
	require.True(t, w.seen(key, now.Add(time.Second)))
	other := key
	other.cluster = "b"
	require.False(t, w.seen(other, now))
	other.namespace = "other"
	require.False(t, w.seen(other, now))
	other.uid = "recreated"
	require.False(t, w.seen(other, now))
	require.False(t, w.seen(key, now.Add(auditReadDedupeWindow)))
	require.Len(t, w.entries, 1)
}

type auditCapture struct{ rows []map[string]interface{} }

func (a *auditCapture) LogAPIRequest(_ *uint, _, _, _, _, _, _, _ string, details map[string]interface{}) error {
	a.rows = append(a.rows, details)
	return nil
}

type unexpectedReader struct{ t *testing.T }

func (r unexpectedReader) Read([]byte) (int, error) {
	r.t.Fatal("audit middleware read a request body")
	return 0, io.EOF
}

func TestAuditPreservesScopeWithoutReadingOrPersistingPayloads(t *testing.T) {
	records := &auditCapture{}
	r := gin.New()
	r.Use(AuditMiddleware(records))
	const path = "/api/v1/namespaces/default/deployments/api"
	const batch = "782a1c60-357d-4178-ac2d-42332388c708"
	r.PUT("/api/v1/namespaces/:namespace/deployments/:name", func(c *gin.Context) {
		SetAuditTarget(c, "resolved-cluster", "default")
		SetAuditObject(c, "object-uid", "api")
		c.AbortWithStatus(403)
	})
	r.POST("/api/v1/auth/change-password", func(c *gin.Context) {
		var fields map[string]string
		require.NoError(t, c.ShouldBindJSON(&fields))
		require.Equal(t, "hidden-old", fields["old_password"])
		c.Status(200)
	})
	r.GET("/api/v1/proxy/*filepath", func(c *gin.Context) { c.Status(200) })
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("PUT", path+"?token=hidden&command=hidden&clusterId=hidden&batch_id="+batch, unexpectedReader{t}))
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/v1/auth/change-password", strings.NewReader(`{"old_password":"hidden-old","new_password":"hidden-new"}`)))
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/v1/proxy/hidden?raw=hidden", nil))
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/v1/hidden-unknown-path", nil))
	require.Len(t, records.rows, 4)
	require.Equal(t, "/(unmatched)", records.rows[3]["path"])
	require.Equal(t, "resolved-cluster", records.rows[0]["cluster_id"])
	require.Equal(t, "default", records.rows[0]["namespace"])
	require.Equal(t, "object-uid", records.rows[0]["object_uid"])
	require.Equal(t, batch, records.rows[0]["batch_id"])
	require.Equal(t, 403, records.rows[0]["status_code"])
	raw, err := json.Marshal(records.rows)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "hidden")
	require.NotContains(t, string(raw), "request_body")
}
