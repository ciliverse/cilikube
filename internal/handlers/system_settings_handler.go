package handlers

import (
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ciliverse/cilikube"
	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
)

// SystemSettingsHandler handles system settings operations for administrators
type SystemSettingsHandler struct {
	config *configs.Config
}

// NewSystemSettingsHandler creates a new SystemSettingsHandler instance
func NewSystemSettingsHandler(config *configs.Config) *SystemSettingsHandler {
	return &SystemSettingsHandler{config: config}
}

func (h *SystemSettingsHandler) cfg() *configs.Config {
	if h.config != nil {
		return h.config
	}
	return configs.GlobalConfig
}

// GetSystemInfo gets basic system information
func (h *SystemSettingsHandler) GetSystemInfo(c *gin.Context) {
	cfg := h.cfg()
	prom := cfg.PrometheusSnapshot()
	version := cilikube.Version()
	env := "production"
	if cfg != nil && cfg.Server.Mode == "debug" {
		env = "development"
	}

	systemInfo := gin.H{
		"high_availability": cfg != nil && cfg.HighAvailability,
		"version":           version,
		"build_time":        cilikube.BuildTime,
		"go_version":        runtime.Version(),
		"environment":       env,
		"features": gin.H{
			"oauth_enabled":      cfg != nil && cfg.OAuth.GitHub.Enabled && cfg.OAuth.GitHub.ClientID != "",
			"rbac_enabled":       cfg != nil && cfg.Database.Enabled,
			"audit_log_enabled":  cfg != nil && cfg.SecuritySnapshot().Audit.LogAdminActions,
			"metrics_enabled":    cfg == nil || cfg.PreferencesSnapshot().FeatureFlags.AdvancedMetrics,
			"ai_enabled":         cfg.AISnapshot().Ready(),
			"prometheus_enabled": prom.Enabled && (prom.URL != "" || len(prom.ClusterURLs) > 0),
		},
	}

	utils.ApiSuccess(c, systemInfo, "System information retrieved successfully")
}

// GetOAuthSettings gets OAuth provider settings
func (h *SystemSettingsHandler) GetOAuthSettings(c *gin.Context) {
	cfg := h.cfg()
	if cfg == nil {
		utils.ApiError(c, http.StatusInternalServerError, "Configuration not available")
		return
	}

	configured := cfg.OAuth.GitHub.ClientID != ""
	oauthSettings := gin.H{
		"providers": []gin.H{
			{
				"name":              "github",
				"display_name":      "GitHub",
				"enabled":           cfg.OAuth.GitHub.Enabled,
				"configured":        configured,
				"login_ready":       cfg.OAuth.GitHub.Enabled && configured,
				"icon":              "github",
				"description":       "Login with your GitHub account",
				"redirect_url":      cfg.OAuth.GitHub.RedirectURL,
				"client_id":         cfg.OAuth.GitHub.ClientID,
				"client_secret_set": cfg.OAuth.GitHub.ClientSecret != "",
			},
		},
		"settings": gin.H{
			"allow_registration": cfg.OAuth.AllowRegistration,
			"auto_link_accounts": cfg.OAuth.AutoLinkAccounts,
		},
	}

	utils.ApiSuccess(c, oauthSettings, "OAuth settings retrieved successfully")
}

