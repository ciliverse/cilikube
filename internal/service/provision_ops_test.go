package service

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
)

func stepKeys(d *PlanDetail) string {
	keys := make([]string, 0, len(d.Steps))
	for _, s := range d.Steps {
		keys = append(keys, s.Key)
	}
	return strings.Join(keys, ",")
}

// tickingClock returns times one second apart so backup names never collide.
func tickingClock() func() time.Time {
	var mu sync.Mutex
	t := time.Date(2026, 11, 30, 15, 30, 0, 0, time.Local)
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		t = t.Add(time.Second)
		return t
	}
}

func installedPlan(t *testing.T, svc *ProvisionService, workers int) *PlanView {
	t.Helper()
	svc.importKubeconfig = func(string, string) (string, error) { return "cluster-1", nil }
	plan := createTestPlan(t, svc, workers)
	if err := svc.Start(plan.ID, ""); err != nil {
		t.Fatal(err)
	}
	if done := waitPlan(t, svc, plan.ID); done.Status != "succeeded" {
		t.Fatalf("install status=%s log=%s", done.Status, done.Log)
	}
	return plan
}

// createHAPlan creates three control planes, one worker, and a draft HA plan behind an external endpoint.
func createHAPlan(t *testing.T, svc *ProvisionService) (*PlanView, []string, string) {
	t.Helper()
	var cpIDs []string
	for i, addr := range []string{"192.0.2.10", "192.0.2.11", "192.0.2.12"} {
		h, err := svc.CreateHost(HostInput{Name: "cp" + string(rune('1'+i)), Address: addr, User: "root", AuthKind: "password", Secret: "s3cret"})
		if err != nil {
			t.Fatal(err)
		}
		cpIDs = append(cpIDs, h.ID)
	}
	wk, err := svc.CreateHost(HostInput{Name: "wk", Address: "192.0.2.21", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := svc.CreatePlan(PlanInput{
		Name: "ha", KubernetesVersion: "1.32.2", Topology: "ha", EndpointMode: "external", ControlPlaneEndpoint: "192.0.2.40",
		ControlPlaneHostIDs: cpIDs, WorkerHostIDs: []string{wk.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	return plan, cpIDs, wk.ID
}

func TestUpgradeVersionRules(t *testing.T) {
	for _, tc := range []struct {
		target string
		ok     bool
		msg    string
	}{
		{"1.31.9", false, "not newer"},
		{"1.32.2", false, "not newer"},
		{"1.32.1", false, "not newer"},
		{"1.34.0", false, "one minor version"},
		{"1.35.1", false, "one minor version"},
		{"1.32.3", true, ""},
		{"1.33.0", true, ""},
		{"v1.33.4", true, ""},
		{"1.33", false, "look like"},
	} {
		err := validateUpgradeVersion("1.32.2", strings.TrimPrefix(tc.target, "v"))
		if tc.ok && err != nil {
			t.Fatalf("%s: %v", tc.target, err)
		}
		if !tc.ok && (err == nil || !strings.Contains(err.Error(), tc.msg)) {
			t.Fatalf("%s: err=%v want %q", tc.target, err, tc.msg)
		}
	}
	base := store.ProvisionPlan{KubernetesVersion: "1.32.2", Status: "draft"}
	if _, _, err := upgradeRequest(base, "1.33.0", false); err == nil || !strings.Contains(err.Error(), "succeeded") {
		t.Fatalf("draft err=%v", err)
	}
	base.Status = "succeeded"
	if target, resume, err := upgradeRequest(base, "v1.33.0", false); err != nil || resume || target != "1.33.0" {
		t.Fatalf("target=%s resume=%v err=%v", target, resume, err)
	}
	base.Status, base.TargetVersion = "failed", "1.33.0"
	if _, _, err := upgradeRequest(base, "1.33.1", false); err == nil || !strings.Contains(err.Error(), "1.33.0") {
		t.Fatalf("other version during a pending upgrade err=%v", err)
	}
	if _, resume, err := upgradeRequest(base, "1.33.0", false); err != nil || !resume {
		t.Fatalf("same version should resume: resume=%v err=%v", resume, err)
	}
	if target, resume, err := upgradeRequest(base, "1.33.1", true); err != nil || resume || target != "1.33.1" {
		t.Fatalf("another version before any node changed should start over: target=%s resume=%v err=%v", target, resume, err)
	}
	if _, _, err := upgradeRequest(base, "1.35.0", true); err == nil || !strings.Contains(err.Error(), "one minor") {
		t.Fatalf("starting over still applies the skew rule: err=%v", err)
	}
}

func TestUpgradeSingleNodeSkipsDrain(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	plan := installedPlan(t, svc, 0)
	node.wide = "NAME STATUS ROLES AGE VERSION INTERNAL-IP\nnode-192.0.2.10 Ready control-plane 10m v1.32.2 192.0.2.10\n"

	if err := svc.StartUpgrade(plan.ID, "1.34.0"); err == nil {
		t.Fatal("a two minor jump must be refused")
	}
	if err := svc.StartUpgrade(plan.ID, "1.33.1"); err != nil {
		t.Fatal(err)
	}
	done := waitPlan(t, svc, plan.ID)
	if done.Status != "succeeded" || done.KubernetesVersion != "1.33.1" || done.TargetVersion != "" {
		t.Fatalf("status=%s version=%s target=%s log=%s", done.Status, done.KubernetesVersion, done.TargetVersion, done.Log)
	}
	if got, want := stepKeys(done), "upgrade-plan,upgrade-cp:"+plan.ControlPlaneIDs[0]+",verify"; got != want {
		t.Fatalf("steps=%s\nwant  %s", got, want)
	}
	for marker, want := range map[string]int{
		"kubeadm upgrade plan v1.33.1":                1,
		"kubeadm upgrade apply -y v1.33.1":            1,
		"kubeadm upgrade node":                        0,
		"kubectl drain":                               0,
		"kubectl uncordon":                            0,
		"'kubelet=1.33.1-*' 'kubectl=1.33.1-*'":       1,
		"==> kubernetes package repository v1.33":     3,
		"apt-mark hold kubeadm":                       2,
		"--disableexcludes=kubernetes kubeadm-1.33.1": 2,
		"WANT=1": 2, // install verify and upgrade verify
	} {
		if got := node.count(marker); got != want {
			t.Fatalf("%q ran %d times, want %d", marker, got, want)
		}
	}
	if err := svc.StartUpgrade(plan.ID, "1.33.1"); err == nil || !strings.Contains(err.Error(), "not newer") {
		t.Fatalf("same version after success err=%v", err)
	}
}

func TestUpgradeTo135RefusesCgroupV1Nodes(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	plan := installedPlan(t, svc, 0)
	if err := db.Model(&store.ProvisionPlan{}).Where("id = ?", plan.ID).Update("kubernetes_version", "1.34.13").Error; err != nil {
		t.Fatal(err)
	}
	node.wide = "NAME STATUS ROLES AGE VERSION INTERNAL-IP\nnode-192.0.2.10 Ready control-plane 10m v1.34.13 192.0.2.10\n"
	node.replies["stat -fc %T /sys/fs/cgroup"] = "cgroup=v1\n"

	if err := svc.StartUpgrade(plan.ID, "1.35.11"); err != nil {
		t.Fatal(err)
	}
	done := waitPlan(t, svc, plan.ID)
	if done.Status != "failed" || done.TargetVersion != "1.35.11" || !strings.Contains(done.Log, "cgroup v1") {
		t.Fatalf("status=%s target=%s log=%s", done.Status, done.TargetVersion, done.Log)
	}
	if got := node.count("kubeadm upgrade plan"); got != 0 {
		t.Fatalf("kubeadm upgrade plan ran %d times on a cgroup v1 node", got)
	}

	node.mu.Lock()
	node.replies["stat -fc %T /sys/fs/cgroup"] = "cgroup=v2\n"
	node.mu.Unlock()
	if err := svc.StartUpgrade(plan.ID, "1.35.11"); err != nil {
		t.Fatal(err)
	}
	if done = waitPlan(t, svc, plan.ID); done.Status != "succeeded" || done.KubernetesVersion != "1.35.11" {
		t.Fatalf("status=%s version=%s log=%s", done.Status, done.KubernetesVersion, done.Log)
	}
}

func TestUpgradeStoppedBeforeNodesCanChangeTargetOrBeAbandoned(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	plan := installedPlan(t, svc, 0)
	if err := svc.AbandonUpgrade(plan.ID); err == nil || !strings.Contains(err.Error(), "no unfinished upgrade") {
		t.Fatalf("abandon without an upgrade err=%v", err)
	}
	node.wide = "NAME STATUS ROLES AGE VERSION INTERNAL-IP\nnode-192.0.2.10 Ready control-plane 10m v1.32.2 192.0.2.10\n"
	node.failOnce("kubeadm upgrade plan")
	if err := svc.StartUpgrade(plan.ID, "1.33.9"); err != nil {
		t.Fatal(err)
	}
	if done := waitPlan(t, svc, plan.ID); done.Status != "failed" || done.TargetVersion != "1.33.9" {
		t.Fatalf("status=%s target=%s", done.Status, done.TargetVersion)
	}

	if err := svc.AbandonUpgrade(plan.ID); err != nil {
		t.Fatal(err)
	}
	back, err := svc.GetPlan(plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if back.Status != "succeeded" || back.TargetVersion != "" || back.KubernetesVersion != "1.32.2" || !strings.Contains(back.Log, "abandoned") {
		t.Fatalf("status=%s target=%s version=%s log=%s", back.Status, back.TargetVersion, back.KubernetesVersion, back.Log)
	}
	for _, step := range back.Steps {
		if step.Status == stepFailed {
			t.Fatalf("step %s still failed after abandon", step.Key)
		}
	}

	node.failOnce("kubeadm upgrade plan")
	if err := svc.StartUpgrade(plan.ID, "1.33.9"); err != nil {
		t.Fatal(err)
	}
	waitPlan(t, svc, plan.ID)
	if err := svc.StartUpgrade(plan.ID, "1.33.0"); err != nil {
		t.Fatalf("another target before any node changed: %v", err)
	}
	if done := waitPlan(t, svc, plan.ID); done.Status != "succeeded" || done.KubernetesVersion != "1.33.0" || done.TargetVersion != "" {
		t.Fatalf("status=%s version=%s target=%s log=%s", done.Status, done.KubernetesVersion, done.TargetVersion, done.Log)
	}
}

func TestUpgradeChecksRepositoryBeforeChangingPackageSource(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	plan := installedPlan(t, svc, 0)
	node.replies["K8S_REPO_HTTP"] = "pkgs=ok\npkgs_version=nominor\npkgs_repo=pkgs.k8s.io\n"
	if err := svc.StartUpgrade(plan.ID, "1.33.9"); err != nil {
		t.Fatal(err)
	}
	done := waitPlan(t, svc, plan.ID)
	if done.Status != "failed" || !strings.Contains(done.Log, "no Kubernetes v1.33 packages") {
		t.Fatalf("status=%s log=%s", done.Status, done.Log)
	}
	if node.count("kubeadm upgrade plan") != 0 {
		t.Fatal("upgrade changed the package source although the repository lacks the target")
	}
	if err := svc.AbandonUpgrade(plan.ID); err != nil {
		t.Fatal(err)
	}

	script := RepoVersionScript(PlanSpec{KubernetesVersion: "1.33.9"})
	for _, path := range []string{"/etc/apt/", "/etc/yum.repos.d/", "apt-get update", "apt-get install", "dnf install", "yum install"} {
		if strings.Contains(script, path) {
			t.Fatalf("repository check touches the host package setup (%s)", path)
		}
	}
}

func TestUpgradeHAWithWorkersResumesFailedStep(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	plan, cpIDs, wkID := createHAPlan(t, svc)
	if err := svc.StartUpgrade(plan.ID, "1.33.0"); err == nil {
		t.Fatal("a draft plan must not upgrade")
	}
	for _, id := range append(append([]string{}, cpIDs...), wkID) {
		var h store.ProvisionHost
		db.First(&h, "id = ?", id)
		db.Model(&store.ProvisionHost{}).Where("id = ?", id).Update("hostname", "node-"+h.Address)
	}
	db.Model(&store.ProvisionPlan{}).Where("id = ?", plan.ID).Updates(map[string]any{"status": "succeeded", "attempt": 1, "cluster_id": "c1"})

	workerDrain := "NODE='node-192.0.2.21'\nwait_api 3\necho \"==> cordon"
	node.failOnce(workerDrain)
	if err := svc.StartUpgrade(plan.ID, "1.33.0"); err != nil {
		t.Fatal(err)
	}
	failed := waitPlan(t, svc, plan.ID)
	if failed.Status != "failed" || failed.TargetVersion != "1.33.0" || failed.KubernetesVersion != "1.32.2" {
		t.Fatalf("status=%s target=%s version=%s log=%s", failed.Status, failed.TargetVersion, failed.KubernetesVersion, failed.Log)
	}
	want := strings.Join([]string{
		"upgrade-plan", "upgrade-cp:" + cpIDs[0], "upgrade-cp:" + cpIDs[1], "upgrade-cp:" + cpIDs[2],
		"upgrade-worker:" + wkID, "verify",
	}, ",")
	if got := stepKeys(failed); got != want {
		t.Fatalf("steps=%s\nwant  %s", got, want)
	}

	if err := svc.StartUpgrade(plan.ID, "1.33.1"); err == nil || !strings.Contains(err.Error(), "not finished") {
		t.Fatalf("different version err=%v", err)
	}
	if err := svc.AbandonUpgrade(plan.ID); err == nil || !strings.Contains(err.Error(), "already changed nodes") {
		t.Fatalf("abandon after nodes were upgraded err=%v", err)
	}
	if err := svc.Start(plan.ID, "resume"); err == nil || !strings.Contains(err.Error(), "upgrade") {
		t.Fatalf("install during a pending upgrade err=%v", err)
	}
	if err := svc.StartScale(plan.ID, nil, []string{wkID}); err == nil || !strings.Contains(err.Error(), "upgrade") {
		t.Fatalf("scale during a pending upgrade err=%v", err)
	}

	if err := svc.StartUpgrade(plan.ID, "v1.33.0"); err != nil {
		t.Fatal(err)
	}
	done := waitPlan(t, svc, plan.ID)
	if done.Status != "succeeded" || done.KubernetesVersion != "1.33.0" || done.TargetVersion != "" {
		t.Fatalf("status=%s version=%s target=%s log=%s", done.Status, done.KubernetesVersion, done.TargetVersion, done.Log)
	}
	if got := stepKeys(done); got != want {
		t.Fatalf("resume steps=%s", got)
	}
	for marker, n := range map[string]int{
		"kubeadm upgrade plan v1.33.0":                          1,
		"kubeadm upgrade apply -y v1.33.0":                      1,
		"kubeadm upgrade node":                                  3,
		workerDrain:                                             2,
		"NODE='node-192.0.2.10'\nwait_api 3\necho \"==> cordon": 1,
		"WANT=4": 1,
	} {
		if got := node.count(marker); got != n {
			t.Fatalf("%q ran %d times, want %d", marker, got, n)
		}
	}
	if addrs := node.addresses("kubeadm upgrade apply"); len(addrs) != 1 || addrs[0] != "192.0.2.10" {
		t.Fatalf("apply ran on %v", addrs)
	}
	cpUpgrade := node.index("192.0.2.11\n", "kubeadm upgrade node")
	cpDrain := node.index("NODE='node-192.0.2.11'\nwait_api 3\necho \"==> cordon")
	if cpUpgrade < 0 || cpDrain < cpUpgrade {
		t.Fatalf("control plane: kubeadm upgrade node (%d) must run before its drain (%d)", cpUpgrade, cpDrain)
	}
	wkUpgrade := node.index("192.0.2.21\n", "kubeadm upgrade node")
	wkUncordon := node.index("NODE='node-192.0.2.21'\nwait_api 3\necho \"==> uncordon")
	if wkUpgrade < 0 || wkUncordon < wkUpgrade || node.index(workerDrain) > wkUpgrade {
		t.Fatalf("worker order: drain %d, upgrade %d, uncordon %d", node.index(workerDrain), wkUpgrade, wkUncordon)
	}
}

func TestBackupRecordsSnapshotListAndDelete(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	svc.now = tickingClock()
	draft := createTestPlan(t, svc, 0)
	if err := svc.StartBackup(draft.ID); err == nil {
		t.Fatal("a draft plan has no cluster to back up")
	}
	if err := svc.DeletePlan(draft.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range draft.ControlPlaneIDs {
		_ = svc.DeleteHost(id)
	}
	plan := installedPlan(t, svc, 0)
	cpID := plan.ControlPlaneIDs[0]
	old := store.ProvisionBackup{ID: "old", PlanID: plan.ID, Name: "etcd-20200101-000000", HostID: cpID,
		RemotePath: "/var/lib/cilikube/backups/etcd-20200101-000000.db", Status: "succeeded", SHA256: strings.Repeat("cd", 32)}
	if err := db.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	node.pruned = []string{old.RemotePath}

	if err := svc.StartBackup(plan.ID); err != nil {
		t.Fatal(err)
	}
	done := waitPlan(t, svc, plan.ID)
	if done.Status != "succeeded" || stepKeys(done) != "backup" || done.Steps[0].Phase != "backup" {
		t.Fatalf("status=%s steps=%s log=%s", done.Status, stepKeys(done), done.Log)
	}
	if node.count("POD='etcd-node-192.0.2.10'") != 1 || node.count("etcdctl \"${ETCD_TLS[@]}\" snapshot save") != 1 {
		t.Fatal("backup should exec etcdctl in the first control plane's etcd pod")
	}
	list, err := svc.ListBackups(plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("pruned row should be gone: %+v", list)
	}
	b := list[0]
	if b.Status != "succeeded" || b.SHA256 != strings.Repeat("ab", 32) || b.SizeBytes != 4096 || b.HostName != "cp" ||
		b.RemotePath != "/var/lib/cilikube/backups/"+b.Name+".db" || !backupPathRE.MatchString(b.RemotePath) {
		t.Fatalf("backup=%+v", b)
	}

	var buf bytes.Buffer
	if err := svc.DownloadBackup(context.Background(), plan.ID, b.ID, &buf); err != nil || buf.String() != "SNAPSHOT-BYTES" {
		t.Fatalf("download=%q err=%v", buf.String(), err)
	}

	node.failOnce("snapshot save")
	if err := svc.StartBackup(plan.ID); err != nil {
		t.Fatal(err)
	}
	if failed := waitPlan(t, svc, plan.ID); failed.Status != "failed" {
		t.Fatalf("status=%s", failed.Status)
	}
	list, _ = svc.ListBackups(plan.ID)
	if len(list) != 2 || list[0].Status != "failed" || list[0].Message == "" || list[0].RemotePath != "" {
		t.Fatalf("failed backup row=%+v", list)
	}
	if _, err := svc.BackupForDownload(plan.ID, list[0].ID); err == nil {
		t.Fatal("a failed backup has no file to download")
	}
	if err := svc.StartUpgrade(plan.ID, "1.32.3"); err == nil {
		t.Fatal("upgrade needs a succeeded plan")
	}
	if err := svc.StartBackup(plan.ID); err != nil {
		t.Fatalf("backup after a failed backup on an imported cluster: %v", err)
	}
	if again := waitPlan(t, svc, plan.ID); again.Status != "succeeded" {
		t.Fatalf("status=%s", again.Status)
	}

	node.failOnce(`rm -f -- "$F"`)
	if removed, _, err := svc.DeleteBackup(context.Background(), plan.ID, b.ID); err == nil || removed {
		t.Fatalf("failed remote delete must keep the row: removed=%v err=%v", removed, err)
	}
	if _, err := svc.BackupForDownload(plan.ID, b.ID); err != nil {
		t.Fatalf("backup row was lost after failed remote delete: %v", err)
	}

	removed, warning, err := svc.DeleteBackup(context.Background(), plan.ID, b.ID)
	if err != nil || !removed || warning != "" {
		t.Fatalf("removed=%v warning=%q err=%v", removed, warning, err)
	}
	if node.count(`rm -f -- "$F"`) != 2 {
		t.Fatal("delete should retry removing the file on the host")
	}
	if _, _, err := svc.DeleteBackup(context.Background(), plan.ID, b.ID); err == nil {
		t.Fatal("deleted backup should be gone")
	}
	list, _ = svc.ListBackups(plan.ID)
	if len(list) != 2 {
		t.Fatalf("list=%+v", list)
	}
}

func TestRestoreSingleControlPlane(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	svc.now = tickingClock()
	plan := installedPlan(t, svc, 1)
	if err := svc.StartBackup(plan.ID); err != nil {
		t.Fatal(err)
	}
	waitPlan(t, svc, plan.ID)
	list, _ := svc.ListBackups(plan.ID)
	if len(list) != 1 {
		t.Fatalf("list=%+v", list)
	}
	if err := svc.StartRestore(plan.ID, "missing"); err == nil {
		t.Fatal("unknown backup must be refused")
	}
	if list[0].KubernetesVersion != plan.KubernetesVersion {
		t.Fatalf("backup version %q, plan %q", list[0].KubernetesVersion, plan.KubernetesVersion)
	}
	db.Model(&store.ProvisionPlan{}).Where("id = ?", plan.ID).Update("kubernetes_version", "1.33.0")
	if err := svc.StartRestore(plan.ID, list[0].ID); err == nil || !strings.Contains(err.Error(), "across minor versions") {
		t.Fatalf("a snapshot from another minor must be refused, err=%v", err)
	}
	db.Model(&store.ProvisionPlan{}).Where("id = ?", plan.ID).Updates(map[string]any{"kubernetes_version": plan.KubernetesVersion, "target_version": "1.33.0"})
	if err := svc.StartRestore(plan.ID, list[0].ID); err == nil || !strings.Contains(err.Error(), "has not finished") {
		t.Fatalf("a restore during an unfinished upgrade must be refused, err=%v", err)
	}
	db.Model(&store.ProvisionPlan{}).Where("id = ?", plan.ID).Update("target_version", "")
	if err := svc.StartRestore(plan.ID, list[0].ID); err != nil {
		t.Fatal(err)
	}
	done := waitPlan(t, svc, plan.ID)
	if done.Status != "succeeded" || stepKeys(done) != "restore,verify" || done.Steps[0].Phase != "restore" {
		t.Fatalf("status=%s steps=%s log=%s", done.Status, stepKeys(done), done.Log)
	}
	for _, want := range []string{
		"SNAP='" + list[0].RemotePath + "'",
		"WANT_SHA='" + strings.Repeat("ab", 32) + "'",
		"manifests.cilikube-stopped",
		"ctr -n k8s.io run --rm",
		`etcdutl "${RESTORE_ARGS[@]}"`,
	} {
		if node.count(want) != 1 {
			t.Fatalf("restore script missing %s", want)
		}
	}
	if node.count("WANT=2") != 2 {
		t.Fatal("restore should verify both nodes, like the install did")
	}
}

func TestRestoreRefusedForHA(t *testing.T) {
	db := openProvisionDB(t)
	svc := newTestProvision(t, db, newFakeCluster())
	plan, cpIDs, _ := createHAPlan(t, svc)
	db.Model(&store.ProvisionPlan{}).Where("id = ?", plan.ID).Updates(map[string]any{"status": "succeeded", "attempt": 1, "cluster_id": "c1"})
	db.Create(&store.ProvisionBackup{ID: "b1", PlanID: plan.ID, Name: "etcd-20261130-153000", HostID: cpIDs[0],
		RemotePath: "/var/lib/cilikube/backups/etcd-20261130-153000.db", SHA256: strings.Repeat("ab", 32), Status: "succeeded"})
	err := svc.StartRestore(plan.ID, "b1")
	if err == nil || !strings.Contains(err.Error(), "single control plane") {
		t.Fatalf("err=%v", err)
	}
	if err := svc.StartBackup(plan.ID); err != nil {
		t.Fatalf("an HA plan can still be backed up: %v", err)
	}
	waitPlan(t, svc, plan.ID)
}

func TestAddonImageRewrite(t *testing.T) {
	aliyun := "registry.aliyuncs.com/google_containers"
	ingress := addonManifest("ingress-nginx", aliyun)
	for _, want := range []string{
		"image: " + aliyun + "/nginx-ingress-controller:v1.12.0\n",
		"image: " + aliyun + "/kube-webhook-certgen:v1.5.0\n",
	} {
		if !strings.Contains(ingress, want) {
			t.Fatalf("ingress manifest missing %s", want)
		}
	}
	if strings.Contains(ingress, "@sha256:") || strings.Contains(ingress, "registry.k8s.io/") {
		t.Fatal("mirrored images must drop upstream digests and names")
	}
	metrics := addonManifest("metrics-server", aliyun)
	if !strings.Contains(metrics, "image: "+aliyun+"/metrics-server:v0.7.2") {
		t.Fatal("metrics-server image not mirrored")
	}
	if !strings.Contains(metrics, "        - --metric-resolution=15s\n        - --kubelet-insecure-tls\n") {
		t.Fatal("metrics-server needs --kubelet-insecure-tls after --metric-resolution with the same indent")
	}
	local := addonManifest("local-path", aliyun)
	if !strings.Contains(local, "image: rancher/local-path-provisioner:v0.0.30") || !strings.Contains(local, "image: busybox") {
		t.Fatal("docker.io images must stay as they are")
	}

	upstream := addonManifest("ingress-nginx", "registry.k8s.io")
	if upstream != ingressNginxManifest || !strings.Contains(upstream, "controller:v1.12.0@sha256:") {
		t.Fatal("registry.k8s.io keeps the manifest unchanged")
	}
	upMetrics := addonManifest("metrics-server", "registry.k8s.io")
	if !strings.Contains(upMetrics, "registry.k8s.io/metrics-server/metrics-server:v0.7.2") || !strings.Contains(upMetrics, "--kubelet-insecure-tls") {
		t.Fatal("upstream metrics-server keeps its image and still gets insecure TLS")
	}
	if strings.Count(withKubeletInsecureTLS(upMetrics), "--kubelet-insecure-tls") != 1 {
		t.Fatal("insecure TLS must not be added twice")
	}

	script := AddonsScript(singleSpec(), []string{"metrics-server", "local-path"})
	for _, want := range []string{
		"wait_rollout kube-system metrics-server metrics-server",
		"wait_rollout local-path-storage local-path-provisioner local-path",
		`storageclass.kubernetes.io/is-default-class":"true"`,
		`$2 == "(default)"`,
		"--watch=false",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("add-on script missing %s", want)
		}
	}
	if strings.Contains(script, "ingress-nginx") {
		t.Fatal("unselected add-ons must not be applied")
	}
	if raw := decodeEmbeddedManifest(t, script); !strings.Contains(raw, aliyun+"/metrics-server:v0.7.2") {
		t.Fatal("embedded manifest should be the rewritten one")
	}
}

func TestAddonInstallRunsBeforeImport(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	svc.importKubeconfig = func(string, string) (string, error) { return "cluster-1", nil }
	cp, err := svc.CreateHost(HostInput{Name: "cp", Address: "192.0.2.10", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreatePlan(PlanInput{Name: "bad", ControlPlaneHostIDs: []string{cp.ID}, Addons: []string{"traefik"}}); err == nil {
		t.Fatal("unknown add-on must be refused")
	}
	plan, err := svc.CreatePlan(PlanInput{
		Name: "lab", ControlPlaneHostIDs: []string{cp.ID}, Addons: []string{"ingress-nginx", " Metrics-Server ", "metrics-server"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(plan.Addons, ",") != "metrics-server,ingress-nginx" {
		t.Fatalf("addons=%v", plan.Addons)
	}
	if err := svc.StartAddons(plan.ID, []string{"local-path"}); err == nil {
		t.Fatal("add-ons need an installed cluster")
	}
	if err := svc.Start(plan.ID, ""); err != nil {
		t.Fatal(err)
	}
	done := waitPlan(t, svc, plan.ID)
	if done.Status != "succeeded" {
		t.Fatalf("status=%s log=%s", done.Status, done.Log)
	}
	keys := stepKeys(done)
	if !strings.HasSuffix(keys, ",verify,addons,import") {
		t.Fatalf("steps=%s", keys)
	}
	if node.count("wait_rollout ingress-nginx ingress-nginx-controller ingress-nginx") != 1 ||
		node.count("wait_rollout local-path-storage") != 0 {
		t.Fatal("install should apply exactly the plan's add-ons")
	}

	if err := svc.StartAddons(plan.ID, nil); err == nil {
		t.Fatal("an empty add-on list must be refused")
	}
	if err := svc.StartAddons(plan.ID, []string{"local-path"}); err != nil {
		t.Fatal(err)
	}
	after := waitPlan(t, svc, plan.ID)
	if after.Status != "succeeded" || stepKeys(after) != "addons" || after.Steps[0].Phase != "addons" {
		t.Fatalf("status=%s steps=%s log=%s", after.Status, stepKeys(after), after.Log)
	}
	if strings.Join(after.Addons, ",") != "metrics-server,local-path,ingress-nginx" {
		t.Fatalf("merged addons=%v", after.Addons)
	}

	plain := createTestPlanNamed(t, svc, "plain")
	if len(plain.Addons) != 0 {
		t.Fatalf("default add-ons=%v", plain.Addons)
	}
	var row store.ProvisionPlan
	db.First(&row, "id = ?", plain.ID)
	h, _ := svc.loadHost(plain.ControlPlaneIDs[0])
	if steps := buildSteps(plain.ID, []loadedHost{h}, nil, decodeAddons(row.Addons)); strings.Contains(steps[len(steps)-2].Key, "addons") {
		t.Fatal("no add-ons means no addons step")
	}
}

func createTestPlanNamed(t *testing.T, svc *ProvisionService, name string) *PlanView {
	t.Helper()
	h, err := svc.CreateHost(HostInput{Name: name + "-cp", Address: "192.0.2.99", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := svc.CreatePlan(PlanInput{Name: name, ControlPlaneHostIDs: []string{h.ID}})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestMaskProxyCredentialsRoundTrip(t *testing.T) {
	for in, want := range map[string]string{
		"http://user:pa55@proxy.example:3128":      "http://user:***@proxy.example:3128",
		"https://u:p@mirror.example/k8s?x=1":       "https://u:***@mirror.example/k8s?x=1",
		"http://proxy.example:3128":                "http://proxy.example:3128",
		"http://user@proxy.example:3128":           "http://user@proxy.example:3128",
		"http://proxy.example:3128/path@not-creds": "http://proxy.example:3128/path@not-creds",
		"": "",
	} {
		if got := maskURLPassword(in); got != want {
			t.Fatalf("mask(%q)=%q want %q", in, got, want)
		}
	}

	db := openProvisionDB(t)
	svc := newTestProvision(t, db, newFakeCluster())
	cp, err := svc.CreateHost(HostInput{Name: "cp", Address: "192.0.2.10", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	secretProxy := "http://user:pa55@proxy.example:3128"
	if _, err := svc.CreatePlan(PlanInput{Name: "masked", ControlPlaneHostIDs: []string{cp.ID}, HTTPProxy: "http://user:***@proxy.example:3128"}); err == nil {
		t.Fatal("a masked password must not be stored")
	}
	plan, err := svc.CreatePlan(PlanInput{Name: "lab", ControlPlaneHostIDs: []string{cp.ID}, HTTPProxy: secretProxy})
	if err != nil {
		t.Fatal(err)
	}
	if plan.HTTPProxy != "http://user:***@proxy.example:3128" || plan.HTTPSProxy != "" {
		t.Fatalf("view proxies=%q %q", plan.HTTPProxy, plan.HTTPSProxy)
	}
	stored := func() store.ProvisionPlan {
		var row store.ProvisionPlan
		db.First(&row, "id = ?", plan.ID)
		return row
	}
	row := stored()
	if row.HTTPProxy != secretProxy || row.HTTPSProxy != "" {
		t.Fatalf("stored proxies=%q %q", row.HTTPProxy, row.HTTPSProxy)
	}
	if spec := specFromPlan(&row); spec.HTTPSProxy != secretProxy || spec.HTTPProxy != secretProxy {
		t.Fatalf("http proxy should also serve https: %+v", spec)
	}
	httpsOnly := store.ProvisionPlan{HTTPSProxy: "http://p:1"}
	if spec := specFromPlan(&httpsOnly); spec.HTTPProxy != "" {
		t.Fatal("an https proxy alone must not be copied to http")
	}
	detail, _ := svc.GetPlan(plan.ID)
	if strings.Contains(detail.HTTPProxy, "pa55") {
		t.Fatal("plan detail must mask the proxy password")
	}

	edit := PlanInput{Name: "lab", ControlPlaneHostIDs: []string{cp.ID}, HTTPProxy: plan.HTTPProxy, NoProxy: "corp.example"}
	if _, err := svc.UpdatePlan(plan.ID, edit); err != nil {
		t.Fatal(err)
	}
	if row := stored(); row.HTTPProxy != secretProxy || row.NoProxy != "corp.example" {
		t.Fatalf("masked value sent back must keep the password: %q", row.HTTPProxy)
	}
	edit.HTTPProxy = "http://user:***@other.example:3128"
	if _, err := svc.UpdatePlan(plan.ID, edit); err == nil || !strings.Contains(err.Error(), "masked") {
		t.Fatalf("changed URL with a masked password err=%v", err)
	}
	edit.HTTPProxy = "http://user:n3w@proxy.example:3128"
	if _, err := svc.UpdatePlan(plan.ID, edit); err != nil {
		t.Fatal(err)
	}
	if row := stored(); row.HTTPProxy != "http://user:n3w@proxy.example:3128" {
		t.Fatalf("new password not stored: %q", row.HTTPProxy)
	}
}

func TestUpdateHostMoveClearsFacts(t *testing.T) {
	db := openProvisionDB(t)
	svc := newTestProvision(t, db, newFakeCluster())
	h, err := svc.CreateHost(HostInput{Name: "cp", Address: "192.0.2.10", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	facts := map[string]any{"os": "ubuntu", "os_version": "24.04", "arch": "x86_64", "kernel": "6.8", "hostname": "cp", "cpus": 4, "memory_mb": 8192}
	db.Model(&store.ProvisionHost{}).Where("id = ?", h.ID).Updates(facts)
	view, err := svc.UpdateHost(h.ID, HostInput{Name: "cp", Address: "192.0.2.10", Port: 2222, User: "root"})
	if err != nil {
		t.Fatal(err)
	}
	if view.OS != "" || view.OSVersion != "" || view.Arch != "" || view.Kernel != "" || view.Hostname != "" || view.CPUs != 0 || view.MemoryMB != 0 {
		t.Fatalf("a port change must clear facts: %+v", view)
	}
	db.Model(&store.ProvisionHost{}).Where("id = ?", h.ID).Updates(facts)
	view, err = svc.UpdateHost(h.ID, HostInput{Name: "cp-renamed", Address: "192.0.2.10", Port: 2222, User: "root"})
	if err != nil {
		t.Fatal(err)
	}
	if view.OS != "ubuntu" || view.CPUs != 4 || view.Hostname != "cp" {
		t.Fatalf("a rename keeps facts: %+v", view)
	}
}

func TestHAJoinRemovesStaleEtcdMember(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	svc.importKubeconfig = func(string, string) (string, error) { return "cluster-1", nil }
	plan, _, _ := createHAPlan(t, svc)
	if err := svc.Start(plan.ID, ""); err != nil {
		t.Fatal(err)
	}
	done := waitPlan(t, svc, plan.ID)
	if done.Status != "succeeded" {
		t.Fatalf("status=%s log=%s", done.Status, done.Log)
	}
	if got := node.addresses("cilikube: stale member cleanup finished"); len(got) != 2 || got[0] != "192.0.2.10" || got[1] != "192.0.2.10" {
		t.Fatalf("cleanup should run on the first control plane once per joining control plane: %v", got)
	}
	for _, ip := range []string{"192.0.2.11", "192.0.2.12"} {
		cleanup := node.index("NEEDLE='//"+ip+":'", "POD='etcd-node-192.0.2.10'", "NODE='node-"+ip+"'")
		join := node.index(ip+"\n", "kubeadm join as control plane")
		if cleanup < 0 || join < cleanup {
			t.Fatalf("%s: cleanup %d must run before join %d", ip, cleanup, join)
		}
	}

	db2 := openProvisionDB(t)
	ready := newFakeCluster()
	ready.replies["api=ready"] = "api=ready\n"
	svc2 := newTestProvision(t, db2, ready)
	svc2.importKubeconfig = func(string, string) (string, error) { return "cluster-1", nil }
	plan2, _, _ := createHAPlan(t, svc2)
	if err := svc2.Start(plan2.ID, ""); err != nil {
		t.Fatal(err)
	}
	if done := waitPlan(t, svc2, plan2.ID); done.Status != "succeeded" {
		t.Fatalf("status=%s log=%s", done.Status, done.Log)
	}
	if ready.count("member remove") != 0 {
		t.Fatal("a control plane whose API is ready must not lose its etcd member")
	}
}
