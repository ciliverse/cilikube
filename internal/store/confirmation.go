package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Confirmation is an opaque, one-time reference to a server-built plan.
// Never store the bearer value or a raw Kubernetes object in this table.
type Confirmation struct {
	Digest    string `gorm:"size:64;primaryKey"`
	Principal uint   `gorm:"not null;index"`
	Binding   string `gorm:"size:64;not null"`
	ExpiresMS int64  `gorm:"index;not null"`
	Plan      string `gorm:"type:text;not null"`
}

var ErrConfirmationLimit = errors.New("too many outstanding confirmations")
var ErrStaleConfirmation = errors.New("confirmation unavailable or already used")

func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func IssueConfirmation(ctx context.Context, db *gorm.DB, user uint, binding string, plan any, now time.Time) (string, time.Time, error) {
	if db == nil || user == 0 || binding == "" {
		return "", time.Time{}, ErrStaleConfirmation
	}
	body, err := json.Marshal(plan)
	if err != nil || len(body) > 32768 {
		return "", time.Time{}, ErrStaleConfirmation
	}
	key := uuid.NewString()
	expiry := now.UTC().Add(5 * time.Minute)
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("expires_ms <= ?", now.UnixMilli()).Delete(&Confirmation{}).Error; err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&Confirmation{}).Where("principal = ?", user).Count(&count).Error; err != nil {
			return err
		}
		if count >= 32 {
			return ErrConfirmationLimit
		}
		return tx.Create(&Confirmation{Digest: digest(key), Principal: user, Binding: digest(binding), ExpiresMS: expiry.UnixMilli(), Plan: string(body)}).Error
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return key, expiry, nil
}

// The conditional delete is the linearization point. A caller that loses a
// race must never receive the plan, including on another server process.
func ConsumeConfirmation(ctx context.Context, db *gorm.DB, user uint, binding, key string, now time.Time, out any) error {
	if db == nil || user == 0 || binding == "" || len(key) != 36 || uuid.Validate(key) != nil {
		return ErrStaleConfirmation
	}
	match := func() *gorm.DB {
		return db.WithContext(ctx).Where("digest = ? AND principal = ? AND binding = ? AND expires_ms > ?", digest(key), user, digest(binding), now.UnixMilli())
	}
	var row Confirmation
	q := match().Limit(1).Find(&row)
	if q.Error != nil {
		return q.Error
	}
	if q.RowsAffected != 1 {
		return ErrStaleConfirmation
	}
	q = match().Delete(&Confirmation{})
	if q.Error != nil {
		return q.Error
	}
	if q.RowsAffected != 1 {
		return ErrStaleConfirmation
	}
	return json.Unmarshal([]byte(row.Plan), out)
}
