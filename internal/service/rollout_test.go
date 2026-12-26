package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func waitRollout(t *testing.T, svc *ProvisionService, id string) RolloutDetail {
	t.Helper()
	svc.mu.Lock()
	done := svc.runDone
	svc.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(6 * time.Second):
			t.Fatal("rollout timeout")
		}
	}
	detail, err := svc.GetRollout(t.Context(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	return detail
}

func TestRolloutSimulationAndRecovery(t *testing.T) {
	db := openProvisionDB(t)
	svc := NewProvisionService(db, "test-key", nil)
	sim := true
	in := RolloutInput{Name: "Change", TargetVersion: "1.36.2", Simulation: &sim, Batches: [][]string{{"sim-lab"}, {"sim-east"}}, Scenario: "health"}
	row, err := svc.CreateRollout(t.Context(), 3, in)
	if err != nil {
		t.Fatal(err)
	}
	act := func(operation string) error {
		return svc.ActOnRollout(t.Context(), 4, row.ID, RolloutAction{Revision: row.Revision, Operation: operation, Simulation: &sim})
	}
	if err = act("advance"); !errors.Is(err, ErrRolloutChanged) {
		t.Fatal(err)
	}
	if err = act("start"); err != nil {
		t.Fatal(err)
	}
	detail := waitRollout(t, svc, row.ID)
	if err = act("start"); !errors.Is(err, ErrRolloutChanged) {
		t.Fatal(err)
	}
	row = detail.Rollout
	if row.Status != "paused" || row.Reason != "health" || !row.Targets[0].Upgraded || row.Targets[1].Attempts > 0 || row.Targets[0].Health.Score != 55 {
		t.Fatalf("health failure: %+v", row)
	}
	if err = act("retry"); err != nil {
		t.Fatal(err)
	}
	detail = waitRollout(t, svc, row.ID)
	row = detail.Rollout
	dispatches := 0
	for _, e := range detail.Events {
		if e.Kind == "dispatch" {
			dispatches++
		}
	}
	if row.Status != "review" || row.Targets[0].Health.Samples < 3 || row.Targets[1].Attempts > 0 || dispatches != 1 {
		t.Fatalf("review: %+v, dispatches %d", row, dispatches)
	}
	if err = act("advance"); err != nil {
		t.Fatal(err)
	}
	row = waitRollout(t, svc, row.ID).Rollout
	if row.Status != "succeeded" || row.Batch != 2 || row.Targets[1].Status != "healthy" {
		t.Fatal(row)
	}
	if err = act("retry"); !errors.Is(err, ErrRolloutChanged) {
		t.Fatal(err)
	}

	if err = db.Model(&store.UpgradeRollout{}).Where("id=?", row.ID).Updates(map[string]any{"status": "running", "run_id": "lost"}).Error; err != nil {
		t.Fatal(err)
	}
	after := NewProvisionService(db, "test-key", nil)
	detail = waitRollout(t, after, row.ID)
	if detail.Rollout.Status != "paused" || detail.Rollout.Reason != "interrupted" || detail.Rollout.Revision != row.Revision+1 || detail.Events[0].Kind != "interrupted" || !detail.Rollout.Targets[1].Upgraded {
		t.Fatal(detail)
	}
}

func TestRolloutManagedEngineAndDrift(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	first := installedPlan(t, svc, 0)
	second := createTestPlanNamed(t, svc, "prod")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Model(&store.ProvisionPlan{}).Where("id=?", second.ID).Updates(map[string]any{"status": "succeeded", "attempt": 1, "cluster_id": "cluster-2", "kubernetes_version": "1.32.2"}).Error)
	must(db.Model(&store.ProvisionHost{}).Where("id=?", second.ControlPlaneIDs[0]).Update("host_key_fingerprint", "SHA256:prod").Error)
	for _, c := range []store.Cluster{
		{ID: "cluster-1", Name: "Lab", Environment: "test"},
		{ID: "cluster-2", Name: "East", Environment: "production"},
		{ID: "external", Name: "Imported", Environment: "development"},
	} {
		c.KubeconfigData, c.Provider = []byte("private-config"), "kubeadm"
		must(db.Create(&c).Error)
	}
	inventory, err := svc.RolloutCandidates(t.Context(), false)
	must(err)
	if inventory.Excluded != 1 || len(inventory.Candidates) != 2 {
		t.Fatal(inventory)
	}
	sim := false
	in := RolloutInput{Name: "Live fixture", Simulation: &sim, TargetVersion: "1.33.1", Batches: [][]string{{first.ID}, {second.ID}}}
	env := store.Environment{ID: "mixed", Name: "mixed", ClusterID: "cluster-1", Namespace: "payments", Purpose: "production"}
	must(db.Create(&env).Error)
	if _, err := svc.CreateRollout(t.Context(), 1, in); !errors.Is(err, ErrRolloutScope) {
		t.Fatal(err)
	}
	must(db.Delete(&env).Error)
	row, err := svc.CreateRollout(t.Context(), 1, in)
	must(err)
	encoded, err := json.Marshal(row)
	must(err)
	if strings.Contains(string(encoded), "private-config") || strings.Contains(string(encoded), row.Bindings[0]) || strings.Contains(string(encoded), "s3cret") {
		t.Fatal("leaked source data")
	}
	action := RolloutAction{Operation: "start", Revision: 1, Simulation: &sim}
	if err = svc.ActOnRollout(t.Context(), 1, row.ID, action); !errors.Is(err, ErrRolloutConfirm) {
		t.Fatal(err)
	}
	action.Acknowledge, action.Confirmation = true, row.Name+"@"+row.TargetVersion
	node.wide = "NAME STATUS ROLES AGE VERSION INTERNAL-IP\nnode-192.0.2.10 Ready control-plane 10m v1.32.2 192.0.2.10\n"
	svc.rolloutProbe = func(_ context.Context, src rolloutSource, target, phase string) (store.RolloutGate, string) {
		now := time.Now()
		gate := store.RolloutGate{BackupAt: &now, Score: 100, Coverage: 100, Nodes: 1, Version: src.Version}
		if phase != "preflight" {
			gate.Blocked = []string{"nodes"}
		}
		return gate, "original"
	}
	must(svc.ActOnRollout(t.Context(), 1, row.ID, action))
	row = waitRollout(t, svc, row.ID).Rollout
	plan, err := svc.GetPlan(first.ID)
	must(err)
	if row.Reason != "health" || !row.Targets[0].Upgraded || plan.KubernetesVersion != in.TargetVersion || node.count("kubeadm upgrade apply") != 1 {
		t.Fatalf("managed dispatch: %+v, %s, calls=%d", row, plan.Log, node.count("kubeadm upgrade apply"))
	}
	action.Operation, action.Revision = "retry", row.Revision
	svc.rolloutProbe = func(_ context.Context, src rolloutSource, target, phase string) (store.RolloutGate, string) {
		return store.RolloutGate{Version: target, Score: 100, Coverage: 100, Nodes: 1}, "replaced"
	}
	must(svc.ActOnRollout(t.Context(), 1, row.ID, action))
	row = waitRollout(t, svc, row.ID).Rollout
	if row.Reason != "health" || row.Targets[0].Health.Blocked[0] != "identity" || node.count("kubeadm upgrade apply") != 1 {
		t.Fatal(row)
	}
	must(db.Model(&store.ProvisionHost{}).Where("id=?", first.ControlPlaneIDs[0]).Update("host_key_fingerprint", "changed").Error)
	action.Revision = row.Revision
	must(svc.ActOnRollout(t.Context(), 1, row.ID, action))
	row = waitRollout(t, svc, row.ID).Rollout
	if row.Reason != "drift" || row.Targets[1].Attempts != 0 {
		t.Fatal(row)
	}
}

