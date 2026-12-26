package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
)

func TestDeleteRequiresUnambiguousPreconditions(t *testing.T) {
	const valid = "clusterId=a&uid=object-1&resourceVersion=0001%2Bv%3D"
	cluster, pre := deleteTarget(valid)
	require.Equal(t, "a", cluster)
	require.NotNil(t, pre)
	require.Equal(t, "object-1", string(*pre.UID))
	require.Equal(t, "0001+v=", *pre.ResourceVersion)
	for _, invalid := range []string{
		"", "uid=a&resourceVersion=b", "clusterId=a&uid=b", "clusterId=a&resourceVersion=b",
		"clusterId=+&uid=a&resourceVersion=b", "clusterId=a&uid=&resourceVersion=b",
		"clusterId=a&uid=b&resourceVersion=", "clusterId=a&uid=b&resourceVersion=+1",
		"clusterId=a&uid=a%2Cb&resourceVersion=10", "clusterId=a&uid=a&resourceVersion=%0D",
		"clusterId=a&uid=" + strings.Repeat("x", 65) + "&resourceVersion=1",
		"clusterId=a&uid=x&resourceVersion=" + strings.Repeat("0", 257),
		valid + "&uid=object-1", valid + "&clusterId=b", valid + "&resourceVersion=next",
		valid + "&namespace=other", valid + "&dryRun=All", valid + "&uid=%ZZ",
	} {
		_, pre := deleteTarget(invalid)
		require.Nil(t, pre, invalid)
	}
}

func TestDeleteIfCurrentDeniesUnscopedWritesBeforeClientLookup(t *testing.T) {
	k8s.SetClusterAccessChecker(func(_ *gin.Context, id, ns string) bool {
		return id == "a" && (ns == "dev" || ns == "")
	})
	defer k8s.SetClusterAccessChecker(nil)
	router := gin.New()
	configs := NewResourceHandler[*corev1.ConfigMap](nil, nil, "configmaps")
	nodes := NewResourceHandler[*corev1.Node](nil, nil, "nodes")
	router.DELETE("/namespaces/:namespace/configmaps/:name/_if-current", configs.DeleteIfCurrent)
	router.DELETE("/nodes/:name/_if-current", nodes.DeleteIfCurrent)
	for path, code := range map[string]int{
		"/nodes/node/_if-current?clusterId=a&uid=x&resourceVersion=1":                     http.StatusForbidden,
		"/namespaces/prod/configmaps/web/_if-current?clusterId=a&uid=x&resourceVersion=1": http.StatusForbidden,
		"/namespaces/dev/configmaps/web/_if-current?clusterId=b&uid=x&resourceVersion=1":  http.StatusForbidden,
		"/namespaces/dev/configmaps/web/_if-current?uid=x&resourceVersion=1":              http.StatusBadRequest,
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, path, nil))
		require.Equal(t, code, w.Code, path)
	}
}
