package ai

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
)

type Handler struct {
	cfg     *configs.Config
	manager *k8s.ClusterManager
	prom    *service.PrometheusService
}

func NewHandler(cfg *configs.Config, manager *k8s.ClusterManager, prom *service.PrometheusService) *Handler {
	return &Handler{cfg: cfg, manager: manager, prom: prom}
}

func (h *Handler) Status(c *gin.Context) {
	cfg := h.cfg
	if cfg == nil {
		cfg = configs.GlobalConfig
	}
	provider := "mock"
	model := ""
	if cfg != nil {
		model = cfg.AI.Model
		if cfg.AI.Provider != "" {
			provider = cfg.AI.Provider
		}
	}
	names := make([]string, 0, len(toolDefinitions()))
	for _, t := range toolDefinitions() {
		names = append(names, t.Name)
	}
	utils.ApiSuccess(c, gin.H{
		"enabled":  cfg != nil && cfg.AI.Enabled,
		"ready":    Ready(cfg),
		"provider": provider,
		"model":    model,
		"mcp":      "/api/v1/ai/mcp",
		"tools":    names,
	}, "ok")
}

func (h *Handler) Chat(c *gin.Context) {
	cfg := h.cfg
	if cfg == nil {
		cfg = configs.GlobalConfig
	}
	if !Ready(cfg) {
		utils.ApiError(c, http.StatusBadRequest, "AI is not enabled or not configured")
		return
	}
	client, ok := k8s.GetClientFromQuery(c, h.manager)
	if !ok {
		return
	}
	var req ChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Invalid request", err.Error())
		return
	}
	req.ClusterID = k8s.RequestClusterID(c, h.manager)
	// A namespace hint cannot establish the scope of general-purpose tools.
	auth.SetAuditTarget(c, req.ClusterID, "")
	if req.Investigate != nil && (strings.TrimSpace(c.Query("clusterId")) == "" || !req.Investigate.valid(req.Namespace)) {
		utils.ApiError(c, http.StatusBadRequest, "Expected an explicit cluster and matching Deployment or Pod target")
		return
	}
	if len(req.Messages) == 0 || len(req.Messages) > 40 {
		utils.ApiError(c, http.StatusBadRequest, "Expected 1 to 40 messages")
		return
	}
	for i := range req.Messages {
		if len(req.Messages[i].Content) > 8000 {
			req.Messages[i].Content = req.Messages[i].Content[:8000]
		}
	}

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-store")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		utils.ApiError(c, http.StatusInternalServerError, "Streaming unsupported")
		return
	}

	send := func(ev SSEEvent) {
		// Only correlate a live object verified by the collector. A user-supplied
		// UID alone must never create a record against another object.
		if report, ok := ev.Data.(investigation); ok && report.Version != "" {
			auth.SetAuditTarget(c, report.ClusterID, report.Target.Namespace)
			auth.SetAuditObject(c, string(report.Target.UID), report.Target.Name)
		}
		_, _ = fmt.Fprint(c.Writer, MarshalSSE(ev))
		flusher.Flush()
	}

	ProcessChat(c.Request.Context(), cfg, client, h.prom.ForCluster(req.ClusterID, h.manager), &req, send)
}
