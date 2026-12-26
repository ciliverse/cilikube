package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	backupPathRE = regexp.MustCompile(`^/var/lib/cilikube/backups/etcd-[0-9]{8}-[0-9]{6}\.db$`)
	backupNameRE = regexp.MustCompile(`NAME='(etcd-[0-9]{8}-[0-9]{6})'`)
	sha256RE     = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

const maskedPassword = ":***@"

func (s *ProvisionService) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// BackupView is one etcd snapshot of a plan.
type BackupView struct {
	Scheduled  bool   `json:"scheduled"`
	ID         string `json:"id"`
	PlanID     string `json:"plan_id"`
	Name       string `json:"name"`
	HostID     string `json:"host_id"`
	HostName   string `json:"host_name"`
	RemotePath string `json:"remote_path"`
	SizeBytes  int64  `json:"size_bytes"`
	SHA256     string `json:"sha256"`
	// KubernetesVersion is the cluster version when the snapshot was taken; empty if unknown.
	KubernetesVersion string    `json:"kubernetes_version"`
	Status            string    `json:"status"`
	Message           string    `json:"message"`
	CreatedAt         time.Time `json:"created_at"`
}

// noPendingUpgrade blocks installs, checks, and scales while an upgrade has not finished: an
// install would pin the old packages again and a scale would join nodes at the old version.
func noPendingUpgrade(plan store.ProvisionPlan) error {
	if plan.TargetVersion != "" {
		return fmt.Errorf("the upgrade to %s has not finished; retry the upgrade first", plan.TargetVersion)
	}
	return nil
}

// clusterAvailable allows backup, restore, and add-on runs on a finished install: a succeeded
// plan, or a later run that failed or was canceled while the cluster stays imported.
func clusterAvailable(plan store.ProvisionPlan) error {
	if plan.Status == "running" {
		return fmt.Errorf("plan is already running")
	}
	if plan.Status == "succeeded" || (plan.ClusterID != "" && (plan.Status == "failed" || plan.Status == "canceled")) {
		return nil
	}
	return fmt.Errorf("plan needs an installed cluster; status is %s", plan.Status)
}

// restoreVersionAllowed refuses a snapshot from another Kubernetes minor version: the API server
// cannot be trusted to read objects stored by a different minor, and the nodes would run a version
// the restored cluster state does not expect. A half-finished upgrade is refused for the same reason.
func restoreVersionAllowed(plan store.ProvisionPlan, backup store.ProvisionBackup) error {
	if err := noPendingUpgrade(plan); err != nil {
		return err
	}
	if backup.KubernetesVersion == "" {
		return nil
	}
	if minorRepo(backup.KubernetesVersion) != minorRepo(plan.KubernetesVersion) {
		return fmt.Errorf("backup %s was taken on Kubernetes v%s and the cluster now runs v%s; etcd cannot be restored across minor versions",
			backup.Name, strings.TrimPrefix(backup.KubernetesVersion, "v"), strings.TrimPrefix(plan.KubernetesVersion, "v"))
	}
	return nil
}

type k8sVersion struct{ minor, patch int }

func parseK8sVersion(v string) (k8sVersion, bool) {
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
	if len(parts) != 3 || parts[0] != "1" {
		return k8sVersion{}, false
	}
	minor, err1 := strconv.Atoi(parts[1])
	patch, err2 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil {
		return k8sVersion{}, false
	}
	return k8sVersion{minor, patch}, true
}

// validateUpgradeVersion applies the kubeadm skew rule: the target must be newer than the
// current version and at most one minor version ahead. Patch upgrades are allowed.
func validateUpgradeVersion(current, target string) error {
	if !k8sVersionRE.MatchString(strings.TrimPrefix(target, "v")) {
		return fmt.Errorf("version must look like 1.33.1")
	}
	cur, ok := parseK8sVersion(current)
	if !ok {
		return fmt.Errorf("installed version %s is not a Kubernetes version", current)
	}
	tgt, _ := parseK8sVersion(target)
	if tgt.minor < cur.minor || (tgt.minor == cur.minor && tgt.patch <= cur.patch) {
		return fmt.Errorf("version %s is not newer than the installed %s", target, current)
	}
	if tgt.minor > cur.minor+1 {
		return fmt.Errorf("kubeadm upgrades one minor version at a time; upgrade to 1.%d.x first", cur.minor+1)
	}
	return nil
}

