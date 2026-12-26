package handlers

import (
	"net/http"
	"strconv"

	"github.com/ciliverse/cilikube/internal/models"
	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
)

type EventHandler struct {
	manager *k8s.ClusterManager
}

func NewEventHandler(manager *k8s.ClusterManager) *EventHandler {
	return &EventHandler{manager: manager}
}

func (h *EventHandler) forRequest(c *gin.Context) *service.EventService {
	client, ok := k8s.GetClientFromQuery(c, h.manager)
	if !ok {
		return nil
	}
	id := k8s.RequestClusterID(c, h.manager)
	return service.NewEventService(client.Clientset, func(ns string) bool { return k8s.AllowClusterAccess(c, id, ns) })
}

// ListEvents handles GET /api/v1/events
func (h *EventHandler) ListEvents(c *gin.Context) {
	svc := h.forRequest(c)
	if svc == nil {
		return
	}
	var req models.EventListRequest

	// Parse query parameters
	req.Namespace = c.Query("namespace")
	req.Type = c.Query("type")
	req.Since = c.Query("since")

	if limitStr := c.Query("limit"); limitStr != "" {
		if limit, err := strconv.Atoi(limitStr); err == nil {
			req.Limit = limit
		}
	}

	response, err := svc.ListEvents(c.Request.Context(), req)
	if err != nil {
		utils.ApiError(c, http.StatusInternalServerError, "failed to retrieve cluster events", err.Error())
		return
	}

	utils.ApiSuccess(c, response, "successfully retrieved cluster events")
}

// GetRecentEvents handles GET /api/v1/events/recent
func (h *EventHandler) GetRecentEvents(c *gin.Context) {
	svc := h.forRequest(c)
	if svc == nil {
		return
	}
	limit := 10 // Default limit for recent events
	if limitStr := c.Query("limit"); limitStr != "" {
		if parsedLimit, err := strconv.Atoi(limitStr); err == nil && parsedLimit > 0 {
			limit = parsedLimit
		}
	}

	events, err := svc.GetRecentEvents(c.Request.Context(), c.Query("namespace"), limit)
	if err != nil {
		utils.ApiError(c, http.StatusInternalServerError, "failed to retrieve recent events", err.Error())
		return
	}

	utils.ApiSuccess(c, gin.H{
		"events": events,
		"total":  len(events),
	}, "successfully retrieved recent events")
}

// GetEventsByObject handles GET /api/v1/events/object/:kind/:name
func (h *EventHandler) GetEventsByObject(c *gin.Context) {
	svc := h.forRequest(c)
	if svc == nil {
		return
	}
	kind := c.Param("kind")
	name := c.Param("name")
	namespace := c.Query("namespace")

	if kind == "" || name == "" {
		utils.ApiError(c, http.StatusBadRequest, "invalid parameters", "kind and name are required")
		return
	}

	events, err := svc.GetEventsByObject(c.Request.Context(), namespace, kind, name)
	if err != nil {
		utils.ApiError(c, http.StatusInternalServerError, "failed to retrieve object events", err.Error())
		return
	}

	utils.ApiSuccess(c, gin.H{
		"events": events,
		"total":  len(events),
		"object": gin.H{
			"kind":      kind,
			"name":      name,
			"namespace": namespace,
		},
	}, "successfully retrieved object events")
}
