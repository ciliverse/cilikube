package service

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/smtp"
	"strings"
	"sync"
	"time"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/internal/store"
	"gorm.io/gorm"
)

// MonitoringService provides real-time monitoring and alerting
type MonitoringService struct {
	coordinator  *store.Coordinator
	store        store.Store
	config       *configs.Config
	auditService *AuditService

	// Real-time metrics
	metrics      *RealTimeMetrics
	metricsMutex sync.RWMutex

	// Alert channels
	alertChannels []AlertChannel

	db            *gorm.DB
	receiverIDs   map[string]bool
	cancelAlerts  context.CancelFunc
	webhookURL    string
	webhookClient *http.Client
	emailMu       sync.Mutex
	workers       sync.WaitGroup
	inboxMu       sync.Mutex
	inbox         []Alert
	lastByType    map[string]time.Time

	// Monitoring state
	isRunning bool
	stopChan  chan bool
}

// NewMonitoringService creates a new monitoring service
func NewMonitoringService(store store.Store, config *configs.Config, auditService *AuditService) *MonitoringService {
	return &MonitoringService{
		store:         store,
		config:        config,
		auditService:  auditService,
		metrics:       NewRealTimeMetrics(),
		alertChannels: []AlertChannel{NewLogAlertChannel()},
		lastByType:    map[string]time.Time{},
		receiverIDs:   map[string]bool{},
	}
}

// RealTimeMetrics holds real-time security and system metrics
type RealTimeMetrics struct {
	// Authentication metrics
	LoginAttemptsPerMinute float64 `json:"login_attempts_per_minute"`
	FailedLoginsPerMinute  float64 `json:"failed_logins_per_minute"`
	ActiveSessions         int     `json:"active_sessions"`
	LockedAccounts         int     `json:"locked_accounts"`

	// Security metrics
	SecurityViolationsPerHour int `json:"security_violations_per_hour"`
	SuspiciousActivities      int `json:"suspicious_activities"`
	ActiveThreats             int `json:"active_threats"`

	// System metrics
	TotalUsers           int     `json:"total_users"`
	ActiveUsers          int     `json:"active_users"`
	APIRequestsPerMinute float64 `json:"api_requests_per_minute"`

	// Resource access metrics
	ResourceAccessPerMinute  float64 `json:"resource_access_per_minute"`
	PermissionDenialsPerHour int     `json:"permission_denials_per_hour"`

	// Timestamps
	LastUpdated    time.Time     `json:"last_updated"`
	UpdateInterval time.Duration `json:"update_interval"`
}

// NewRealTimeMetrics creates a new real-time metrics instance
func NewRealTimeMetrics() *RealTimeMetrics {
	return &RealTimeMetrics{
		LastUpdated:    time.Now(),
		UpdateInterval: 1 * time.Minute,
	}
}

// AlertLevel defines the severity of an alert
type AlertLevel string

const (
	AlertLevelInfo     AlertLevel = "info"
	AlertLevelWarning  AlertLevel = "warning"
	AlertLevelError    AlertLevel = "error"
	AlertLevelCritical AlertLevel = "critical"
)

// Alert represents a security or system alert
type Alert struct {
	ID             string                 `json:"id" gorm:"primaryKey;size:128"`
	ClusterID      string                 `json:"clusterId,omitempty" gorm:"index;size:255"`
	Namespace      string                 `json:"namespace,omitempty" gorm:"size:63"`
	Pod            string                 `json:"pod,omitempty" gorm:"size:253"`
	PodUID         string                 `json:"podUid,omitempty" gorm:"size:64"`
	Container      string                 `json:"container,omitempty" gorm:"size:63"`
	Fingerprint    string                 `json:"fingerprint,omitempty" gorm:"size:128"`
	Version        uint64                 `json:"version"`
	StartsAt       time.Time              `json:"startsAt"`
	AcknowledgedBy string                 `json:"acknowledgedBy,omitempty"`
	SilencedUntil  *time.Time             `json:"silencedUntil,omitempty"`
	WebhookStatus  string                 `json:"webhookStatus,omitempty"`
	Attempts       int                    `json:"attempts,omitempty"`
	DeliveryID     string                 `json:"-"`
	NextAttempt    *time.Time             `json:"-" gorm:"index"`
	Level          AlertLevel             `json:"level"`
	Type           string                 `json:"type"`
	Title          string                 `json:"title"`
	Description    string                 `json:"description"`
	Source         string                 `json:"source"`
	Timestamp      time.Time              `json:"timestamp" gorm:"index"`
	Data           map[string]interface{} `json:"data,omitempty" gorm:"-"`
	Resolved       bool                   `json:"resolved"`
	ResolvedAt     *time.Time             `json:"resolved_at,omitempty"`
	EmailStatus    string                 `json:"email_status,omitempty"` // skipped, pending, sent, failed
}

