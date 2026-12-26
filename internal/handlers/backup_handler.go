package handlers

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/models"
	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type BackupHandler struct {
	svc     *service.BackupService
	manager *k8s.ClusterManager
}

func NewBackupHandler(svc *service.BackupService, manager *k8s.ClusterManager) *BackupHandler {
	return &BackupHandler{svc: svc, manager: manager}
}

func (h *BackupHandler) List(c *gin.Context) {
	rows, err := h.svc.List(c.Query("clusterId"))
	if err != nil {
		utils.ApiError(c, http.StatusInternalServerError, "Failed to list backups", err.Error())
		return
	}
	visible := rows[:0]
	for _, row := range rows {
		if k8s.AllowClusterAccess(c, row.ClusterID, row.Namespace) {
			visible = append(visible, row)
		}
	}
	utils.ApiSuccess(c, visible, "ok")
}

func (h *BackupHandler) authorizedBackup(c *gin.Context) *models.ResourceBackup {
	row, err := h.svc.Get(c.Param("id"))
	if err != nil || !k8s.AllowClusterAccess(c, row.ClusterID, row.Namespace) {
		utils.ApiError(c, http.StatusNotFound, "Backup not found")
		return nil
	}
	if _, err := service.SnapshotClusterForRestore(c.Query("clusterId"), row.ClusterID); err != nil {
		utils.ApiError(c, http.StatusConflict, err.Error())
		return nil
	}
	auth.SetAuditTarget(c, row.ClusterID, row.Namespace)
	return row
}

func canAccessSnapshot(c *gin.Context, row *models.ResourceBackup) bool {
	if row.IncludeSecrets && c.GetString("user_role") != "admin" {
		utils.ApiError(c, http.StatusForbidden, "Snapshots including Secrets require an administrator")
		return false
	}
	return true
}

func (h *BackupHandler) Get(c *gin.Context) {
	if row := h.authorizedBackup(c); row != nil && canAccessSnapshot(c, row) {
		if c.Query("preview") == "true" {
			items, err := service.RestorePreview(row)
			if err != nil {
				utils.ApiError(c, 400, err.Error())
				return
			}
			utils.ApiSuccess(c, items, "ok")
			return
		}
		utils.ApiSuccess(c, row, "ok")
	}
}

func (h *BackupHandler) Create(c *gin.Context) {
	var body struct {
		Namespace      string `json:"namespace"`
		IncludeSecrets bool   `json:"include_secrets"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Invalid request", err.Error())
		return
	}
	if body.IncludeSecrets && c.GetString("user_role") != "admin" {
		utils.ApiError(c, http.StatusForbidden, "Including Secrets requires an administrator")
		return
	}
	clusterID := k8s.RequestClusterID(c, h.manager)
	body.Namespace = strings.TrimSpace(body.Namespace)
	client, ok := k8s.GetClientFor(c, h.manager, clusterID, body.Namespace)
	if !ok {
		return
	}

	row, err := h.svc.Create(c.Request.Context(), client.Clientset, service.SnapshotOptions{
		ClusterID:      clusterID,
		Namespace:      body.Namespace,
		CreatedBy:      usernameOf(c),
		IncludeSecrets: body.IncludeSecrets,
	})
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Failed to snapshot namespace", err.Error())
		return
	}
	utils.ApiSuccess(c, row, "backup created")
}

func (h *BackupHandler) RequestRestore(c *gin.Context) {
	row := h.authorizedBackup(c)
	if row == nil || !canAccessSnapshot(c, row) {
		return
	}
	req, err := h.svc.RequestRestore(row.ID, usernameOf(c))
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Failed to request restore", err.Error())
		return
	}
	c.Set("approval_id", req.ID)
	utils.ApiSuccess(c, req, "restore submitted for approval")
}

func (h *BackupHandler) ListApprovals(c *gin.Context) {
	var rows []models.ApprovalRequest
	var err error
	if id := c.Query("id"); id != "" {
		row, e := h.svc.GetApproval(id)
		if e == nil {
			rows = append(rows, *row)
		} else if errors.Is(e, gorm.ErrRecordNotFound) {
			rows = []models.ApprovalRequest{}
		} else {
			err = e
		}
	} else {
		rows, err = h.svc.ListApprovals()
	}
	if err != nil {
		utils.ApiError(c, http.StatusInternalServerError, "Failed to list approvals", err.Error())
		return
	}
	visible := rows[:0]
	for _, row := range rows {
		if k8s.AllowClusterAccess(c, row.ClusterID, row.Namespace) {
			if row.Status == "pending" && row.ExpiresAt != nil && !row.ExpiresAt.After(time.Now()) {
				row.Status = "expired"
			}
			visible = append(visible, row)
		}
	}
	utils.ApiSuccess(c, visible, "ok")
}
func (h *BackupHandler) Decide(c *gin.Context) {
	var body struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Invalid request", err.Error())
		return
	}
	body.Status = strings.ToLower(strings.TrimSpace(body.Status))
	approval, err := h.svc.GetApproval(c.Param("id"))
	if err != nil || !k8s.AllowClusterAccess(c, approval.ClusterID, approval.Namespace) {
		utils.ApiError(c, http.StatusNotFound, "Approval not found")
		return
	}
	if _, err = service.SnapshotClusterForRestore(c.Query("clusterId"), approval.ClusterID); err != nil {
		utils.ApiError(c, http.StatusConflict, err.Error())
		return
	}
	auth.SetAuditTarget(c, approval.ClusterID, approval.Namespace)
	c.Set("approval_id", approval.ID)
	switch body.Status {
	case "approved", "rejected", "retry":
		c.Set("audit.decision", body.Status)
	}
	if approval.Kind == deploymentApproval {
		h.decideDeployment(c, approval, body.Status, body.Reason)
		return
	}
	if body.Status == "approved" || body.Status == "retry" {
		client, ok := k8s.GetClientFor(c, h.manager, approval.ClusterID, approval.Namespace)
		if !ok {
			return
		}
		err = h.svc.Decide(c.Request.Context(), approval.ID, body.Status, usernameOf(c), body.Reason, client.DynamicClient)
	} else {
		err = h.svc.Decide(c.Request.Context(), approval.ID, body.Status, usernameOf(c), body.Reason, nil)
	}
	if err != nil {
		utils.ApiError(c, http.StatusConflict, "Failed to decide approval", err.Error())
		return
	}
	if body.Status == "retry" {
		body.Status = "approved"
	}
	utils.ApiSuccess(c, gin.H{"id": c.Param("id"), "status": body.Status}, "decision recorded")
}

func usernameOf(c *gin.Context) string {
	if name, ok := c.Get("username"); ok {
		if s, ok := name.(string); ok {
			return s
		}
	}
	return ""
}
