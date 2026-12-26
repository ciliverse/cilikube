package auth

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/casbin/casbin/v2"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPathIgnored(t *testing.T) {
	cases := []struct {
		pattern string
		path    string
		want    bool
	}{
		{"/api/v1/auth/login", "/api/v1/auth/login", true},
		{"/api/v1/auth/oauth/*", "/api/v1/auth/oauth/github/auth", true},
		{"/api/v1/auth/oauth/*", "/api/v1/auth/oauth/callback", true},
		{"/api/v1/auth/oauth/*", "/api/v1/auth/login", false},
		{"/api/v1/system/healthz", "/api/v1/system/healthz", true},
	}

	for _, tc := range cases {
		if got := pathIgnored(tc.pattern, tc.path); got != tc.want {
			t.Fatalf("pathIgnored(%q, %q)=%v want %v", tc.pattern, tc.path, got, tc.want)
		}
	}
}

func TestCasbinRejectionIncludesStandardAndLegacyFields(t *testing.T) {
	enforcer, err := casbin.NewEnforcer("model.conf")
	require.NoError(t, err)
	for _, tc := range []struct {
		id     any
		status int
	}{{nil, 401}, {"bad-id", 401}, {uint(42), 403}} {
		r := gin.New()
		r.Use(func(c *gin.Context) {
			if tc.id != nil {
				c.Set("user_id", tc.id)
			}
		}, NewCasbinBuilder().CasbinMiddleware(enforcer))
		r.GET("/api/v1/audit/logs", func(c *gin.Context) { t.Fatal("forbidden handler was called") })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/audit/logs", nil))
		require.Equal(t, tc.status, w.Code)
		var body struct {
			Code           int
			Message, Error string
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		require.Equal(t, w.Code, body.Code)
		require.NotEmpty(t, body.Message)
		require.Equal(t, body.Message, body.Error)
	}
}

func TestReadPolicyCheckedAgainDuringResponse(t *testing.T) {
	e, err := casbin.NewSyncedEnforcer("model.conf")
	require.NoError(t, err)
	_, err = e.AddPolicy("reader", "/api/v1/configmaps", "GET")
	require.NoError(t, err)
	_, err = e.AddGroupingPolicy("user:42", "reader")
	require.NoError(t, err)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("user_id", uint(42)) }, NewCasbinBuilder().CasbinMiddleware(e))
	r.GET("/api/v1/configmaps", func(c *gin.Context) {
		require.True(t, RecheckReadPermission(c))
		_, err := e.RemovePolicy("reader", "/api/v1/configmaps", "GET")
		require.NoError(t, err)
		require.False(t, RecheckReadPermission(c))
		c.Status(204)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/configmaps", nil))
	require.Equal(t, 204, w.Code)
}
