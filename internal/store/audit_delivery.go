package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	DeliveryPending      = "pending"
	DeliverySending      = "sending"
	DeliveryRetry        = "retry"
	DeliverySent         = "sent"
	DeliveryFailed       = "failed"
	DeliveryAttemptLimit = 5
)

// Delivery bookkeeping only. The event and its queue entry are committed in
// one transaction. Do not copy audit bodies, endpoints or secrets here.
type AuditDelivery struct {
	AuditID     uint      `gorm:"primaryKey;autoIncrement:false"`
	EventID     string    `gorm:"size:36;uniqueIndex;not null"`
	Destination string    `gorm:"size:64;not null;index:idx_delivery_due,priority:1"`
	State       string    `gorm:"size:12;not null;index:idx_delivery_due,priority:2;index:idx_delivery_failed,priority:1"`
	NextMS      int64     `gorm:"not null;index:idx_delivery_due,priority:3"`
	Lease       string    `gorm:"size:36;not null"`
	Attempts    int       `gorm:"not null"`
	Failures    int       `gorm:"not null"`
	Issue       string    `gorm:"size:32;not null"`
	UpdatedAt   time.Time `gorm:"index:idx_delivery_failed,priority:2"`
}

// Set once during startup, before any request or background service runs.
func (s *DatabaseStore) ConfigureAuditDestination(id string) { s.auditDestination = id }

func (s *DatabaseStore) CreateAuditLog(log *AuditLog) error {
	if s.auditDestination == "" {
		return s.db.Create(log).Error
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(log).Error; err != nil {
			return err
		}
		return tx.Create(&AuditDelivery{AuditID: log.ID, EventID: uuid.NewString(), Destination: s.auditDestination,
			State: DeliveryPending, NextMS: time.Now().UnixMilli()}).Error
	})
}

// A compare-and-swap grants a bounded lease. A slow or restarted sender
// cannot complete another worker's lease. No DB lock spans an HTTP call.
func (s *DatabaseStore) ClaimAuditDelivery(ctx context.Context, now time.Time) (*AuditDelivery, *AuditLog, error) {
	if s.auditDestination == "" {
		return nil, nil, nil
	}
	db := s.db.WithContext(ctx)
	var item AuditDelivery
	result := db.Where("destination = ? AND state IN ? AND next_ms <= ?", s.auditDestination,
		[]string{DeliveryPending, DeliveryRetry, DeliverySending}, now.UnixMilli()).Order("next_ms, audit_id").Limit(1).Find(&item)
	if result.Error != nil || result.RowsAffected == 0 {
		return nil, nil, result.Error
	}
	match := db.Model(&AuditDelivery{}).Where("audit_id = ? AND destination = ? AND state = ? AND lease = ? AND next_ms = ? AND attempts = ?",
		item.AuditID, item.Destination, item.State, item.Lease, item.NextMS, item.Attempts)
	if item.State == DeliverySending {
		item.Failures++
		item.Issue = "expired"
	}
	if item.Attempts >= DeliveryAttemptLimit {
		err := match.UpdateColumns(map[string]any{"state": DeliveryFailed, "issue": "expired", "failures": item.Failures, "lease": "", "updated_at": now.UTC()}).Error
		return nil, nil, err
	}
	item.Lease = uuid.NewString()
	item.State = DeliverySending
	item.Attempts++
	item.NextMS = now.Add(time.Minute).UnixMilli()
	item.UpdatedAt = now.UTC()
	result = match.UpdateColumns(map[string]any{"state": item.State, "lease": item.Lease, "attempts": item.Attempts,
		"next_ms": item.NextMS, "failures": item.Failures, "issue": item.Issue, "updated_at": item.UpdatedAt})
	if result.Error != nil || result.RowsAffected != 1 {
		return nil, nil, result.Error
	}
	var log AuditLog
	// Explicit projection avoids loading IP address, user agent or resource ID.
	err := db.Select("id", "user_id", "action", "resource", "details", "created_at").First(&log, item.AuditID).Error
	if err != nil {
		return nil, nil, err
	}
	return &item, &log, nil
}

func (s *DatabaseStore) FinishAuditDelivery(ctx context.Context, item *AuditDelivery, issue string, now time.Time, delay time.Duration) (bool, error) {
	state := DeliverySent
	failures := item.Failures
	if issue != "" {
		state = DeliveryRetry
		failures++
		if item.Attempts >= DeliveryAttemptLimit {
			state = DeliveryFailed
		}
	}
	result := s.db.WithContext(ctx).Model(&AuditDelivery{}).
		Where("audit_id = ? AND destination = ? AND state = ? AND lease = ?", item.AuditID, s.auditDestination, DeliverySending, item.Lease).
		UpdateColumns(map[string]any{"state": state, "failures": failures, "issue": issue, "lease": "", "next_ms": now.Add(delay).UnixMilli(), "updated_at": now.UTC()})
	return result.RowsAffected == 1, result.Error
}