// upgradeRequest checks an upgrade request. A plan with an unfinished upgrade accepts the same
// version again, which resumes it; it takes another version only while no node has been
// upgraded (untouched), which starts over. Otherwise the plan must be a succeeded install.
func upgradeRequest(plan store.ProvisionPlan, version string, untouched bool) (target string, resume bool, err error) {
	if plan.Status == "running" {
		return "", false, fmt.Errorf("plan is already running")
	}
	target = strings.TrimPrefix(strings.TrimSpace(version), "v")
	if plan.TargetVersion != "" {
		if target == plan.TargetVersion {
			return target, true, validateUpgradeVersion(plan.KubernetesVersion, target)
		}
		if !untouched {
			return "", false, fmt.Errorf("the upgrade to %s has not finished; retry it with version %s", plan.TargetVersion, plan.TargetVersion)
		}
		return target, false, validateUpgradeVersion(plan.KubernetesVersion, target)
	}
	if plan.Status != "succeeded" {
		return "", false, fmt.Errorf("only a succeeded install can be upgraded; status is %s", plan.Status)
	}
	return target, false, validateUpgradeVersion(plan.KubernetesVersion, target)
}

// StartUpgrade moves the cluster to version, one node at a time: kubeadm upgrade plan and apply
// on the first control plane, kubeadm upgrade node on the other control planes and then the
// workers, each drained, given the new kubelet and kubectl, and uncordoned. The only node of a
// cluster is not drained.
//
// The target is stored on the plan as target_version when the run starts. Success sets
// kubernetes_version to the target and clears target_version. A failed or canceled upgrade keeps
// target_version; installs, checks, and scales are then refused, and calling StartUpgrade again
// with the same version resumes: upgrade steps that succeeded are kept and the rest run again.
// If another run (a backup, for example) replaced the steps meanwhile, the resume starts the
// upgrade steps over; every step is safe to repeat on a node that is already upgraded.
func (s *ProvisionService) StartUpgrade(id, version string) error {
	if err := s.ready(); err != nil {
		return err
	}
	var plan store.ProvisionPlan
	if err := s.db.First(&plan, "id = ?", id).Error; err != nil {
		return fmt.Errorf("plan not found")
	}
	return s.launchUpgrade(plan, version, nil)
}

// A rollout already owns the deploy slot. Keep it for every step and for the
// subsequent health observations. Interactive upgrades reserve it in startRun.
func (s *ProvisionService) launchUpgrade(plan store.ProvisionPlan, version string, slot context.Context) error {
	if plan.OfflineBundleID != "" {
		return errors.New("online upgrades are disabled while an offline bundle is bound")
	}
	untouched, err := s.upgradeUntouched(plan)
	if err != nil {
		return err
	}
	target, resume, err := upgradeRequest(plan, version, untouched)
	if err != nil {
		return err
	}
	cps, err := s.loadHosts(decodeIDs(plan.ControlPlaneIDs))
	if err != nil {
		return err
	}
	if len(cps) == 0 {
		return fmt.Errorf("plan has no control plane")
	}
	workers, err := s.loadHosts(decodeIDs(plan.WorkerIDs))
	if err != nil {
		return err
	}
	all := append(append([]loadedHost{}, cps...), workers...)
	hosts := map[string]loadedHost{}
	for _, h := range all {
		hosts[h.row.ID] = h
	}
	spec := specForHosts(&plan, all)
	spec.KubernetesVersion = target
	want := buildUpgradeSteps(plan.ID, cps, workers)
	r := &provisionRun{
		spec: spec, cps: cps, workers: workers, hosts: hosts, kind: runUpgrade, resume: resume,
		target: target, nodeCount: len(all),
	}
	prepare := func() ([]*store.ProvisionStep, error) {
		if err := s.write(func(db *gorm.DB) error {
			return db.Model(&store.ProvisionPlan{}).Where("id = ?", plan.ID).Update("target_version", target).Error
		}); err != nil {
			return nil, err
		}
		plan.TargetVersion = target
		return s.reuseSteps(plan.ID, want, resume, nil)
	}
	if slot == nil {
		return s.startRun(&plan, r, resume, prepare)
	}
	if err := slot.Err(); err != nil {
		return err
	}
	steps, err := prepare()
	if err != nil {
		return err
	}
	if err = s.markPlanRunning(&plan, resume, true); err != nil {
		return err
	}
	r.s, r.ctx, r.plan, r.steps, r.facts = s, slot, &plan, steps, map[string]hostFacts{}
	r.run()
	var completed store.ProvisionPlan
	if err = s.db.First(&completed, "id = ?", plan.ID).Error; err != nil {
		return err
	}
	if completed.Status != "succeeded" || completed.KubernetesVersion != target || completed.TargetVersion != "" {
		return errors.New("upgrade did not finish")
	}
	return nil
}

// upgradeUntouched reports whether an unfinished upgrade stopped before any node was upgraded:
// its steps are still on the plan and no per-node upgrade step has started. Only upgrade-plan
// may have run, which installs the target kubeadm on the first control plane and changes nothing
// in the cluster. When other steps replaced the upgrade's, it is unknown, so false.
func (s *ProvisionService) upgradeUntouched(plan store.ProvisionPlan) (bool, error) {
	if plan.TargetVersion == "" {
		return false, nil
	}
	var steps []store.ProvisionStep
	if err := s.db.Select("key", "status").Where("plan_id = ?", plan.ID).Find(&steps).Error; err != nil {
		return false, err
	}
	return upgradeStepsUntouched(steps), nil
}

