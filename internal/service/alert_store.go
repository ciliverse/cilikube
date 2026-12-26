package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/apimachinery/pkg/util/validation"
)

var (
	ErrAlertConflict = errors.New("alert has changed")
	ErrAlertInvalid  = errors.New("invalid alert")
	ErrAlertDisabled = errors.New("durable alerts unavailable")
)

type AlertChange struct {
	ID      uint64    `gorm:"primaryKey" json:"id"`
	AlertID string    `gorm:"index;size:128" json:"-"`
	Action  string    `json:"action"`
	Actor   string    `json:"actor"`
	At      time.Time `json:"at"`
}

func (Alert) TableName() string { return "monitoring_alerts" }

func (m *MonitoringService) ConfigureAlerts(db *gorm.DB, webhookURL string) error {
	if db == nil {
		return ErrAlertDisabled
	}
	if err := m.configureWebhook(webhookURL); err != nil {
		return err
	}
	if err := db.AutoMigrate(&Alert{}, &AlertChange{}); err != nil {
		return err
	}
	m.db = db
	return nil
}

// SetReceiverIDs records configuration presence at startup without exposing tokens.
func (m *MonitoringService) SetReceiverIDs(ids []string) {
	for _, id := range ids {
		m.receiverIDs[id] = true
	}
}

func (m *MonitoringService) ReceiverEnabled(cluster string) bool { return m.receiverIDs[cluster] }

func (m *MonitoringService) PersistentAlerts() bool { return m.db != nil }

func (m *MonitoringService) QueryAlerts(ctx context.Context, cluster, severity, state string, limit int) ([]Alert, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if m.db == nil {
		if cluster != "" {
			return nil, ErrAlertDisabled
		}
		return m.ListAlerts(severity, limit), nil
	}
	q := m.db.WithContext(ctx).Where("cluster_id = ?", cluster)
	if severity != "" {
		q = q.Where("level = ?", strings.ToLower(severity))
	}
	switch state {
	case "active":
		q = q.Where("resolved = ?", false)
	case "resolved":
		q = q.Where("resolved = ?", true)
	case "silenced":
		q = q.Where("resolved = ? AND silenced_until > ?", false, time.Now().UTC())
	case "":
	default:
		return nil, ErrAlertInvalid
	}
	out := []Alert{}
	err := q.Order("timestamp DESC, id DESC").Limit(limit).Find(&out).Error
	return out, err
}

func (m *MonitoringService) AlertHistory(ctx context.Context, cluster, id string) ([]AlertChange, error) {
	if m.db == nil {
		return nil, ErrAlertDisabled
	}
	out := []AlertChange{}
	scoped := m.db.Model(&Alert{}).Select("id").Where("cluster_id = ? AND id = ?", cluster, id)
	err := m.db.WithContext(ctx).Where("alert_id IN (?)", scoped).Order("id DESC").Limit(50).Find(&out).Error
	return out, err
}

// Write the state and its history atomically. Version guards concurrent edits
// and prevents an old browser tab from acknowledging a newer incident.
func (m *MonitoringService) saveAlert(tx *gorm.DB, a *Alert, action, actor string, now time.Time) error {
	previous := a.Version
	a.Version++
	if action == "firing" || action == "resolved" {
		a.Timestamp = now
		a.WebhookStatus = ""
		a.Attempts = 0
		a.DeliveryID = ""
		a.NextAttempt = nil
		if m.webhookURL != "" {
			a.WebhookStatus = "pending"
			a.DeliveryID = uuid.NewString()
			a.NextAttempt = &now
		}
	}
	if previous == 0 {
		if err := tx.Create(a).Error; err != nil {
			return err
		}
	} else {
		// User edits must never overwrite a concurrent delivery result.
		fields := []string{"version", "acknowledged_by", "silenced_until", "resolved", "resolved_at"}
		if action == "firing" || action == "resolved" {
			fields = append(fields, "timestamp", "title", "description", "level", "starts_at", "namespace", "pod", "pod_uid", "container", "email_status", "webhook_status", "attempts", "delivery_id", "next_attempt")
		}
		res := tx.Model(&Alert{}).Where("id = ? AND version = ?", a.ID, previous).Select(fields).Updates(a)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrAlertConflict
		}
	}
	return tx.Create(&AlertChange{AlertID: a.ID, Action: action, Actor: actor, At: now}).Error
}

