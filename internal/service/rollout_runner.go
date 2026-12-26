package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"gorm.io/gorm"
)

type rolloutRun struct {
	service *ProvisionService
	row     *store.UpgradeRollout
	actor   uint
}

func (g *rolloutRun) execute(ctx context.Context) {
	status, reason := "paused", "interrupted"
	defer func() {
		if recover() != nil || ctx.Err() != nil {
			status, reason = "paused", "interrupted"
		}
		err := g.service.write(func(db *gorm.DB) error {
			return db.Transaction(func(tx *gorm.DB) error { return finishRollout(tx, g.row, g.actor, status, reason) })
		})
		if err != nil {
			slog.Warn("rollout completion could not be committed", "id", g.row.ID, "error", err)
		}
	}()
	if stop := g.runBatch(ctx); stop != "" {
		reason = stop
		return
	}
	if g.row.Batch == g.row.Batches {
		status = "succeeded"
	} else {
		status = "review"
	}
	reason = ""
}

// A pause is durable and cooperative. It takes effect at the next safe
// boundary. Do not terminate kubeadm halfway through a node change.
func (g *rolloutRun) checkpoint(ctx context.Context) string {
	if ctx.Err() != nil {
		return "interrupted"
	}
	var state store.UpgradeRollout
	q := g.service.db.WithContext(ctx).Select("pause_requested").
		Where("id = ? AND status = ? AND run_id = ?", g.row.ID, "running", g.row.RunID).Take(&state)
	if q.Error != nil {
		return "interrupted"
	}
	if state.PauseRequested {
		return "requested"
	}
	return ""
}

func (g *rolloutRun) save(index int, kind string, gate *store.RolloutGate) string {
	row := g.row
	data, err := json.Marshal(row.Targets)
	if err != nil {
		return "interrupted"
	}
	err = g.service.write(func(db *gorm.DB) error {
		return db.Transaction(func(tx *gorm.DB) error {
			q := tx.Model(&store.UpgradeRollout{}).Where("id = ? AND status = ? AND run_id = ?", row.ID, "running", row.RunID)
			// Linearize the last safe pause point with dispatch itself.
			if kind == "dispatch" {
				q = q.Where("pause_requested = ?", false)
			}
			result := q.Update("targets", string(data))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrRolloutChanged
			}
			return rolloutEvent(tx, row, g.actor, kind, row.Targets[index].PlanID, gate)
		})
	})
	if errors.Is(err, ErrRolloutChanged) && kind == "dispatch" {
		return "requested"
	}
	if err != nil {
		return "interrupted"
	}
	return ""
}

func (g *rolloutRun) fail(index int, reason string, gate *store.RolloutGate) string {
	g.row.Targets[index].Status = "failed"
	if stop := g.save(index, "blocked", gate); stop != "" {
		return stop
	}
	return reason
}

func (g *rolloutRun) runBatch(ctx context.Context) string {
	r := g.row
	if len(r.Targets) < 2 || len(r.Targets) != len(r.Bindings) || r.Batch < 1 || r.Batch > r.Batches {
		return "drift"
	}
	// Recheck the last known-good clusters even when an approval sat in
	// review for days. A retry after a health failure never repeats kubeadm.
	for i := range r.Targets {
		t := &r.Targets[i]
		if t.Batch > r.Batch {
			continue
		}
		if t.Batch < r.Batch && !t.Upgraded {
			return "drift"
		}
		if stop := g.checkpoint(ctx); stop != "" {
			return stop
		}
		src, err := g.service.boundSource(ctx, r, i)
		if err != nil {
			return g.fail(i, "drift", nil)
		}
		if t.Status == "healthy" {
			gate := g.sample(ctx, i, src, "recheck")
			if len(gate.Blocked) > 0 {
				t.Health = &gate
				return g.fail(i, "health", &gate)
			}
			if stop := g.save(i, "recheck", &gate); stop != "" {
				return stop
			}
			continue
		}
		t.Attempts++
		if !r.Simulation && t.Dispatched && src.Version == r.TargetVersion {
			t.Upgraded = true
		}
		if !t.Upgraded {
			if stop := g.upgrade(ctx, i, src); stop != "" {
				return stop
			}
		}
		if stop := g.observe(ctx, i); stop != "" {
			return stop
		}
	}
	return g.checkpoint(ctx)
}

func (g *rolloutRun) upgrade(ctx context.Context, index int, src rolloutSource) string {
	r := g.row
	t := &r.Targets[index]
	t.Status = "checking"
	if stop := g.save(index, "checking", nil); stop != "" {
		return stop
	}
	gate := g.sample(ctx, index, src, "preflight")
	t.Preflight = &gate
	if len(gate.Blocked) > 0 {
		return g.fail(index, "preflight", &gate)
	}
	if stop := g.save(index, "preflight", &gate); stop != "" {
		return stop
	}
	if stop := g.checkpoint(ctx); stop != "" {
		return stop
	}
	current, err := g.service.boundSource(ctx, r, index)
	if err != nil || current.Version != src.Version || current.plan.TargetVersion != src.plan.TargetVersion {
		return g.fail(index, "drift", nil)
	}
	t.Status, t.Dispatched = "upgrading", true
	if stop := g.save(index, "dispatch", nil); stop != "" {
		return stop
	}
	if r.Simulation {
		if index == 0 && t.Attempts == 1 && r.Scenario == "upgrade" {
			return g.fail(index, "upgrade", nil)
		}
	} else if g.service.launchUpgrade(current.plan, r.TargetVersion, ctx) != nil {
		return g.fail(index, "upgrade", nil)
	}
	t.Upgraded = true
	return g.save(index, "upgraded", nil)
}

func (g *rolloutRun) observe(ctx context.Context, index int) string {
	r := g.row
	t := &r.Targets[index]
	t.Status, t.Health = "observing", nil
	if stop := g.save(index, "observing", nil); stop != "" {
		return stop
	}
	window := time.Duration(r.StableSeconds) * time.Second
	interval := min(30*time.Second, window/3)
	if r.Simulation {
		window, interval = 800*time.Millisecond, 400*time.Millisecond
	}
	var since time.Time
	for samples := 1; ; samples++ {
		if stop := g.checkpoint(ctx); stop != "" {
			return stop
		}
		src, err := g.service.boundSource(ctx, r, index)
		if err != nil {
			return g.fail(index, "drift", nil)
		}
		gate := g.sample(ctx, index, src, "health")
		gate.Samples = samples
		t.Health = &gate
		if len(gate.Blocked) > 0 {
			return g.fail(index, "health", &gate)
		}
		if since.IsZero() {
			since = time.Now()
		}
		if samples >= 3 && time.Since(since) >= window {
			t.Status = "healthy"
			return g.save(index, "healthy", &gate)
		}
		if stop := g.save(index, "sample", &gate); stop != "" {
			return stop
		}
		// Check pause promptly without shortening the stability window.
		deadline := time.Now().Add(min(interval, max(time.Second, time.Until(since.Add(window)))))
		for time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				return "interrupted"
			case <-time.After(min(2*time.Second, time.Until(deadline))):
				if stop := g.checkpoint(ctx); stop != "" {
					return stop
				}
			}
		}
	}
}
