package k8s

import (
	"github.com/ciliverse/cilikube/internal/store"
	"testing"
)

func TestProductionTarget(t *testing.T) {
	db := store.NewMemoryStore()
	if err := db.CreateEnvironment(&store.Environment{ID: "one", Name: "prod", Purpose: "prod", ClusterID: "mixed", Namespace: "shop"}); err != nil {
		t.Fatal(err)
	}
	cm := &ClusterManager{store: db, statusCache: map[string]ClusterInfoResponse{"mixed": {}, "test": {}, "prod": {Environment: "Production"}}}
	for _, tt := range []struct {
		id, ns string
		prod   bool
	}{{"mixed", "shop", true}, {"mixed", "other", false}, {"test", "shop", false}, {"prod", "other", true}} {
		if got, err := cm.ProductionTarget(tt.id, tt.ns); err != nil || got != tt.prod {
			t.Fatalf("policy %+v: %v %v", tt, got, err)
		}
	}
	if _, err := cm.ProductionTarget("missing", "shop"); err == nil {
		t.Fatal("missing cluster did not fail closed")
	}
}
