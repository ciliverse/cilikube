package service

import (
	"bytes"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// postgres.sh makes this socket in a new private directory. Use a separate
// schema per test and two genuinely independent connection pools.
func postgresPair(t *testing.T, tables ...any) (*gorm.DB, *gorm.DB) {
	t.Helper()
	socket := os.Getenv("CILIKUBE_TEST_PG_SOCKET")
	if socket == "" {
		t.Skip("run tests/integration/postgres.sh to test shared PostgreSQL")
	}
	if !regexp.MustCompile(`^/[\w./-]+/pg$`).MatchString(socket) || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(os.Getenv("CILIKUBE_TEST_PG_CONTAINER")) {
		t.Fatal("invalid test socket")
	}
	schema := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	open := func() *gorm.DB {
		db, err := gorm.Open(postgres.Open("host="+socket+" port=5432 user=postgres dbname=postgres sslmode=disable search_path="+schema), &gorm.Config{})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pool.Close() })
		return db
	}
	a := open()
	if err := a.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := a.Exec("DROP SCHEMA " + schema + " CASCADE").Error; err != nil {
			t.Error(err)
		}
	})
	b := open()
	if err := a.AutoMigrate(tables...); err != nil {
		t.Fatal(err)
	}
	return a, b
}

func TestPostgresLeaseAndSharedChallenges(t *testing.T) {
	a, b := postgresPair(t, &store.JobLease{}, &store.Replica{}, &store.ControlRevision{}, &store.AuthChallenge{})
	if err := a.Create(&store.ControlRevision{ID: 1}).Error; err != nil {
		t.Fatal(err)
	}
	left, right := store.NewCoordinator(a), store.NewCoordinator(b)
	ctx := t.Context()
	if err := left.Register(ctx, "test", "tag"); err != nil {
		t.Fatal(err)
	}
	if err := right.Register(ctx, "test", "drift"); !errors.Is(err, store.ErrReplicaConflict) {
		t.Fatal("drift", err)
	}
	if err := right.Register(ctx, "test", "tag"); err != nil {
		t.Fatal(err)
	}
	if err := right.Heartbeat(ctx, "tag", store.ControlRevision{}); err != nil {
		t.Fatal(err)
	}
	if err := right.Retire(ctx); err != nil {
		t.Fatal(err)
	}
	if err := right.Heartbeat(ctx, "tag", store.ControlRevision{}); !errors.Is(err, store.ErrReplicaConflict) {
		t.Fatal("retired", err)
	}
	if !left.Due(ctx, "audit", time.Minute) || right.Due(ctx, "audit", time.Minute) {
		t.Fatal("duplicate maintenance")
	}
	type result struct {
		lease *store.Lease
		err   error
	}
	done := make(chan result, 2)
	for _, c := range []*store.Coordinator{left, right} {
		go func() { l, err := c.Claim(ctx, "shared", "one", time.Minute); done <- result{l, err} }()
	}
	got, miss := <-done, <-done
	if got.lease == nil {
		got, miss = miss, got
	}
	if got.err != nil || !errors.Is(miss.err, store.ErrLeaseBusy) {
		t.Fatal(got.err, miss.err)
	}
	if got.lease.Owner == right.Owner {
		left, right = right, left
	}
	if err := right.Cancel(ctx, "shared", "different"); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatal(err)
	}
	if err := right.Cancel(ctx, "shared", "one"); err != nil {
		t.Fatal(err)
	}
	if canceled, err := got.lease.Renew(ctx); err != nil || !canceled {
		t.Fatal("cancel not delivered", err)
	}
	if err := a.Exec("UPDATE job_leases SET expires_at=clock_timestamp() WHERE name='shared'").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := got.lease.Renew(ctx); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatal("revived expired lease", err)
	}
	fresh, err := right.Claim(ctx, "shared", "two", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err = got.lease.Fenced(a, func(*gorm.DB) error { t.Fatal("stale write"); return nil }); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatal(err)
	}
	if err = got.lease.Release(ctx); err != nil {
		t.Fatal(err)
	}
	if canceled, err := fresh.Renew(ctx); err != nil || canceled {
		t.Fatal("new owner inherited stale cancellation", err)
	}
	if err = fresh.Fenced(b, func(tx *gorm.DB) error { return tx.Exec("SELECT 1").Error }); err != nil {
		t.Fatal(err)
	}
	key := []byte("12345678901234567890123456789012")
	x, y := &store.SharedChallenges{DB: a, Key: key, Domain: "demo"}, &store.SharedChallenges{DB: b, Key: key, Domain: "demo"}
	if err = x.Put("handle", "private-value", time.Minute, 2); err != nil {
		t.Fatal(err)
	}
	var row store.AuthChallenge
	if err = b.First(&row).Error; err != nil || bytes.Contains(row.Value, []byte("private-value")) {
		t.Fatal("encrypted challenge", err)
	}
	consumed := make(chan bool, 2)
	for _, c := range []*store.SharedChallenges{x, y} {
		go func() { var v string; consumed <- c.Take("handle", &v, nil) && v == "private-value" }()
	}
	if (<-consumed) == (<-consumed) {
		t.Fatal("challenge did not have a single winner")
	}
}

