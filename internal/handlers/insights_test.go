package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/gin-gonic/gin"
)

func TestInsightsRequireExplicitScopeBeforeClientLookup(t *testing.T) {
	h := Insights{Manager: &k8s.ClusterManager{}}
	var checked string
	k8s.SetClusterAccessChecker(func(_ *gin.Context, cluster, ns string) bool {
		checked = cluster + "/" + ns
		return false
	})
	defer k8s.SetClusterAccessChecker(nil)
	for _, tt := range []struct {
		handler     gin.HandlerFunc
		query, want string
		status      int
	}{
		{h.Inspection, "", "", 400},
		{h.Efficiency, "clusterId=a&namespace=bad.ns", "", 400},
		{h.GitOps, "clusterId=a&namespace=*", "", 400},
		{h.GitOps, "clusterId=a&namespace=argocd", "a/argocd", 403},
		{h.GitOps, "clusterId=a", "a/*", 403},
		{h.Compliance, "", "", 400},
		{h.Compliance, "clusterId=a", "a/*", 403},
		{h.Compliance, "clusterId=b&namespace=shop", "b/shop", 403},
		{h.LogHistory, "clusterId=a", "", 400},
		{h.LogHistory, "clusterId=b&namespace=shop", "b/shop", 403},
		{h.Inspection, "clusterId=a&namespace=permitted", "a/*", 403},
		{h.Efficiency, "clusterId=a", "a/*", 403},
		{h.Efficiency, "clusterId=a&namespace=shop", "a/shop", 403},
		{h.Network, "clusterId=b&namespace=shop&service=api", "b/shop", 403},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/?"+tt.query, nil)
		checked = ""
		tt.handler(c)
		if w.Code != tt.status || checked != tt.want {
			t.Errorf("%s: status %d, scope %q", tt.query, w.Code, checked)
		}
	}
}
