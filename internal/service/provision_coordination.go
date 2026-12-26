package service

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"gorm.io/gorm"
)

// During boot and after a replica loss, recover only while owning the same
// slot every installer and maintenance worker must hold. An interrupted SSH
// action needs inspection, never an automatic second remote execution.
func (s *ProvisionService) recoverOrphans() {
	if s.db == nil {
		return
	}
	recoverRows := func(db *gorm.DB) error {
		if err := s.recoverInterrupted(db); err != nil {
			return err
		}
		if err := pauseInterruptedRollouts(db); err != nil {
			return err
		}
		return db.Model(&store.ProvisionSchedule{}).Where("last_status = ?", "running").Updates(map[string]any{
			"last_status": "failed", "message": "Worker interrupted. Inspect remote state before retrying.",
		}).Error
	}
	if s.coordinator == nil {
		if err := s.db.Transaction(recoverRows); err != nil {
			slog.Error("cannot reconcile provision workers", "error", err)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var orphan bool
	err := s.db.WithContext(ctx).Raw("SELECT EXISTS (SELECT 1 FROM provision_plans WHERE status = 'running' OR bundle_build_status = 'building') OR EXISTS (SELECT 1 FROM provision_schedules WHERE last_status = 'running') OR EXISTS (SELECT 1 FROM upgrade_rollouts WHERE status = 'running')").Scan(&orphan).Error
	if err == nil && !orphan {
		return
	}
	if err == nil {
		var lease *store.Lease
		lease, err = s.coordinator.Claim(ctx, "provision", "", store.DefaultLeaseDuration)
		if errors.Is(err, store.ErrLeaseBusy) {
			return
		}
		if err == nil {
			defer lease.Release(context.Background())
			err = lease.Fenced(s.db.WithContext(ctx), recoverRows)
		}
	}
	if err != nil {
		slog.Error("cannot reconcile provision workers", "error", err)
	}
}

// Caller holds s.mu until the edit transaction and release complete.
func (s *ProvisionService) lockEdit(id string) (func(), error) {
	if s.draining || s.runningID == id || strings.HasPrefix(s.runningID, "rollout:") {
		return nil, errPlanRunning
	}
	if s.coordinator == nil {
		return func() {}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	lease, err := s.coordinator.Claim(ctx, "provision", id, store.DefaultLeaseDuration)
	if errors.Is(err, store.ErrLeaseBusy) {
		return nil, errPlanRunning
	}
	if err != nil {
		return nil, err
	}
	s.lease.Store(lease)
	return func() {
		s.lease.Store(nil)
		_ = lease.Release(context.Background())
	}, nil
}

// Drain prevents a new local deployment and lets the running worker persist
// its final state while it still owns the lease and the database is open.
func (s *ProvisionService) Drain(ctx context.Context) error {
	s.mu.Lock()
	s.draining = true
	done := s.runDone
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
