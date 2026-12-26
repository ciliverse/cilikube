package auth

import (
	"maps"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Successful GET polls (overview / fleet / monitoring) would flood audit logs.
// Separate targets even when they share the same resource path.
const auditReadDedupeWindow = 60 * time.Second

type auditRead struct {
	user                                  uint
	method, path, cluster, namespace, uid string
	status                                int
}

type readWindow struct {
	sync.Mutex
	entries   map[auditRead]time.Time
	nextSweep time.Time
}

var auditIdentifier = regexp.MustCompile(`^[a-zA-Z0-9_.:@-]{1,253}$`)

// SetAuditTarget records the target resolved by a handler. Keep raw URL
// parameters, command text, credential fields and arbitrary bodies out of logs.
func SetAuditTarget(c *gin.Context, cluster, namespace string) {
	c.Set("audit.cluster_id", cluster)
	c.Set("audit.namespace", namespace)
}

func SetAuditObject(c *gin.Context, uid, name string) {
	c.Set("audit.object_uid", uid)
	c.Set("audit.object_name", name)
}

// APIAuditLogger records API audit events without importing internal packages.
type APIAuditLogger interface {
	LogAPIRequest(userID *uint, username, ip, userAgent, resource, action, result, severity string, details map[string]interface{}) error
}

// AuditMiddleware creates middleware for auditing API requests
func AuditMiddleware(auditLogger APIAuditLogger) gin.HandlerFunc {
	reads := readWindow{entries: make(map[auditRead]time.Time)}
	return func(c *gin.Context) {
		if auditLogger == nil || shouldSkipAudit(c.Request.URL.Path) {
			c.Next()
			return
		}

		startTime := time.Now()

		// Never buffer a body for auditing, including on unauthenticated routes.
		c.Next()

		userID, username, _, hasAuth := GetCurrentUser(c)
		duration := time.Since(startTime)

		status := c.Writer.Status()
		path := c.Request.URL.Path
		if !shouldLogEvent(c.Request.Method, path, status) {
			return
		}
		// Wildcard suffixes and unmatched paths can contain arbitrary data.
		switch route := c.FullPath(); {
		case route == "":
			path = "/(unmatched)"
		case strings.Contains(route, "/*") || strings.HasPrefix(route, "/api/v1/auth/sessions/") || len(path) > 1024 || strings.ContainsAny(path, "\r\n?#"):
			path = route
		}
		success := status < 400
		details := map[string]interface{}{
			"method": c.Request.Method, "path": path,
			"status_code": status, "duration_ms": duration.Milliseconds(),
		}
		for _, key := range []string{"cluster_id", "namespace", "object_uid", "object_name", "decision"} {
			if value := c.GetString("audit." + key); auditIdentifier.MatchString(value) {
				details[key] = value
			}
		}
		if diff, ok := c.Get("audit.changes"); ok {
			details["changes"] = diff
			details["change_stage"] = c.GetString("audit.stage")
			details["changes_limited"] = c.GetBool("audit.limited")
		}

		// The client batch ID correlates per-object updates and previews. It is
		// never an authorization, idempotency or approval token.
		if id := c.Query("batch_id"); c.Request.Method == "PUT" && len(id) == 36 && uuid.Validate(id) == nil && strings.HasPrefix(c.FullPath(), "/api/v1/namespaces/") {
			details["batch_id"] = id
		}
		for _, key := range []string{"approval_id", "verification"} {
			if value := c.GetString(key); value != "" {
				details[key] = value
			}
		}
		action, resource := parsePathForAudit(c.Request.Method, path)
		uidPtr := getUserIDForAudit(userID, hasAuth)
		if success && c.Request.Method == "GET" && isAPIPath(path) {
			key := auditRead{user: userID, method: c.Request.Method, path: path, status: status,
				cluster: c.GetString("audit.cluster_id"), namespace: c.GetString("audit.namespace"), uid: c.GetString("audit.object_uid")}
			if reads.seen(key, time.Now()) {
				return
			}
		}

		_ = auditLogger.LogAPIRequest(
			uidPtr,
			username,
			AuditClientIP(c),
			c.GetHeader("User-Agent"),
			resource,
			action,
			getResultFromStatus(success),
			getSeverityFromStatus(status),
			details,
		)
	}
}

func shouldSkipAudit(path string) bool {
	skipPaths := []string{
		"/health",
		"/metrics",
		"/favicon.ico",
		"/static/",
		"/assets/",
		"/uploads/",
	}

	for _, skipPath := range skipPaths {
		if len(path) >= len(skipPath) && path[:len(skipPath)] == skipPath {
			return true
		}
	}
	return false
}

func parsePathForAudit(method, path string) (string, string) {
	resource := "unknown"
	action := method

	if strings.HasPrefix(path, "/api/v1/") {
		resource, _, _ = strings.Cut(strings.TrimPrefix(path, "/api/v1/"), "/")
	}

	switch method {
	case "GET":
		action = "read"
	case "POST":
		action = "create"
		// Chat, MCP and log history accept bodies but expose read operations.
		if path == "/api/v1/ai/chat" || path == "/api/v1/ai/mcp" || path == "/api/v1/logs/history" {
			action = "read"
		}
	case "PUT", "PATCH":
		action = "update"
	case "DELETE":
		action = "delete"
	}

	return action, resource
}

func getSeverityFromStatus(statusCode int) string {
	switch {
	case statusCode >= 500:
		return "error"
	case statusCode >= 400:
		return "warning"
	default:
		return "info"
	}
}

func getResultFromStatus(success bool) string {
	if success {
		return "success"
	}
	return "failure"
}

func getUserIDForAudit(userID uint, hasAuth bool) *uint {
	if hasAuth && userID > 0 {
		return &userID
	}
	return nil
}

func shouldLogEvent(method, path string, statusCode int) bool {
	if containsString(path, []string{"/auth/", "/login", "/logout"}) {
		return true
	}
	if containsString(path, []string{"/admin/", "/users/", "/roles/", "/settings/"}) {
		return true
	}
	if statusCode >= 400 {
		return true
	}
	if method == "POST" || method == "PUT" || method == "PATCH" || method == "DELETE" {
		return true
	}
	// Browse activity: successful API GETs (pods / AI / fleet / …).
	// Previously only mutations/auth/admin were kept, so "I opened the demo"
	// often looked like it was never recorded.
	if method == "GET" && isAPIPath(path) && !isNoisyAuditReadPath(path) {
		return true
	}
	return false
}

func isAPIPath(path string) bool {
	return strings.HasPrefix(path, "/api/")
}

func isNoisyAuditReadPath(path string) bool {
	// High-frequency or self-referential reads — skip even when GET audit is on.
	noisy := []string{
		"/watch",
		"/stream",
		"/metrics",
		"/prometheus",
		"/monitoring",
		"/api/v1/audit/",
	}
	return containsString(path, noisy)
}

// Sweep expired keys without a background process. At capacity, log new
// reads instead of dropping audit events or growing the cache without bound.
func (w *readWindow) seen(key auditRead, now time.Time) bool {
	if len(key.path)+len(key.cluster)+len(key.namespace)+len(key.uid) > 1024 {
		return false
	}
	w.Lock()
	defer w.Unlock()
	if !now.Before(w.nextSweep) {
		maps.DeleteFunc(w.entries, func(_ auditRead, t time.Time) bool { return now.Sub(t) >= auditReadDedupeWindow })
		w.nextSweep = now.Add(auditReadDedupeWindow)
	}
	if t, ok := w.entries[key]; ok {
		if now.Sub(t) < auditReadDedupeWindow {
			return true
		}
	} else if len(w.entries) >= 8192 {
		return false
	}
	w.entries[key] = now
	return false
}

func containsString(str string, substrings []string) bool {
	for _, substring := range substrings {
		if strings.Contains(str, substring) {
			return true
		}
	}
	return false
}
