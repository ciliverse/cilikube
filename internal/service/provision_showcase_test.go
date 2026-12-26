package service

import (
	"testing"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/k8s"
)

func TestSeedShowcaseProvisionIsIdempotent(t *testing.T) {
	t.Setenv("CILIKUBE_SHOWCASE", "1")
	if !k8s.IsShowcase() {
		t.Fatal("showcase flag not set")
	}
	db := openProvisionDB(t)
	svc := NewProvisionService(db, "test-key", nil)

	var hosts int64
	if err := db.Model(&store.ProvisionHost{}).Count(&hosts).Error; err != nil {
		t.Fatal(err)
	}
	if hosts != 4 {
		t.Fatalf("hosts=%d", hosts)
	}
	var plans int64
	if err := db.Model(&store.ProvisionPlan{}).Count(&plans).Error; err != nil {
		t.Fatal(err)
	}
	if plans != 2 {
		t.Fatalf("plans=%d", plans)
	}
	var steps int64
	if err := db.Model(&store.ProvisionStep{}).Where("plan_id = ?", showcasePlanLab).Count(&steps).Error; err != nil {
		t.Fatal(err)
	}
	if steps < 10 {
		t.Fatalf("steps=%d", steps)
	}
	var backups int64
	if err := db.Model(&store.ProvisionBackup{}).Count(&backups).Error; err != nil {
		t.Fatal(err)
	}
	if backups != 1 {
		t.Fatalf("backups=%d", backups)
	}

	svc.seedShowcaseProvision()
	if err := db.Model(&store.ProvisionHost{}).Count(&hosts).Error; err != nil {
		t.Fatal(err)
	}
	if hosts != 4 {
		t.Fatalf("second seed changed hosts to %d", hosts)
	}
}

func TestSeedShowcaseProvisionSkippedOutsideShowcase(t *testing.T) {
	t.Setenv("CILIKUBE_SHOWCASE", "")
	t.Setenv("CILIKUBE_MODE", "")
	db := openProvisionDB(t)
	_ = NewProvisionService(db, "test-key", nil)
	var hosts int64
	if err := db.Model(&store.ProvisionHost{}).Count(&hosts).Error; err != nil {
		t.Fatal(err)
	}
	if hosts != 0 {
		t.Fatalf("hosts=%d outside showcase", hosts)
	}
}
