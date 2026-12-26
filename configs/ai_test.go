package configs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAIModelDefaultsAndSettings(t *testing.T) {
	before, path := GlobalConfig, configFilePath
	t.Cleanup(func() { GlobalConfig, configFilePath = before, path })
	t.Setenv("CILIKUBE_JWT_SECRET", strings.Repeat("test", 12))
	t.Setenv("CILIKUBE_ENCRYPTION_KEY", strings.Repeat("test", 8))
	file := filepath.Join(t.TempDir(), "config.yaml")
	for _, tc := range []struct {
		yaml, provider, model string
	}{
		{"{}", "mock", "mock"},
		{"{provider: mock}", "mock", "mock"},
		{"{provider: openai}", "openai", "gpt-6-luna"},
		{"{provider: ' OpenAI ', model: '  '}", "openai", "gpt-6-luna"},
		{"{provider: openai, model: gpt-4o-mini}", "openai", "gpt-4o-mini"},
		{"{provider: openai, model: ' custom/Model '}", "openai", "custom/Model"},
	} {
		require.NoError(t, os.WriteFile(file, []byte("ai: "+tc.yaml+"\n"), 0600))
		cfg, err := Load(file)
		require.NoError(t, err)
		require.Equal(t, tc.provider, cfg.AI.Provider)
		require.Equal(t, tc.model, cfg.AI.Model)
		require.Equal(t, cfg.AI, cfg.AISnapshot())
	}
	cfg := GlobalConfig
	previous := cfg.AISnapshot()
	next := previous
	next.Model = "   "
	next.Enabled = true
	next.APIKey = "local-test"
	require.NoError(t, cfg.SaveAISettings(previous, next))
	active := cfg.AISnapshot()
	require.True(t, active.Ready())
	require.Equal(t, DefaultOpenAIModel, active.Model)
	saved, err := loadYAMLConfig(file)
	require.NoError(t, err)
	require.Equal(t, active, saved.AI)
	require.ErrorIs(t, cfg.SaveAISettings(previous, previous), ErrAISettingsChanged)
	configFilePath = filepath.Join(t.TempDir(), "missing", "config.yaml")
	require.Error(t, cfg.SaveAISettings(active, previous))
	require.Equal(t, active, cfg.AISnapshot(), "failed persistence must not change the live provider")
}
