package service

import (
	"strings"
	"testing"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/stretchr/testify/require"
)

func TestOIDCRuleSelection(t *testing.T) {
	rules := []store.OIDCRule{
		{Group: "app", Role: "viewer", ProjectID: "a"},
		{Group: "ops", Role: "editor", ProjectID: "a"},
		{Group: "app", Role: "viewer", ProjectID: "b"},
		{Group: "ops", Role: "viewer", ProjectID: "a"},
		{Group: "platform", Role: "editor"},
		{Group: "bad", Role: "admin"},
	}
	for _, tc := range []struct {
		groups   []string
		role     string
		projects map[string]string
	}{
		{[]string{"ops", "app"}, "editor", map[string]string{"a": "editor", "b": "viewer"}},
		{[]string{"platform"}, "editor", map[string]string{}},
		{[]string{"app", "platform"}, "editor", map[string]string{"a": "viewer", "b": "viewer"}},
		{[]string{"bad", "Ops", "app-dev"}, "", map[string]string{}},
		{nil, "", map[string]string{}},
	} {
		role, grants := matchingRules(rules, tc.groups)
		require.Equal(t, tc.role, role)
		require.Equal(t, tc.projects, grants)
	}
}

func TestOIDCIndependentIdentityAndRevocation(t *testing.T) {
	svc, _, p, _ := setupProject(t)
	db := svc.DB
	require.NoError(t, db.AutoMigrate(&store.OIDCPolicy{}, &store.OIDCIdentity{}, &store.OIDCBarrier{}, &store.UserRole{}, &store.Role{}, &store.UserSession{}))
	require.NoError(t, db.Create(&store.Role{Name: "viewer", IsSystem: true}).Error)
	cfg := &configs.Config{Storage: configs.StorageConfig{Type: "database"}, Database: configs.DatabaseConfig{Enabled: true}, OIDC: configs.OIDCConfig{
		Enabled: true, PublicClient: true, Issuer: "https://id.example.org", ClientID: "test", RedirectURL: "https://app.example.org/login/oidc/callback",
	}}
	t.Setenv("CILIKUBE_DESKTOP", "")
	t.Setenv("CILIKUBE_SHOWCASE", "")
	cfg.Server.EncryptionKey = strings.Repeat("x", 32)
	open := func() *OIDCService {
		s := NewOIDCService(cfg, db, &AuthService{})
		require.NoError(t, s.Bootstrap())
		return s
	}
	s := open()
	ctx := t.Context()
	rules := []store.OIDCRule{{Group: "dev", Role: "viewer", ProjectID: p.ID}}
	require.NoError(t, s.Replace(ctx, OIDCMappingInput{Rules: rules, Revision: 1, Revoke: true}))
	identity := oidcClaims{Subject: "one", Name: "admin", Groups: []string{"dev"}, Sequence: 1}
	user, _, err := s.syncIdentity(ctx, identity, 2)
	require.NoError(t, err)
	require.NotEqual(t, "admin", user.Username)
	require.Equal(t, "!", user.PasswordHash)
	require.False(t, user.CheckPassword("!"))
	require.NoError(t, db.Create(&store.ProjectMember{UserID: user.ID, ProjectID: p.ID, Role: "editor", Source: "manual"}).Error)
	identity.Sequence = 2
	identity.Groups = []string{"elsewhere"}
	_, _, err = s.syncIdentity(ctx, identity, 2)
	require.ErrorIs(t, err, ErrOIDCMapping)
	var grants []store.ProjectMember
	require.NoError(t, db.Find(&grants).Error)
	require.Len(t, grants, 1)
	require.Equal(t, "manual", grants[0].Source)
	cfg.OIDC.Enabled = false
	disabled := open()
	meta, err := disabled.Settings(ctx)
	require.NoError(t, err)
	require.False(t, meta.Configured)
	require.Equal(t, rules, meta.Rules)
	cfg.OIDC.Enabled = true
	cfg.OIDC.Issuer = "https://second.example.org"
	next := open()
	meta, err = next.Settings(ctx)
	require.NoError(t, err)
	require.Empty(t, meta.Rules)
	require.NoError(t, next.Replace(ctx, OIDCMappingInput{Rules: rules, Revision: meta.Revision, Revoke: true}))
	identity.Sequence = 3
	identity.Groups = []string{"dev"}
	second, _, err := next.syncIdentity(ctx, identity, meta.Revision+1)
	require.NoError(t, err)
	require.NotEqual(t, user.ID, second.ID)
}
