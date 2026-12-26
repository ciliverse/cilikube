package k8s

import (
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
)

// ClusterAccessFunc is an optional second-layer grant check (cluster + namespace).
type ClusterAccessFunc func(c *gin.Context, clusterID, namespace string) bool

var (
	accessMu      sync.RWMutex
	accessChecker ClusterAccessFunc
)

func SetClusterAccessChecker(fn ClusterAccessFunc) {
	accessMu.Lock()
	accessChecker = fn
	accessMu.Unlock()
}

func RequestNamespace(c *gin.Context) string {
	if ns := c.Param("namespace"); ns != "" {
		return ns
	}
	return c.Query("namespace")
}

// AllowClusterAccess evaluates the request's cluster and namespace grants.
func AllowClusterAccess(c *gin.Context, clusterID, namespace string) bool {
	accessMu.RLock()
	fn := accessChecker
	accessMu.RUnlock()
	if fn == nil {
		return true
	}
	return fn(c, clusterID, namespace)
}

// RequestClusterID resolves the default at most once per request.
func RequestClusterID(c *gin.Context, cm *ClusterManager) string {
	if id := strings.TrimSpace(c.Query("clusterId")); id != "" {
		auth.SetAuditTarget(c, id, RequestNamespace(c))
		return id
	}
	const key = "cilikube.resolvedCluster"
	if id, ok := c.Get(key); ok {
		return id.(string)
	}
	id := cm.GetActiveClusterID()
	c.Set(key, id)
	auth.SetAuditTarget(c, id, RequestNamespace(c))
	return id
}

func GetClientFromQuery(c *gin.Context, cm *ClusterManager) (*Client, bool) {
	return GetClientFor(c, cm, RequestClusterID(c, cm), RequestNamespace(c))
}

// GetClientFor returns the client for a known cluster id and checks namespace access.
func GetClientFor(c *gin.Context, cm *ClusterManager, clusterID, namespace string) (*Client, bool) {
	clusterID = strings.TrimSpace(clusterID)
	auth.SetAuditTarget(c, clusterID, namespace)
	if clusterID == "" {
		utils.ApiError(c, http.StatusBadRequest, "missing cluster id", "")
		return nil, false
	}
	if !AllowClusterAccess(c, clusterID, namespace) {
		utils.ApiError(c, http.StatusForbidden, "access denied for this cluster or namespace", clusterID)
		return nil, false
	}
	client, err := cm.GetClientByID(clusterID)
	if err != nil {
		utils.ApiError(c, http.StatusNotFound, fmt.Sprintf("cluster ID '%s' not found or unavailable", clusterID), err.Error())
		return nil, false
	}
	return client, true
}
