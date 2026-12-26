package configs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAuditSettingsRequireDeploymentOptIn(t *testing.T) {
	before, originalPath := GlobalConfig, configFilePath
	t.Cleanup(func() { GlobalConfig, configFilePath = before, originalPath })
	t.Setenv("CILIKUBE_JWT_SECRET", strings.Repeat("test", 12))
	t.Setenv("CILIKUBE_ENCRYPTION_KEY", strings.Repeat("test", 8))
	dir := t.TempDir()
	load := func(name, body string) (*Config, error) {
		file := filepath.Join(dir, name+".yaml")
		require.NoError(t, os.WriteFile(file, []byte(body), 0600))
		return Load(file)
	}
	_, err := load("default", "{}\n")
	require.NoError(t, err)
	require.Equal(t, 90, GlobalConfig.SecuritySnapshot().Audit.RetentionDays)
	require.False(t, GlobalConfig.SecuritySnapshot().Audit.AutoPrune)

	cfg, err := load("legacy", "security:\n  audit:\n    retention_days: 30\n    log_api_calls: true\n")
	require.NoError(t, err)
	start := cfg.SecuritySnapshot()
	require.False(t, start.Audit.AutoPrune)
	require.Equal(t, 30, start.Audit.RetentionDays)
	next := start
	next.Audit.AutoPrune = true
	require.Error(t, cfg.SaveSecurity(start, next))
	for _, line := range []string{"", "retention_days: 0", "retention_days: -1", "retention_days: 3651"} {
		_, err = load("invalid", "security:\n  audit:\n    auto_prune: true\n    "+line+"\n")
		require.Error(t, err)
		require.Same(t, cfg, GlobalConfig)
		require.Equal(t, filepath.Join(dir, "legacy.yaml"), configFilePath)
	}
	next = start
	next.Audit.RetentionDays = 7
	require.NoError(t, cfg.SaveSecurity(start, next))
	require.ErrorIs(t, cfg.SaveSecurity(start, start), ErrSecurityChanged)
	saved, err := loadYAMLConfig(configFilePath)
	require.NoError(t, err)
	require.Equal(t, next, saved.Security)
	configFilePath = filepath.Join(dir, "missing", "config.yaml")
	require.Error(t, cfg.SaveSecurity(next, start))
	require.Equal(t, next, cfg.SecuritySnapshot())
	for _, days := range []int{1, 3650} {
		cfg, err = load("active", fmt.Sprintf("security:\n  audit:\n    auto_prune: true\n    retention_days: %d\n", days))
		require.NoError(t, err)
		before := cfg.SecuritySnapshot()
		require.True(t, before.Audit.AutoPrune)
		changed := before
		changed.Audit.RetentionDays = 30
		require.Error(t, cfg.SaveSecurity(before, changed))
		changed = before
		changed.Audit.AutoPrune = false
		require.Error(t, cfg.SaveSecurity(before, changed))
		require.Equal(t, before, cfg.SecuritySnapshot())
	}
}
