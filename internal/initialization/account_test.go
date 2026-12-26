package initialization

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ciliverse/cilikube/internal/routes"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestShowcaseBlocksAccountWritesWithoutBlockingSignIn(t *testing.T) {
	router := gin.New()
	api := router.Group("/api/v1", readOnlyShowcaseAccounts)
	// Use the actual route definitions, and stop before invoking any services.
	api.Use(func(c *gin.Context) { c.AbortWithStatus(http.StatusNoContent) })
	routes.RegisterAuthRoutes(api.Group("/auth"), nil, nil)
	routes.RegisterProfileRoutes(api, nil, nil)
	routes.RegisterUserManagementRoutes(api.Group("/admin"), nil, nil)
	for _, route := range router.Routes() {
		path := strings.TrimPrefix(route.Path, "/api/v1")
		expected := http.StatusForbidden
		if route.Method == http.MethodGet {
			expected = http.StatusNoContent
		}
		switch path {
		// Public registration and OAuth have their own showcase checks.
		case "/auth/login", "/auth/logout", "/auth/register", "/auth/refresh",
			"/auth/mfa/verify", "/auth/passkey/login/begin", "/auth/passkey/login/finish",
			"/auth/oauth/callback", "/auth/admin/ldap/test":
			expected = http.StatusNoContent
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(route.Method, strings.ReplaceAll(route.Path, ":id", "1"), nil))
		require.Equal(t, expected, w.Code, "%s %s", route.Method, route.Path)
	}
}
