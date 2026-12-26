package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestLoadPluginsSkipsDisabled(t *testing.T) {
	dir := t.TempDir()
	write := func(id, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, id), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, id, "plugin.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("on", `{"id":"on","name":"On"}`)
	write("off", `{"id":"off","name":"Off","enabled":false}`)
	got := LoadPlugins(dir)
	if len(got) != 1 || got[0].ID != "on" {
		t.Fatalf("plugins %+v", got)
	}
}

func TestPluginRegistryConstraints(t *testing.T) {
	dir := t.TempDir()
	resources := NewResourceServiceFactory()
	resources.InitializeDefaultServices()
	s := NewPluginService(dir, nil, resources)
	s.Version = "1.8.0"
	ctx := t.Context()
	for id, tc := range map[string]struct{ body, problem string }{
		"bad":       {`{`, "invalid_manifest"},
		"null":      {`null`, "invalid_manifest"},
		"mismatch":  {`{"id":"other"}`, "invalid_manifest"},
		"traversal": {`{"entry":"../index.html"}`, "invalid_manifest"},
		"role":      {`{"minRole":"owner"}`, "permissions"},
		"unknown":   {`{"permissions":["read:secrets"]}`, "permissions"},
		"duplicate": {`{"resources":["pods","pods"]}`, "resources"},
		"missing":   {`{"resources":["nonexistent"]}`, "resources"},
		"disabled":  {`{"enabled":false}`, "manifest_disabled"},
		"version":   {`{"version":"1"}`, "version"},
		"obsolete":  {`{"version":"1.0.0","minVersion":"1.7.0","maxVersionExclusive":"1.8.0"}`, "incompatible"},
		"absent":    {`{}`, "entry_unavailable"},
		"link":      {`{}`, "entry_unavailable"},
	} {
		base := filepath.Join(dir, id)
		require.NoError(t, os.Mkdir(base, 0755))
		require.NoError(t, os.WriteFile(filepath.Join(base, "plugin.json"), []byte(tc.body), 0644))
		if id == "link" {
			if err := os.Symlink("plugin.json", filepath.Join(base, "index.html")); err != nil {
				t.Log("symlinks unavailable")
			}
		}
		row, _ := s.scan(id, true)
		require.Equal(t, tc.problem, row.Problem, id)
		require.False(t, row.Active)
	}
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "valid", "nested"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "valid", "plugin.json"), []byte(`{"entry":"nested/detail.html","minRole":"editor"}`), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "valid", "nested", "detail.html"), []byte("ok"), 0644))
	visible, err := s.List(ctx, "viewer")
	require.NoError(t, err)
	require.Empty(t, visible)
	visible, err = s.List(ctx, "editor")
	require.NoError(t, err)
	require.Len(t, visible, 1)
	require.True(t, visible[0].Legacy)
	_, err = s.Entry(ctx, "valid", "viewer", visible[0].Digest)
	require.ErrorIs(t, err, ErrPluginMissing)
	html, err := s.Entry(ctx, "valid", "admin", visible[0].Digest)
	require.NoError(t, err)
	require.Equal(t, "ok", html)
}

func TestPluginReviewAndRevision(t *testing.T) {
	dir := t.TempDir()
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "state.db")), &gorm.Config{})
	require.NoError(t, err)
	sql, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sql.Close() })
	require.NoError(t, db.AutoMigrate(&store.PluginSetting{}))
	s := NewPluginService(dir, db, nil)
	base := filepath.Join(dir, "demo")
	require.NoError(t, os.Mkdir(base, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(base, "plugin.json"), []byte(`{}`), 0644))
	index := filepath.Join(base, "index.html")
	require.NoError(t, os.WriteFile(index, []byte("v1"), 0644))
	ctx := t.Context()
	data, err := s.Catalog(ctx)
	require.NoError(t, err)
	p := data.Items[0]
	enabled := false
	change := PluginSwitch{Digest: p.Digest, Enabled: &enabled}
	current, err := s.Set(ctx, 1, p.ID, change)
	require.NoError(t, err)
	require.False(t, current.Active)
	_, err = s.Set(ctx, 1, p.ID, change)
	require.ErrorIs(t, err, ErrPluginChanged)
	enabled = true
	change.Revision = current.Revision
	current, err = s.Set(ctx, 2, p.ID, change)
	require.NoError(t, err)
	require.True(t, current.Active)
	require.NoError(t, os.WriteFile(index, []byte("v2"), 0644))
	data, err = s.Catalog(ctx)
	require.NoError(t, err)
	review := data.Items[0]
	require.True(t, review.NeedsReview)
	require.False(t, review.Active)
	_, err = s.Entry(ctx, p.ID, "admin", review.Digest)
	require.ErrorIs(t, err, ErrPluginMissing)
	change.Revision = current.Revision
	_, err = s.Set(ctx, 2, p.ID, change)
	require.ErrorIs(t, err, ErrPluginChanged)
	change.Digest = review.Digest
	_, err = s.Set(ctx, 2, p.ID, change)
	require.NoError(t, err)
	html, err := s.Entry(ctx, p.ID, "admin", review.Digest)
	require.NoError(t, err)
	require.Equal(t, "v2", html)
}
