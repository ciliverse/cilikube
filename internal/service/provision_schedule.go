package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
)

const certSchedule = "certificates"

var scheduleZone = time.FixedZone("UTC+8", 8*60*60)
var scheduleParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

type ScheduleInput struct {
	Enabled         *bool  `json:"enabled" binding:"required"`
	Cron            string `json:"cron"`
	RenewBeforeDays int    `json:"renew_before_days"`
}

func defaultSchedules(id string) []store.ProvisionSchedule {
	return []store.ProvisionSchedule{
		{PlanID: id, Kind: runBackup, Cron: "0 2 * * *"},
		{PlanID: id, Kind: certSchedule, Cron: "0 3 * * *", RenewBeforeDays: 30},
	}
}

func nextSchedule(expr string, now time.Time) (time.Time, error) {
	if len(expr) > 128 || len(strings.Fields(expr)) != 5 || strings.Contains(expr, "=") {
		return time.Time{}, errors.New("enter a five-field cron expression (minute hour day month weekday)")
	}
	schedule, err := scheduleParser.Parse(expr)
	if err != nil {
		return time.Time{}, err
	}
	next := schedule.Next(now.In(scheduleZone))
	if next.IsZero() {
		return next, errors.New("schedule has no upcoming execution")
	}
	return next.UTC(), nil
}

func (s *ProvisionService) Schedules(id string) ([]store.ProvisionSchedule, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	var plan store.ProvisionPlan
	if err := s.db.Select("id").First(&plan, "id = ?", id).Error; err != nil {
		return nil, err
	}
	result := defaultSchedules(id)
	var saved []store.ProvisionSchedule
	if err := s.db.Where("plan_id = ?", id).Find(&saved).Error; err != nil {
		return nil, err
	}
	for i, policy := range result {
		for _, row := range saved {
			if row.Kind == policy.Kind {
				result[i] = row
			}
		}
	}
	return result, nil
}

