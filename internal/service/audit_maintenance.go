package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/internal/store"
)

type AuditMaintenance struct {
	coordinator     *store.Coordinator
	db              *store.DatabaseStore
	cfg             *configs.Config
	endpoint, token string
	client          *http.Client
	mu              sync.RWMutex
	activity        AuditActivity
}

// Per-process worker health. Queue totals come from shared storage.
type AuditActivity struct {
	LastPrune  *time.Time `json:"lastPrune,omitempty"`
	LastPruned int64      `json:"lastPruned"`
	PruneError bool       `json:"pruneError"`
	QueueError bool       `json:"queueError"`
}
type AuditMaintenanceStatus struct {
	AuditActivity
	store.AuditDeliveryStats
	Database      bool       `json:"database"`
	Enabled       bool       `json:"enabled"`
	AutoPrune     bool       `json:"autoPrune"`
	RetentionDays int        `json:"retentionDays"`
	Cutoff        *time.Time `json:"cutoff,omitempty"`
	AttemptLimit  int        `json:"attemptLimit"`
}

var errAuditEndpoint = errors.New("invalid audit webhook configuration, expected an HTTPS endpoint and optional bearer token")

func NewAuditMaintenance(repo store.Store, cfg *configs.Config, endpoint, token string) (*AuditMaintenance, error) {
	db, _ := repo.(*store.DatabaseStore)
	m := &AuditMaintenance{db: db, cfg: cfg}
	policy := cfg.SecuritySnapshot().Audit
	if policy.AutoPrune && !configs.ValidAuditRetention(policy.RetentionDays) {
		return nil, errors.New("invalid audit retention period")
	}
	if db == nil && (endpoint != "" || token != "" || policy.AutoPrune) {
		return nil, errors.New("audit delivery and automatic retention require database storage")
	}
	if endpoint == "" && token == "" {
		return m, nil
	}
	u := integrationEndpoint(endpoint)
	if u == nil || u.Scheme != "https" || u.RawQuery != "" || u.ForceQuery || strings.Contains(endpoint, "#") || !validIntegrationToken(token) {
		return nil, errAuditEndpoint
	}
	m.endpoint, m.token = endpoint, token
	m.client = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableCompression: true, MaxIdleConns: 2, IdleConnTimeout: 30 * time.Second,
		MaxResponseHeaderBytes: 32 * 1024, TLSHandshakeTimeout: 4 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// A token rotation resumes the same queue. An endpoint change must never
	// silently reroute previously collected audit events.
	db.ConfigureAuditDestination(fmt.Sprintf("%x", sha256.Sum256([]byte(endpoint))))
	return m, nil
}