// UpdateOAuthSettings updates OAuth provider settings
func (h *SystemSettingsHandler) UpdateOAuthSettings(c *gin.Context) {
	cfg := h.cfg()
	if cfg == nil {
		utils.ApiError(c, http.StatusInternalServerError, "Configuration not available")
		return
	}

	var req struct {
		AllowRegistration  bool    `json:"allow_registration"`
		AutoLinkAccounts   bool    `json:"auto_link_accounts"`
		GitHubEnabled      *bool   `json:"github_enabled"`
		GitHubClientID     *string `json:"github_client_id"`
		GitHubClientSecret *string `json:"github_client_secret"`
		GitHubRedirectURL  *string `json:"github_redirect_url"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Invalid request data", err.Error())
		return
	}

	cfg.OAuth.AllowRegistration = req.AllowRegistration
	cfg.OAuth.AutoLinkAccounts = req.AutoLinkAccounts
	if req.GitHubEnabled != nil {
		cfg.OAuth.GitHub.Enabled = *req.GitHubEnabled
	}
	if req.GitHubClientID != nil {
		cfg.OAuth.GitHub.ClientID = strings.TrimSpace(*req.GitHubClientID)
	}
	if req.GitHubClientSecret != nil {
		secret := strings.TrimSpace(*req.GitHubClientSecret)
		// Empty string means "leave unchanged" so UI can omit re-sending secrets
		if secret != "" {
			cfg.OAuth.GitHub.ClientSecret = secret
		}
	}
	if req.GitHubRedirectURL != nil {
		// Empty means leave unchanged (UI placeholder must not wipe a saved callback).
		if u := strings.TrimSpace(*req.GitHubRedirectURL); u != "" {
			cfg.OAuth.GitHub.RedirectURL = u
		}
	}
	if strings.TrimSpace(cfg.OAuth.GitHub.RedirectURL) == "" {
		cfg.OAuth.GitHub.RedirectURL = "https://cilikube.cillian.website/login/oauth/callback"
	}

	if err := configs.SaveGlobalConfig(); err != nil {
		utils.ApiError(c, http.StatusInternalServerError, "Failed to save OAuth settings", err.Error())
		return
	}

	response := gin.H{
		"allow_registration": cfg.OAuth.AllowRegistration,
		"auto_link_accounts": cfg.OAuth.AutoLinkAccounts,
		"github_enabled":     cfg.OAuth.GitHub.Enabled,
		"github_configured":  cfg.OAuth.GitHub.ClientID != "",
		"github_login_ready": cfg.OAuth.GitHub.Enabled && cfg.OAuth.GitHub.ClientID != "",
		"updated_at":         time.Now().UTC().Format(time.RFC3339),
	}

	utils.ApiSuccess(c, response, "OAuth settings updated successfully")
}

// GetSecuritySettings gets security-related settings
func (h *SystemSettingsHandler) GetSecuritySettings(c *gin.Context) {
	cfg := h.cfg()
	if cfg == nil {
		utils.ApiError(c, http.StatusInternalServerError, "Configuration not available")
		return
	}

	security := cfg.SecuritySnapshot()
	securitySettings := gin.H{
		"password_policy": gin.H{
			"min_length":        security.Password.MinLength,
			"require_uppercase": security.Password.RequireUppercase,
			"require_lowercase": security.Password.RequireLowercase,
			"require_numbers":   security.Password.RequireNumbers,
			"require_symbols":   security.Password.RequireSymbols,
			"password_history":  security.Password.PasswordHistory,
		},
		"session_settings": gin.H{
			"session_timeout": int(security.Session.IdleTimeout.Seconds()),
			"max_sessions":    security.Session.MaxConcurrentSessions,
			"require_2fa":     security.Session.Require2FA,
		},
		"audit_settings": gin.H{
			"log_login_attempts": security.Audit.LogLoginAttempts,
			"log_api_calls":      security.Audit.LogAPICalls,
			"log_admin_actions":  security.Audit.LogAdminActions,
			"retention_days":     security.Audit.RetentionDays,
			"auto_prune":         security.Audit.AutoPrune,
		},
	}

	utils.ApiSuccess(c, securitySettings, "Security settings retrieved successfully")
}

// UpdateSecuritySettings updates security-related settings
func (h *SystemSettingsHandler) UpdateSecuritySettings(c *gin.Context) {
	cfg := h.cfg()
	if cfg == nil {
		utils.ApiError(c, http.StatusInternalServerError, "Configuration not available")
		return
	}

	var req struct {
		PasswordPolicy struct {
			MinLength        int   `json:"min_length"`
			RequireUppercase *bool `json:"require_uppercase"`
			RequireLowercase *bool `json:"require_lowercase"`
			RequireNumbers   *bool `json:"require_numbers"`
			RequireSymbols   *bool `json:"require_symbols"`
			PasswordHistory  *int  `json:"password_history"`
		} `json:"password_policy"`
		SessionSettings struct {
			SessionTimeout int   `json:"session_timeout"`
			MaxSessions    int   `json:"max_sessions"`
			Require2FA     *bool `json:"require_2fa"`
		} `json:"session_settings"`
		AuditSettings struct {
			AutoPrune        *bool `json:"auto_prune"`
			LogLoginAttempts *bool `json:"log_login_attempts"`
			LogAPICalls      *bool `json:"log_api_calls"`
			LogAdminActions  *bool `json:"log_admin_actions"`
			RetentionDays    *int  `json:"retention_days"`
		} `json:"audit_settings"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Invalid request data", err.Error())
		return
	}

	previous := cfg.SecuritySnapshot()
	security := previous
	if mode := req.AuditSettings.AutoPrune; mode != nil && *mode != security.Audit.AutoPrune {
		utils.ApiError(c, 409, "automatic retention is managed in deployment configuration")
		return
	}
	if days := req.AuditSettings.RetentionDays; days != nil {
		if !configs.ValidAuditRetention(*days) {
			utils.ApiError(c, 400, "retention_days must be between 1 and 3650")
			return
		}
		if security.Audit.AutoPrune && security.Audit.RetentionDays != *days {
			utils.ApiError(c, 409, "active retention policy is managed in deployment configuration")
			return
		}
		security.Audit.RetentionDays = *days
	}
	if req.PasswordPolicy.MinLength > 0 {
		security.Password.MinLength = req.PasswordPolicy.MinLength
	}
	if days := req.PasswordPolicy.PasswordHistory; days != nil && *days >= 0 {
		security.Password.PasswordHistory = *days
	}
	if req.SessionSettings.SessionTimeout > 0 {
		security.Session.IdleTimeout = time.Duration(req.SessionSettings.SessionTimeout) * time.Second
	}
	if req.SessionSettings.MaxSessions > 0 {
		security.Session.MaxConcurrentSessions = req.SessionSettings.MaxSessions
	}
	apply := func(dst *bool, src *bool) {
		if src != nil {
			*dst = *src
		}
	}
	apply(&security.Password.RequireUppercase, req.PasswordPolicy.RequireUppercase)
	apply(&security.Password.RequireLowercase, req.PasswordPolicy.RequireLowercase)
	apply(&security.Password.RequireNumbers, req.PasswordPolicy.RequireNumbers)
	apply(&security.Password.RequireSymbols, req.PasswordPolicy.RequireSymbols)
	apply(&security.Session.Require2FA, req.SessionSettings.Require2FA)
	apply(&security.Audit.LogLoginAttempts, req.AuditSettings.LogLoginAttempts)
	apply(&security.Audit.LogAPICalls, req.AuditSettings.LogAPICalls)
	apply(&security.Audit.LogAdminActions, req.AuditSettings.LogAdminActions)
	if err := cfg.SaveSecurity(previous, security); err != nil {
		if err == configs.ErrSecurityChanged {
			utils.ApiError(c, 409, err.Error())
			return
		}
		utils.ApiError(c, 500, "Failed to persist security settings")
		return
	}
	utils.ApiSuccess(c, req, "Security settings updated successfully")
}