// AlertChannel defines an interface for alert delivery
type AlertChannel interface {
	SendAlert(alert Alert) error
	GetName() string
}

// LogAlertChannel sends alerts to logs
type LogAlertChannel struct {
	name string
}

func NewLogAlertChannel() *LogAlertChannel {
	return &LogAlertChannel{name: "log"}
}

func (c *LogAlertChannel) SendAlert(alert Alert) error {
	fmt.Printf("[ALERT] %s - %s: %s\n", alert.Level, alert.Type, alert.Description)
	return nil
}

func (c *LogAlertChannel) GetName() string {
	return c.name
}

// Start begins the monitoring process
func (m *MonitoringService) Start() error {
	if m.isRunning {
		return fmt.Errorf("monitoring service is already running")
	}

	m.isRunning = true

	ctx, cancel := context.WithCancel(context.Background())
	m.cancelAlerts = cancel

	// Start monitoring goroutines
	m.stopChan = make(chan bool)
	m.workers.Go(m.metricsCollector)
	m.workers.Go(m.threatDetector)
	m.workers.Go(func() { m.alertProcessor(ctx) })

	return nil
}

// Stop stops the monitoring process
func (m *MonitoringService) Stop() error {
	if !m.isRunning {
		return fmt.Errorf("monitoring service is not running")
	}

	m.isRunning = false
	m.cancelAlerts()
	close(m.stopChan)
	m.workers.Wait()

	return nil
}

// GetRealTimeMetrics returns current real-time metrics
func (m *MonitoringService) GetRealTimeMetrics() *RealTimeMetrics {
	m.metricsMutex.RLock()
	defer m.metricsMutex.RUnlock()

	// Create a copy to avoid race conditions
	metricsCopy := *m.metrics
	return &metricsCopy
}

// metricsCollector collects and updates real-time metrics
func (m *MonitoringService) metricsCollector() {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			m.updateMetrics()
		case <-m.stopChan:
			return
		}
	}
}

// updateMetrics updates the real-time metrics
func (m *MonitoringService) updateMetrics() {
	now := time.Now()
	oneMinuteAgo := now.Add(-1 * time.Minute)
	oneHourAgo := now.Add(-1 * time.Hour)

	// Get recent audit logs
	logs, _, err := m.store.QueryAuditLogs(store.AuditLogQuery{StartTime: &oneHourAgo, EndTime: &now, SummaryOnly: true, Limit: 10000})
	if err != nil {
		fmt.Printf("Error getting audit logs for metrics: %v\n", err)
		return
	}

	// Reset counters
	loginAttempts := 0
	failedLogins := 0
	securityViolations := 0
	apiRequests := 0
	resourceAccess := 0
	permissionDenials := 0

	// Count events in different time windows
	for _, log := range logs {
		// Count events in the last minute
		if log.CreatedAt.After(oneMinuteAgo) {
			switch log.Action {
			case "api_request":
				apiRequests++
			case "login", "login_failed":
				loginAttempts++
				if log.Action == "login_failed" {
					failedLogins++
				}
			case "resource_access":
				resourceAccess++
			}
		}

		// Count events in the last hour
		if log.CreatedAt.After(oneHourAgo) {
			if log.IsPermissionDenied() {
				permissionDenials++
			}
			switch log.Action {
			case "security_violation", "suspicious_activity":
				securityViolations++
			}
		}
	}

	users, total, err := m.store.ListUsers(0, 10000)
	m.metricsMutex.Lock()
	m.metrics.LoginAttemptsPerMinute = float64(loginAttempts)
	m.metrics.FailedLoginsPerMinute = float64(failedLogins)
	m.metrics.SecurityViolationsPerHour = securityViolations
	m.metrics.APIRequestsPerMinute = float64(apiRequests)
	m.metrics.ResourceAccessPerMinute = float64(resourceAccess)
	m.metrics.PermissionDenialsPerHour = permissionDenials

	// Get user statistics
	if err == nil {
		m.metrics.TotalUsers = int(total)
		activeUsers := 0
		for _, user := range users {
			if user.IsActive {
				activeUsers++
			}
		}
		m.metrics.ActiveUsers = activeUsers
	}

	// Update timestamp
	m.metrics.LastUpdated = now
	m.metricsMutex.Unlock()

	// Check for alert conditions
	if m.coordinator.Due(context.Background(), "alerts", 55*time.Second) {
		m.checkAlertConditions()
	}
}

