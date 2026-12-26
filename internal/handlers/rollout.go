package handlers

import (
	"errors"
	"strconv"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func rolloutResponse(c *gin.Context, data any, err error) {
	c.Header("Cache-Control", "no-store")
	switch {
	case err == nil:
		utils.ApiSuccess(c, data, "")
	case errors.Is(err, gorm.ErrRecordNotFound):
		utils.ApiError(c, 404, "rollout not found")
	case errors.Is(err, service.ErrRolloutInput):
		utils.ApiError(c, 400, service.ErrRolloutInput.Error())
	case errors.Is(err, service.ErrRolloutConfirm):
		utils.ApiError(c, 422, service.ErrRolloutConfirm.Error())
	case errors.Is(err, service.ErrRolloutScope):
		utils.ApiError(c, 422, service.ErrRolloutScope.Error())
	case errors.Is(err, service.ErrRolloutChanged):
		utils.ApiError(c, 409, service.ErrRolloutChanged.Error())
	default:
		utils.ApiError(c, 503, "rollout data unavailable")
	}
}

func (h *ProvisionHandler) RolloutCandidates(c *gin.Context) {
	mode := c.Query("simulation")
	if mode != "true" && mode != "false" {
		rolloutResponse(c, nil, service.ErrRolloutInput)
		return
	}
	rows, err := h.svc.RolloutCandidates(c.Request.Context(), mode == "true")
	rolloutResponse(c, rows, err)
}

func (h *ProvisionHandler) ListRollouts(c *gin.Context) {
	rows, err := h.svc.ListRollouts(c.Request.Context())
	rolloutResponse(c, rows, err)
}

func (h *ProvisionHandler) GetRollout(c *gin.Context) {
	before, err := strconv.ParseUint(c.DefaultQuery("before", "0"), 10, 64)
	if err != nil || before > 1<<63-1 {
		rolloutResponse(c, nil, service.ErrRolloutInput)
		return
	}
	data, err := h.svc.GetRollout(c.Request.Context(), c.Param("id"), uint(before))
	rolloutResponse(c, data, err)
}

func (h *ProvisionHandler) CreateRollout(c *gin.Context) {
	var in service.RolloutInput
	uid, _, _, _ := auth.GetCurrentUser(c)
	if !strictBody(c, &in, 16384) {
		rolloutResponse(c, nil, service.ErrRolloutInput)
		return
	}
	row, err := h.svc.CreateRollout(c.Request.Context(), uid, in)
	if err == nil {
		auth.SetAuditObject(c, row.ID, row.Name)
	}
	rolloutResponse(c, row, err)
}

func (h *ProvisionHandler) RolloutAction(c *gin.Context) {
	var in service.RolloutAction
	uid, _, _, _ := auth.GetCurrentUser(c)
	if !strictBody(c, &in, 1024) {
		rolloutResponse(c, nil, service.ErrRolloutInput)
		return
	}
	id := c.Param("id")
	err := h.svc.ActOnRollout(c.Request.Context(), uid, id, in)
	if err == nil {
		auth.SetAuditObject(c, id, in.Operation)
	}
	rolloutResponse(c, gin.H{"accepted": err == nil}, err)
}