// GetSystemPreferences gets system preferences
func (h *SystemSettingsHandler) GetSystemPreferences(c *gin.Context) {
	cfg := h.cfg()
	if cfg == nil {
		utils.ApiError(c, http.StatusInternalServerError, "Configuration not available")
		return
	}

	prefs := cfg.PreferencesSnapshot()
	preferences := gin.H{
		"ui_settings": gin.H{
			"default_theme":    prefs.UI.DefaultTheme,
			"default_language": prefs.UI.DefaultLanguage,
			"items_per_page":   prefs.UI.ItemsPerPage,
			"auto_refresh":     prefs.UI.AutoRefresh,
			"refresh_interval": prefs.UI.RefreshInterval,
		},
		"notification_settings": gin.H{
			"email_notifications":   prefs.Notifications.EmailNotifications,
			"browser_notifications": prefs.Notifications.BrowserNotifications,
			"notification_types":    prefs.Notifications.NotificationTypes,
			"email_to":              prefs.Notifications.EmailTo,
			"smtp_host":             prefs.Notifications.SMTPHost,
			"smtp_port":             prefs.Notifications.SMTPPort,
			"smtp_username":         prefs.Notifications.SMTPUsername,
			"smtp_from":             prefs.Notifications.SMTPFrom,
			"smtp_password_set":     strings.TrimSpace(prefs.Notifications.SMTPPassword) != "",
		},
		"feature_flags": gin.H{
			"beta_features":    prefs.FeatureFlags.BetaFeatures,
			"experimental_ui":  prefs.FeatureFlags.ExperimentalUI,
			"advanced_metrics": prefs.FeatureFlags.AdvancedMetrics,
		},
	}

	utils.ApiSuccess(c, preferences, "System preferences retrieved successfully")
}

