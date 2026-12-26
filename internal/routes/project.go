package routes

import (
	"github.com/ciliverse/cilikube/internal/handlers"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/gin-gonic/gin"
)

func RegisterProjects(api, admin *gin.RouterGroup, h handlers.ProjectHandler) {
	// The two self-service routes always filter by current membership.
	me := api.Group("/me/projects", h.Available)
	me.GET("", h.Read)
	me.GET("/:id", h.Read)
	teams := admin.Group("/teams", auth.AdminRequiredMiddleware(), h.Available)
	teams.GET("", h.Teams)
	teams.POST("", h.CreateTeam)
	teams.DELETE("/:id", h.DeleteTeam)
	teams.PUT("/:id/members", h.SetMember)
	teams.DELETE("/:id/members/:userId", h.RemoveMember)
	projects := admin.Group("/projects", auth.AdminRequiredMiddleware(), h.Available)
	projects.POST("", h.Save)
	projects.PUT("/:id", h.Save)
	projects.DELETE("/:id", h.Delete)
	projects.POST("/:id/namespaces/_preview", h.Preview)
	projects.POST("/:id/namespaces", h.Confirm)
	projects.POST("/:id/namespaces/:allocation/reconcile", h.Reconcile)
}
