package service

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/gin-gonic/gin"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func (d AccessDecision) accept(g store.AccessGrant) bool {
	if g.ProjectID == "" {
		return true
	}
	return g.Namespace != "" && g.NamespaceUID != "" && (g.ScopeRole == "viewer" || g.ScopeRole == "editor") && d.valid != nil && d.valid(g)
}

// Verify each distinct derived grant at most once per HTTP request. A
// namespace recreated with the same name does not inherit the former team.
func (s *ProjectService) scopeCheck(ctx context.Context) func(store.AccessGrant) bool {
	type key struct{ cluster, namespace, uid string }
	var checked sync.Map
	return func(g store.AccessGrant) bool {
		id := key{g.ClusterID, g.Namespace, g.NamespaceUID}
		if valid, ok := checked.Load(id); ok {
			return valid.(bool)
		}
		cl, err := s.cluster(g.ClusterID)
		if err != nil {
			return false
		}
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		ns, err := cl.Clientset.CoreV1().Namespaces().Get(probe, g.Namespace, metav1.GetOptions{})
		valid := err == nil && ns.DeletionTimestamp == nil && string(ns.UID) == g.NamespaceUID
		checked.Store(id, valid)
		return valid
	}
}

func (d AccessDecision) AllowsEdit(cluster, ns string) bool {
	if d.Unrestricted {
		return true
	}
	for _, g := range d.Grants {
		if cluster != g.ClusterID || (g.Namespace != "" && g.Namespace != ns) || (g.ProjectID != "" && g.ScopeRole != "editor") {
			continue
		}
		if d.accept(g) {
			return true
		}
	}
	return false
}

// Project roles cap the permissions already checked by Casbin. Streaming
// actions use HTTP GET in some clients and still need an editor grant.
func (d AccessDecision) AllowsRequest(c *gin.Context, cluster, ns string) bool {
	if !d.AllowsNamespace(cluster, ns) {
		return false
	}
	if d.Unrestricted {
		return true
	}
	path := strings.TrimPrefix(c.FullPath(), "/api/v1/")
	read := c.Request.Method == http.MethodGet || (path == "logs/history" && c.Request.Method == http.MethodPost)
	for _, segment := range strings.Split(path, "/") {
		if segment == "exec" || segment == "attach" || segment == "portforward" || segment == "proxy" || segment == "secrets" {
			read = false
			break
		}
	}
	if read {
		return true
	}
	// A list spanning all namespaces is filtered again per object.
	if ns == "" && c.Request.Method == http.MethodGet && path == "secrets" {
		return true
	}
	return d.AllowsEdit(cluster, ns)
}