// UpdateSystemPreferences updates system preferences
func (h *SystemSettingsHandler) UpdateSystemPreferences(c *gin.Context) {
	cfg := h.cfg()
	if cfg == nil {
		utils.ApiError(c, http.StatusInternalServerError, "Configuration not available")
		return
	}

	var req struct {
		UISettings struct {
			DefaultTheme    string `json:"default_theme"`
			DefaultLanguage string `json:"default_language"`
			ItemsPerPage    int    `json:"items_per_page"`
			AutoRefresh     bool   `json:"auto_refresh"`
			RefreshInterval int    `json:"refresh_interval"`
		} `json:"ui_settings"`
		NotificationSettings struct {
			EmailNotifications   bool     `json:"email_notifications"`
			BrowserNotifications bool     `json:"browser_notifications"`
			NotificationTypes    []string `json:"notification_types"`
			EmailTo              string   `json:"email_to"`
			SMTPHost             string   `json:"smtp_host"`
			SMTPPort             int      `json:"smtp_port"`
			SMTPUsername         string   `json:"smtp_username"`
			SMTPPassword         string   `json:"smtp_password"`
			SMTPFrom             string   `json:"smtp_from"`
		} `json:"notification_settings"`
		FeatureFlags struct {
			BetaFeatures    bool `json:"beta_features"`
			ExperimentalUI  bool `json:"experimental_ui"`
			AdvancedMetrics bool `json:"advanced_metrics"`
		} `json:"feature_flags"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Invalid request data", err.Error())
		return
	}

	prefs := cfg.PreferencesSnapshot()
	if req.UISettings.DefaultTheme != "" {
		prefs.UI.DefaultTheme = req.UISettings.DefaultTheme
	}
	if req.UISettings.DefaultLanguage != "" {
		prefs.UI.DefaultLanguage = req.UISettings.DefaultLanguage
	}
	if req.UISettings.ItemsPerPage > 0 {
		prefs.UI.ItemsPerPage = req.UISettings.ItemsPerPage
	}
	prefs.UI.AutoRefresh = req.UISettings.AutoRefresh
	if req.UISettings.RefreshInterval > 0 {
		prefs.UI.RefreshInterval = req.UISettings.RefreshInterval
	}

	prefs.Notifications.EmailNotifications = req.NotificationSettings.EmailNotifications
	prefs.Notifications.BrowserNotifications = req.NotificationSettings.BrowserNotifications
	if req.NotificationSettings.NotificationTypes != nil {
		prefs.Notifications.NotificationTypes = req.NotificationSettings.NotificationTypes
	}
	prefs.Notifications.EmailTo = strings.TrimSpace(req.NotificationSettings.EmailTo)
	prefs.Notifications.SMTPHost = strings.TrimSpace(req.NotificationSettings.SMTPHost)
	prefs.Notifications.SMTPPort = req.NotificationSettings.SMTPPort
	prefs.Notifications.SMTPUsername = strings.TrimSpace(req.NotificationSettings.SMTPUsername)
	prefs.Notifications.SMTPFrom = strings.TrimSpace(req.NotificationSettings.SMTPFrom)
	if strings.TrimSpace(req.NotificationSettings.SMTPPassword) != "" {
		prefs.Notifications.SMTPPassword = req.NotificationSettings.SMTPPassword
	}

	prefs.FeatureFlags.BetaFeatures = req.FeatureFlags.BetaFeatures
	prefs.FeatureFlags.ExperimentalUI = req.FeatureFlags.ExperimentalUI
	prefs.FeatureFlags.AdvancedMetrics = req.FeatureFlags.AdvancedMetrics

	if err := cfg.SavePreferences(prefs); err != nil {
		utils.ApiError(c, http.StatusInternalServerError, "Failed to save system preferences", err.Error())
		return
	}

	req.NotificationSettings.SMTPPassword = ""
	utils.ApiSuccess(c, req, "System preferences updated successfully")
}

// GetAISettings returns AI assistant settings (API key never returned).
func (h *SystemSettingsHandler) GetAISettings(c *gin.Context) {
	cfg := h.cfg()
	if cfg == nil {
		utils.ApiError(c, http.StatusInternalServerError, "Configuration not available")
		return
	}
	settings := cfg.AISnapshot()
	utils.ApiSuccess(c, gin.H{
		"enabled":              settings.Enabled,
		"provider":             settings.Provider,
		"base_url":             settings.BaseURL,
		"model":                settings.Model,
		"default_openai_model": configs.DefaultOpenAIModel,
		"api_key_set":          settings.APIKey != "",
		"ready":                settings.Ready(),
	}, "AI settings retrieved successfully")
}

// UpdateAISettings updates AI assistant settings.
func (h *SystemSettingsHandler) UpdateAISettings(c *gin.Context) {
	cfg := h.cfg()
	if cfg == nil {
		utils.ApiError(c, http.StatusInternalServerError, "Configuration not available")
		return
	}
	var req struct {
		Enabled  *bool   `json:"enabled"`
		Provider *string `json:"provider"`
		BaseURL  *string `json:"base_url"`
		Model    *string `json:"model"`
		APIKey   *string `json:"api_key"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "Invalid request data", err.Error())
		return
	}
	previous := cfg.AISnapshot()
	next := previous
	if req.Enabled != nil {
		next.Enabled = *req.Enabled
	}
	if req.Provider != nil {
		p := strings.TrimSpace(strings.ToLower(*req.Provider))
		if p != "mock" && p != "openai" {
			utils.ApiError(c, http.StatusBadRequest, "provider must be mock or openai")
			return
		}
		next.Provider = p
	}
	if req.BaseURL != nil {
		next.BaseURL = strings.TrimSpace(*req.BaseURL)
	}
	if req.Model != nil {
		next.Model = strings.TrimSpace(*req.Model)
	}
	// Older consoles submit the previous provider's placeholder on a switch.
	if next.Provider != previous.Provider && next.Model == previous.Model &&
		(previous.Provider == "mock" && previous.Model == "mock" ||
			previous.Provider == "openai" && previous.Model == configs.DefaultOpenAIModel) {
		next.Model = ""
	}
	if req.APIKey != nil {
		key := strings.TrimSpace(*req.APIKey)
		if key != "" {
			next.APIKey = key
		}
	}
	if err := cfg.SaveAISettings(previous, next); err != nil {
		if err == configs.ErrAISettingsChanged {
			utils.ApiError(c, http.StatusConflict, err.Error())
			return
		}
		utils.ApiError(c, http.StatusInternalServerError, "Failed to save AI settings", err.Error())
		return
	}
	h.GetAISettings(c)
}

