package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ciliverse/cilikube/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestBackupSecretPolicy(t *testing.T) {
	for _, role := range []string{"viewer", "editor", "admin"} {
		t.Run(role, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("GET", "/api/v1/backups/snapshot", nil)
			c.Set("user_role", role)
			require.True(t, canAccessSnapshot(c, &models.ResourceBackup{}))
			require.Equal(t, role == "admin", canAccessSnapshot(c, &models.ResourceBackup{IncludeSecrets: true}))
			if role == "admin" {
				return
			}
			require.Equal(t, http.StatusForbidden, w.Code)
			w = httptest.NewRecorder()
			c, _ = gin.CreateTestContext(w)
			c.Set("user_role", role)
			c.Request = httptest.NewRequest("POST", "/api/v1/backups", strings.NewReader(`{"namespace":"dev","include_secrets":true}`))
			NewBackupHandler(nil, nil).Create(c)
			require.Equal(t, http.StatusForbidden, w.Code)
		})
	}
}