// checkAlertConditions checks if any alert conditions are met
func (m *MonitoringService) checkAlertConditions() {
	snapshot := m.GetRealTimeMetrics()
	// Check for high failed login rate
	if snapshot.FailedLoginsPerMinute > 10 {
		m.createAlert(AlertLevelWarning, "high_failed_logins",
			"High Failed Login Rate",
			fmt.Sprintf("%.0f failed logins per minute detected", snapshot.FailedLoginsPerMinute),
			map[string]interface{}{
				"rate":      snapshot.FailedLoginsPerMinute,
				"threshold": 10,
			})
	}

	// Check for high permission denials
	if snapshot.PermissionDenialsPerHour > 50 {
		m.createAlert(AlertLevelWarning, "high_permission_denials",
			"High Permission Denials",
			fmt.Sprintf("%d permission denials per hour detected", snapshot.PermissionDenialsPerHour),
			map[string]interface{}{
				"count":     snapshot.PermissionDenialsPerHour,
				"threshold": 50,
			})
	}

	// Check for security violations
	if snapshot.SecurityViolationsPerHour > 5 {
		m.createAlert(AlertLevelError, "security_violations",
			"Security Violations Detected",
			fmt.Sprintf("%d security violations per hour detected", snapshot.SecurityViolationsPerHour),
			map[string]interface{}{
				"count":     snapshot.SecurityViolationsPerHour,
				"threshold": 5,
			})
	}
}

// threatDetector runs threat detection periodically
func (m *MonitoringService) threatDetector() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			m.detectThreats()
		case <-m.stopChan:
			return
		}
	}
}

// detectThreats detects security threats and creates alerts
func (m *MonitoringService) detectThreats() {
	if !m.coordinator.Due(context.Background(), "threats", 55*time.Second) {
		return
	}
	threats, err := m.auditService.DetectAnomalousActivity()
	if err != nil {
		fmt.Printf("Error detecting threats: %v\n", err)
		return
	}

	m.metricsMutex.Lock()
	m.metrics.ActiveThreats = len(threats)
	m.metricsMutex.Unlock()

	// Create alerts for detected threats
	for _, threat := range threats {
		alertLevel := AlertLevelWarning
		if threat.Severity == SeverityError || threat.Severity == SeverityCritical {
			alertLevel = AlertLevelError
		}

		m.createAlert(alertLevel, threat.Type,
			fmt.Sprintf("Security Threat: %s", threat.Type),
			threat.Description,
			map[string]interface{}{
				"threat_type": threat.Type,
				"severity":    threat.Severity,
				"count":       threat.Count,
				"ip_address":  threat.IPAddress,
				"user_id":     threat.UserID,
				"first_seen":  threat.FirstSeen,
				"last_seen":   threat.LastSeen,
				"details":     threat.Details,
			})
	}
}

const alertDedupWindow = 10 * time.Minute

// alertProcessor delivers pending mail and retries queued webhook notifications.
func (m *MonitoringService) alertProcessor(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			if err := m.deliverWebhooks(ctx, time.Now().UTC()); err != nil {
				fmt.Println("webhook delivery queue unavailable")
			}
			m.emailWorker(ctx)
		case <-m.stopChan:
			return
		}
	}
}

// ListAlerts returns the newest stored alerts, optionally filtered by level.
func (m *MonitoringService) ListAlerts(severity string, limit int) []Alert {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	severity = strings.ToLower(strings.TrimSpace(severity))
	m.inboxMu.Lock()
	defer m.inboxMu.Unlock()
	out := make([]Alert, 0, limit)
	for i := len(m.inbox) - 1; i >= 0 && len(out) < limit; i-- {
		item := m.inbox[i]
		if severity != "" && strings.ToLower(string(item.Level)) != severity {
			continue
		}
		out = append(out, item)
	}
	return out
}