func upgradeStepsUntouched(steps []store.ProvisionStep) bool {
	sawPlan := false
	for _, step := range steps {
		switch {
		case step.Key == "upgrade-plan":
			sawPlan = true
		case strings.HasPrefix(step.Key, "upgrade-cp:"), strings.HasPrefix(step.Key, "upgrade-worker:"):
			if step.Status != stepPending {
				return false
			}
		}
	}
	return sawPlan
}

// AbandonUpgrade drops an unfinished upgrade that stopped before any node was upgraded, so the
// plan is a succeeded install at its old version again.
func (s *ProvisionService) AbandonUpgrade(id string) error {
	if err := s.ready(); err != nil {
		return err
	}
	_, release, err := s.acquire(id)
	if err != nil {
		return err
	}
	defer release()
	var plan store.ProvisionPlan
	if err := s.db.First(&plan, "id = ?", id).Error; err != nil {
		return fmt.Errorf("plan not found")
	}
	if plan.TargetVersion == "" {
		return fmt.Errorf("plan has no unfinished upgrade")
	}
	untouched, err := s.upgradeUntouched(plan)
	if err != nil {
		return err
	}
	if !untouched {
		return fmt.Errorf("the upgrade to %s already changed nodes; retry it with version %s to finish", plan.TargetVersion, plan.TargetVersion)
	}
	line := s.clock().Format("15:04:05") + " upgrade to " + plan.TargetVersion + " abandoned before any node was upgraded"
	logText := line
	if plan.Log != "" {
		logText = trimText(plan.Log+"\n"+line, maxPlanLog)
	}
	return s.write(func(db *gorm.DB) error {
		if err := db.Model(&store.ProvisionStep{}).
			Where("plan_id = ? AND status IN ?", id, []string{stepFailed, stepCanceled, stepPending}).
			Updates(map[string]any{"status": stepCanceled, "message": "upgrade abandoned"}).Error; err != nil {
			return err
		}
		return db.Model(&store.ProvisionPlan{}).Where("id = ?", id).Updates(map[string]any{
			"target_version": "", "status": "succeeded", "log": logText,
		}).Error
	})
}

// buildUpgradeSteps is upgrade-plan, then each control plane, then each worker, then verify.
func buildUpgradeSteps(planID string, cps, workers []loadedHost) []store.ProvisionStep {
	var out []store.ProvisionStep
	add := func(phase, key string, h loadedHost) {
		out = append(out, store.ProvisionStep{
			PlanID: planID, Seq: len(out) + 1, Key: key, Phase: phase, Status: stepPending,
			HostID: h.row.ID, HostName: h.row.Name,
		})
	}
	add("upgrade", "upgrade-plan", cps[0])
	for _, h := range cps {
		add("upgrade", "upgrade-cp:"+h.row.ID, h)
	}
	for _, h := range workers {
		add("upgrade", "upgrade-worker:"+h.row.ID, h)
	}
	add("verify", "verify", cps[0])
	return out
}

// startRun reserves the deploy slot, writes the steps through prepare, marks the plan running,
// and runs r in the background.
func (s *ProvisionService) startRun(plan *store.ProvisionPlan, r *provisionRun, keepLog bool, prepare func() ([]*store.ProvisionStep, error)) error {
	ctx, release, err := s.acquireSelectedPlan(plan)
	if err != nil {
		return err
	}
	steps, err := prepare()
	if err != nil {
		release()
		return err
	}
	if err := s.markPlanRunning(plan, keepLog, true); err != nil {
		release()
		return err
	}
	r.s, r.ctx, r.plan, r.steps = s, ctx, plan, steps
	if r.facts == nil {
		r.facts = map[string]hostFacts{}
	}
	go func() {
		defer release()
		r.run()
	}()
	return nil
}

func (r *provisionRun) runUpgrade() {
	if r.resume {
		r.event("resuming the upgrade to v%s, attempt %d", r.target, r.plan.Attempt)
	} else {
		r.event("upgrade from v%s to v%s started, attempt %d", r.plan.KubernetesVersion, r.target, r.plan.Attempt)
	}
	for _, phase := range []string{"upgrade", "verify"} {
		if err := r.runPhase(phase); err != nil {
			if r.ctx.Err() != nil {
				r.finish(stepCanceled, "upgrade to v"+r.target+" canceled")
				return
			}
			r.finish(stepFailed, "upgrade to v"+r.target+" failed: "+err.Error())
			return
		}
	}
	if err := r.s.write(func(db *gorm.DB) error {
		return db.Model(&store.ProvisionPlan{}).Where("id = ?", r.plan.ID).Updates(map[string]any{
			"kubernetes_version": r.target, "target_version": "",
		}).Error
	}); err != nil {
		r.finish(stepFailed, "failed: "+err.Error())
		return
	}
	r.plan.KubernetesVersion, r.plan.TargetVersion = r.target, ""
	r.finish(stepSucceeded, "cluster upgraded to v"+r.target)
}

