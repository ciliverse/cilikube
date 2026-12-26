package handlers

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type ProjectHandler struct{ Service *service.ProjectService }

func (h ProjectHandler) Available(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if h.Service == nil || h.Service.DB == nil {
		c.Abort()
		utils.ApiError(c, 503, "project storage unavailable")
	}
}

func projectResponse(c *gin.Context, out any, err error) {
	switch {
	case err == nil:
		utils.ApiSuccess(c, out, "")
	case errors.Is(err, gorm.ErrRecordNotFound):
		utils.ApiError(c, 404, "project, team or user unavailable")
	case errors.Is(err, service.ErrProjectInvalid):
		utils.ApiError(c, 400, service.ErrProjectInvalid.Error())
	case errors.Is(err, service.ErrProjectChanged), errors.Is(err, store.ErrStaleConfirmation):
		utils.ApiError(c, 409, service.ErrProjectChanged.Error())
	case errors.Is(err, service.ErrProjectBusy):
		utils.ApiError(c, 409, service.ErrProjectBusy.Error())
	case errors.Is(err, service.ErrBudgetExceeded):
		utils.ApiError(c, 422, service.ErrBudgetExceeded.Error())
	case errors.Is(err, service.ErrInitialization):
		utils.ApiError(c, 502, service.ErrInitialization.Error())
	case errors.Is(err, service.ErrReview):
		utils.ApiError(c, 409, service.ErrReview.Error())
	case errors.Is(err, service.ErrProjectCluster):
		utils.ApiError(c, 502, service.ErrProjectCluster.Error())
	case errors.Is(err, store.ErrConfirmationLimit):
		utils.ApiError(c, 429, "too many pending previews")
	default:
		utils.ApiError(c, 503, "project data unavailable")
	}
}

func (h ProjectHandler) Read(c *gin.Context) {
	uid, _, role, ok := auth.GetCurrentUser(c)
	if !ok || uid == 0 {
		utils.ApiError(c, 401, "login required")
		return
	}
	id := c.Param("id")
	if id == "" {
		list, err := h.Service.List(c.Request.Context(), uid, role == "admin", "")
		projectResponse(c, list, err)
		return
	}
	data, err := h.Service.Detail(c.Request.Context(), uid, role == "admin", id)
	projectResponse(c, data, err)
}

func (h ProjectHandler) Teams(c *gin.Context) {
	teams, err := h.Service.Teams(c.Request.Context())
	projectResponse(c, teams, err)
}
func (h ProjectHandler) CreateTeam(c *gin.Context) {
	var in struct {
		Name string `json:"name"`
	}
	if !strictBody(c, &in, 512) {
		projectResponse(c, nil, service.ErrProjectInvalid)
		return
	}
	team, err := h.Service.CreateTeam(c.Request.Context(), in.Name)
	if err == nil {
		auth.SetAuditObject(c, team.ID, team.Name)
	}
	projectResponse(c, team, err)
}
func (h ProjectHandler) DeleteTeam(c *gin.Context) {
	projectResponse(c, nil, h.Service.DeleteTeam(c.Request.Context(), c.Param("id")))
}
func (h ProjectHandler) SetMember(c *gin.Context) {
	var in struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	if !strictBody(c, &in, 512) {
		projectResponse(c, nil, service.ErrProjectInvalid)
		return
	}
	auth.SetAuditObject(c, c.Param("id"), in.Username)
	projectResponse(c, nil, h.Service.SetTeamMember(c.Request.Context(), c.Param("id"), in.Username, in.Role))
}
func (h ProjectHandler) RemoveMember(c *gin.Context) {
	user, err := strconv.ParseUint(c.Param("userId"), 10, 32)
	if err != nil {
		projectResponse(c, nil, service.ErrProjectInvalid)
		return
	}
	projectResponse(c, nil, h.Service.RemoveTeamMember(c.Request.Context(), c.Param("id"), uint(user)))
}
func (h ProjectHandler) Save(c *gin.Context) {
	var input service.ProjectInput
	if !strictBody(c, &input, 2048) {
		projectResponse(c, nil, service.ErrProjectInvalid)
		return
	}
	p, err := h.Service.Save(c.Request.Context(), c.Param("id"), input)
	if err == nil {
		auth.SetAuditObject(c, p.ID, p.Name)
	}
	projectResponse(c, p, err)
}
func (h ProjectHandler) Delete(c *gin.Context) {
	revision, err := strconv.ParseInt(c.Query("revision"), 10, 64)
	if err != nil || revision < 1 {
		projectResponse(c, nil, service.ErrProjectInvalid)
		return
	}
	projectResponse(c, nil, h.Service.Delete(c.Request.Context(), c.Param("id"), revision))
}
func (h ProjectHandler) Preview(c *gin.Context) {
	uid, _ := service.UserIDFromContext(c)
	var input service.AllocationInput
	if !strictBody(c, &input, 2048) {
		projectResponse(c, nil, service.ErrProjectInvalid)
		return
	}
	auth.SetAuditTarget(c, input.ClusterID, input.Namespace)
	auditChanges(c, "preview", previewResult{})
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	plan, err := h.Service.Preview(ctx, uid, c.Param("id"), input)
	projectResponse(c, plan, err)
}
func (h ProjectHandler) Confirm(c *gin.Context) {
	uid, _ := service.UserIDFromContext(c)
	var input struct {
		Ticket    string `json:"ticket"`
		ClusterID string `json:"clusterId"`
	}
	if !strictBody(c, &input, 512) || input.Ticket == "" || input.ClusterID == "" {
		projectResponse(c, nil, service.ErrProjectInvalid)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 18*time.Second)
	defer cancel()
	row, err := h.Service.Confirm(ctx, uid, c.Param("id"), input.ClusterID, input.Ticket)
	auth.SetAuditTarget(c, input.ClusterID, row.Namespace)
	auth.SetAuditObject(c, row.ID, row.Namespace)
	if err == nil {
		auditChanges(c, "applied", previewResult{})
	}
	projectResponse(c, row, err)
}
func (h ProjectHandler) Reconcile(c *gin.Context) {
	var input struct {
		Namespace string `json:"namespace"`
		Release   bool   `json:"release"`
		Retry     bool   `json:"retry"`
	}
	if !strictBody(c, &input, 512) || input.Namespace == "" {
		projectResponse(c, nil, service.ErrProjectInvalid)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	if input.Retry && input.Release {
		projectResponse(c, nil, service.ErrProjectInvalid)
		return
	}
	var row store.ProjectNamespace
	var err error
	if input.Retry {
		row, err = h.Service.Retry(ctx, c.Param("id"), c.Param("allocation"), input.Namespace)
	} else {
		row, err = h.Service.Reconcile(ctx, c.Param("id"), c.Param("allocation"), input.Namespace, input.Release)
	}
	auth.SetAuditTarget(c, row.ClusterID, row.Namespace)
	auth.SetAuditObject(c, row.ID, row.Namespace)
	projectResponse(c, row, err)
}