func TestPostgresScheduledJobAndTakeover(t *testing.T) {
	a, b := postgresPair(t, &store.JobLease{}, &store.ProvisionHost{}, &store.ProvisionPlan{}, &store.ProvisionStep{}, &store.ProvisionBackup{}, &store.ProvisionSchedule{}, &store.UpgradeRollout{}, &store.RolloutEvent{}, &store.Cluster{}, &store.Environment{})
	node := newFakeCluster()
	one := newTestProvision(t, a, node)
	one.coordinator = store.NewCoordinator(a)
	two := NewCoordinatedProvisionService(b, "test-key", nil, store.NewCoordinator(b))
	two.dial = one.dial
	p := installedPlan(t, one, 0)
	now := time.Date(2026, 12, 20, 17, 55, 0, 0, time.UTC)
	one.now = func() time.Time { return now }
	two.now = one.now
	enabled := true
	if _, err := one.SetSchedule(p.ID, runBackup, ScheduleInput{Enabled: &enabled, Cron: "0 2 * * *"}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(12 * time.Hour)
	done := make(chan error, 2)
	for _, worker := range []*ProvisionService{one, two} {
		go func() { done <- worker.runDueSchedules(t.Context()) }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if err := two.runDueSchedules(t.Context()); err != nil {
		t.Fatal(err)
	}
	backups, err := two.ListBackups(p.ID)
	if err != nil || len(backups) != 1 || backups[0].Status != "succeeded" || node.count("snapshot save") != 1 {
		t.Fatalf("duplicated snapshot or job failure: %+v %v", backups, err)
	}
	lease, err := one.coordinator.Claim(t.Context(), "provision", p.ID, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Model(&store.ProvisionPlan{}).Where("id=?", p.ID).Update("status", "running").Error; err != nil {
		t.Fatal(err)
	}
	simulation := true
	rollout, err := one.CreateRollout(t.Context(), 1, RolloutInput{Name: "orphan", Simulation: &simulation, TargetVersion: "1.36.2", Batches: [][]string{{"sim-lab"}, {"sim-west"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Model(&store.UpgradeRollout{}).Where("id=?", rollout.ID).Updates(map[string]any{"status": "running", "run_id": "old"}).Error; err != nil {
		t.Fatal(err)
	}
	two.recoverOrphans()
	if detail, err := two.GetRollout(t.Context(), rollout.ID, 0); err != nil || detail.Rollout.Status != "running" {
		t.Fatal("active rollout interrupted", err)
	}
	if plan, err := two.GetPlan(p.ID); err != nil || plan.Status != "running" {
		t.Fatal("active owner interrupted", err)
	}
	if err := b.Exec("UPDATE job_leases SET expires_at=clock_timestamp() WHERE token=?", lease.Token).Error; err != nil {
		t.Fatal(err)
	}
	two.recoverOrphans()
	if detail, err := two.GetRollout(t.Context(), rollout.ID, 0); err != nil || detail.Rollout.Status != "paused" || detail.Rollout.Reason != "interrupted" {
		t.Fatal("rollout was not paused", err)
	}
	if plan, err := two.GetPlan(p.ID); err != nil || plan.Status != "failed" {
		t.Fatal("did not mark interrupted", err)
	}
	if node.count("snapshot save") != 1 {
		t.Fatal("replayed remote commands during recovery")
	}
}