func (r *provisionRun) isControlPlane(id string) bool {
	for _, cp := range r.cps {
		if cp.row.ID == id {
			return true
		}
	}
	return false
}

// nodeName finds the Node of h and counts the nodes, through the first control plane.
func (r *provisionRun) nodeName(h loadedHost) (string, int, error) {
	wide, err := r.s.captureRoot(r.ctx, r.cps[0], NodesWideScript())
	if err != nil {
		return "", 0, fmt.Errorf("list nodes: %w", err)
	}
	name, err := matchNodeName(wide, h.row.Hostname, h.row.Address)
	if err != nil {
		return "", 0, err
	}
	return name, len(parseNodeRows(wide)), nil
}

// checkCgroupForUpgrade stops an upgrade to 1.35 or newer before any node changes when a node
// still runs cgroup v1, where the new kubelet would not start.
func (r *provisionRun) checkCgroupForUpgrade(w io.Writer) error {
	if minorNumber(r.spec.KubernetesVersion) < cgroupV2Minor {
		return nil
	}
	var v1 []string
	for _, h := range append(append([]loadedHost{}, r.cps...), r.workers...) {
		out, err := r.s.captureRoot(r.ctx, h, CgroupScript())
		if err != nil {
			return fmt.Errorf("check cgroup on %s: %w", h.row.Name, err)
		}
		cg := "unknown"
		for _, line := range strings.Split(out, "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "cgroup="); ok {
				cg = v
			}
		}
		fmt.Fprintf(w, "%s uses cgroup %s\n", h.row.Name, cg)
		if cg == "v1" {
			v1 = append(v1, h.row.Name)
		}
	}
	if len(v1) > 0 {
		return fmt.Errorf("%s still use cgroup v1, where kubelet %s refuses to start; move them to cgroup v2 before upgrading",
			strings.Join(v1, ", "), minorRepo(r.spec.KubernetesVersion))
	}
	return nil
}

// checkRepoForUpgrade stops an upgrade before the first control plane's package source is
// pointed at the target, when the repository does not carry the target or cannot be reached.
// An unknown answer (no curl, an unreadable index) lets the package manager decide.
func (r *provisionRun) checkRepoForUpgrade(w io.Writer) error {
	first := r.cps[0]
	out, err := r.s.captureRoot(r.ctx, first, RepoVersionScript(r.spec))
	if err != nil {
		return fmt.Errorf("check the package repository on %s: %w", first.row.Name, err)
	}
	f := repoVersionFacts(out)
	fmt.Fprintf(w, "%s: package repository %s, Kubernetes %s %s\n", first.row.Name, f.PkgsRepo, r.spec.bareVersion(), f.PkgsVersion)
	if fatal, _ := evaluateVersionFacts(hostFacts{PkgsVersion: f.PkgsVersion, PkgsRepo: f.PkgsRepo}, r.spec.KubernetesVersion); len(fatal) > 0 {
		return errors.New(fatal[0])
	}
	if f.Pkgs == "fail" {
		return fmt.Errorf("%s cannot reach the package repository %s; check DNS, proxy, mirror, or firewall", first.row.Name, f.PkgsRepo)
	}
	return nil
}

// upgradeNode upgrades one node. Control planes run kubeadm first and are drained after it;
// workers are drained first. A failure after the drain leaves the node cordoned on purpose.
func (r *provisionRun) upgradeNode(h loadedHost, w io.Writer) error {
	first := r.cps[0]
	name, total, err := r.nodeName(h)
	if err != nil {
		return err
	}
	drain := total > 1
	if !drain {
		fmt.Fprintf(w, "%s is the only node; skipping drain\n", name)
	}
	drainNode := func() error {
		if !drain {
			return nil
		}
		fmt.Fprintf(w, "draining node %s (%s)\n", name, h.row.Address)
		return r.s.runRoot(r.ctx, first, CordonDrainScript(name), w)
	}
	if r.isControlPlane(h.row.ID) {
		if err := r.s.runRoot(r.ctx, h, UpgradeKubeadmScript(r.spec, h.row.ID == first.row.ID), w); err != nil {
			return err
		}
		if err := drainNode(); err != nil {
			return err
		}
	} else {
		if err := drainNode(); err != nil {
			return err
		}
		if err := r.s.runRoot(r.ctx, h, UpgradeKubeadmScript(r.spec, false), w); err != nil {
			return err
		}
	}
	if err := r.s.runRoot(r.ctx, h, UpgradeKubeletScript(r.spec, r.isControlPlane(h.row.ID)), w); err != nil {
		if drain {
			fmt.Fprintf(w, "node %s stays cordoned; retry the upgrade or run kubectl uncordon %s\n", name, name)
		}
		return err
	}
	if !drain {
		return nil
	}
	return r.s.runRoot(r.ctx, first, UncordonScript(name), w)
}

