package service

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/stretchr/testify/require"
)

func TestPrometheusClusterBindings(t *testing.T) {
	t.Setenv("CILIKUBE_SHOWCASE", "")
	server := func(id string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"status":"success","data":{"source":%q,"path":%q}}`, id, r.URL.Path)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	clusters := []k8s.ClusterInfoResponse{{ID: "a"}, {ID: "b"}}
	a, b := server("a"), server("b")
	cfg := &configs.Config{Prometheus: configs.PrometheusConfig{Enabled: true, URL: a}}
	svc := NewPrometheusService(cfg)
	require.True(t, svc.scoped("a", clusters[:1]).Enabled())
	require.False(t, svc.scoped("b", clusters[:1]).Enabled())
	require.False(t, svc.scoped("a", clusters).Enabled())
	cfg.Prometheus.ClusterURLs = map[string]string{"b": b}
	require.False(t, svc.scoped("a", clusters[:1]).Enabled())
	cfg.Prometheus.ClusterURLs = map[string]string{"a": a, "b": b, "deleted": a}
	for _, id := range []string{"", "deleted", "other"} {
		source := svc.scoped(id, clusters)
		status, err := source.GetStatus(t.Context())
		require.NoError(t, err)
		require.Equal(t, false, status["enabled"])
		_, err = source.Query(t.Context(), "up", nil)
		require.Error(t, err)
	}
	for _, id := range []string{"a", "b", "a"} {
		source := svc.scoped(id, clusters)
		status, err := source.GetStatus(t.Context())
		require.NoError(t, err)
		require.Equal(t, cfg.Prometheus.ClusterURLs[id], status["url"])
		instant, err := source.Query(t.Context(), "up", nil)
		require.NoError(t, err)
		require.JSONEq(t, fmt.Sprintf(`{"source":%q,"path":"/api/v1/query"}`, id), string(instant.Data))
		series, err := source.QueryRange(t.Context(), "up", time.Now().Add(-time.Hour), time.Now(), "1m")
		require.NoError(t, err)
		require.JSONEq(t, fmt.Sprintf(`{"source":%q,"path":"/api/v1/query_range"}`, id), string(series.Data))
	}
}
