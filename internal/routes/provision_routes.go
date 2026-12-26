package routes

import (
	"github.com/ciliverse/cilikube/internal/handlers"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/gin-gonic/gin"
)

func RegisterProvisionRoutes(router *gin.RouterGroup, handler *handlers.ProvisionHandler) {
	if handler == nil {
		return
	}
	g := router.Group("/provision")
	g.Use(auth.AdminRequiredMiddleware())
	g.GET("/rollouts/candidates", handler.RolloutCandidates)
	g.GET("/rollouts", handler.ListRollouts)
	g.POST("/rollouts", handler.CreateRollout)
	g.GET("/rollouts/:id", handler.GetRollout)
	g.POST("/rollouts/:id/actions", handler.RolloutAction)
	g.GET("/defaults", handler.Defaults)
	g.GET("/versions", handler.Versions)
	g.POST("/versions", handler.Versions)
	g.POST("/package-mirrors/check", handler.CheckPackageMirror)
	g.GET("/hosts", handler.ListHosts)
	g.POST("/hosts", handler.CreateHost)
	g.PUT("/hosts/:id", handler.UpdateHost)
	g.DELETE("/hosts/:id", handler.DeleteHost)
	g.POST("/hosts/:id/check", handler.CheckHost)
	g.POST("/hosts/:id/forget-key", handler.ForgetHostKey)
	g.GET("/bundles", handler.ListBundles)
	g.POST("/bundles", handler.UploadBundle)
	g.GET("/bundles/:bundle", handler.DownloadBundle)
	g.GET("/plans/:id/offline", handler.OfflineState)
	g.PUT("/plans/:id/offline", handler.BindBundle)
	g.POST("/plans/:id/offline/build", handler.BuildBundle)
	g.GET("/plans", handler.ListPlans)
	g.POST("/plans", handler.CreatePlan)
	g.GET("/plans/:id", handler.GetPlan)
	g.PUT("/plans/:id", handler.UpdatePlan)
	g.DELETE("/plans/:id", handler.DeletePlan)
	g.POST("/plans/:id/run", handler.RunPlan)
	g.POST("/plans/:id/scale", handler.ScalePlan)
	g.POST("/plans/:id/uninstall", handler.UninstallPlan)
	g.POST("/plans/:id/upgrade", handler.UpgradePlan)
	g.POST("/plans/:id/upgrade/abandon", handler.AbandonUpgrade)
	g.POST("/plans/:id/addons", handler.InstallAddons)
	g.GET("/plans/:id/schedules", handler.Schedules)
	g.PUT("/plans/:id/schedules/:kind", handler.SetSchedule)
	g.GET("/plans/:id/backups", handler.ListBackups)
	g.POST("/plans/:id/backups", handler.CreateBackup)
	g.DELETE("/plans/:id/backups/:bid", handler.DeleteBackup)
	g.GET("/plans/:id/backups/:bid/download", handler.DownloadBackup)
	g.POST("/plans/:id/backups/:bid/restore", handler.RestoreBackup)
	g.POST("/plans/:id/cancel", handler.CancelPlan)
}
