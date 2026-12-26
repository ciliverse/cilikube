package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUnconfiguredResourceReadFailsClosed(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/configmaps?clusterId=east", nil)
	require.False(t, resourceReadAllowed(c, "east"))
	ResourceReads("shared", nil)(c)
	require.False(t, confirmResourceScope(c, "east"))
	require.Equal(t, http.StatusForbidden, c.Writer.Status())
}

func TestResourceReadScope(t *testing.T) {
	repo := store.NewMemoryStore()
	require.NoError(t, repo.CreateUserSession(&store.UserSession{
		UserID: 42, SessionID: "reader", IsActive: true, ExpiresAt: time.Now().Add(time.Hour),
	}))
	grant := &store.AccessGrant{UserID: 42, ClusterID: "east", Namespace: "default"}
	require.NoError(t, repo.CreateAccessGrant(grant))
	access := service.NewAccessService(repo)
	access.Security = service.NewSecurityService(repo, &configs.Config{})
	const query = "view=page&limit=2&labelSelector=app%3Ddemo&nameContains=demo&matchUID=x,y"
	request := func(secret, q string, uid uint) (*gin.Context, *pageCodec) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/configmaps?clusterId=east&"+q, nil)
		c.Set("user_id", uid)
		c.Set("user_role", "viewer")
		c.Set("session_id", "reader")
		c.Set("token_expires_at", time.Now().Add(time.Hour))
		ResourceReads(secret, access)(c)
		return c, c.MustGet(resourceReadsKey).(*pageCodec)
	}
	c, p := request("shared", query, 42)
	now := time.Unix(1700000000, 0)
	binding := p.binding(c, "east", "configmaps")
	const kubeToken = "opaque-key-hidden-resource"
	token, err := p.seal(binding, kubeToken, now)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(token, cursorPrefix))
	require.NotContains(t, token, kubeToken)

	other, second := request("shared", query, 42)
	raw, ok := second.open(second.binding(other, "east", "configmaps"), token, now.Add(time.Minute))
	require.True(t, ok)
	require.Equal(t, kubeToken, raw)
	require.True(t, confirmResourceScope(c, "east"))

	for _, bad := range []string{kubeToken, token + "x", token + "\n", cursorPrefix, cursorPrefix + strings.Repeat("a", 16*1024+1)} {
		_, ok = second.open(binding, bad, now)
		require.False(t, ok)
	}
	for _, at := range []time.Time{now.Add(-time.Second), now.Add(cursorLifetime)} {
		_, ok = second.open(binding, token, at)
		require.False(t, ok)
	}
	_, different := request("isolated", query, 42)
	_, ok = different.open(binding, token, now)
	require.False(t, ok)
	for _, field := range []string{"view", "limit", "labelSelector", "nameContains", "matchUID"} {
		changed, _ := request("shared", strings.Replace(query, field+"=", field+"=other", 1), 42)
		require.NotEqual(t, binding, p.binding(changed, "east", "configmaps"), field)
	}
	require.NotEqual(t, binding, p.binding(other, "west", "configmaps"))
	require.NotEqual(t, binding, p.binding(other, "east", "secrets"))
	other.Params = gin.Params{{Key: "namespace", Value: "default"}}
	require.NotEqual(t, binding, p.binding(other, "east", "configmaps"))
	account, _ := request("shared", query, 43)
	require.NotEqual(t, binding, p.binding(account, "east", "configmaps"))
	require.False(t, confirmResourceScope(account, "east"))

	// Changes to a different cluster should not end this view.
	require.NoError(t, repo.CreateAccessGrant(&store.AccessGrant{UserID: 42, ClusterID: "west"}))
	require.True(t, confirmResourceScope(c, "east"))
	require.NoError(t, repo.DeleteAccessGrant(grant.ID))
	require.False(t, confirmResourceScope(c, "east"))
	require.Equal(t, 403, c.Writer.Status())
	require.NoError(t, repo.CreateAccessGrant(grant))
	fresh, _ := request("shared", query, 42)
	require.NotEqual(t, binding, p.binding(fresh, "east", "configmaps"))
	require.True(t, confirmResourceScope(fresh, "east"))
	require.NoError(t, repo.DeleteUserSession("reader"))
	require.False(t, confirmResourceScope(fresh, "east"))
}

func TestRejectAmbiguousResourcePage(t *testing.T) {
	for _, q := range []string{"view=page", "view=names&clusterId=", "clusterId=a&clusterId=b", "matchUID=a&matchUID=b", "continue=a&continue=b", "namespace=ns&namespace="} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/configmaps?"+q, nil)
		require.False(t, validateResourceList(c), q)
		require.Equal(t, 400, c.Writer.Status())
	}
}

func TestLogAccessCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	count := 0
	monitorLogAccess(ctx, time.Millisecond, func() bool { count++; return count < 2 }, cancel)
	require.Equal(t, 2, count)
	require.ErrorIs(t, ctx.Err(), context.Canceled)
}
