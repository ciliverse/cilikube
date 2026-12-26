package handlers

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestAlertReceiverAndUserPermissions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "receiver.db")), &gorm.Config{})
	require.NoError(t, err)
	sql, _ := db.DB()
	defer sql.Close()
	m := service.NewMonitoringService(nil, nil, nil)
	require.NoError(t, m.ConfigureAlerts(db, ""))
	known := func(id string) bool { return id == "one" }
	disabled, err := NewAlertReceiver("", m, known)
	require.NoError(t, err)
	require.Nil(t, disabled)
	_, err = NewAlertReceiver(`{"one":"invalid"}`, m, known)
	require.Error(t, err)
	token := strings.Repeat("a", 32)
	_, err = NewAlertReceiver(`{"one":"`+token+`","two":"`+token+`"}`, m, known)
	require.Error(t, err)
	receiver, err := NewAlertReceiver(`{"one":"`+token+`"}`, m, known)
	require.NoError(t, err)
	r := gin.New()
	r.POST("/receiver/:clusterId", receiver)
	h := NewMonitoringHandler(m)
	r.POST("/action/:id", func(c *gin.Context) {
		c.Set("user_id", uint(1))
		c.Set("username", "test")
		c.Set("user_role", c.GetHeader("Role"))
		h.ChangeAlert(c)
	})
	request := func(path, credential, role, body string) int {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+credential)
		req.Header.Set("Role", role)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}
	body := `{"alerts":[{"status":"firing","fingerprint":"test","startsAt":"2026-01-01T00:00:00Z","labels":{"alertname":"HighCPU"}}]}`
	require.Equal(t, 401, request("/receiver/one", "bad", "", body))
	require.Equal(t, 401, request("/receiver/two", token, "", body))
	require.Equal(t, 400, request("/receiver/one", token, "", body+body))
	require.Equal(t, 400, request("/receiver/one", token, "", strings.Repeat(" ", 1<<20)+body))
	require.Equal(t, 200, request("/receiver/one", token, "", body))
	rows, err := m.QueryAlerts(t.Context(), "one", "", "", 20)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	path := "/action/" + rows[0].ID + "?source=alertmanager&clusterId=one"
	action := `{"version":1,"action":"acknowledge"}`
	require.Equal(t, 403, request(path, "", "viewer", action))
	require.Equal(t, 200, request(path, "", "admin", action))
	require.Equal(t, 409, request(path, "", "admin", action))
}
