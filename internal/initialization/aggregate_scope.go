package initialization

import (
	"net/http"
	"strings"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
)

// Requests that can fan out beyond one namespace must not rely on the
// namespace query parameter alone. Other collections filter their own results.
func aggregateScope(access *service.AccessService, cm *k8s.ClusterManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := strings.TrimPrefix(c.FullPath(), "/api/v1/")
		ns := "*"
		switch {
		case strings.HasPrefix(path, "prometheus/"), path == "summary/resources", path == "ai/chat", path == "ai/mcp", strings.HasPrefix(path, "proxy/"), path == "informers/namespaces":
			// These APIs can inspect multiple namespaces in a single operation.
		case path == "topology", path == "topology/traffic", path == "timeline", strings.HasPrefix(path, "crds/resources/"), strings.HasPrefix(path, "informers/"):
			ns = strings.TrimSpace(c.Query("namespace"))
			if ns == "" || strings.EqualFold(ns, "all") {
				ns = "*"
			}
			if path == "informers/nodes" || path == "informers/status" {
				ns = ""
			}
		default:
			return
		}
		d := access.DecisionFromContext(c)
		if d.Unrestricted {
			return
		}
		id := k8s.RequestClusterID(c, cm)
		if d.AllowsNamespace(id, ns) {
			return
		}
		c.Abort()
		utils.ApiError(c, http.StatusForbidden, "this operation requires access to the requested cluster and namespace scope")
	}
}