// finishMaintenance ends a backup, restore, or add-on run. Success leaves the plan succeeded,
// unless an upgrade has not finished; the plan then stays failed so the upgrade is retried.
func (r *provisionRun) finishMaintenance(label string, err error, okMsg string) {
	if err != nil {
		if r.ctx.Err() != nil {
			r.finish(stepCanceled, label+" canceled")
			return
		}
		r.finish(stepFailed, label+" failed: "+err.Error())
		return
	}
	if r.plan.TargetVersion != "" {
		r.finish(stepFailed, okMsg+"; the upgrade to "+r.plan.TargetVersion+" has not finished, so the plan stays failed")
		return
	}
	r.finish(stepSucceeded, okMsg)
}

func singleStep(planID, key, phase string, h loadedHost) []store.ProvisionStep {
	return []store.ProvisionStep{{
		PlanID: planID, Seq: 1, Key: key, Phase: phase, Status: stepPending, HostID: h.row.ID, HostName: h.row.Name,
	}}
}

// StartBackup saves an etcd snapshot on the first control plane under /var/lib/cilikube/backups
// and records it, succeeded or failed, in provision_backups. The host keeps the newest 10
// snapshots; rows of snapshots removed by that rule are deleted.
func (s *ProvisionService) StartBackup(id string) error {
	if err := s.ready(); err != nil {
		return err
	}
	var plan store.ProvisionPlan
	if err := s.db.First(&plan, "id = ?", id).Error; err != nil {
		return fmt.Errorf("plan not found")
	}
	if err := clusterAvailable(plan); err != nil {
		return err
	}
	cps, err := s.loadHosts(decodeIDs(plan.ControlPlaneIDs))
	if err != nil {
		return err
	}
	if len(cps) == 0 {
		return fmt.Errorf("plan has no control plane")
	}
	r, err := s.backupRun(&plan, cps, false)
	if err != nil {
		return err
	}
	return s.startRun(&plan, r, false, func() ([]*store.ProvisionStep, error) {
		return s.replaceSteps(plan.ID, singleStep(plan.ID, "backup", "backup", cps[0]))
	})
}

func (s *ProvisionService) backupRun(plan *store.ProvisionPlan, cps []loadedHost, scheduled bool) (*provisionRun, error) {
	name := "etcd-" + s.clock().Format("20060102-150405")
	var n int64
	if err := s.db.Model(&store.ProvisionBackup{}).Where("plan_id = ? AND name = ?", plan.ID, name).Count(&n).Error; err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, fmt.Errorf("a backup named %s already exists; try again in a second", name)
	}
	return &provisionRun{
		s: s, plan: plan, scheduled: scheduled,
		spec: specForHosts(plan, cps), cps: cps, hosts: map[string]loadedHost{cps[0].row.ID: cps[0]},
		kind: runBackup, backupName: name,
	}, nil
}

func (r *provisionRun) runBackup() {
	r.event("etcd backup %s started, attempt %d", r.backupName, r.plan.Attempt)
	r.finishMaintenance("backup", r.runPhase("backup"), "etcd snapshot "+r.backupName+" saved")
}

// backupEtcd takes the snapshot and stores the backup row whether or not it worked.
func (r *provisionRun) backupEtcd(w io.Writer) error {
	first := r.cps[0]
	row := store.ProvisionBackup{
		Scheduled: r.scheduled, ID: uuid.NewString(), PlanID: r.plan.ID, Name: r.backupName, HostID: first.row.ID, Status: stepFailed,
		KubernetesVersion: r.plan.KubernetesVersion,
	}
	err := r.takeSnapshot(first, &row, w)
	if err != nil {
		row.Message = trimText(redactSecrets(err.Error()), 2000)
	} else {
		row.Status = stepSucceeded
	}
	if werr := r.s.write(func(db *gorm.DB) error { return db.Create(&row).Error }); werr != nil && err == nil {
		err = fmt.Errorf("save backup record: %w", werr)
	}
	return err
}

func (r *provisionRun) takeSnapshot(first loadedHost, row *store.ProvisionBackup, w io.Writer) error {
	name, _, err := r.nodeName(first)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	runErr := r.s.runRoot(r.ctx, first, EtcdBackupScript("etcd-"+name, r.backupName), io.MultiWriter(w, &buf))
	res := parseBackupOutput(buf.String())
	r.forgetPruned(first.row.ID, res.pruned)
	if runErr != nil {
		return fmt.Errorf("%w: %s", runErr, trimText(redactSecrets(strings.TrimSpace(buf.String())), 800))
	}
	if want := backupDir + "/" + r.backupName + ".db"; res.path != want {
		return fmt.Errorf("backup did not report the snapshot path %s", want)
	}
	if !sha256RE.MatchString(res.sha) || res.size <= 0 {
		return fmt.Errorf("backup did not report the snapshot checksum and size")
	}
	row.RemotePath, row.SHA256, row.SizeBytes = res.path, res.sha, res.size
	fmt.Fprintf(w, "snapshot %s: %d bytes, sha256 %s\n", res.path, res.size, res.sha)
	return nil
}