func (m *MonitoringService) admitAlert(alertType string, now time.Time) bool {
	if prev, ok := m.lastByType[alertType]; ok && now.Sub(prev) < alertDedupWindow {
		return false
	}
	m.lastByType[alertType] = now
	return true
}

// createAlert stores an alert unless the same type was already recorded in the dedup window.
func (m *MonitoringService) createAlert(level AlertLevel, alertType, title, description string, data map[string]interface{}) {
	now := time.Now().UTC()
	m.inboxMu.Lock()
	if m.db == nil && !m.admitAlert(alertType, now) {
		m.inboxMu.Unlock()
		return
	}
	alert := Alert{
		ID:          fmt.Sprintf("%s_%d", alertType, now.UnixNano()),
		Level:       level,
		Type:        alertType,
		Title:       title,
		Description: description,
		Source:      "monitoring_service",
		Timestamp:   now,
		StartsAt:    now,
		Data:        data,
		Resolved:    false,
		EmailStatus: "skipped",
	}
	if m.emailConfigured() {
		alert.EmailStatus = "pending"
	}
	if m.db != nil {
		inserted, err := m.recordPlatform(&alert)
		if err != nil || !inserted {
			m.inboxMu.Unlock()
			if err != nil {
				fmt.Println("failed to persist platform alert")
			}
			return
		}
	} else {
		m.inbox = append(m.inbox, alert)
		if len(m.inbox) > 100 {
			m.inbox = m.inbox[len(m.inbox)-100:]
		}
	}
	m.inboxMu.Unlock()

	for _, channel := range m.alertChannels {
		if err := channel.SendAlert(alert); err != nil {
			fmt.Printf("Error sending alert through channel %s: %v\n", channel.GetName(), err)
		}
	}

	if m.auditService != nil {
		// Log the alert as a security event
		m.auditService.LogSecurityEvent(SecurityEvent{
			Type:      "alert_generated",
			Severity:  string(level),
			Resource:  "monitoring",
			Action:    "alert",
			Result:    "generated",
			Details:   data,
			Timestamp: time.Now(),
		})
	}
}

// GetSystemHealth returns overall system health status
func (m *MonitoringService) GetSystemHealth() *SystemHealth {
	metrics := m.GetRealTimeMetrics()

	health := &SystemHealth{
		Status:    "healthy",
		Timestamp: time.Now(),
		Metrics:   metrics,
		Issues:    make([]HealthIssue, 0),
	}

	// Check for health issues
	if metrics.FailedLoginsPerMinute > 20 {
		health.Status = "warning"
		health.Issues = append(health.Issues, HealthIssue{
			Type:        "security",
			Severity:    "warning",
			Description: "High rate of failed login attempts",
			Value:       metrics.FailedLoginsPerMinute,
			Threshold:   20,
		})
	}

	if metrics.ActiveThreats > 0 {
		health.Status = "critical"
		health.Issues = append(health.Issues, HealthIssue{
			Type:        "security",
			Severity:    "critical",
			Description: "Active security threats detected",
			Value:       float64(metrics.ActiveThreats),
			Threshold:   0,
		})
	}

	if metrics.SecurityViolationsPerHour > 10 {
		if health.Status == "healthy" {
			health.Status = "warning"
		}
		health.Issues = append(health.Issues, HealthIssue{
			Type:        "security",
			Severity:    "warning",
			Description: "High rate of security violations",
			Value:       float64(metrics.SecurityViolationsPerHour),
			Threshold:   10,
		})
	}

	return health
}

// SystemHealth represents the overall system health
type SystemHealth struct {
	Status    string           `json:"status"`
	Timestamp time.Time        `json:"timestamp"`
	Metrics   *RealTimeMetrics `json:"metrics"`
	Issues    []HealthIssue    `json:"issues"`
}

// HealthIssue represents a system health issue
type HealthIssue struct {
	Type        string  `json:"type"`
	Severity    string  `json:"severity"`
	Description string  `json:"description"`
	Value       float64 `json:"value"`
	Threshold   float64 `json:"threshold"`
}

