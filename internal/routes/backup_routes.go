package routes

import (
	"github.com/ciliverse/cilikube/internal/handlers"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/gin-gonic/gin"
)

func RegisterBackupRoutes(router *gin.RouterGroup, h *handlers.BackupHandler) {
	if h == nil {
		return
	}
	backups := router.Group("/backups")
	{
		backups.GET("", h.List)
		backups.POST("", h.Create)
		backups.GET("/:id", h.Get)
		backups.POST("/:id/restore", h.RequestRestore)
	}
	approvals := router.Group("/approvals")
	{
		approvals.GET("", h.ListApprovals)
		approvals.POST("/:id/decision", auth.AdminRequiredMiddleware(), h.Decide)
	}
}