type backupResult struct {
	path, sha string
	size      int64
	pruned    []string
}

func parseBackupOutput(out string) backupResult {
	var res backupResult
	for _, line := range strings.Split(out, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "cilikube-backup: ")
		if !ok {
			continue
		}
		k, v, _ := strings.Cut(rest, "=")
		v = strings.TrimSpace(v)
		switch k {
		case "path":
			res.path = v
		case "sha256":
			res.sha = strings.ToLower(v)
		case "size":
			res.size, _ = strconv.ParseInt(v, 10, 64)
		case "pruned":
			if backupPathRE.MatchString(v) {
				res.pruned = append(res.pruned, v)
			}
		}
	}
	return res
}

// forgetPruned deletes the rows of snapshots the retention rule removed from the host.
func (r *provisionRun) forgetPruned(hostID string, paths []string) {
	if len(paths) == 0 {
		return
	}
	_ = r.s.write(func(db *gorm.DB) error {
		return db.Where("host_id = ? AND remote_path IN ?", hostID, paths).Delete(&store.ProvisionBackup{}).Error
	})
}

func (s *ProvisionService) ListBackups(planID string) ([]BackupView, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	var n int64
	if err := s.db.Model(&store.ProvisionPlan{}).Where("id = ?", planID).Count(&n).Error; err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, fmt.Errorf("plan not found")
	}
	var rows []store.ProvisionBackup
	if err := s.db.Where("plan_id = ?", planID).Order("created_at desc").Find(&rows).Error; err != nil {
		return nil, err
	}
	names := map[string]string{}
	var hosts []store.ProvisionHost
	if err := s.db.Select("id", "name").Find(&hosts).Error; err == nil {
		for _, h := range hosts {
			names[h.ID] = h.Name
		}
	}
	out := make([]BackupView, 0, len(rows))
	for _, row := range rows {
		out = append(out, toBackupView(row, names[row.HostID]))
	}
	return out, nil
}

func toBackupView(row store.ProvisionBackup, hostName string) BackupView {
	return BackupView{
		Scheduled: row.Scheduled, ID: row.ID, PlanID: row.PlanID, Name: row.Name, HostID: row.HostID, HostName: hostName,
		RemotePath: row.RemotePath, SizeBytes: row.SizeBytes, SHA256: row.SHA256, KubernetesVersion: row.KubernetesVersion,
		Status: row.Status, Message: row.Message, CreatedAt: row.CreatedAt,
	}
}

func (s *ProvisionService) loadBackup(planID, backupID string) (store.ProvisionBackup, error) {
	var row store.ProvisionBackup
	if err := s.db.First(&row, "id = ? AND plan_id = ?", backupID, planID).Error; err != nil {
		return row, fmt.Errorf("backup not found")
	}
	return row, nil
}

func (s *ProvisionService) planIsRunning(planID string) bool {
	s.mu.Lock()
	running := s.runningID == planID
	s.mu.Unlock()
	if running {
		return true
	}
	if s.coordinator != nil {
		var active int64
		if err := s.db.Model(&store.JobLease{}).Where("name = ? AND reference = ? AND expires_at > CURRENT_TIMESTAMP", "provision", planID).Count(&active).Error; err != nil || active > 0 {
			return true
		}
	}
	var plan store.ProvisionPlan
	return s.db.Select("status").First(&plan, "id = ?", planID).Error == nil && plan.Status == "running"
}

// DeleteBackup removes the snapshot file before deleting its row. If a valid snapshot path
// cannot be removed, the row is retained so the file is not orphaned and deletion can be retried.
func (s *ProvisionService) DeleteBackup(ctx context.Context, planID, backupID string) (fileRemoved bool, warning string, err error) {
	if err := s.ready(); err != nil {
		return false, "", err
	}
	_, release, err := s.acquire("backup-delete:" + planID)
	if err != nil {
		return false, "", err
	}
	defer release()
	row, err := s.loadBackup(planID, backupID)
	if err != nil {
		return false, "", err
	}
	if s.planIsRunning(planID) {
		return false, "", fmt.Errorf("plan is running; delete the backup after it finishes")
	}
	switch {
	case row.RemotePath == "":
		fileRemoved = true
	case !backupPathRE.MatchString(row.RemotePath):
		warning = "the stored path is not a cilikube backup path; the file was left alone"
	default:
		h, herr := s.loadHost(row.HostID)
		if herr != nil {
			return false, "", fmt.Errorf("host is gone; backup record was kept: %w", herr)
		}
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		_, rerr := s.captureRoot(cctx, h, BackupDeleteScript(row.RemotePath))
		cancel()
		if rerr != nil {
			return false, "", fmt.Errorf("could not remove %s; backup record was kept: %s", row.RemotePath, trimText(rerr.Error(), 500))
		}
		fileRemoved = true
	}
	if err := s.write(func(db *gorm.DB) error {
		return db.Delete(&store.ProvisionBackup{}, "id = ?", row.ID).Error
	}); err != nil {
		return fileRemoved, warning, err
	}
	return fileRemoved, warning, nil
}

