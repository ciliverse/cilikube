package configs

import (
	"errors"
	"strings"
)

const (
	OpenAILunaModel = "gpt-6-luna"
	// DefaultOpenAIModel applies only when the operator leaves the model blank.
	DefaultOpenAIModel = OpenAILunaModel
)

func (a AIConfig) withDefaults() AIConfig {
	a.Provider = strings.ToLower(strings.TrimSpace(a.Provider))
	if a.Provider == "" {
		a.Provider = "mock"
	}
	a.Model = strings.TrimSpace(a.Model)
	if a.Model == "" {
		if a.Provider == "mock" {
			a.Model = "mock"
		} else {
			a.Model = DefaultOpenAIModel
		}
	}
	return a
}

func (a AIConfig) Ready() bool {
	return a.Enabled && (a.Provider == "mock" || (a.Provider == "openai" && strings.TrimSpace(a.APIKey) != ""))
}

// AISnapshot keeps the model, endpoint and key together for every round of a chat.
func (c *Config) AISnapshot() AIConfig {
	settingsMu.RLock()
	defer settingsMu.RUnlock()
	if c == nil {
		return AIConfig{}.withDefaults()
	}
	return c.AI.withDefaults()
}

var ErrAISettingsChanged = errors.New("AI settings changed, refresh before saving")

func (c *Config) SaveAISettings(expected, next AIConfig) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	if c == nil || c != GlobalConfig {
		return errors.New("configuration is not active")
	}
	previous := c.AI
	if previous.withDefaults() != expected {
		return ErrAISettingsChanged
	}
	c.AI = next.withDefaults()
	if err := saveGlobalConfig(); err != nil {
		c.AI = previous
		return err
	}
	return nil
}
