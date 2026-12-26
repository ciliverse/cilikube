package handlers

import (
	"time"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
)

func ClusterCapabilities(cm *k8s.ClusterManager, prom *service.PrometheusService) gin.HandlerFunc {
	return func(c *gin.Context) {
		id := k8s.RequestClusterID(c, cm)
		client, ok := k8s.GetClientFor(c, cm, id, "*")
		if !ok {
			return
		}
		checks := service.CheckCapabilities(c.Request.Context(), client, prom.ForCluster(id, cm))
		utils.ApiSuccess(c, gin.H{"clusterId": id, "checks": checks, "collectedAt": time.Now().UTC()}, "")
	}
}