// BackupForDownload returns a succeeded backup whose file can be streamed.
func (s *ProvisionService) BackupForDownload(planID, backupID string) (*BackupView, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	row, err := s.loadBackup(planID, backupID)
	if err != nil {
		return nil, err
	}
	if row.Status != stepSucceeded || !backupPathRE.MatchString(row.RemotePath) {
		return nil, fmt.Errorf("backup %s has no snapshot file", row.Name)
	}
	view := toBackupView(row, "")
	return &view, nil
}

// DownloadBackup streams the snapshot file from its host to w over SSH.
func (s *ProvisionService) DownloadBackup(ctx context.Context, planID, backupID string, w io.Writer) error {
	view, err := s.BackupForDownload(planID, backupID)
	if err != nil {
		return err
	}
	h, err := s.loadHost(view.HostID)
	if err != nil {
		return err
	}
	return s.streamRoot(ctx, h, BackupFileScript(view.RemotePath), w)
}

// StartRestore restores etcd from a backup on a single control plane cluster, then verifies the
// nodes. An HA cluster is refused: every etcd member would need a coordinated restore.
func (s *ProvisionService) StartRestore(planID, backupID string) error {
	if err := s.ready(); err != nil {
		return err
	}
	var plan store.ProvisionPlan
	if err := s.db.First(&plan, "id = ?", planID).Error; err != nil {
		return fmt.Errorf("plan not found")
	}
	if plan.Topology != "single" {
		return fmt.Errorf("restore is only supported for a single control plane; an HA cluster needs a coordinated etcd restore on every member, which cilikube does not run")
	}
	if err := clusterAvailable(plan); err != nil {
		return err
	}
	cpIDs := decodeIDs(plan.ControlPlaneIDs)
	if len(cpIDs) != 1 {
		return fmt.Errorf("restore needs exactly one control plane")
	}
	backup, err := s.loadBackup(plan.ID, backupID)
	if err != nil {
		return err
	}
	if backup.Status != stepSucceeded || !backupPathRE.MatchString(backup.RemotePath) || !sha256RE.MatchString(backup.SHA256) {
		return fmt.Errorf("backup %s did not succeed and cannot be restored", backup.Name)
	}
	if backup.HostID != cpIDs[0] {
		return fmt.Errorf("backup %s is stored on a host that is no longer the control plane", backup.Name)
	}
	if err := restoreVersionAllowed(plan, backup); err != nil {
		return err
	}
	cps, err := s.loadHosts(cpIDs)
	if err != nil {
		return err
	}
	workerIDs := decodeIDs(plan.WorkerIDs)
	steps := []store.ProvisionStep{
		{PlanID: plan.ID, Seq: 1, Key: "restore", Phase: "restore", Status: stepPending, HostID: cps[0].row.ID, HostName: cps[0].row.Name},
		{PlanID: plan.ID, Seq: 2, Key: "verify", Phase: "verify", Status: stepPending, HostID: cps[0].row.ID, HostName: cps[0].row.Name},
	}
	r := &provisionRun{
		spec: specForHosts(&plan, cps), cps: cps, hosts: map[string]loadedHost{cps[0].row.ID: cps[0]},
		kind: runRestore, backup: &backup, nodeCount: 1 + len(workerIDs),
		restoreTS: s.clock().Format("20060102-150405"),
	}
	return s.startRun(&plan, r, false, func() ([]*store.ProvisionStep, error) {
		return s.replaceSteps(plan.ID, steps)
	})
}

func (r *provisionRun) runRestore() {
	r.event("restore of etcd snapshot %s started, attempt %d", r.backup.Name, r.plan.Attempt)
	var err error
	for _, phase := range []string{"restore", "verify"} {
		if err = r.runPhase(phase); err != nil {
			break
		}
	}
	r.finishMaintenance("restore", err, "etcd restored from "+r.backup.Name)
}

// StartAddons installs add-ons on a finished cluster. On success they are merged into the plan.
func (s *ProvisionService) StartAddons(id string, addons []string) error {
	if err := s.ready(); err != nil {
		return err
	}
	var plan store.ProvisionPlan
	if err := s.db.First(&plan, "id = ?", id).Error; err != nil {
		return fmt.Errorf("plan not found")
	}
	if err := clusterAvailable(plan); err != nil {
		return err
	}
	list, err := normalizeAddons(addons)
	if err != nil {
		return err
	}
	if plan.OfflineBundleID != "" {
		b, err := s.bundleInfo(plan.OfflineBundleID)
		if err != nil {
			return err
		}
		for _, a := range list {
			if !slices.Contains(b.Addons, a) {
				return fmt.Errorf("offline bundle does not include %s", a)
			}
		}
	}
	if len(list) == 0 {
		return fmt.Errorf("choose at least one add-on")
	}
	cps, err := s.loadHosts(decodeIDs(plan.ControlPlaneIDs))
	if err != nil {
		return err
	}
	if len(cps) == 0 {
		return fmt.Errorf("plan has no control plane")
	}
	r := &provisionRun{
		spec: specForHosts(&plan, cps), cps: cps, hosts: map[string]loadedHost{cps[0].row.ID: cps[0]},
		kind: runAddons, addons: list,
	}
	return s.startRun(&plan, r, false, func() ([]*store.ProvisionStep, error) {
		return s.replaceSteps(plan.ID, singleStep(plan.ID, "addons", "addons", cps[0]))
	})
}

