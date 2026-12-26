package initialization

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// The public exhibit shares its credentials with every visitor. Protect both
// profile APIs and the matching administrative routes, including for demo admins.
func readOnlyShowcaseAccounts(c *gin.Context) {
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		path := strings.TrimPrefix(c.FullPath(), "/api/v1")
		switch path {
		case "/profile", "/profile/password", "/profile/avatar",
			"/auth/profile", "/auth/change-password", "/auth/mfa/setup", "/auth/mfa/enable", "/auth/mfa/disable",
			"/auth/passkey/register/begin", "/auth/passkey/register/finish", "/auth/passkeys/:id",
			"/auth/oauth/link", "/auth/oauth/unlink", "/auth/admin/users/:id/reset-mfa",
			"/auth/admin/users/:id/status", "/auth/admin/users/:id",
			"/admin/users", "/admin/users/:id", "/admin/users/:id/status":
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"code": http.StatusForbidden, "message": "Showcase accounts are read-only"})
			return
		}
	}
	c.Next()
}