// GetPrometheusSettings returns Prometheus integration settings.
func (h *SystemSettingsHandler) GetPrometheusSettings(c *gin.Context) {
	cfg := h.cfg()
	if cfg == nil {
		utils.ApiError(c, http.StatusInternalServerError, "Configuration not available")
		return
	}
	prom := cfg.PrometheusSnapshot()
	mode := "off"
	if prom.Enabled && len(prom.ClusterURLs) > 0 {
		mode = "cluster"
	} else if prom.Enabled && prom.URL != "" {
		mode = "remote"
	} else if k8s.IsShowcase() {
		mode = "showcase"
	}
	utils.ApiSuccess(c, gin.H{
		"enabled":      prom.Enabled,
		"url":          prom.URL,
		"cluster_urls": prom.ClusterURLs,
		"timeout":      prom.Timeout.String(),
		"mode":         mode,
		"showcase":     k8s.IsShowcase(),
	}, "Prometheus settings retrieved successfully")
}

func validPrometheusURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

func (h *SystemSettingsHandler) UpdatePrometheusSettings(c *gin.Context) {
	cfg := h.cfg()
	if cfg == nil {
		utils.ApiError(c, 500, "Configuration not available")
		return
	}
	var req struct {
		Enabled     *bool             `json:"enabled"`
		URL         *string           `json:"url"`
		ClusterURLs map[string]string `json:"cluster_urls"`
		Timeout     *string           `json:"timeout"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.ApiError(c, 400, "Invalid request data", err.Error())
		return
	}
	next := cfg.PrometheusSnapshot()
	if req.Enabled != nil {
		next.Enabled = *req.Enabled
	}
	if req.URL != nil {
		next.URL = strings.TrimSpace(*req.URL)
		if next.URL != "" && !validPrometheusURL(next.URL) {
			utils.ApiError(c, 400, "Invalid Prometheus HTTP(S) base URL")
			return
		}
	}
	if req.ClusterURLs != nil {
		next.ClusterURLs = map[string]string{}
		seen := map[string]bool{}
		for id, endpoint := range req.ClusterURLs {
			endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
			if endpoint == "" {
				continue
			}
			if !validPrometheusURL(endpoint) || strings.TrimSpace(id) == "" || seen[endpoint] {
				utils.ApiError(c, 400, "Each cluster requires a distinct Prometheus HTTP(S) base URL without credentials or query parameters")
				return
			}
			seen[endpoint] = true
			next.ClusterURLs[id] = endpoint
		}
	}
	if req.Timeout != nil && strings.TrimSpace(*req.Timeout) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(*req.Timeout))
		if err != nil || d <= 0 {
			utils.ApiError(c, 400, "timeout must be a positive duration (e.g. 15s)")
			return
		}
		next.Timeout = d
	}
	if err := cfg.SavePrometheusSettings(next); err != nil {
		utils.ApiError(c, 500, "Failed to save Prometheus settings", err.Error())
		return
	}
	h.GetPrometheusSettings(c)
}