func TestRolloutGateRequiresNodeAndControlPlaneEvidence(t *testing.T) {
	score := 100
	r := Inspection{Score: &score, Coverage: 100, Current: "v1.32.2"}
	for _, key := range []string{"nodes", "skew", "pdb", "pods", "capacity", "addons", "certificate", "compatibility"} {
		r.Checks = append(r.Checks, InspectionCheck{Key: key, State: "pass", Total: 1})
	}
	if gate := evaluateInspection(r, true); len(gate.Blocked) > 0 {
		t.Fatal(gate)
	}
	r.Checks[7].State = "unknown"
	if gate := evaluateInspection(r, true); len(gate.Blocked) != 1 || gate.Blocked[0] != "compatibility" {
		t.Fatal(gate)
	}
	src := rolloutSource{RolloutCandidate: RolloutCandidate{Version: "1.32.2"}, hosts: []store.ProvisionHost{{ID: "1", Address: "192.0.2.10", Hostname: "a"}}}
	nodes := &corev1.NodeList{Items: []corev1.Node{{ObjectMeta: metav1.ObjectMeta{Name: "a"}, Status: corev1.NodeStatus{NodeInfo: corev1.NodeSystemInfo{KubeletVersion: "v1.32.2"}}}}}
	if !matchRolloutNodes(nodes, src, "1.33.1", "preflight") || matchRolloutNodes(nodes, src, "1.33.1", "health") {
		t.Fatal("wrong version guard")
	}
	nodes.Items[0].Name = "b"
	if matchRolloutNodes(nodes, src, "1.33.1", "preflight") {
		t.Fatal("unknown node accepted")
	}
	nodes.Items[0].Name = "a"
	nodes.Continue = "more"
	if matchRolloutNodes(nodes, src, "1.33.1", "preflight") {
		t.Fatal("truncated nodes accepted")
	}
}