func (m *AuditMaintenance) status(now time.Time) AuditMaintenanceStatus {
	policy := m.cfg.SecuritySnapshot().Audit
	status := AuditMaintenanceStatus{Database: m.db != nil, Enabled: m.client != nil, AutoPrune: policy.AutoPrune, RetentionDays: policy.RetentionDays,
		AttemptLimit: store.DeliveryAttemptLimit, AuditDeliveryStats: store.AuditDeliveryStats{Recent: []store.DeliveryFailure{}}}
	if configs.ValidAuditRetention(policy.RetentionDays) {
		cutoff := now.UTC().AddDate(0, 0, -policy.RetentionDays)
		status.Cutoff = &cutoff
	}
	m.mu.RLock()
	status.AuditActivity = m.activity
	m.mu.RUnlock()
	return status
}
func (m *AuditMaintenance) Status(ctx context.Context) (AuditMaintenanceStatus, error) {
	status := m.status(time.Now())
	if m.db == nil {
		return status, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var cutoff time.Time
	if status.Cutoff != nil {
		cutoff = *status.Cutoff
	}
	stats, err := m.db.AuditDeliveryStatus(ctx, cutoff)
	status.AuditDeliveryStats = stats
	return status, err
}

func (m *AuditMaintenance) Retry(ctx context.Context, id uint) (bool, error) {
	if m.db == nil || m.client == nil || id == 0 {
		return false, nil
	}
	return m.db.RetryAuditDelivery(ctx, id, time.Now())
}

// Reduce to an allowlist of identifiers and enums. No IP, username, query,
// free text, user agent, object name, diff, resource ID or upstream response.
type auditEnvelope struct {
	Schema    string    `json:"schema"`
	EventID   string    `json:"eventId"`
	AuditID   uint      `json:"auditId"`
	Time      time.Time `json:"time"`
	UserID    *uint     `json:"userId,omitempty"`
	Action    string    `json:"action"`
	Resource  string    `json:"resource,omitempty"`
	Method    string    `json:"method,omitempty"`
	Status    int       `json:"status,omitempty"`
	Result    string    `json:"result,omitempty"`
	ClusterID string    `json:"clusterId,omitempty"`
	Namespace string    `json:"namespace,omitempty"`
	UID       string    `json:"objectUid,omitempty"`
	Batch     string    `json:"batchId,omitempty"`
	Approval  string    `json:"approvalId,omitempty"`
	Stage     string    `json:"stage,omitempty"`
}

var deliveryIdentifier = regexp.MustCompile(`^[A-Za-z0-9_.:@-]{1,128}$`)
var deliveryCategory = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

func auditEnvelopeFor(id string, log *store.AuditLog) auditEnvelope {
	event := auditEnvelope{Schema: "cilikube.audit.v1", EventID: id, AuditID: log.ID, Time: log.CreatedAt.UTC(), UserID: log.UserID, Action: "other"}
	if deliveryCategory.MatchString(log.Action) {
		event.Action = log.Action
	}
	if log.Action == "api_request" && deliveryCategory.MatchString(log.Resource) {
		event.Resource = log.Resource
	}
	if len(log.Details) > 64*1024 {
		return event
	}
	var d struct {
		Method    string `json:"method"`
		Status    int    `json:"status_code"`
		Result    string `json:"result"`
		Cluster   string `json:"cluster_id"`
		Namespace string `json:"namespace"`
		UID       string `json:"object_uid"`
		Batch     string `json:"batch_id"`
		Approval  string `json:"approval_id"`
		Stage     string `json:"change_stage"`
	}
	if json.Unmarshal([]byte(log.Details), &d) != nil {
		return event
	}
	switch d.Result {
	case "success", "failure", "failed", "denied", "detected":
		event.Result = d.Result
	}
	if log.Action != "api_request" {
		return event
	}
	switch d.Method {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
		event.Method = d.Method
	}
	switch d.Stage {
	case "preview", "submitted", "applied":
		event.Stage = d.Stage
	}
	if d.Status >= 100 && d.Status <= 599 {
		event.Status = d.Status
	}
	safe := func(value string) string {
		if deliveryIdentifier.MatchString(value) {
			return value
		}
		return ""
	}
	event.ClusterID = safe(d.Cluster)
	event.Namespace = safe(d.Namespace)
	event.UID = safe(d.UID)
	event.Batch = safe(d.Batch)
	event.Approval = safe(d.Approval)
	return event
}

func (m *AuditMaintenance) deliver(ctx context.Context, event auditEnvelope) string {
	body, err := json.Marshal(event)
	if err != nil {
		return "invalid"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.endpoint, bytes.NewReader(body))
	if err != nil {
		return "invalid"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", event.EventID)
	if m.token != "" {
		req.Header.Set("Authorization", "Bearer "+m.token)
	}
	resp, err := m.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return "timeout"
		}
		return "connection"
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	switch resp.StatusCode / 100 {
	case 2:
		return ""
	case 3:
		return "redirect"
	case 4:
		return "http4xx"
	default:
		return "http5xx"
	}
}

func (m *AuditMaintenance) dispatch(ctx context.Context) (bool, error) {
	if m.client == nil {
		return false, nil
	}
	job, row, err := m.db.ClaimAuditDelivery(ctx, time.Now())
	if err != nil || job == nil {
		return false, err
	}
	issue := m.deliver(ctx, auditEnvelopeFor(job.EventID, row))
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	waits := [store.DeliveryAttemptLimit]time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute, 0}
	ok, err := m.db.FinishAuditDelivery(ctx, job, issue, time.Now(), waits[job.Attempts-1])
	return ok, err
}

func (m *AuditMaintenance) prune(ctx context.Context, now time.Time) {
	policy := m.status(now)
	if !policy.AutoPrune || policy.Cutoff == nil || m.db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var count int64
	var failed bool
	for range 4 {
		n, err := m.db.PruneAuditBatch(ctx, *policy.Cutoff)
		if err != nil {
			failed = true
			break
		}
		count += n
		if n < 250 {
			break
		}
	}
	ts := now.UTC()
	m.mu.Lock()
	m.activity.LastPrune = &ts
	m.activity.LastPruned = count
	m.activity.PruneError = failed
	m.mu.Unlock()
	slog.Info("audit retention check", "removed", count, "failed", failed)
}

func (m *AuditMaintenance) Run(ctx context.Context) {
	if m.db == nil {
		return
	}
	var tasks sync.WaitGroup
	if m.cfg.SecuritySnapshot().Audit.AutoPrune {
		tasks.Add(1)
		go func() {
			defer tasks.Done()
			ticker := time.NewTicker(time.Hour)
			defer ticker.Stop()
			for ctx.Err() == nil {
				if m.coordinator.Due(ctx, "audit-retention", 55*time.Minute) {
					m.prune(ctx, time.Now())
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}
	if m.client != nil {
		defer m.client.CloseIdleConnections()
		for ctx.Err() == nil {
			sent, err := m.dispatch(ctx)
			if ctx.Err() != nil {
				break
			}
			m.mu.Lock()
			m.activity.QueueError = err != nil
			m.mu.Unlock()
			if err == nil && sent {
				continue
			}
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
			}
		}
	}
	tasks.Wait()
}
