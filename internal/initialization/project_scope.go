package initialization

import (
	"net/http"
	"strings"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
)

// A namespace grant cannot manage the namespace itself or the controls
// enforcing its budget. A namespace query must not unlock cluster resources.
func namespaceGuard(access *service.AccessService, cm *k8s.ClusterManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		if service.RoleFromContext(c) == "admin" {
			return
		}
		path := strings.TrimPrefix(c.FullPath(), "/api/v1/")
		root, _, _ := strings.Cut(path, "/")
		write := c.Request.Method != http.MethodGet
		full := false
		switch root {
		case "nodes", "clusterroles", "clusterrolebindings", "storageclasses", "persistentvolumes", "gatewayclasses",
			"ingressclasses", "servicecidrs", "priorityclasses", "runtimeclasses", "mutatingwebhookconfigurations",
			"validatingwebhookconfigurations", "volumeattachments", "csidrivers", "csinodes", "crds", "proxy":
			full = true
		case "namespaces":
			full = write && (path == "namespaces" || path == "namespaces/_preview" || path == "namespaces/:namespace" ||
				path == "namespaces/:namespace/_preview" || strings.HasPrefix(path, "namespaces/:namespace/resourcequotas") || strings.HasPrefix(path, "namespaces/:namespace/limitranges"))
		case "resourcequotas", "limitranges", "helm":
			full = write
		case "informers":
			full = path == "informers/nodes"
		}
		if !full {
			return
		}
		if root == "namespaces" && write && c.Param("namespace") != "" && access.Projects != nil && access.Projects.DB != nil {
			var managed int64
			if err := access.Projects.DB.WithContext(c.Request.Context()).Model(&store.ProjectNamespace{}).Where("cluster_id=? AND namespace=?", k8s.RequestClusterID(c, cm), c.Param("namespace")).Count(&managed).Error; err != nil {
				c.Abort()
				utils.ApiError(c, 503, "project state unavailable")
				return
			}
			if managed > 0 {
				c.Abort()
				utils.ApiError(c, 403, "project-managed namespace requires administrative access")
				return
			}
		}
		d := access.DecisionFromContext(c)
		if d.Unrestricted || d.AllowsNamespace(k8s.RequestClusterID(c, cm), "*") {
			return
		}
		c.Abort()
		utils.ApiError(c, http.StatusForbidden, "cluster-wide access required")
	}
}
