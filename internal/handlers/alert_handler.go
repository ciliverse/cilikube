package handlers

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func alertError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrAlertInvalid):
		utils.ApiError(c, 400, "invalid alert payload or operation")
	case errors.Is(err, service.ErrAlertConflict):
		utils.ApiError(c, 409, "alert state changed, refresh and retry")
	case errors.Is(err, gorm.ErrRecordNotFound):
		utils.ApiError(c, 404, "alert not found")
	default:
		utils.ApiError(c, 503, "alert storage unavailable")
	}
}

func alertScope(c *gin.Context) (string, bool) {
	switch c.Query("source") {
	case "", "platform":
		return "", true
	case "alertmanager":
		id := strings.TrimSpace(c.Query("clusterId"))
		if id == "" || !k8s.AllowClusterAccess(c, id, "*") {
			utils.ApiError(c, 403, "cluster-wide access required")
			return "", false
		}
		return id, true
	default:
		alertError(c, service.ErrAlertInvalid)
		return "", false
	}
}

func (h *MonitoringHandler) AlertHistory(c *gin.Context) {
	cluster, ok := alertScope(c)
	if !ok {
		return
	}
	changes, err := h.monitoringService.AlertHistory(c.Request.Context(), cluster, c.Query("id"))
	if err != nil {
		alertError(c, err)
		return
	}
	utils.ApiSuccess(c, changes, "ok")
}

func (h *MonitoringHandler) ChangeAlert(c *gin.Context) {
	_, username, role, ok := auth.GetCurrentUser(c)
	if !ok || role != "admin" {
		utils.ApiError(c, 403, "administrator required")
		return
	}
	cluster, ok := alertScope(c)
	if !ok {
		return
	}
	var req struct {
		Action  string `json:"action"`
		Version uint64 `json:"version"`
	}
	if c.ShouldBindJSON(&req) != nil || req.Version == 0 {
		alertError(c, service.ErrAlertInvalid)
		return
	}
	err := h.monitoringService.ChangeAlert(c.Request.Context(), cluster, c.Param("id"), req.Version, req.Action, username)
	if err != nil {
		alertError(c, err)
		return
	}
	utils.ApiSuccess(c, gin.H{"updated": true}, "ok")
}

// A machine receiver has its own per-cluster credentials and accepts no user JWT.
func NewAlertReceiver(raw string, svc *service.MonitoringService, known func(string) bool) (gin.HandlerFunc, error) {
	if raw == "" {
		return nil, nil
	}
	tokens := map[string]string{}
	invalid := errors.New("CILIKUBE_ALERTMANAGER_TOKENS requires a JSON map of cluster IDs to distinct bearer tokens of at least 32 characters and database storage")
	if svc == nil || !svc.PersistentAlerts() || json.Unmarshal([]byte(raw), &tokens) != nil || len(tokens) == 0 {
		return nil, invalid
	}
	used := map[string]bool{}
	var ids []string
	for id, token := range tokens {
		if strings.TrimSpace(id) == "" || len(token) < 32 || strings.ContainsAny(token, " \r\n\t") || used[token] {
			return nil, invalid
		}
		used[token] = true
		ids = append(ids, id)
	}
	svc.SetReceiverIDs(ids)
	return func(c *gin.Context) {
		id := c.Param("clusterId")
		expected := tokens[id]
		if expected == "" || subtle.ConstantTimeCompare([]byte("Bearer "+expected), []byte(c.GetHeader("Authorization"))) != 1 {
			utils.ApiError(c, http.StatusUnauthorized, "invalid receiver credentials")
			return
		}
		if !known(id) {
			utils.ApiError(c, 404, "unknown cluster")
			return
		}
		var batch struct {
			Alerts []service.IncomingAlert `json:"alerts"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20))
		if decoder.Decode(&batch) != nil || decoder.Decode(&struct{}{}) != io.EOF {
			alertError(c, service.ErrAlertInvalid)
			return
		}
		if err := svc.ReceiveAlerts(c.Request.Context(), id, batch.Alerts); err != nil {
			alertError(c, err)
			return
		}
		utils.ApiSuccess(c, gin.H{"received": len(batch.Alerts)}, "ok")
	}, nil
}
