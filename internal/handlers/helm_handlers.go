package handlers

import (
	"net/http"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
)

type HelmHandler struct {
	service        *service.HelmService
	clusterManager *k8s.ClusterManager
}

func NewHelmHandler(svc *service.HelmService, cm *k8s.ClusterManager) *HelmHandler {
	return &HelmHandler{service: svc, clusterManager: cm}
}

func (h *HelmHandler) target(c *gin.Context, namespace string) (string, bool) {
	id := k8s.RequestClusterID(c, h.clusterManager)
	auth.SetAuditTarget(c, id, namespace)
	if !k8s.AllowClusterAccess(c, id, namespace) {
		utils.ApiError(c, http.StatusForbidden, "access denied for this cluster or namespace")
		return "", false
	}
	return id, true
}

func (h *HelmHandler) ListReleases(c *gin.Context) {
	id, ok := h.target(c, c.Query("namespace"))
	if !ok {
		return
	}
	releases, err := h.service.ListReleases(id, c.Query("namespace"))
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	visible := releases[:0]
	for _, release := range releases {
		if k8s.AllowClusterAccess(c, id, release.Namespace) {
			visible = append(visible, release)
		}
	}
	utils.ApiSuccess(c, visible, "ok")
}

func (h *HelmHandler) GetRelease(c *gin.Context) {
	id, ok := h.target(c, c.Param("namespace"))
	if !ok {
		return
	}
	detail, err := h.service.GetRelease(id, c.Param("namespace"), c.Param("name"))
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, detail, "ok")
}

func (h *HelmHandler) InstallRelease(c *gin.Context) {
	var req service.HelmInstallRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	id, ok := h.target(c, req.Namespace)
	if !ok {
		return
	}
	out, err := h.service.Install(id, req)
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"output": out}, "installed")
}

func (h *HelmHandler) ChangeRelease(rollback, dry bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req service.HelmUpgradeRequest
		if c.Query("clusterId") == "" || c.ShouldBindJSON(&req) != nil || rollback != (req.Revision > 0) {
			utils.ApiError(c, 400, "invalid release operation")
			return
		}
		id, ok := h.target(c, c.Param("namespace"))
		if !ok {
			return
		}
		out, err := h.service.ChangeRelease(id, c.Param("namespace"), c.Param("name"), req, dry)
		if err != nil {
			utils.ApiError(c, 400, err.Error())
			return
		}
		utils.ApiSuccess(c, out, "ok")
	}
}

func (h *HelmHandler) UninstallRelease(c *gin.Context) {
	id, ok := h.target(c, c.Param("namespace"))
	if !ok {
		return
	}
	out, err := h.service.Uninstall(id, c.Param("namespace"), c.Param("name"))
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"output": out}, "uninstalled")
}

func (h *HelmHandler) ListRepos(c *gin.Context) {
	repos, err := h.service.ListRepos()
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, repos, "ok")
}

func (h *HelmHandler) AddRepo(c *gin.Context) {
	var req service.HelmRepoRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.service.AddRepo(req.Name, req.URL); err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"name": req.Name}, "repository added")
}

func (h *HelmHandler) RemoveRepo(c *gin.Context) {
	if err := h.service.RemoveRepo(c.Param("name")); err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"name": c.Param("name")}, "repository removed")
}

func (h *HelmHandler) UpdateRepos(c *gin.Context) {
	if err := h.service.UpdateRepos(); err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"updated": true}, "repositories updated")
}

func (h *HelmHandler) ListCharts(c *gin.Context) {
	charts, err := h.service.Catalog(c.Query("refresh") == "1")
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, charts, "ok")
}

func (h *HelmHandler) GetChart(c *gin.Context) {
	ref := c.Query("ref")
	if ref == "" {
		utils.ApiError(c, http.StatusBadRequest, "ref is required")
		return
	}
	detail, err := h.service.ChartDetail(ref, c.Query("version"))
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, detail, "ok")
}