func (s *ProvisionService) SetSchedule(id, kind string, in ScheduleInput) (*store.ProvisionSchedule, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if in.Enabled == nil || (kind != runBackup && kind != certSchedule) {
		return nil, errors.New("invalid maintenance policy")
	}
	if kind == certSchedule && (in.RenewBeforeDays < 1 || in.RenewBeforeDays > 180) {
		return nil, errors.New("renewal threshold must be 1–180 days")
	}
	expr := strings.TrimSpace(in.Cron)
	next, err := nextSchedule(expr, s.clock())
	if err != nil {
		return nil, err
	}
	if *in.Enabled {
		s.mu.Lock()
		defer s.mu.Unlock()
		release, err := s.lockEdit(id)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	row := store.ProvisionSchedule{PlanID: id, Kind: kind}
	err = s.write(func(db *gorm.DB) error {
		return db.Transaction(func(tx *gorm.DB) error {
			var plan store.ProvisionPlan
			if err := tx.First(&plan, "id = ?", id).Error; err != nil {
				return err
			}
			if *in.Enabled {
				if err := clusterAvailable(plan); err != nil {
					return err
				}
			}
			err := tx.Where("plan_id = ? AND kind = ?", id, kind).Take(&row).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			// Re-saving a policy preserves an execution that is already due.
			if *in.Enabled && (!row.Enabled || row.Cron != expr || row.NextRun == nil) {
				row.NextRun = &next
			}
			if !*in.Enabled {
				row.NextRun = nil
			}
			row.Enabled, row.Cron = *in.Enabled, expr
			if kind == certSchedule {
				row.RenewBeforeDays = in.RenewBeforeDays
			}
			return tx.Save(&row).Error
		})
	})
	return &row, err
}

func (s *ProvisionService) disableSchedules(id string) error {
	return s.write(func(db *gorm.DB) error {
		return db.Model(&store.ProvisionSchedule{}).Where("plan_id = ?", id).Updates(map[string]any{"enabled": false, "next_run": nil}).Error
	})
}

// RunSchedules shares the single deployment slot with interactive operations. It
// never replaces a deployment's steps or changes its status to record maintenance.
func (s *ProvisionService) RunSchedules(ctx context.Context) {
	if s.ready() != nil {
		return
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if s.coordinator != nil {
			s.recoverOrphans()
		}
		if err := s.runDueSchedules(ctx); err != nil {
			slog.Error("cluster maintenance scheduler", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *ProvisionService) runDueSchedules(ctx context.Context) error {
	var due []store.ProvisionSchedule
	if err := s.db.Where("enabled = ? AND next_run <= ?", true, s.clock().UTC()).Order("next_run, plan_id, kind").Find(&due).Error; err != nil {
		return err
	}
	for _, row := range due {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.runSchedule(ctx, row); err != nil {
			return err
		}
	}
	return nil
}

func (s *ProvisionService) runSchedule(parent context.Context, row store.ProvisionSchedule) error {
	slot, release, err := s.acquire(row.PlanID)
	// Leave the due time in place while a user operation owns the slot.
	if errors.Is(err, errPlanRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(slot, 45*time.Minute)
	defer cancel()
	stop := context.AfterFunc(parent, cancel)
	defer stop()
	now := s.clock().UTC()
	next, err := nextSchedule(row.Cron, now)
	if err != nil {
		return err
	}
	// Claim this exact schedule before SSH. A disabled or edited policy can be present in the earlier scan.
	var claimed bool
	err = s.write(func(db *gorm.DB) error {
		res := db.Model(&store.ProvisionSchedule{}).Where("plan_id = ? AND kind = ? AND enabled = ? AND next_run = ? AND cron = ? AND renew_before_days = ?",
			row.PlanID, row.Kind, true, row.NextRun, row.Cron, row.RenewBeforeDays).Updates(map[string]any{
			"last_status": "running", "message": "", "last_run": now, "next_run": next,
		})
		claimed = res.RowsAffected == 1
		return res.Error
	})
	if err != nil || !claimed {
		return err
	}
	status, message := s.executeSchedule(ctx, row, now)
	return s.write(func(db *gorm.DB) error {
		return db.Model(&store.ProvisionSchedule{}).Where("plan_id = ? AND kind = ?", row.PlanID, row.Kind).
			Updates(map[string]any{"last_status": status, "message": trimText(redactSecrets(message), 3000)}).Error
	})
}

func (s *ProvisionService) executeSchedule(ctx context.Context, row store.ProvisionSchedule, now time.Time) (status, message string) {
	var plan store.ProvisionPlan
	if err := s.db.First(&plan, "id = ?", row.PlanID).Error; err != nil {
		return stepFailed, err.Error()
	}
	if err := clusterAvailable(plan); err != nil {
		return "skipped", err.Error()
	}
	if err := noPendingUpgrade(plan); err != nil {
		return "skipped", err.Error()
	}
	if row.Kind == certSchedule && now.Sub(*row.NextRun) >= 5*time.Minute {
		// The oldest outstanding occurrence may be stale while a newer one is in its window.
		recent, err := nextSchedule(row.Cron, now.Add(-5*time.Minute))
		if err != nil {
			return stepFailed, err.Error()
		}
		if recent.After(now) {
			return "skipped", "Missed the certificate maintenance window"
		}
	}
	cps, err := s.loadHosts(decodeIDs(plan.ControlPlaneIDs))
	if err != nil {
		return stepFailed, err.Error()
	}
	if len(cps) == 0 {
		return stepFailed, "Plan has no control plane"
	}
	if row.Kind == runBackup {
		run, err := s.backupRun(&plan, cps, true)
		if err != nil {
			return stepFailed, err.Error()
		}
		run.ctx = ctx
		if err := run.backupEtcd(io.Discard); err != nil {
			return stepFailed, err.Error()
		}
		return stepSucceeded, run.backupName
	}
	run := provisionRun{s: s, ctx: ctx, plan: &plan, cps: cps, spec: specForHosts(&plan, cps)}
	result, err := run.maintainCertificates(row.RenewBeforeDays)
	if err != nil {
		return stepFailed, err.Error()
	}
	return stepSucceeded, result
}