// AddAlertChannel adds a new alert channel
func (m *MonitoringService) AddAlertChannel(channel AlertChannel) {
	m.alertChannels = append(m.alertChannels, channel)
}

func (m *MonitoringService) FeatureFlags() map[string]bool {
	flags := map[string]bool{
		"beta_features":    false,
		"experimental_ui":  false,
		"advanced_metrics": true,
	}
	if m.config == nil {
		return flags
	}
	features := m.config.PreferencesSnapshot().FeatureFlags
	flags["beta_features"] = features.BetaFeatures
	flags["experimental_ui"] = features.ExperimentalUI
	flags["advanced_metrics"] = features.AdvancedMetrics
	return flags
}

func (m *MonitoringService) NotificationFlags() map[string]any {
	out := map[string]any{
		"email_notifications":   false,
		"browser_notifications": false,
		"email_ready":           false,
	}
	if m.config == nil {
		return out
	}
	n := m.config.PreferencesSnapshot().Notifications
	out["email_notifications"] = n.EmailNotifications
	out["browser_notifications"] = n.BrowserNotifications
	out["email_ready"] = m.emailConfigured()
	return out
}

func (m *MonitoringService) emailConfigured() bool {
	if m.config == nil {
		return false
	}
	n := m.config.PreferencesSnapshot().Notifications
	return n.EmailNotifications && strings.TrimSpace(n.SMTPHost) != "" && strings.TrimSpace(n.EmailTo) != ""
}

func (m *MonitoringService) deliverPendingEmail(ctx context.Context) {
	if !m.emailConfigured() {
		return
	}
	m.emailMu.Lock()
	defer m.emailMu.Unlock()
	var pending []Alert
	if m.db != nil {
		if err := m.db.Where("email_status = ? AND resolved = ? AND (silenced_until IS NULL OR silenced_until <= ?)", "pending", false, time.Now().UTC()).Limit(10).Find(&pending).Error; err != nil {
			return
		}
	} else {
		m.inboxMu.Lock()
		for _, a := range m.inbox {
			if a.EmailStatus == "pending" {
				pending = append(pending, a)
			}
		}
		m.inboxMu.Unlock()
	}
	for _, a := range pending {
		select {
		case <-m.stopChan:
			return
		default:
		}
		status := "sent"
		if err := sendAlertEmail(ctx, m.config.PreferencesSnapshot().Notifications, a); err != nil {
			if ctx.Err() != nil {
				return
			}
			status = "failed"
		}
		if m.db != nil {
			m.db.Model(&Alert{}).Where("id = ? AND email_status = ?", a.ID, "pending").Update("email_status", status)
		} else {
			m.inboxMu.Lock()
			for i := range m.inbox {
				if m.inbox[i].ID == a.ID {
					m.inbox[i].EmailStatus = status
				}
			}
			m.inboxMu.Unlock()
		}
	}
}

func sendAlertEmail(ctx context.Context, n configs.NotificationPreferencesConfig, alert Alert) error {
	host := strings.TrimSpace(n.SMTPHost)
	port := n.SMTPPort
	if port == 0 {
		port = 587
	}
	from := strings.TrimSpace(n.SMTPFrom)
	if from == "" {
		from = strings.TrimSpace(n.SMTPUsername)
	}
	to := strings.TrimSpace(n.EmailTo)
	if host == "" || from == "" || to == "" {
		return fmt.Errorf("smtp host, from, and recipient are required")
	}
	body := fmt.Sprintf("Subject: [CiliKube] %s\r\nTo: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n\r\n%s\r\n",
		alert.Title, to, alert.Title, alert.Description)
	if strings.ContainsAny(alert.Title+from+to, "\r\n") {
		return fmt.Errorf("invalid mail header")
	}
	addr := net.JoinHostPort(host, fmt.Sprint(port))
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer client.Close()
	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return err
		}
	}
	if strings.TrimSpace(n.SMTPUsername) != "" {
		if err := client.Auth(smtp.PlainAuth("", n.SMTPUsername, n.SMTPPassword, host)); err != nil {
			return err
		}
	}
	if err := client.Mail(from); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}
	data, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := data.Write([]byte(body)); err != nil {
		return err
	}
	if err := data.Close(); err != nil {
		return err
	}
	return client.Quit()
}