func (m *MonitoringService) ChangeAlert(ctx context.Context, cluster, id string, version uint64, action, actor string) error {
	if m.db == nil {
		return ErrAlertDisabled
	}
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var a Alert
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND cluster_id = ?", id, cluster).Take(&a).Error; err != nil {
			return err
		}
		now := time.Now().UTC()
		if a.Version != version || a.Resolved {
			return ErrAlertConflict
		}
		switch action {
		case "acknowledge":
			if a.AcknowledgedBy != "" {
				return ErrAlertConflict
			}
			a.AcknowledgedBy = actor
		case "silence":
			until := now.Add(time.Hour)
			a.SilencedUntil = &until
		case "unsilence":
			a.SilencedUntil = nil
		case "resolved":
			if cluster != "" {
				return ErrAlertInvalid
			}
			a.Resolved = true
			a.ResolvedAt = &now
			a.SilencedUntil = nil
			if a.EmailStatus == "pending" {
				a.EmailStatus = "skipped"
			}
		default:
			return ErrAlertInvalid
		}
		return m.saveAlert(tx, &a, action, actor, now)
	})
}

func (m *MonitoringService) recordPlatform(a *Alert) (bool, error) {
	var inserted bool
	err := m.db.Transaction(func(tx *gorm.DB) error {
		var last Alert
		res := tx.Where("cluster_id = ? AND type = ?", "", a.Type).Order("timestamp DESC").Limit(1).Find(&last)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected > 0 && !last.Resolved && (a.Timestamp.Sub(last.Timestamp) < alertDedupWindow || (last.SilencedUntil != nil && a.Timestamp.Before(*last.SilencedUntil))) {
			return nil
		}
		inserted = true
		return m.saveAlert(tx, a, "firing", "CiliKube", a.Timestamp)
	})
	return inserted, err
}

// Alertmanager v4 sends a group. Status and timestamps belong to each
// member. Cluster identity is bound to the receiver, never to untrusted labels.
type IncomingAlert struct {
	Status      string            `json:"status"`
	Fingerprint string            `json:"fingerprint"`
	StartsAt    time.Time         `json:"startsAt"`
	EndsAt      time.Time         `json:"endsAt"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
}

func (m *MonitoringService) ReceiveAlerts(ctx context.Context, cluster string, alerts []IncomingAlert) error {
	if m.db == nil {
		return ErrAlertDisabled
	}
	if cluster == "" || len(alerts) == 0 || len(alerts) > 200 {
		return ErrAlertInvalid
	}
	now := time.Now().UTC()
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, in := range alerts {
			resolved := in.Status == "resolved"
			title := strings.TrimSpace(in.Labels["alertname"])
			if (!resolved && in.Status != "firing") || in.StartsAt.IsZero() || (resolved && in.EndsAt.Before(in.StartsAt)) ||
				strings.TrimSpace(in.Fingerprint) == "" || len(in.Fingerprint) > 128 || title == "" || len(title) > 255 {
				return ErrAlertInvalid
			}
			id := fmt.Sprintf("am_%x", sha256.Sum256([]byte(cluster+"\x00"+in.Fingerprint)))
			var a Alert
			res := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Limit(1).Find(&a)
			if res.Error != nil {
				return res.Error
			}
			start := in.StartsAt.UTC().Truncate(time.Millisecond)
			if res.RowsAffected > 0 {
				if start.Before(a.StartsAt) || (start.Equal(a.StartsAt) && (a.Resolved || !resolved)) {
					continue
				}
				if start.After(a.StartsAt) {
					a.AcknowledgedBy = ""
					a.ResolvedAt = nil
				}
			}
			a.ID = id
			a.ClusterID = cluster
			// Persist only Kubernetes coordinates for log search. They are
			// suggestions, never a substitute for a scoped read authorization.
			a.Namespace, a.Pod, a.PodUID, a.Container = "", "", "", ""
			if name := in.Labels["namespace"]; len(validation.IsDNS1123Label(name)) == 0 {
				a.Namespace = name
				if pod := in.Labels["pod"]; len(validation.IsDNS1123Subdomain(pod)) == 0 {
					a.Pod = pod
					if uid := in.Labels["pod_uid"]; incidentUID.MatchString(uid) {
						a.PodUID = uid
					}
					if container := in.Labels["container"]; len(validation.IsDNS1123Label(container)) == 0 {
						a.Container = container
					}
				}
			}
			a.Fingerprint = in.Fingerprint
			a.Source = "alertmanager"
			a.Type = "alertmanager"
			a.Title = title
			a.StartsAt = start
			a.Resolved = resolved
			if resolved {
				end := in.EndsAt.UTC()
				a.ResolvedAt = &end
			}
			a.Description = strings.TrimSpace(in.Annotations["summary"])
			if a.Description == "" {
				a.Description = strings.TrimSpace(in.Annotations["description"])
			}
			if len(a.Description) > 8192 {
				return ErrAlertInvalid
			}
			a.Level = AlertLevel(strings.ToLower(in.Labels["severity"]))
			switch a.Level {
			case AlertLevelCritical, AlertLevelError, AlertLevelWarning, AlertLevelInfo:
			default:
				a.Level = AlertLevelWarning
			}
			if err := m.saveAlert(tx, &a, in.Status, "Alertmanager", now); err != nil {
				return err
			}
		}
		return nil
	})
}
