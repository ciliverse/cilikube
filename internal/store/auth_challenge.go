package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// AuthChallenge never contains a raw challenge handle, session ID, PKCE
// verifier or pending authenticator secret. The value is encrypted at rest.
type AuthChallenge struct {
	Digest    string    `gorm:"size:64;primaryKey"`
	Value     []byte    `gorm:"not null"`
	ExpiresAt time.Time `gorm:"index;not null"`
}

type SharedChallenges struct {
	DB     *gorm.DB
	Key    []byte
	Domain string
}

func (s *SharedChallenges) Put(key string, value any, ttl time.Duration, limit int64) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(data) > 65536 || len(key) > 4096 || key == "" {
		return errors.New("invalid authentication challenge")
	}
	encrypted, err := Encrypt(data, s.Key)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if tx.Dialector.Name() == "postgres" {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(112900101, 2)").Error; err != nil {
				return err
			}
		}
		now, err := DatabaseTime(tx)
		if err != nil {
			return err
		}
		if err = tx.Where("expires_at <= ?", now).Delete(&AuthChallenge{}).Error; err != nil {
			return err
		}
		row := AuthChallenge{Digest: digest(s.Domain + "\x00" + key), Value: encrypted, ExpiresAt: now.Add(ttl)}
		var count int64
		if err = tx.Model(&AuthChallenge{}).Where("digest <> ?", row.Digest).Count(&count).Error; err != nil {
			return err
		}
		if count >= limit {
			return errors.New("too many pending authentication requests")
		}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
	})
}

func (s *SharedChallenges) Take(key string, out any, keep func() bool) bool {
	if len(key) > 4096 || key == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	ok := false
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row AuthChallenge
		q := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("digest = ?", digest(s.Domain+"\x00"+key)).Limit(1).Find(&row)
		if q.Error != nil || q.RowsAffected != 1 {
			return q.Error
		}
		now, err := DatabaseTime(tx)
		if err != nil {
			return err
		}
		if row.ExpiresAt.After(now) {
			data, err := Decrypt(row.Value, s.Key)
			if err != nil {
				return err
			}
			if err = json.Unmarshal(data, out); err != nil {
				return err
			}
			if keep != nil && keep() {
				return nil
			}
			ok = true
		}
		removed := tx.Delete(&row)
		if removed.RowsAffected != 1 {
			ok = false
		}
		return removed.Error
	})
	return err == nil && ok
}