func TestRolloutBackupBoundToSourceAndControlPlane(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	plan := installedPlan(t, svc, 0)
	var host store.ProvisionHost
	if err := db.First(&host, "id=?", plan.ControlPlaneIDs[0]).Error; err != nil {
		t.Fatal(err)
	}
	src := rolloutSource{RolloutCandidate: RolloutCandidate{PlanID: plan.ID, Version: plan.KubernetesVersion}, hosts: []store.ProvisionHost{host}}
	now := time.Now().UTC()
	svc.now = func() time.Time { return now }
	b := store.ProvisionBackup{ID: "backup", PlanID: plan.ID, HostID: host.ID, CreatedAt: now.Add(-time.Hour), SizeBytes: 4096, KubernetesVersion: plan.KubernetesVersion,
		SHA256: strings.Repeat("ab", 32), RemotePath: "/var/lib/cilikube/backups/etcd-20261225-221200.db", Status: "succeeded"}
	if err := db.Create(&b).Error; err != nil {
		t.Fatal(err)
	}
	const marker = "get namespace kube-system"
	node.replies[marker] = "system-uid\n"
	if svc.checkedSnapshot(t.Context(), src, "system-uid") == nil || node.index(marker, "sha256sum", b.SHA256, b.RemotePath, "4096") < 0 {
		t.Fatal("valid backup not checked")
	}
	if svc.checkedSnapshot(t.Context(), src, "other") != nil {
		t.Fatal("wrong cluster accepted")
	}
	for _, change := range []map[string]any{
		{"created_at": now.Add(-25 * time.Hour)}, {"created_at": now.Add(time.Minute)}, {"host_id": "other"},
		{"plan_id": "other"}, {"kubernetes_version": "1.29.1"}, {"status": "failed"}, {"remote_path": "/tmp/other"},
		{"sha256": "unknown"}, {"size_bytes": 0},
	} {
		if err := db.Model(&store.ProvisionBackup{}).Where("id=?", b.ID).Updates(change).Error; err != nil {
			t.Fatal(err)
		}
		if svc.checkedSnapshot(t.Context(), src, "system-uid") != nil {
			t.Fatalf("accepted mismatched backup: %+v", change)
		}
		if err := db.Save(&b).Error; err != nil {
			t.Fatal(err)
		}
	}
	if node.count(marker) != 2 {
		t.Fatal("invalid backup was queried on host")
	}
}