func (s *DatabaseStore) RetryAuditDelivery(ctx context.Context, id uint, now time.Time) (bool, error) {
	if s.auditDestination == "" {
		return false, nil
	}
	result := s.db.WithContext(ctx).Model(&AuditDelivery{}).
		Where("audit_id = ? AND destination = ? AND state = ?", id, s.auditDestination, DeliveryFailed).
		UpdateColumns(map[string]any{"state": DeliveryPending, "attempts": 0, "next_ms": now.UnixMilli(), "updated_at": now.UTC()})
	return result.RowsAffected == 1, result.Error
}

type DeliveryFailure struct {
	AuditID   uint      `json:"auditId"`
	Failures  int       `json:"failures"`
	Issue     string    `json:"issue"`
	UpdatedAt time.Time `json:"updatedAt"`
	CanRetry  bool      `json:"canRetry"`
}
type AuditDeliveryStats struct {
	Pending   int64             `json:"pending"`
	Sending   int64             `json:"sending"`
	Retrying  int64             `json:"retrying"`
	Sent      int64             `json:"sent"`
	Failed    int64             `json:"failed"`
	Failures  int64             `json:"failures"`
	Paused    int64             `json:"paused"`
	Eligible  int64             `json:"eligible"`
	Protected int64             `json:"protected"`
	Recent    []DeliveryFailure `json:"recent"`
}

func (s *DatabaseStore) AuditDeliveryStatus(ctx context.Context, cutoff time.Time) (AuditDeliveryStats, error) {
	summary := AuditDeliveryStats{Recent: []DeliveryFailure{}}
	db := s.db.WithContext(ctx)
	var groups []struct {
		State                   string
		Total, Failures, Paused int64
	}
	err := db.Model(&AuditDelivery{}).Select("state,count(*) AS total,sum(failures) AS failures,sum(CASE WHEN destination <> ? THEN 1 ELSE 0 END) AS paused", s.auditDestination).
		Group("state").Scan(&groups).Error
	if err != nil {
		return summary, err
	}
	for _, row := range groups {
		summary.Failures += row.Failures
		if row.State != DeliverySent {
			summary.Paused += row.Paused
		}
		switch row.State {
		case DeliveryPending:
			summary.Pending = row.Total
		case DeliverySending:
			summary.Sending = row.Total
		case DeliveryRetry:
			summary.Retrying = row.Total
		case DeliverySent:
			summary.Sent = row.Total
		case DeliveryFailed:
			summary.Failed = row.Total
		}
	}
	var recent []AuditDelivery
	// A paused destination can have more than twenty newer failures. Keep
	// actionable rows reachable even after the destination changes.
	order := clause.OrderBy{Expression: clause.Expr{
		SQL:  "CASE WHEN destination = ? THEN 0 ELSE 1 END, updated_at DESC, audit_id DESC",
		Vars: []any{s.auditDestination},
	}}
	if err = db.Where("state = ?", DeliveryFailed).Clauses(order).Limit(20).Find(&recent).Error; err != nil {
		return summary, err
	}
	for _, item := range recent {
		summary.Recent = append(summary.Recent, DeliveryFailure{item.AuditID, item.Failures, item.Issue, item.UpdatedAt,
			s.auditDestination != "" && item.Destination == s.auditDestination})
	}
	if !cutoff.IsZero() {
		if err = oldAuditRows(db, cutoff, false).Count(&summary.Eligible).Error; err != nil {
			return summary, err
		}
		err = oldAuditRows(db, cutoff, true).Count(&summary.Protected).Error
	}
	return summary, err
}

// Existing SQLite timestamps may include offsets. Reuse the audit expression
// index and compare instants strictly before the configured UTC cutoff.
func oldAuditRows(db *gorm.DB, cutoff time.Time, protected bool) *gorm.DB {
	exists := "EXISTS"
	if !protected {
		exists = "NOT EXISTS"
	}
	return db.Model(&AuditLog{}).Where(auditTimeColumn(db)+" < ?", auditTimeValue(db, cutoff)).
		Where(exists+" (SELECT 1 FROM audit_deliveries d WHERE d.audit_id = audit_logs.id AND d.state <> ?)", DeliverySent)
}

func (s *DatabaseStore) PruneAuditBatch(ctx context.Context, cutoff time.Time) (int64, error) {
	var count int64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ids []uint
		if err := oldAuditRows(tx, cutoff, false).Order(auditTimeColumn(tx)+", id").Limit(250).Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
			return err
		}
		deleted := oldAuditRows(tx, cutoff, false).Where("id IN ?", ids).Delete(&AuditLog{})
		if deleted.Error != nil {
			return deleted.Error
		}
		count = deleted.RowsAffected
		return tx.Where("audit_id IN ? AND state = ?", ids, DeliverySent).Delete(&AuditDelivery{}).Error
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}
