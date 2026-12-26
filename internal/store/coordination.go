package store

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Replica struct {
	ID             string    `gorm:"primaryKey;size:36" json:"id"`
	Version        string    `gorm:"size:64" json:"version"`
	ConfigTag      string    `gorm:"size:64" json:"-"`
	ClusterVersion int64     `json:"clusterVersion"`
	PolicyVersion  int64     `json:"policyVersion"`
	StartedAt      time.Time `json:"startedAt"`
	SeenAt         time.Time `gorm:"index" json:"seenAt"`
}
type JobLease struct {
	Name            string    `gorm:"primaryKey;size:100" json:"name"`
	Owner           string    `gorm:"size:36" json:"owner"`
	Token           string    `gorm:"size:36" json:"-"`
	Reference       string    `gorm:"size:128" json:"reference,omitempty"`
	CancelRequested bool      `json:"cancelRequested"`
	ExpiresAt       time.Time `gorm:"index" json:"expiresAt"`
}

const DefaultLeaseDuration = 30 * time.Second

var ErrLeaseLost = errors.New("job lease expired or transferred")
var ErrLeaseBusy = errors.New("job already claimed")

type Coordinator struct {
	paused atomic.Bool
	DB     *gorm.DB
	Owner  string
}

func (c *Coordinator) Pause(v bool) { c.paused.Store(v) }
func NewCoordinator(db *gorm.DB) *Coordinator {
	return &Coordinator{DB: db, Owner: uuid.NewString()}
}

// Use one clock for all replicas even if a node's system time drifts.
func DatabaseTime(db *gorm.DB) (time.Time, error) {
	if db.Dialector.Name() != "postgres" {
		return time.Now().UTC(), nil
	}
	var now time.Time
	err := db.Raw("SELECT clock_timestamp()").Scan(&now).Error
	return now.UTC(), err
}

type Lease struct {
	JobLease
	db       *gorm.DB
	duration time.Duration
}

// A single conditional upsert elects a worker. A new token per acquisition
// also fences out an old goroutine in the same process.
func (c *Coordinator) Claim(ctx context.Context, name, reference string, ttl time.Duration) (*Lease, error) {
	if c == nil || c.paused.Load() || c.DB == nil || name == "" || c.Owner == "" || ttl <= 0 {
		return nil, ErrLeaseLost
	}
	db := c.DB.WithContext(ctx)
	now, err := DatabaseTime(db)
	if err != nil {
		return nil, err
	}
	row := JobLease{Name: name, Reference: reference, Token: uuid.NewString(), Owner: c.Owner, ExpiresAt: now.Add(ttl)}
	result := db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "name"}},
		DoUpdates: clause.AssignmentColumns([]string{"token", "owner", "reference", "expires_at", "cancel_requested"}),
		Where:     clause.Where{Exprs: []clause.Expression{gorm.Expr("job_leases.expires_at <= ?", now)}},
	}).Create(&row)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected != 1 {
		return nil, ErrLeaseBusy
	}
	return &Lease{JobLease: row, db: c.DB, duration: ttl}, nil
}

// Once per interval, including across restarts. No lease release for a
// completed schedule window: a late peer must skip the same occurrence.
func (c *Coordinator) Due(ctx context.Context, name string, interval time.Duration) bool {
	if c == nil {
		return true
	}
	_, err := c.Claim(ctx, name, "", interval)
	return err == nil
}

func (l *Lease) current(db *gorm.DB) *gorm.DB {
	return db.Model(&JobLease{}).Where("name = ? AND token = ? AND owner = ?", l.Name, l.Token, l.Owner)
}

func (l *Lease) Renew(ctx context.Context) (bool, error) {
	db := l.db.WithContext(ctx)
	now, err := DatabaseTime(db)
	if err != nil {
		return false, err
	}
	var result JobLease
	q := l.current(db).Model(&result).Clauses(clause.Returning{}).Where("expires_at > ?", now).UpdateColumn("expires_at", now.Add(l.duration))
	if q.Error != nil {
		return false, q.Error
	}
	if q.RowsAffected != 1 {
		return false, ErrLeaseLost
	}
	return result.CancelRequested, nil
}

func (l *Lease) Release(ctx context.Context) error {
	return l.current(l.db.WithContext(ctx)).Delete(&JobLease{}).Error
}

func (c *Coordinator) Cancel(ctx context.Context, name, reference string) error {
	db := c.DB.WithContext(ctx)
	now, err := DatabaseTime(db)
	if err != nil {
		return err
	}
	result := db.Model(&JobLease{}).Where("name = ? AND reference = ? AND expires_at > ?", name, reference, now).UpdateColumn("cancel_requested", true)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrLeaseLost
	}
	return nil
}

// Fenced takes a short row lock while committing progress. A lease that
// expired while waiting cannot update a new owner's operation.
func (l *Lease) Fenced(db *gorm.DB, fn func(*gorm.DB) error) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var row JobLease
		q := l.current(tx).Clauses(clause.Locking{Strength: "UPDATE"}).Limit(1).Find(&row)
		if q.Error != nil {
			return q.Error
		}
		now, err := DatabaseTime(tx)
		if err != nil {
			return err
		}
		if q.RowsAffected != 1 || !row.ExpiresAt.After(now) {
			return ErrLeaseLost
		}
		return fn(tx)
	})
}

// Hold keeps the lease through cancellation cleanup. Losing the database or
// receiving a cancellation signals work to stop. Cleanup must still be fenced.
func (l *Lease) Hold(cancel context.CancelFunc) func() {
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		period := min(3*time.Second, l.duration/4)
		ticker := time.NewTicker(period)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				ctx, stop := context.WithTimeout(context.Background(), period)
				requested, err := l.Renew(ctx)
				stop()
				if requested || err != nil {
					cancel()
				}
				if err != nil {
					return
				}
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(done)
		<-stopped
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = l.Release(ctx)
	})
}
