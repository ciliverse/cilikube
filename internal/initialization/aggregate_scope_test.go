package initialization

import (
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type scopeStore struct {
	store.Store
	grants []store.AccessGrant
	err    error
}

func (s scopeStore) GetUserRoles(uint) ([]*store.Role, error)                 { return nil, nil }
func (s scopeStore) ListAccessGrantsByUser(uint) ([]store.AccessGrant, error) { return s.grants, s.err }

func TestAggregateScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := &scopeStore{grants: []store.AccessGrant{{ClusterID: "one", Namespace: "dev"}, {ClusterID: "two"}}}
	svc := service.NewAccessService(db)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("user_id", uint(2)) }, aggregateScope(svc, nil))
	for _, route := range []string{"topology", "topology/traffic", "prometheus/query_range", "ai/chat", "summary/resources", "timeline", "informers/pods", "applications"} {
		r.GET("/api/v1/"+route, func(c *gin.Context) { c.Status(204) })
	}
	check := func(path string, code int) {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/"+path, nil))
		require.Equal(t, code, w.Code, path)
	}
	check("topology?clusterId=one&namespace=dev", 204)
	check("topology/traffic?clusterId=one&namespace=prod", 403)
	check("timeline?clusterId=one", 403)
	check("timeline?clusterId=one&namespace=all", 403)
	check("informers/pods?clusterId=three&namespace=dev", 403)
	check("summary/resources?clusterId=one&namespace=dev", 403)
	check("ai/chat?clusterId=one&namespace=dev", 403)
	check("ai/chat?clusterId=two", 204)
	check("prometheus/query_range?clusterId=one&namespace=dev", 403)
	check("prometheus/query_range?clusterId=two", 204)
	check("applications?clusterId=one", 204)
	db.grants = nil
	check("timeline?clusterId=two", 204)
	db.err = errors.New("grant store down")
	check("timeline?clusterId=two", 403)
	require.False(t, svc.DecisionFor(2, "viewer").AllowsCluster(""))
}
