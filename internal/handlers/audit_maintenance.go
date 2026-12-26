package handlers

import (
	"strconv"

	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
)

func (h *AuditHandler) Maintenance(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	status, err := h.auditService.Maintenance.Status(c.Request.Context())
	if err != nil {
		utils.ApiError(c, 503, "cannot read audit maintenance status")
		return
	}
	utils.ApiSuccess(c, status, "")
}

func (h *AuditHandler) RetryDelivery(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id, err := strconv.ParseUint(c.Param("id"), 10, strconv.IntSize)
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if err != nil || id == 0 || !strictBody(c, &body, 128) || !body.Confirm {
		utils.ApiError(c, 400, "audit ID and retry confirmation required")
		return
	}
	ok, err := h.auditService.Maintenance.Retry(c.Request.Context(), uint(id))
	if err != nil {
		utils.ApiError(c, 503, "cannot requeue audit delivery")
		return
	}
	if !ok {
		utils.ApiError(c, 409, "delivery is no longer eligible for retry")
		return
	}
	utils.ApiSuccess(c, gin.H{"auditId": id, "queued": true}, "")
}