func (r *provisionRun) runAddons() {
	label := strings.Join(r.addons, ", ")
	r.event("add-ons %s started, attempt %d", label, r.plan.Attempt)
	err := r.runPhase("addons")
	if err == nil {
		merged, _ := normalizeAddons(append(decodeAddons(r.plan.Addons), r.addons...))
		raw := encodeAddons(merged)
		if err = r.s.write(func(db *gorm.DB) error {
			return db.Model(&store.ProvisionPlan{}).Where("id = ?", r.plan.ID).Update("addons", raw).Error
		}); err == nil {
			r.plan.Addons = raw
		}
	}
	r.finishMaintenance("add-ons", err, "add-ons installed: "+label)
}

// normalizeAddons validates names and returns them in install order without duplicates.
func normalizeAddons(in []string) ([]string, error) {
	want := map[string]bool{}
	for _, name := range in {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			continue
		}
		if _, ok := addonRollouts[name]; !ok {
			return nil, fmt.Errorf("add-on %s is not supported; choose from %s", name, strings.Join(supportedAddons, ", "))
		}
		want[name] = true
	}
	out := []string{}
	for _, name := range supportedAddons {
		if want[name] {
			out = append(out, name)
		}
	}
	return out, nil
}

func decodeAddons(raw string) []string {
	names := []string{}
	for _, part := range strings.Split(raw, ",") {
		if _, ok := addonRollouts[strings.TrimSpace(part)]; ok {
			names = append(names, strings.TrimSpace(part))
		}
	}
	out, _ := normalizeAddons(names)
	return out
}

func encodeAddons(names []string) string {
	return strings.Join(names, ",")
}

// maskURLPassword hides the password of a URL such as http://user:pass@host as http://user:***@host.
func maskURLPassword(raw string) string {
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok {
		return raw
	}
	authority := rest
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		authority = rest[:i]
	}
	at := strings.LastIndex(authority, "@")
	if at < 0 {
		return raw
	}
	user, _, hasPassword := strings.Cut(authority[:at], ":")
	if !hasPassword {
		return raw
	}
	return scheme + "://" + user + maskedPassword + rest[at+1:]
}

// unmaskURL returns stored when incoming is exactly the masked form of stored, so a form that
// sends back the masked value keeps the real password.
func unmaskURL(incoming, stored string) string {
	if stored != "" && strings.Contains(incoming, maskedPassword) && incoming == maskURLPassword(stored) {
		return stored
	}
	return incoming
}

// cleanStaleMember runs before a control plane join. When the joining host's API server is not
// ready, a previous join may have stopped after adding the host to etcd; the member whose peer
// URL uses the host's address and the host's Node are then removed through the first control
// plane, so kubeadm reset and join start clean. Problems are printed as warnings; the join
// reports its own error if the member is still there.
func (r *provisionRun) cleanStaleMember(h loadedHost, w io.Writer) {
	ip := advertiseIP(h)
	if ip == "" {
		fmt.Fprintln(w, "warning: host address is not an IP; skipping the stale etcd member check")
		return
	}
	probe, err := r.s.captureRoot(r.ctx, h, LocalAPIProbeScript(r.spec.APIPort))
	if err != nil {
		fmt.Fprintf(w, "warning: could not probe the local API server: %s\n", err)
		return
	}
	if strings.Contains(probe, "api=ready") {
		fmt.Fprintln(w, "local API server is ready; no etcd cleanup needed")
		return
	}
	first := r.cps[0]
	firstName, _, err := r.nodeName(first)
	if err != nil {
		fmt.Fprintf(w, "warning: skipping the stale etcd member check: %s\n", err)
		return
	}
	r.mu.Lock()
	hostname := r.facts[h.row.ID].Hostname
	r.mu.Unlock()
	if hostname == "" {
		hostname = h.row.Hostname
	}
	node := strings.ToLower(strings.TrimSpace(hostname))
	if node == firstName {
		node = ""
	}
	fmt.Fprintf(w, "==> checking etcd for a stale member at %s\n", ip)
	if err := r.s.runRoot(r.ctx, first, EtcdMemberCleanupScript("etcd-"+firstName, ip, node), w); err != nil {
		fmt.Fprintf(w, "warning: stale etcd member cleanup failed: %s\n", err)
	}
}
