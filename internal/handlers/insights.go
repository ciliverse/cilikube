package handlers

import (
	"strconv"
	"strings"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
	"k8s.io/apimachinery/pkg/util/validation"
)

type Insights struct {
	Manager     *k8s.ClusterManager
	Prom        *service.PrometheusService
	Costs       configs.OpenCostConfig
	AddonRanges map[string]configs.AddonRange
	History     *service.LogHistory
}

type insightTarget struct {
	client *k8s.Client
	id, ns string
	full   bool
	prom   *service.PrometheusService
}

func (h Insights) target(c *gin.Context, clusterWide bool) *insightTarget {
	id := strings.TrimSpace(c.Query("clusterId"))
	ns := c.Query("namespace")
	if id == "" || len(c.QueryArray("clusterId")) != 1 || len(c.QueryArray("namespace")) > 1 ||
		ns != "" && len(validation.IsDNS1123Label(ns)) > 0 {
		utils.ApiError(c, 400, "explicit cluster and valid namespace required")
		return nil
	}
	scope := ns
	if clusterWide || scope == "" {
		scope = "*"
	}
	client, ok := k8s.GetClientFor(c, h.Manager, id, scope)
	if !ok {
		return nil
	}
	c.Header("Cache-Control", "no-store")
	return &insightTarget{client, id, ns, k8s.AllowClusterAccess(c, id, "*"), h.Prom.ForCluster(id, h.Manager)}
}

func (h Insights) Inspection(c *gin.Context) {
	t := h.target(c, true)
	if t == nil {
		return
	}
	target := 0
	if value := c.Query("target"); value != "" {
		version := strings.TrimPrefix(value, "v1.")
		var err error
		target, err = strconv.Atoi(version)
		if err != nil || target < 1 || target > 999 || value != "v1."+strconv.Itoa(target) {
			utils.ApiError(c, 400, "expected Kubernetes minor version such as v1.36")
			return
		}
	}
	respondScoped(c, t.id, service.InspectCluster(c.Request.Context(), t.client, t.id, target, t.prom, h.AddonRanges))
}

func (h Insights) Efficiency(c *gin.Context) {
	t := h.target(c, false)
	if t == nil {
		return
	}
	respondScoped(c, t.id, service.ResourceEfficiency(c.Request.Context(), t.client.Clientset, t.prom, h.Costs, t.id, t.ns))
}

func (h Insights) GitOps(c *gin.Context) {
	t := h.target(c, false)
	if t == nil {
		return
	}
	client := t.client.DynamicClient
	if k8s.IsShowcaseConfig(t.client.Config) {
		client = nil
	}
	data := service.ArgoApplications(c.Request.Context(), client, t.id, t.ns, t.full, func(ns string) bool {
		return ns != "" && k8s.AllowClusterAccess(c, t.id, ns)
	})
	respondScoped(c, t.id, data)
}

// Keep search text in a bounded request body, outside URLs and API audit details.
func (h Insights) LogHistory(c *gin.Context) {
	if c.Query("namespace") == "" {
		utils.ApiError(c, 400, "namespace required")
		return
	}
	t := h.target(c, false)
	if t == nil {
		return
	}
	body := service.HistoryRequest{Limit: service.DefaultHistoryLimit}
	if !strictBody(c, &body, 4096) || body.Limit < 1 {
		utils.ApiError(c, 400, "invalid historical log request")
		return
	}
	source := h.History
	if k8s.IsShowcaseConfig(t.client.Config) {
		source = nil
	}
	data, err := source.Read(c.Request.Context(), t.id, t.ns, body)
	if err != nil {
		utils.ApiError(c, 400, err.Error())
		return
	}
	if body.PodUID != "" && data.State == "ready" {
		auth.SetAuditObject(c, body.PodUID, body.Pod)
	}
	respondScoped(c, t.id, data)
}

func (h Insights) Compliance(c *gin.Context) {
	t := h.target(c, false)
	if t == nil {
		return
	}
	client := t.client.DynamicClient
	if k8s.IsShowcaseConfig(t.client.Config) {
		client = nil
	}
	respondScoped(c, t.id, service.Compliance(c.Request.Context(), client, t.id, t.ns))
}

func (h Insights) Network(c *gin.Context) {
	t := h.target(c, false)
	if t == nil {
		return
	}
	name := c.Query("service")
	if t.ns == "" || len(validation.IsDNS1123Label(name)) > 0 {
		utils.ApiError(c, 400, "namespace and service required")
		return
	}
	data, err := service.DiagnoseService(c.Request.Context(), t.client.Clientset, t.prom, t.id, t.ns, name, t.full)
	if err != nil {
		utils.ApiError(c, resourceErrorCode(err), "cannot read target Service")
		return
	}
	respondScoped(c, t.id, data)
}
