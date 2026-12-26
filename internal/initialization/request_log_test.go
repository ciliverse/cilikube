package initialization

import (
	"bytes"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRequestLogsOnlyIncludeRegisteredRoutes(t *testing.T) {
	var logs bytes.Buffer
	r := gin.New()
	r.Use(accessLog(&logs), recoverRequest(&logs))
	r.GET("/api/v1/proxy/*path", func(c *gin.Context) {
		// The logging middleware must not strip parameters needed by the handler.
		require.Equal(t, "private-query", c.Query("token"))
		require.Equal(t, "/private-path", c.Param("path"))
		c.Status(204)
	})
	r.GET("/callback/:id", func(c *gin.Context) { panic("private-value") })
	for path, status := range map[string]int{
		"/api/v1/proxy/private-path?token=private-query": 204,
		"/callback/private-user?code=private-code":       500,
		"/private-url?token=private-key":                 404,
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Cookie", "session=private-cookie")
		r.ServeHTTP(w, req)
		require.Equal(t, status, w.Code)
		require.NotContains(t, w.Body.String(), "private-")
	}
	require.NotContains(t, logs.String(), "private-")
	require.Contains(t, logs.String(), "204 GET /api/v1/proxy/*path")
	require.Contains(t, logs.String(), "500 GET /callback/:id")
	require.Contains(t, logs.String(), "404 GET (unmatched)")
	require.Contains(t, logs.String(), "panic (string)")
}
