package service

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
)

// A restricted user's visible set may change between two upstream pages or
// while a slower report runs. Use the actual accepted grant IDs and project
// namespace identities. Database order and other clusters are immaterial.
func (d AccessDecision) ReadScope(cluster, routeNamespace string) []string {
	if d.Unrestricted {
		return []string{"*"}
	}
	var grants []string
	for _, g := range d.Grants {
		if g.ClusterID != cluster || routeNamespace != "" && g.Namespace != "" && g.Namespace != routeNamespace || !d.accept(g) {
			continue
		}
		b, _ := json.Marshal([]any{g.ID, g.Source, g.Namespace, g.ProjectID, g.NamespaceUID, g.ScopeRole})
		grants = append(grants, string(b))
	}
	slices.Sort(grants)
	return grants
}

// Re-evaluate the request after collecting the response, bypassing the
// per-request lookup cache. In particular a viewer losing the last explicit
// grant must not receive data from an in-flight history search.
func (s *AccessService) ReadStillAllowed(c *gin.Context, cluster string) bool {
	if s == nil {
		return false
	}
	uid, ok := UserIDFromContext(c)
	if !ok || uid == 0 {
		return false
	}
	// Recheck revocation without extending the session or touching LastSeen.
	sessionID := c.GetString("session_id")
	if sessionID == "" || s.Security == nil || !c.GetTime("token_expires_at").After(time.Now()) {
		return false
	}
	session, err := s.Security.checkSession(sessionID, false)
	if err != nil || session == nil || session.UserID != uid {
		return false
	}
	role := RoleFromContext(c)
	original := s.DecisionFromContext(c)
	if role == "admin" && original.Unrestricted {
		return true
	}
	before := original.ReadScope(cluster, c.Param("namespace"))
	if len(before) == 0 {
		return false
	}
	current := s.DecisionFor(uid, role)
	if s.Projects != nil {
		current.valid = s.Projects.scopeCheck(c.Request.Context())
	}
	return slices.Equal(before, current.ReadScope(cluster, c.Param("namespace")))
}
