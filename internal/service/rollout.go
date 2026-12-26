package service

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type RolloutDetail struct {
	Rollout store.UpgradeRollout `json:"rollout"`
	Events  []store.RolloutEvent `json:"events"`
	More    bool                 `json:"more"`
}

type RolloutAction struct {
	Revision     int64  `json:"revision"`
	Operation    string `json:"operation"`
	Simulation   *bool  `json:"simulation"`
	Confirmation string `json:"confirmation"`
	Acknowledge  bool   `json:"acknowledge"`
}

func rolloutEvent(tx *gorm.DB, row *store.UpgradeRollout, actor uint, kind, planID string, gate *store.RolloutGate) error {
	event := store.RolloutEvent{RolloutID: row.ID, At: time.Now().UTC(), Actor: actor, Batch: row.Batch, Kind: kind, PlanID: planID, Gate: gate}
	return tx.Create(&event).Error
}

func (s *ProvisionService) CreateRollout(ctx context.Context, actor uint, in RolloutInput) (store.UpgradeRollout, error) {
	var row store.UpgradeRollout
	if err := s.ready(); err != nil {
		return row, err
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		row, err = buildRollout(tx, actor, in)
		if err != nil {
			return err
		}
		if err = tx.Create(&row).Error; err != nil {
			return err
		}
		return rolloutEvent(tx, &row, actor, "created", "", nil)
	})
	return row, err
}

func (s *ProvisionService) ListRollouts(ctx context.Context) ([]store.UpgradeRollout, error) {
	rows := []store.UpgradeRollout{}
	if err := s.ready(); err != nil {
		return rows, err
	}
	// Keep active changes visible even with a busy archive.
	err := s.db.WithContext(ctx).Omit("bindings").Order("CASE WHEN status = 'running' THEN 0 WHEN status IN ('paused','review') THEN 1 ELSE 2 END, updated_at DESC, id DESC").Limit(100).Find(&rows).Error
	return rows, err
}

func (s *ProvisionService) GetRollout(ctx context.Context, id string, before uint) (RolloutDetail, error) {
	out := RolloutDetail{Events: []store.RolloutEvent{}}
	if err := s.ready(); err != nil {
		return out, err
	}
	db := s.db.WithContext(ctx)
	if err := db.Omit("bindings").First(&out.Rollout, "id = ?", id).Error; err != nil {
		return out, err
	}
	q := db.Where("rollout_id = ?", id)
	if before > 0 {
		q = q.Where("id < ?", before)
	}
	if err := q.Order("id DESC").Limit(101).Find(&out.Events).Error; err != nil {
		return out, err
	}
	if len(out.Events) > 100 {
		out.Events = out.Events[:100]
		out.More = true
	}
	return out, nil
}

func checkRolloutAction(row *store.UpgradeRollout, in RolloutAction) (bool, error) {
	if in.Simulation == nil || *in.Simulation != row.Simulation {
		return false, ErrRolloutConfirm
	}
	if row.Revision != in.Revision {
		return false, ErrRolloutChanged
	}
	switch in.Operation {
	case "pause":
		if row.Status != "running" || row.PauseRequested {
			return false, ErrRolloutChanged
		}
		return false, nil
	case "cancel":
		if !slices.Contains([]string{"draft", "review", "paused"}, row.Status) {
			return false, ErrRolloutChanged
		}
		return false, nil
	case "start":
		if row.Status != "draft" {
			return false, ErrRolloutChanged
		}
	case "advance":
		if row.Status != "review" || row.Batch >= row.Batches {
			return false, ErrRolloutChanged
		}
	case "resume":
		if row.Status != "paused" || row.Reason != "requested" {
			return false, ErrRolloutChanged
		}
	case "retry":
		if row.Status != "paused" || row.Reason == "requested" {
			return false, ErrRolloutChanged
		}
	default:
		return false, ErrRolloutInput
	}
	if !row.Simulation && (k8s.IsShowcase() || !in.Acknowledge || in.Confirmation != row.Name+"@"+row.TargetVersion) {
		return false, ErrRolloutConfirm
	}
	return true, nil
}

func (s *ProvisionService) ActOnRollout(ctx context.Context, actor uint, id string, in RolloutAction) error {
	if err := s.ready(); err != nil {
		return err
	}
	if actor == 0 || in.Revision <= 0 {
		return ErrRolloutInput
	}
	var row store.UpgradeRollout
	if err := s.db.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		return err
	}
	launch, err := checkRolloutAction(&row, in)
	if err != nil {
		return err
	}
	expected := row.Status
	changes := map[string]any{"revision": gorm.Expr("revision + 1"), "updated_by": actor}
	var slot context.Context
	var release func()
	switch in.Operation {
	case "pause":
		changes["pause_requested"] = true
	case "cancel":
		changes["status"], changes["reason"] = "cancelled", ""
	default:
		slot, release, err = s.acquire("rollout:" + id)
		if errors.Is(err, errPlanRunning) {
			return ErrRolloutChanged
		}
		if err != nil {
			return err
		}
		if in.Operation == "advance" {
			row.Batch++
		}
		row.Status, row.Reason, row.RunID = "running", "", uuid.NewString()
		changes["batch"], changes["status"], changes["reason"] = row.Batch, row.Status, ""
		changes["run_id"], changes["pause_requested"] = row.RunID, false
	}
	write := func(db *gorm.DB) error {
		return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			result := tx.Model(&store.UpgradeRollout{}).Where("id = ? AND revision = ? AND status = ?", id, in.Revision, expected).Updates(changes)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrRolloutChanged
			}
			return rolloutEvent(tx, &row, actor, in.Operation, "", nil)
		})
	}
	if !launch {
		// A pause from another replica must work while the owner holds the slot.
		return write(s.db)
	}
	if err = s.write(write); err != nil {
		release()
		return err
	}
	task := rolloutRun{service: s, row: &row, actor: actor}
	go func() {
		defer release()
		task.execute(slot)
	}()
	return nil
}

func pauseInterruptedRollouts(db *gorm.DB) error {
	var rows []store.UpgradeRollout
	if err := db.Where("status = ?", "running").Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		if err := finishRollout(db, &row, 0, "paused", "interrupted"); err != nil {
			return err
		}
	}
	return nil
}

func finishRollout(tx *gorm.DB, row *store.UpgradeRollout, actor uint, status, reason string) error {
	q := tx.Model(&store.UpgradeRollout{}).Where("id = ? AND status = ? AND run_id = ?", row.ID, "running", row.RunID).
		Updates(map[string]any{"status": status, "reason": reason, "pause_requested": false, "revision": gorm.Expr("revision + 1"), "run_id": ""})
	if q.Error != nil {
		return q.Error
	}
	if q.RowsAffected != 1 {
		return ErrRolloutChanged
	}
	kind := status
	if reason != "" {
		kind = reason
	}
	return rolloutEvent(tx, row, actor, kind, "", nil)
}
