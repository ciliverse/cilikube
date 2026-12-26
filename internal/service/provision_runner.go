package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"gorm.io/gorm"
)

const (
	stepPending   = "pending"
	stepRunning   = "running"
	stepSucceeded = "succeeded"
	stepFailed    = "failed"
	stepCanceled  = "canceled"

	maxStepOutput = 64 * 1024
	maxPlanLog    = 64 * 1024

	runInstall   = "install"
	runScale     = "scale"
	runUninstall = "uninstall"
	runCheck     = "check"
	runUpgrade   = "upgrade"
	runBackup    = "backup"
	runRestore   = "restore"
	runAddons    = "addons"

	// maxParallelHosts caps concurrent SSH sessions in one parallel phase.
	maxParallelHosts = 10
)

var (
	phaseOrder     = []string{"preflight", "prepare", "init", "network", "join", "verify", "addons", "import"}
	secretFlagRE   = regexp.MustCompile(`(--token|--certificate-key)(\s+|=)\S+`)
	kubeServerRE   = regexp.MustCompile(`(?m)^(\s*server:\s*)https://\S+$`)
	errPlanRunning = errors.New("another deploy is already running")
)

// Start launches a deploy. Mode "resume" keeps steps that already succeeded and reruns the rest;
// a plan that only ran a check, or never ran an install, resumes as a fresh run.
// Mode "check" runs only the preflight steps; any other mode starts over with fresh steps.
func (s *ProvisionService) Start(id, mode string) error {
	return s.start(id, mode, nil)
}

func (s *ProvisionService) ResumeWithCNIRepository(id, repo string) error {
	return s.start(id, "resume", &repo)
}

func (s *ProvisionService) start(id, mode string, override *string) error {
	if err := s.ready(); err != nil {
		return err
	}
	switch mode {
	case "", "fresh", "resume", runCheck:
	default:
		return fmt.Errorf("run mode must be fresh, resume, or check")
	}
	var plan store.ProvisionPlan
	if err := s.db.First(&plan, "id = ?", id).Error; err != nil {
		return fmt.Errorf("plan not found")
	}
	if plan.Status == "running" {
		return fmt.Errorf("plan is already running")
	}
	if err := noPendingUpgrade(plan); err != nil {
		return err
	}
	if mode == runCheck {
		if err := checkAllowed(plan.Status, plan.Attempt); err != nil {
			return err
		}
	} else if err := installAllowed(plan); err != nil {
		return err
	}
	repoChanged := false
	if override != nil {
		if plan.Attempt == 0 || (plan.Status != "failed" && plan.Status != "canceled") {
			return errors.New("changing the network plugin repository on resume requires a stopped install")
		}
		repo := strings.TrimRight(strings.TrimSpace(*override), "/")
		if err := validateCNIRepository(plan.CNI, repo); err != nil {
			return err
		}
		repoChanged = plan.CNIImageRepository != repo
		plan.CNIImageRepository = repo
	}
	cpIDs := decodeIDs(plan.ControlPlaneIDs)
	workerIDs := decodeIDs(plan.WorkerIDs)
	if plan.Topology == "ha" && len(cpIDs) != 3 || plan.Topology != "ha" && len(cpIDs) != 1 {
		return fmt.Errorf("control plane count does not match topology %s", plan.Topology)
	}
	cps, err := s.loadHosts(cpIDs)
	if err != nil {
		return err
	}
	workers, err := s.loadHosts(workerIDs)
	if err != nil {
		return err
	}

	ctx, release, err := s.acquireSelectedPlan(&plan)
	if err != nil {
		return err
	}
	all := append(append([]loadedHost{}, cps...), workers...)
	spec := specForHosts(&plan, all)
	if err := s.configureOffline(&plan, &spec); err != nil {
		release()
		return err
	}
	if spec.Offline != nil && override != nil && repoChanged {
		release()
		return errors.New("the bound offline bundle defines the CNI image repository")
	}
	check := mode == runCheck
	resume := mode == "resume" && plan.Status != "checked" && plan.Attempt > 0
	var steps []*store.ProvisionStep
	if check {
		steps, err = s.replaceSteps(plan.ID, buildCheckSteps(plan.ID, all))
	} else {
		steps, err = s.prepareSteps(&plan, cps, workers, resume, repoChanged)
	}
	if err != nil {
		release()
		return err
	}
	firstRun := plan.Attempt == 0
	if err := s.markPlanRunning(&plan, resume, !check); err != nil {
		release()
		return err
	}

	hosts := map[string]loadedHost{}
	for _, h := range all {
		hosts[h.row.ID] = h
	}
	if spec.EndpointMode == "node" {
		spec.ExtraSANs = append(spec.ExtraSANs, cps[0].row.Address)
	}
	kind := runInstall
	if check {
		kind = runCheck
	}
	r := &provisionRun{
		s: s, ctx: ctx, plan: &plan, spec: spec, cps: cps, workers: workers, hosts: hosts,
		steps: steps, firstRun: firstRun, resume: resume, kind: kind, facts: map[string]hostFacts{},
		addons: decodeAddons(plan.Addons),
	}
	go func() {
		defer release()
		r.run()
	}()
	return nil
}

// StartScale adds and removes workers on a finished install.
// It always replaces the plan's steps with a fresh scale list and does not resume a
// scale that stopped halfway. WorkerIDs are updated after each successful join or
// remove, so the next scale sees the hosts that actually joined or left.
func (s *ProvisionService) StartScale(id string, add, remove []string) error {
	if err := s.ready(); err != nil {
		return err
	}
	var plan store.ProvisionPlan
	if err := s.db.First(&plan, "id = ?", id).Error; err != nil {
		return fmt.Errorf("plan not found")
	}
	if err := scaleAllowed(plan); err != nil {
		return err
	}
	if err := noPendingUpgrade(plan); err != nil {
		return err
	}
	add, remove, err := normalizeIDList(add, remove)
	if err != nil {
		return err
	}
	cpIDs := decodeIDs(plan.ControlPlaneIDs)
	workerIDs := decodeIDs(plan.WorkerIDs)
	if err := validateScaleHosts(cpIDs, workerIDs, add, remove); err != nil {
		return err
	}
	if err := s.hostsExist(add); err != nil {
		return err
	}
	cps, err := s.loadHosts(cpIDs)
	if err != nil {
		return err
	}
	if len(cps) == 0 {
		return fmt.Errorf("plan has no control plane")
	}
	adds, err := s.loadHosts(add)
	if err != nil {
		return err
	}
	removes, err := s.loadHosts(remove)
	if err != nil {
		return err
	}
	finalIDs := scaledWorkers(workerIDs, add, remove)
	finalWorkers, err := s.loadHosts(finalIDs)
	if err != nil {
		return err
	}

	ctx, release, err := s.acquireSelectedPlan(&plan)
	if err != nil {
		return err
	}
	spec := specForHosts(&plan, append(append([]loadedHost{}, cps...), finalWorkers...))
	if err := s.configureOffline(&plan, &spec); err != nil {
		release()
		return err
	}
	if spec.Offline != nil && len(adds) > 0 {
		if err := s.checkLiveBundle(ctx, plan, *spec.Offline); err != nil {
			release()
			return err
		}
	}
	steps, err := s.replaceSteps(plan.ID, buildScaleSteps(plan.ID, removes, adds, cps[0]))
	if err != nil {
		release()
		return err
	}
	if err := s.markPlanRunning(&plan, false, true); err != nil {
		release()
		return err
	}

	hosts := map[string]loadedHost{}
	for _, h := range append(append(append([]loadedHost{}, cps...), finalWorkers...), removes...) {
		hosts[h.row.ID] = h
	}
	known := map[string]string{}
	for _, h := range append(append([]loadedHost{}, cps...), finalWorkers...) {
		if h.row.Hostname != "" {
			known[h.row.ID] = h.row.Hostname
		}
	}
	// Added hosts are not members yet; their preflight hostnames are checked against known.
	for _, id := range add {
		delete(known, id)
	}
	r := &provisionRun{
		s: s, ctx: ctx, plan: &plan, spec: spec,
		cps: cps, workers: finalWorkers, hosts: hosts,
		steps: steps, firstRun: true, kind: runScale, nodeCount: len(cps) + len(finalWorkers),
		finalWorkers: finalIDs, knownHosts: known, facts: map[string]hostFacts{},
	}
	go func() {
		defer release()
		r.run()
	}()
	return nil
}

// StartUninstall resets every host in the plan, workers first and the first control plane last.
// Resets keep going after a host fails. The plan is uninstalled only when every reset succeeds.
// deleteCluster removes the imported cluster and clears ClusterID; the plan and its hosts stay.
func (s *ProvisionService) StartUninstall(id string, deleteCluster bool) error {
	if err := s.ready(); err != nil {
		return err
	}
	var plan store.ProvisionPlan
	if err := s.db.First(&plan, "id = ?", id).Error; err != nil {
		return fmt.Errorf("plan not found")
	}
	if err := uninstallAllowed(plan); err != nil {
		return err
	}
	cpIDs := decodeIDs(plan.ControlPlaneIDs)
	workerIDs := decodeIDs(plan.WorkerIDs)
	cps, err := s.loadHosts(cpIDs)
	if err != nil {
		return err
	}
	workers, err := s.loadHosts(workerIDs)
	if err != nil {
		return err
	}

	ctx, release, err := s.acquireSelectedPlan(&plan)
	if err != nil {
		return err
	}
	steps, err := s.replaceSteps(plan.ID, buildUninstallSteps(plan.ID, cps, workers))
	if err != nil {
		release()
		return err
	}
	if err := s.markPlanRunning(&plan, false, true); err != nil {
		release()
		return err
	}
	all := append(append([]loadedHost{}, cps...), workers...)
	hosts := map[string]loadedHost{}
	for _, h := range all {
		hosts[h.row.ID] = h
	}
	r := &provisionRun{
		s: s, ctx: ctx, plan: &plan, spec: specForHosts(&plan, all), cps: cps, workers: workers, hosts: hosts,
		steps: steps, kind: runUninstall, deleteCluster: deleteCluster, facts: map[string]hostFacts{},
	}
	go func() {
		defer release()
		r.run()
	}()
	return nil
}

// acquire reserves the single deploy slot. release clears it and cancels the run context.
func (s *ProvisionService) acquire(id string) (context.Context, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.draining || s.runningID != "" {
		return nil, nil, errPlanRunning
	}
	ctx, cancel := context.WithCancel(context.Background())
	stop := func() {}
	if s.coordinator != nil {
		lease, err := s.coordinator.Claim(ctx, "provision", id, store.DefaultLeaseDuration)
		if err != nil {
			cancel()
			if errors.Is(err, store.ErrLeaseBusy) {
				return nil, nil, errPlanRunning
			}
			return nil, nil, err
		}
		s.lease.Store(lease)
		stop = lease.Hold(cancel)
	}
	s.runDone = make(chan struct{})
	s.runningID, s.cancel = id, cancel
	release := func() {
		cancel()
		s.mu.Lock()
		stop()
		s.lease.Store(nil)
		s.runningID, s.cancel = "", nil
		close(s.runDone)
		s.runDone = nil
		s.mu.Unlock()
	}
	return ctx, release, nil
}

// markPlanRunning sets the plan running. countAttempt is false for a check, which installs
// nothing, so a checked plan still counts as never run.
func (s *ProvisionService) markPlanRunning(plan *store.ProvisionPlan, keepLog, countAttempt bool) error {
	now := time.Now()
	if countAttempt {
		plan.Attempt++
	}
	plan.Status = "running"
	plan.StartedAt = &now
	plan.FinishedAt = nil
	if !keepLog {
		plan.Log = ""
	}
	return s.write(func(db *gorm.DB) error {
		return db.Model(&store.ProvisionPlan{}).Where("id = ?", plan.ID).Updates(map[string]any{
			"status": plan.Status, "attempt": plan.Attempt, "started_at": plan.StartedAt,
			"finished_at": nil, "log": plan.Log, "cni_image_repository": plan.CNIImageRepository,
		}).Error
	})
}

func scaleAllowed(plan store.ProvisionPlan) error {
	if plan.Status == "running" {
		return fmt.Errorf("plan is already running")
	}
	if plan.Status == "succeeded" || (plan.ClusterID != "" && (plan.Status == "failed" || plan.Status == "canceled")) {
		return nil
	}
	return fmt.Errorf("plan must be a finished install before it can scale")
}

// installAllowed prevents the generic run endpoint from being used as a day-2 operation.
// Once a cluster was imported, reinstalling can create a duplicate cluster record and can
// mutate live nodes. It must be uninstalled (and its imported record removed) first.
func installAllowed(plan store.ProvisionPlan) error {
	if plan.ClusterID != "" {
		return fmt.Errorf("plan already has an installed cluster; uninstall it before deploying again")
	}
	switch plan.Status {
	case "draft", "checked", "failed", "canceled", "dry_run", "uninstalled":
		return nil
	default:
		return fmt.Errorf("plan cannot be deployed from status %s", plan.Status)
	}
}

func uninstallAllowed(plan store.ProvisionPlan) error {
	if plan.Status == "running" {
		return fmt.Errorf("plan is already running")
	}
	switch plan.Status {
	case "succeeded", "failed", "canceled", "dry_run":
		if plan.Attempt == 0 {
			return fmt.Errorf("plan has never run an install; there is nothing to uninstall")
		}
		return nil
	default:
		return fmt.Errorf("plan cannot be uninstalled from status %s", plan.Status)
	}
}

// checkAllowed limits a preflight-only run to plans that have not installed a cluster.
// A failed or canceled install has already changed the hosts, so its preflight would no
// longer describe a first run.
func checkAllowed(status string, attempt int) error {
	switch status {
	case "draft", "checked":
		return nil
	case "failed", "canceled":
		if attempt == 0 {
			return nil
		}
		return fmt.Errorf("plan already ran an install; resume or redeploy instead of a check")
	default:
		return fmt.Errorf("plan cannot be checked from status %s", status)
	}
}

func normalizeIDList(add, remove []string) ([]string, []string, error) {
	clean := func(ids []string) ([]string, error) {
		out := make([]string, 0, len(ids))
		seen := map[string]bool{}
		for _, id := range ids {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			if seen[id] {
				return nil, fmt.Errorf("host %s is listed more than once", id)
			}
			seen[id] = true
			out = append(out, id)
		}
		return out, nil
	}
	var err error
	if add, err = clean(add); err != nil {
		return nil, nil, err
	}
	if remove, err = clean(remove); err != nil {
		return nil, nil, err
	}
	return add, remove, nil
}

func validateScaleHosts(cpIDs, workerIDs, add, remove []string) error {
	if len(add) == 0 && len(remove) == 0 {
		return fmt.Errorf("add or remove at least one worker")
	}
	cp := idSet(cpIDs)
	wk := idSet(workerIDs)
	rm := idSet(remove)
	for _, id := range add {
		if rm[id] {
			return fmt.Errorf("host %s cannot be added and removed in the same scale", id)
		}
	}
	for _, id := range add {
		switch {
		case cp[id]:
			return fmt.Errorf("host %s is a control plane", id)
		case wk[id]:
			return fmt.Errorf("host %s is already a worker", id)
		}
	}
	for _, id := range remove {
		switch {
		case cp[id]:
			return fmt.Errorf("control plane hosts cannot be removed by scale")
		case !wk[id]:
			return fmt.Errorf("host %s is not a worker in this plan", id)
		}
	}
	return nil
}

func idSet(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

func scaledWorkers(current, add, remove []string) []string {
	rm := idSet(remove)
	seen := map[string]bool{}
	out := make([]string, 0, len(current)+len(add))
	for _, id := range current {
		if rm[id] || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	for _, id := range add {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// Cancel stops the running deploy. Steps in flight are marked canceled.
func (s *ProvisionService) Cancel(id string) error {
	if strings.Contains(id, ":") {
		return errors.New("use the operation's own pause control")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runningID != id || s.cancel == nil {
		if s.coordinator != nil {
			return s.coordinator.Cancel(context.Background(), "provision", id)
		}
		return fmt.Errorf("plan is not running")
	}
	s.cancel()
	return nil
}

func (s *ProvisionService) loadHosts(ids []string) ([]loadedHost, error) {
	out := make([]loadedHost, 0, len(ids))
	for _, id := range ids {
		h, err := s.loadHost(id)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}

func (s *ProvisionService) prepareSteps(plan *store.ProvisionPlan, cps, workers []loadedHost, resume, repoChanged bool) ([]*store.ProvisionStep, error) {
	want := buildSteps(plan.ID, cps, workers, decodeAddons(plan.Addons))
	return s.reuseSteps(plan.ID, want, resume, func(previous []store.ProvisionStep) []string {
		for _, step := range previous {
			if step.Key == "verify" && (step.Status != stepSucceeded || repoChanged) && plan.CNI != "cilium" {
				return []string{"preflight", "network", "verify"}
			}
		}
		return []string{"preflight"}
	})
}

// reuseSteps keeps the stored steps when resume is set and they match want key for key:
// succeeded steps stay done unless rerun says otherwise, and the rest go back to pending.
// Anything else replaces the steps with want.
func (s *ProvisionService) reuseSteps(planID string, want []store.ProvisionStep, resume bool, rerun func([]store.ProvisionStep) []string) ([]*store.ProvisionStep, error) {
	var existing []store.ProvisionStep
	if err := s.db.Where("plan_id = ?", planID).Order("seq").Find(&existing).Error; err != nil {
		return nil, err
	}
	if resume && sameStepKeys(existing, want) {
		var phases []string
		if rerun != nil {
			phases = rerun(existing)
		}
		out := make([]*store.ProvisionStep, 0, len(existing))
		for i := range existing {
			step := &existing[i]
			if step.Status != stepSucceeded || slices.Contains(phases, step.Phase) {
				step.Status, step.Message, step.Output, step.StartedAt, step.FinishedAt = stepPending, "", "", nil, nil
				step.CheckReport = ""
			}
			out = append(out, step)
		}
		err := s.write(func(db *gorm.DB) error {
			for _, step := range out {
				if err := db.Save(step).Error; err != nil {
					return err
				}
			}
			return nil
		})
		return out, err
	}
	return s.replaceSteps(planID, want)
}

func (s *ProvisionService) replaceSteps(planID string, want []store.ProvisionStep) ([]*store.ProvisionStep, error) {
	out := make([]*store.ProvisionStep, 0, len(want))
	err := s.write(func(db *gorm.DB) error {
		if err := db.Where("plan_id = ?", planID).Delete(&store.ProvisionStep{}).Error; err != nil {
			return err
		}
		for i := range want {
			if err := db.Create(&want[i]).Error; err != nil {
				return err
			}
			out = append(out, &want[i])
		}
		return nil
	})
	return out, err
}

// buildSteps is a full install. The addons step runs after verify and before import when the
// plan selects add-ons.
func buildSteps(planID string, cps, workers []loadedHost, addons []string) []store.ProvisionStep {
	var out []store.ProvisionStep
	add := func(phase, key string, h *loadedHost) {
		step := store.ProvisionStep{PlanID: planID, Seq: len(out) + 1, Key: key, Phase: phase, Status: stepPending}
		if h != nil {
			step.HostID, step.HostName = h.row.ID, h.row.Name
		}
		out = append(out, step)
	}
	all := append(append([]loadedHost{}, cps...), workers...)
	for i := range all {
		add("preflight", "preflight:"+all[i].row.ID, &all[i])
	}
	for i := range all {
		add("prepare", "prepare:"+all[i].row.ID, &all[i])
	}
	add("init", "init", &cps[0])
	add("network", "network", &cps[0])
	for i := 1; i < len(cps); i++ {
		add("join", "join-cp:"+cps[i].row.ID, &cps[i])
	}
	for i := range workers {
		add("join", "join-worker:"+workers[i].row.ID, &workers[i])
	}
	add("verify", "verify", &cps[0])
	if len(addons) > 0 {
		add("addons", "addons", &cps[0])
	}
	add("import", "import", nil)
	return out
}

// buildScaleSteps is a fresh scale: drain and reset each removed worker, then preflight,
// prepare, and join each added worker, then verify on the first control plane.
// StartScale replaces any previous steps with this list. A scale is not resumed mid-way.
func buildScaleSteps(planID string, removes, adds []loadedHost, first loadedHost) []store.ProvisionStep {
	var out []store.ProvisionStep
	add := func(phase, key string, h *loadedHost) {
		step := store.ProvisionStep{PlanID: planID, Seq: len(out) + 1, Key: key, Phase: phase, Status: stepPending}
		if h != nil {
			step.HostID, step.HostName = h.row.ID, h.row.Name
		}
		out = append(out, step)
	}
	for i := range removes {
		add("remove", "drain:"+removes[i].row.ID, &removes[i])
		add("remove", "reset:"+removes[i].row.ID, &removes[i])
	}
	for i := range adds {
		add("preflight", "preflight:"+adds[i].row.ID, &adds[i])
	}
	for i := range adds {
		add("prepare", "prepare:"+adds[i].row.ID, &adds[i])
	}
	for i := range adds {
		add("join", "join-worker:"+adds[i].row.ID, &adds[i])
	}
	add("verify", "verify", &first)
	return out
}

// buildCheckSteps is a preflight on every host and nothing else.
func buildCheckSteps(planID string, hosts []loadedHost) []store.ProvisionStep {
	out := make([]store.ProvisionStep, 0, len(hosts))
	for i, h := range hosts {
		out = append(out, store.ProvisionStep{
			PlanID: planID, Seq: i + 1, Key: "preflight:" + h.row.ID, Phase: "preflight",
			HostID: h.row.ID, HostName: h.row.Name, Status: stepPending,
		})
	}
	return out
}

// buildUninstallSteps resets workers, then the extra control planes, then the first control plane.
func buildUninstallSteps(planID string, cps, workers []loadedHost) []store.ProvisionStep {
	ordered := make([]loadedHost, 0, len(workers)+len(cps))
	ordered = append(ordered, workers...)
	if len(cps) > 1 {
		ordered = append(ordered, cps[1:]...)
	}
	if len(cps) > 0 {
		ordered = append(ordered, cps[0])
	}
	out := make([]store.ProvisionStep, 0, len(ordered))
	for i, h := range ordered {
		out = append(out, store.ProvisionStep{
			PlanID: planID, Seq: i + 1, Key: "reset:" + h.row.ID, Phase: "uninstall",
			HostID: h.row.ID, HostName: h.row.Name, Status: stepPending,
		})
	}
	return out
}

func sameStepKeys(a, b []store.ProvisionStep) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Key != b[i].Key {
			return false
		}
	}
	return true
}

type provisionRun struct {
	scheduled bool
	s         *ProvisionService
	ctx       context.Context
	plan      *store.ProvisionPlan
	spec      PlanSpec
	cps       []loadedHost
	workers   []loadedHost
	hosts     map[string]loadedHost
	steps     []*store.ProvisionStep
	firstRun  bool
	resume    bool
	kind      string
	nodeCount int
	// deleteCluster removes the imported cluster after a successful uninstall.
	deleteCluster bool
	finalWorkers  []string
	// knownHosts are hostnames already in the cluster, used to reject a scale add with a duplicate name.
	knownHosts map[string]string
	// addons are installed by the addons step: the plan's list for an install, the request for an add-on run.
	addons []string
	// target is the version an upgrade run moves to.
	target string
	// backupName names the snapshot of a backup run; backup is the snapshot a restore run uses.
	backupName string
	backup     *store.ProvisionBackup
	restoreTS  string

	mu      sync.Mutex
	facts   map[string]hostFacts
	join    string
	certKey string
	logMu   sync.Mutex
}

func (r *provisionRun) run() {
	defer func() {
		if recovered := recover(); recovered != nil {
			r.finish(stepFailed, fmt.Sprintf("%s failed after an internal panic: %v", r.kind, recovered))
		}
	}()
	switch r.kind {
	case runScale:
		r.runScale()
	case runUninstall:
		r.runUninstall()
	case runCheck:
		r.runCheck()
	case runUpgrade:
		r.runUpgrade()
	case runBackup:
		r.runBackup()
	case runRestore:
		r.runRestore()
	case runAddons:
		r.runAddons()
	default:
		r.runInstall()
	}
}

// runCheck runs preflight on every host and the duplicate hostname check. The plan ends
// checked when everything passes and failed otherwise; hosts and topology are untouched.
func (r *provisionRun) runCheck() {
	r.event("preflight check started")
	r.event("%s", r.spec.summary())
	if err := r.runPhase("preflight"); err != nil {
		if r.ctx.Err() != nil {
			r.finish(stepCanceled, "check canceled")
			return
		}
		r.finish(stepFailed, "check failed: "+err.Error())
		return
	}
	if err := r.checkHostnames(); err != nil {
		r.finish(stepFailed, "check failed: "+err.Error())
		return
	}
	r.finish("checked", "preflight completed without blocking issues")
}

func (r *provisionRun) runInstall() {
	if r.resume {
		r.event("resuming from the first unfinished step, attempt %d", r.plan.Attempt)
	} else {
		r.event("deploy started, attempt %d", r.plan.Attempt)
	}
	r.event("%s", r.spec.summary())
	if k8s.IsShowcase() {
		r.event("showcase mode: no SSH, no package install, cluster import skipped")
	}
	for _, phase := range phaseOrder {
		if err := r.runPhase(phase); err != nil {
			if r.ctx.Err() != nil {
				r.finish(stepCanceled, "deploy canceled")
				return
			}
			r.finish(stepFailed, "failed: "+err.Error())
			return
		}
		if phase == "preflight" {
			if err := r.checkHostnames(); err != nil {
				r.finish(stepFailed, "failed: "+err.Error())
				return
			}
		}
	}
	if k8s.IsShowcase() {
		r.finish("dry_run", "dry run finished; kubeconfig was not imported")
		return
	}
	r.finish(stepSucceeded, "cluster imported as "+r.plan.Name)
}

func (r *provisionRun) runScale() {
	r.event("scale started, attempt %d", r.plan.Attempt)
	r.event("%s", r.spec.summary())
	phases := []string{"remove", "preflight", "prepare", "join", "verify"}
	if r.spec.Offline != nil {
		phases = []string{"preflight", "prepare", "remove", "join", "verify"}
	}
	for _, phase := range phases {
		if err := r.runPhase(phase); err != nil {
			if r.ctx.Err() != nil {
				r.finish(stepCanceled, "scale canceled")
				return
			}
			r.finish(stepFailed, "failed: "+err.Error())
			return
		}
		if phase == "preflight" {
			if err := r.checkHostnames(); err != nil {
				r.finish(stepFailed, "failed: "+err.Error())
				return
			}
		}
	}
	if err := r.storeWorkerIDs(r.finalWorkers); err != nil {
		r.finish(stepFailed, "failed: "+err.Error())
		return
	}
	r.finish(stepSucceeded, "scale finished")
}

// runUninstall resets every host even when one of them fails. The imported cluster is
// removed only after every reset succeeds; a failed reset leaves ClusterID in place.
func (r *provisionRun) runUninstall() {
	if err := r.s.disableSchedules(r.plan.ID); err != nil {
		r.finish(stepFailed, "unable to disable maintenance before uninstall: "+err.Error())
		return
	}
	r.event("uninstall started, attempt %d", r.plan.Attempt)
	var failed []string
	for _, step := range r.steps {
		if err := r.runStep(step); err != nil {
			if r.ctx.Err() != nil {
				r.finish(stepCanceled, "uninstall canceled")
				return
			}
			msg := step.Message
			if msg == "" {
				msg = err.Error()
			}
			failed = append(failed, step.HostName+": "+msg)
		}
	}
	if len(failed) > 0 {
		r.finish(stepFailed, "uninstall failed: "+strings.Join(failed, "; "))
		return
	}
	if r.deleteCluster && r.plan.ClusterID != "" {
		if r.s.deleteCluster == nil {
			r.finish(stepFailed, "failed: cluster service is not available")
			return
		}
		if err := r.s.deleteCluster(r.plan.ClusterID); err != nil {
			r.finish(stepFailed, "failed: "+err.Error())
			return
		}
		if err := r.clearClusterID(); err != nil {
			r.finish(stepFailed, "failed: "+err.Error())
			return
		}
	}
	if r.plan.TargetVersion != "" {
		r.plan.TargetVersion = ""
		_ = r.s.write(func(db *gorm.DB) error {
			return db.Model(&store.ProvisionPlan{}).Where("id = ?", r.plan.ID).Update("target_version", "").Error
		})
	}
	r.finish("uninstalled", "cluster uninstalled")
}

func (r *provisionRun) runPhase(phase string) error {
	var steps []*store.ProvisionStep
	for _, step := range r.steps {
		if step.Phase == phase {
			steps = append(steps, step)
		}
	}
	switch phase {
	case "preflight", "prepare":
		return r.parallel(steps)
	case "join":
		var cpJoins, workerJoins []*store.ProvisionStep
		for _, step := range steps {
			if strings.HasPrefix(step.Key, "join-cp:") {
				cpJoins = append(cpJoins, step)
			} else {
				workerJoins = append(workerJoins, step)
			}
		}
		for _, step := range cpJoins {
			if err := r.runStep(step); err != nil {
				return err
			}
		}
		return r.parallel(workerJoins)
	default:
		for _, step := range steps {
			if err := r.runStep(step); err != nil {
				return err
			}
		}
		return nil
	}
}

// parallel runs independent per-host steps together, at most maxParallelHosts at a time.
// Siblings finish even if one fails, so a retry has less left to do.
func (r *provisionRun) parallel(steps []*store.ProvisionStep) error {
	limit := maxParallelHosts
	if r.s.parallelCap > 0 {
		limit = r.s.parallelCap
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	errs := make([]error, len(steps))
	for i, step := range steps {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, step *store.ProvisionStep) {
			defer func() {
				<-sem
				wg.Done()
			}()
			errs[i] = r.runStep(step)
		}(i, step)
	}
	wg.Wait()
	var msgs []string
	for i, err := range errs {
		if err != nil {
			msgs = append(msgs, steps[i].HostName+": "+err.Error())
		}
	}
	if len(msgs) > 0 {
		return errors.New(strings.Join(msgs, "; "))
	}
	return nil
}

func (r *provisionRun) runStep(step *store.ProvisionStep) (err error) {
	if step.Status == stepSucceeded {
		return nil
	}
	if err := r.ctx.Err(); err != nil {
		return err
	}
	start := time.Now()
	step.CheckReport = ""
	step.Status, step.StartedAt, step.FinishedAt, step.Message, step.Output = stepRunning, &start, nil, "", ""
	r.saveStep(step)
	label := stepLabel(step)
	r.event("%s started", label)

	w := newStepWriter(r.s, step.ID)
	stop := w.autoFlush()
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("internal panic: %v", recovered)
		}
		stop()

		end := time.Now()
		step.FinishedAt = &end
		step.Output = w.text()
		switch {
		case err == nil:
			step.Status = stepSucceeded
			r.event("%s finished in %s", label, end.Sub(start).Round(time.Second))
		case r.ctx.Err() != nil:
			step.Status, step.Message = stepCanceled, "canceled"
			r.event("%s canceled", label)
		default:
			step.Status, step.Message = stepFailed, trimText(redactSecrets(stepFailure(err, step.Output)), 2000)
			r.event("%s failed: %s", label, step.Message)
		}
		r.saveStep(step)
	}()
	err = r.execStep(step, w)
	if err == nil {
		return nil
	}
	if r.ctx.Err() != nil {
		return r.ctx.Err()
	}
	return err
}

// stepFailure explains a failed script with its own words. A bare exit status tells the user
// nothing, so it is prefixed with the last "cilikube:" reason the script printed (and the
// indented lines after it), or else the last line of output.
func stepFailure(err error, output string) string {
	msg := err.Error()
	if !strings.HasPrefix(msg, "Process exited with status") {
		return msg
	}
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	if len(lines) > 60 {
		lines = lines[len(lines)-60:]
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if !strings.HasPrefix(lines[i], "cilikube: ") {
			continue
		}
		reason := strings.TrimPrefix(lines[i], "cilikube: ")
		for _, next := range lines[i+1:] {
			if !strings.HasPrefix(next, "  ") {
				break
			}
			sep := "; "
			if strings.HasSuffix(reason, ":") {
				sep = " "
			}
			reason += sep + strings.TrimSpace(next)
		}
		return reason + " (" + strings.ToLower(msg[:1]) + msg[1:] + ")"
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line + " (" + strings.ToLower(msg[:1]) + msg[1:] + ")"
		}
	}
	return msg
}

func (r *provisionRun) controlPlaneSpec(id string) PlanSpec {
	spec := r.spec
	spec.AllowSchedule = slices.Contains(dualRoleIDs(r.plan), id)
	return spec
}

func (r *provisionRun) execStep(step *store.ProvisionStep, w io.Writer) error {
	first := r.cps[0]
	h := r.hosts[step.HostID]
	switch {
	case step.Phase == "preflight":
		return r.preflight(step, h, w)
	case step.Phase == "prepare":
		if r.spec.Offline != nil {
			if err := r.stageBundle(h, w); err != nil {
				return err
			}
		}
		return r.s.runRoot(r.ctx, h, NodePrepScript(r.spec), w)
	case step.Key == "init":
		return r.s.runRoot(r.ctx, first, InitScript(r.controlPlaneSpec(first.row.ID), advertiseIP(first)), w)
	case step.Key == "network":
		return r.installNetwork(w)
	case strings.HasPrefix(step.Key, "join-cp:"):
		join, err := r.joinCommand(w)
		if err != nil {
			return err
		}
		key, err := r.certificateKey(w)
		if err != nil {
			return err
		}
		r.cleanStaleMember(h, w)
		return r.s.runRoot(r.ctx, h, ControlPlaneJoinScript(r.controlPlaneSpec(h.row.ID), join, key, advertiseIP(h)), w)
	case strings.HasPrefix(step.Key, "join-worker:"):
		join, err := r.joinCommand(w)
		if err != nil {
			return err
		}
		if err := r.s.runRoot(r.ctx, h, WorkerJoinScript(join), w); err != nil {
			return err
		}
		if r.kind == runScale {
			return r.rememberWorker(h.row.ID)
		}
		return nil
	case strings.HasPrefix(step.Key, "drain:"):
		return r.drainWorker(h, w)
	case strings.HasPrefix(step.Key, "reset:"):
		if err := r.s.runRoot(r.ctx, h, ResetNodeScript(), w); err != nil {
			return err
		}
		if r.kind == runScale {
			return r.forgetWorker(h.row.ID)
		}
		return nil
	case step.Key == "verify":
		n := len(r.hosts)
		if r.nodeCount > 0 {
			n = r.nodeCount
		}
		return r.s.runRoot(r.ctx, first, VerifyScript(n), w)
	case step.Key == "import":
		return r.importCluster(w)
	case step.Key == "upgrade-plan":
		if err := r.checkCgroupForUpgrade(w); err != nil {
			return err
		}
		if err := r.checkRepoForUpgrade(w); err != nil {
			return err
		}
		return r.s.runRoot(r.ctx, first, UpgradePlanScript(r.spec), w)
	case strings.HasPrefix(step.Key, "upgrade-cp:"), strings.HasPrefix(step.Key, "upgrade-worker:"):
		return r.upgradeNode(h, w)
	case step.Key == "backup":
		return r.backupEtcd(w)
	case step.Key == "restore":
		return r.s.runRoot(r.ctx, first, EtcdRestoreScript(r.backup.RemotePath, r.backup.SHA256, r.spec.APIPort, r.restoreTS), w)
	case step.Key == "addons":
		return r.s.runRoot(r.ctx, first, AddonsScript(r.spec, r.addons), w)
	}
	return fmt.Errorf("unknown step %s", step.Key)
}

func (r *provisionRun) preflight(step *store.ProvisionStep, h loadedHost, w io.Writer) error {
	role := "worker"
	for _, cp := range r.cps {
		if cp.row.ID == h.row.ID {
			role = "control-plane"
		}
	}
	facts, err := r.s.collectFacts(r.ctx, h, r.spec)
	if r.ctx.Err() != nil {
		return r.ctx.Err()
	}
	report := preflightReport(facts, role, r.firstRun, r.spec, err)
	step.CheckReport = report.encoded()
	if saveErr := r.s.recordHostCheck(h, facts, err, report); saveErr != nil {
		return errors.Join(err, saveErr)
	}
	if err == nil {
		fmt.Fprintf(w, "kernel %s, hostname %s\n", facts.Kernel, facts.Hostname)
	}
	for _, item := range report.Items {
		fmt.Fprintf(w, "[%s] %s %s\n", item.Status, item.Key, item.Value)
	}
	if err != nil {
		return err
	}
	fatal, warn := report.problems()
	for _, msg := range warn {
		fmt.Fprintln(w, "warning: "+msg)
	}
	r.mu.Lock()
	r.facts[h.row.ID] = facts
	r.mu.Unlock()
	if len(fatal) > 0 {
		for _, msg := range fatal {
			fmt.Fprintln(w, "error: "+msg)
		}
		return errors.New(strings.Join(fatal, "; "))
	}
	if message := report.notice(warn); message != "" {
		step.Message = trimText("warning: "+message, 2000)
	}
	fmt.Fprintln(w, "cilikube: preflight passed")
	return nil
}

// checkHostnames fails the run when two hosts report the same hostname; kubeadm would register them as one node.
// knownHosts carries names already in the cluster so a scale add cannot reuse one.
func (r *provisionRun) checkHostnames() error {
	seen := map[string]string{}
	note := func(id, hostname string) error {
		name := strings.ToLower(strings.TrimSpace(hostname))
		if name == "" || id == "" {
			return nil
		}
		if other, ok := seen[name]; ok && other != id {
			return fmt.Errorf("hosts %s and %s both use hostname %s; give each node a unique hostname",
				r.lookupName(other), r.lookupName(id), hostname)
		}
		seen[name] = id
		return nil
	}
	for id, hostname := range r.knownHosts {
		if err := note(id, hostname); err != nil {
			return err
		}
	}
	for id, facts := range r.facts {
		if err := note(id, facts.Hostname); err != nil {
			return err
		}
	}
	return nil
}

func (r *provisionRun) lookupName(id string) string {
	if h, ok := r.hosts[id]; ok && h.row.Name != "" {
		return h.row.Name
	}
	return id
}

func (r *provisionRun) drainWorker(h loadedHost, w io.Writer) error {
	if len(r.cps) == 0 {
		return fmt.Errorf("plan has no control plane")
	}
	wide, err := r.s.captureRoot(r.ctx, r.cps[0], NodesWideScript())
	if err != nil {
		return fmt.Errorf("list nodes: %w", err)
	}
	fmt.Fprint(w, wide)
	name, err := matchNodeName(wide, h.row.Hostname, h.row.Address)
	if err != nil {
		fmt.Fprintf(w, "node %s is already absent from the cluster; continuing with host reset\n", h.row.Name)
		return nil
	}
	fmt.Fprintf(w, "draining node %s (%s)\n", name, h.row.Address)
	return r.s.runRoot(r.ctx, r.cps[0], DrainNodeScript(name), w)
}

// matchNodeName prefers a stored hostname that appears as a node name, then the host
// address matched against INTERNAL-IP, then the address used as a node name.
func matchNodeName(wide, hostname, address string) (string, error) {
	hostname = strings.TrimSpace(hostname)
	address = strings.TrimSpace(address)
	rows := parseNodeRows(wide)
	if hostname != "" {
		for _, row := range rows {
			if row.name == hostname {
				return row.name, nil
			}
		}
	}
	if address != "" {
		for _, row := range rows {
			if row.ip == address {
				return row.name, nil
			}
		}
		for _, row := range rows {
			if row.name == address {
				return row.name, nil
			}
		}
	}
	label := hostname
	if label == "" {
		label = address
	}
	if label == "" {
		label = "host"
	}
	return "", fmt.Errorf("node %s not found in the cluster", label)
}

type nodeRow struct {
	name string
	ip   string
}

// parseNodeRows reads the NAME and INTERNAL-IP columns of kubectl get nodes -o wide.
func parseNodeRows(wide string) []nodeRow {
	ipCol := 5
	headerSeen := false
	var rows []nodeRow
	for _, line := range strings.Split(wide, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if !headerSeen && strings.EqualFold(fields[0], "NAME") {
			headerSeen = true
			for i, field := range fields {
				if strings.EqualFold(field, "INTERNAL-IP") {
					ipCol = i
				}
			}
			continue
		}
		if strings.EqualFold(fields[0], "NAME") {
			continue
		}
		row := nodeRow{name: fields[0]}
		if ipCol < len(fields) {
			row.ip = fields[ipCol]
		}
		rows = append(rows, row)
	}
	return rows
}

func (r *provisionRun) rememberWorker(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := decodeIDs(r.plan.WorkerIDs)
	for _, existing := range ids {
		if existing == id {
			return nil
		}
	}
	return r.storeWorkerIDs(append(ids, id))
}

func (r *provisionRun) forgetWorker(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := make([]string, 0, len(decodeIDs(r.plan.WorkerIDs)))
	for _, existing := range decodeIDs(r.plan.WorkerIDs) {
		if existing != id {
			ids = append(ids, existing)
		}
	}
	return r.storeWorkerIDs(ids)
}

func (r *provisionRun) storeWorkerIDs(ids []string) error {
	if ids == nil {
		ids = []string{}
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	if err := r.s.write(func(db *gorm.DB) error {
		return db.Model(&store.ProvisionPlan{}).Where("id = ?", r.plan.ID).Update("worker_ids", string(raw)).Error
	}); err != nil {
		return err
	}
	r.plan.WorkerIDs = string(raw)
	return nil
}

func (r *provisionRun) clearClusterID() error {
	r.plan.ClusterID = ""
	return r.s.write(func(db *gorm.DB) error {
		return db.Model(&store.ProvisionPlan{}).Where("id = ?", r.plan.ID).Updates(map[string]any{
			"cluster_id": "",
		}).Error
	})
}

func (r *provisionRun) joinCommand(w io.Writer) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.join != "" {
		return r.join, nil
	}
	out, err := r.s.captureRootSensitive(r.ctx, r.cps[0], "export KUBECONFIG=/etc/kubernetes/admin.conf\nkubeadm token create --print-join-command\n")
	if err != nil {
		return "", fmt.Errorf("join command: %w", err)
	}
	join := firstJoinLine(out)
	if !validJoin(join) {
		return "", fmt.Errorf("control plane did not return a kubeadm join command")
	}
	r.join = join
	fmt.Fprintln(w, "join command captured from "+r.cps[0].row.Name)
	return join, nil
}

func (r *provisionRun) certificateKey(w io.Writer) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.certKey != "" {
		return r.certKey, nil
	}
	out, err := r.s.captureRootSensitive(r.ctx, r.cps[0], "export KUBECONFIG=/etc/kubernetes/admin.conf\nkubeadm init phase upload-certs --upload-certs\n")
	if err != nil {
		return "", fmt.Errorf("upload certs: %w", err)
	}
	key, err := parseCertKey(out)
	if err != nil {
		return "", err
	}
	r.certKey = key
	fmt.Fprintln(w, "control plane certificates uploaded")
	return key, nil
}

func (r *provisionRun) adminConfig(w io.Writer) (string, error) {
	first := r.cps[0]
	conf, err := r.s.captureRootSensitive(r.ctx, first, "cat /etc/kubernetes/admin.conf\n")
	if err != nil {
		return "", fmt.Errorf("read admin.conf: %w", err)
	}
	if !strings.Contains(conf, "apiVersion:") {
		return "", fmt.Errorf("admin.conf is not a kubeconfig")
	}
	if r.spec.EndpointMode == "node" {
		server := "https://" + net.JoinHostPort(first.row.Address, strconv.Itoa(r.spec.APIPort))
		conf = kubeServerRE.ReplaceAllString(conf, "${1}"+server)
		fmt.Fprintln(w, "kubeconfig server set to "+server)
	}
	return conf, nil
}

func (r *provisionRun) importCluster(w io.Writer) error {
	conf, err := r.adminConfig(w)
	if err != nil {
		return err
	}
	if k8s.IsShowcase() {
		fmt.Fprintln(w, "showcase: kubeconfig was read but not imported")
		return nil
	}
	if r.s.importKubeconfig == nil {
		return fmt.Errorf("cluster service is not available")
	}
	id, err := r.s.importKubeconfig(r.plan.Name, conf)
	if err != nil {
		return fmt.Errorf("import cluster: %w", err)
	}
	if id != "" {
		r.plan.ClusterID = id
		if werr := r.s.write(func(db *gorm.DB) error {
			return db.Model(&store.ProvisionPlan{}).Where("id = ?", r.plan.ID).Update("cluster_id", id).Error
		}); werr != nil {
			return fmt.Errorf("save cluster id: %w", werr)
		}
		if r.s.clusters != nil {
			if aerr := r.s.clusters.SetActiveCluster(id); aerr != nil {
				fmt.Fprintf(w, "warning: could not switch the active cluster: %s\n", aerr)
			}
		}
	}
	fmt.Fprintln(w, "cluster imported as "+r.plan.Name)
	return nil
}

func (r *provisionRun) finish(status, msg string) {
	now := time.Now()
	r.plan.Status, r.plan.FinishedAt = status, &now
	r.event("%s", msg)
	_ = r.s.write(func(db *gorm.DB) error {
		return db.Model(&store.ProvisionPlan{}).Where("id = ?", r.plan.ID).Updates(map[string]any{
			"status": status, "finished_at": now,
		}).Error
	})
}

func (r *provisionRun) event(format string, args ...any) {
	line := time.Now().Format("15:04:05") + " " + redactSecrets(fmt.Sprintf(format, args...))
	r.logMu.Lock()
	defer r.logMu.Unlock()
	if r.plan.Log != "" {
		r.plan.Log += "\n"
	}
	r.plan.Log = trimText(r.plan.Log+line, maxPlanLog)
	log := r.plan.Log
	_ = r.s.write(func(db *gorm.DB) error {
		return db.Model(&store.ProvisionPlan{}).Where("id = ?", r.plan.ID).Update("log", log).Error
	})
}

func (r *provisionRun) saveStep(step *store.ProvisionStep) {
	snapshot := *step
	_ = r.s.write(func(db *gorm.DB) error {
		return db.Model(&store.ProvisionStep{}).Where("id = ?", snapshot.ID).Updates(map[string]any{
			"status": snapshot.Status, "message": snapshot.Message, "output": snapshot.Output, "check_report": snapshot.CheckReport,
			"started_at": snapshot.StartedAt, "finished_at": snapshot.FinishedAt,
		}).Error
	})
}

func stepLabel(step *store.ProvisionStep) string {
	kind := step.Key
	if i := strings.IndexByte(kind, ':'); i >= 0 {
		kind = kind[:i]
	}
	if step.HostName != "" {
		return kind + " " + step.HostName
	}
	return kind
}

// stepWriter keeps the tail of a step's output and writes it to the database once a second.
type stepWriter struct {
	s     *ProvisionService
	id    uint
	mu    sync.Mutex
	buf   []byte
	dirty bool
}

func newStepWriter(s *ProvisionService, id uint) *stepWriter {
	return &stepWriter{s: s, id: id}
}

func (w *stepWriter) Write(p []byte) (int, error) {
	clean := bytes.ReplaceAll(p, []byte("\r\n"), []byte("\n"))
	clean = bytes.ReplaceAll(clean, []byte("\r"), []byte("\n"))
	w.mu.Lock()
	w.buf = append(w.buf, clean...)
	if len(w.buf) > maxStepOutput {
		w.buf = w.buf[len(w.buf)-maxStepOutput:]
	}
	w.dirty = true
	w.mu.Unlock()
	return len(p), nil
}

func (w *stepWriter) text() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return redactSecrets(strings.ToValidUTF8(string(w.buf), "?"))
}

func (w *stepWriter) flush() {
	w.mu.Lock()
	if !w.dirty {
		w.mu.Unlock()
		return
	}
	w.dirty = false
	w.mu.Unlock()
	out := w.text()
	_ = w.s.write(func(db *gorm.DB) error {
		return db.Model(&store.ProvisionStep{}).Where("id = ?", w.id).Update("output", out).Error
	})
}

func (w *stepWriter) autoFlush() (stop func()) {
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				w.flush()
			case <-done:
				return
			}
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}

func redactSecrets(s string) string {
	return secretFlagRE.ReplaceAllString(s, "$1$2<redacted>")
}

func (s *ProvisionService) dialer() dialFunc {
	if s.dial != nil {
		return s.dial
	}
	if k8s.IsShowcase() {
		return showcaseDial
	}
	return sshDial
}

// sshConnectError distinguishes a failed SSH login from a command failure after login.
type sshConnectError struct{ error }

func (e *sshConnectError) Unwrap() error { return e.error }

// runRoot runs a bash script as root on the host and streams its output to w.
// The first successful dial stores the host key when the host has none yet.
func (s *ProvisionService) runRoot(ctx context.Context, h loadedHost, script string, w io.Writer) error {
	sess, fp, err := s.dialer()(h.row.Address, h.row.Port, h.row.User, h.row.AuthKind, h.secret, s.expectedHostKey(h))
	if err != nil {
		return &sshConnectError{fmt.Errorf("ssh %s@%s:%d: %w", h.row.User, h.row.Address, h.row.Port, err)}
	}
	defer sess.Close()
	s.rememberHostKey(h, fp)
	cmd, stdin := rootCommand(h.row.User, h.row.AuthKind, h.secret, script)
	return sess.Run(ctx, cmd, stdin, w)
}

func (s *ProvisionService) expectedHostKey(h loadedHost) string {
	if fp := strings.TrimSpace(h.row.HostKeyFingerprint); fp != "" {
		return fp
	}
	s.fpMu.Lock()
	defer s.fpMu.Unlock()
	return s.fpSeen[h.row.ID]
}

func (s *ProvisionService) rememberHostKey(h loadedHost, fp string) {
	fp = strings.TrimSpace(fp)
	if fp == "" || strings.TrimSpace(h.row.HostKeyFingerprint) != "" {
		return
	}
	s.fpMu.Lock()
	defer s.fpMu.Unlock()
	if s.fpSeen == nil {
		s.fpSeen = map[string]string{}
	}
	if s.fpSeen[h.row.ID] == fp {
		return
	}
	s.fpSeen[h.row.ID] = fp
	_ = s.write(func(db *gorm.DB) error {
		return db.Model(&store.ProvisionHost{}).Where("id = ? AND (host_key_fingerprint = '' OR host_key_fingerprint IS NULL)", h.row.ID).
			Update("host_key_fingerprint", fp).Error
	})
}

// streamRoot runs a script as root and copies only its stdout to out, so file content is not
// mixed with sudo or shell messages. A session that cannot split the streams falls back to Run.
func (s *ProvisionService) streamRoot(ctx context.Context, h loadedHost, script string, out io.Writer) error {
	var stderr bytes.Buffer
	err := s.streamRootTo(ctx, h, script, out, &stderr)
	if err != nil && stderr.Len() > 0 {
		return fmt.Errorf("%w: %s", err, trimText(strings.TrimSpace(stderr.String()), 500))
	}
	return err
}

func (s *ProvisionService) streamRootTo(ctx context.Context, h loadedHost, script string, out, stderr io.Writer) error {
	sess, fp, err := s.dialer()(h.row.Address, h.row.Port, h.row.User, h.row.AuthKind, h.secret, s.expectedHostKey(h))
	if err != nil {
		return fmt.Errorf("ssh %s@%s:%d: %w", h.row.User, h.row.Address, h.row.Port, err)
	}
	defer sess.Close()
	s.rememberHostKey(h, fp)
	cmd, stdin := rootCommand(h.row.User, h.row.AuthKind, h.secret, script)
	split, ok := sess.(splitSession)
	if !ok {
		return sess.Run(ctx, cmd, stdin, out)
	}
	return split.RunSplit(ctx, cmd, stdin, out, stderr)
}

func (s *ProvisionService) captureRoot(ctx context.Context, h loadedHost, script string) (string, error) {
	var buf bytes.Buffer
	err := s.runRoot(ctx, h, script, &buf)
	if err != nil {
		return buf.String(), fmt.Errorf("%w: %s", err, trimText(redactSecrets(buf.String()), 500))
	}
	return buf.String(), nil
}

// captureRootSensitive captures output that contains credentials (join tokens, certificate
// keys, or kubeconfig data) without copying partial output into an error or persisted step log.
func (s *ProvisionService) captureRootSensitive(ctx context.Context, h loadedHost, script string) (string, error) {
	var buf bytes.Buffer
	if err := s.runRoot(ctx, h, script, &buf); err != nil {
		return "", err
	}
	return buf.String(), nil
}

type hostFacts struct {
	OS, OSVersion, Arch, Kernel, Hostname, Pkgs string
	CPUs, MemoryMB, UID                         int
	KubeConfig                                  bool
	// DiskVarMB is free MB under /var/lib, or -1 when it was not reported.
	DiskVarMB                                         int
	InodesFree                                        *int64
	InitSystem, IPv4Forward, BridgeFilter, DNSServers string
	ConfigChecked                                     bool
	// TimeSync is yes, no, or unknown. Swap is on or off. PkgMgr is apt, dnf, yum, or unknown.
	// SELinux is enforcing, permissive, disabled, or absent.
	TimeSync, Swap, PkgMgr, SELinux string
	// PkgsRepo is the host the package probe used. PkgsVersion is ok, missing, or unknown:
	// whether the repository index lists the plan's kubeadm version.
	PkgsRepo, PkgsVersion, PkgsHTTP string
	// DNSLoopback is the loopback nameserver kubelet would hand to CoreDNS, or empty.
	DNSLoopback string
	// Cgroup is v2, v1, unknown, or empty when the host did not report it.
	Cgroup string
	// PortsBusy lists control plane ports already listening; PortsUnknown means ss was missing.
	PortsBusy    []string
	PortsUnknown bool
}

func (s *ProvisionService) collectFacts(ctx context.Context, h loadedHost, spec PlanSpec) (hostFacts, error) {
	out, err := s.captureRoot(ctx, h, HostFactsScript(spec))
	if err != nil {
		return hostFacts{}, err
	}
	return parseFacts(out)
}

func parseFacts(out string) (hostFacts, error) {
	var f hostFacts
	f.UID = -1
	f.DiskVarMB = -1
	f.PortsUnknown = true
	seen := false
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "os":
			f.OS, seen = v, true
		case "os_version":
			f.OSVersion = v
		case "arch":
			f.Arch = v
		case "kernel":
			f.Kernel = v
		case "hostname":
			f.Hostname = v
		case "cpus":
			f.CPUs, _ = strconv.Atoi(v)
		case "mem_mb":
			f.MemoryMB, _ = strconv.Atoi(v)
		case "uid":
			if n, err := strconv.Atoi(v); err == nil {
				f.UID = n
			}
		case "kube_config":
			f.ConfigChecked = v == "yes" || v == "no"
			f.KubeConfig = v == "yes"
		case "pkgs":
			f.Pkgs = v
		case "pkgs_repo":
			f.PkgsRepo = v
		case "pkgs_version":
			f.PkgsVersion = v
		case "pkg_mgr":
			f.PkgMgr = v
		case "disk_var_mb":
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
				f.DiskVarMB = n
			}
		case "time_sync":
			f.TimeSync = v
		case "swap":
			f.Swap = v
		case "selinux":
			f.SELinux = v
		case "init_system":
			f.InitSystem = v
		case "ipv4_forward":
			f.IPv4Forward = v
		case "bridge_filter":
			f.BridgeFilter = v
		case "dns_servers":
			f.DNSServers = v
		case "inodes_free":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
				f.InodesFree = &n
			}
		case "dns_loopback":
			f.DNSLoopback = strings.TrimSpace(v)
		case "cgroup":
			f.Cgroup = strings.TrimSpace(v)
		case "ports_busy":
			if v == "unknown" {
				f.PortsUnknown = true
				continue
			}
			f.PortsUnknown = false
			for _, p := range strings.Split(v, ",") {
				if p = strings.TrimSpace(p); p != "" {
					f.PortsBusy = append(f.PortsBusy, p)
				}
			}
		}
	}
	if !seen {
		return f, fmt.Errorf("host check returned unexpected output: %s", trimText(strings.TrimSpace(out), 200))
	}
	return f, nil
}

func (f hostFacts) columns() map[string]any {
	return map[string]any{
		"os": f.OS, "os_version": f.OSVersion, "arch": f.Arch, "kernel": f.Kernel,
		"hostname": f.Hostname, "cpus": f.CPUs, "memory_mb": f.MemoryMB,
	}
}

// cgroupV2Minor is the first minor whose kubelet refuses to start on cgroup v1 by default.
const cgroupV2Minor = 35

// evaluateVersionFacts checks what depends on the plan's version: that the package repository
// carries it, and cgroup v2 from 1.35 (older versions only warn on cgroup v1). An empty version
// is a standalone host check, which only warns on cgroup v1.
func evaluateVersionFacts(f hostFacts, version string) (fatal, warn []string) {
	version = strings.TrimPrefix(version, "v")
	switch {
	case version == "":
	case f.PkgsVersion == "missing":
		fatal = append(fatal, fmt.Sprintf("Kubernetes %s is not in the package repository %s; pick a version it lists, "+
			"or set a package mirror that carries it under Proxy and mirrors", version, f.PkgsRepo))
	case f.PkgsVersion == "nominor":
		fatal = append(fatal, fmt.Sprintf("the package repository %s has no Kubernetes %s packages (it answers with an HTTP error "+
			"for that minor); pick a version it lists, set a package mirror that carries it, or check that the proxy allows it",
			f.PkgsRepo, minorRepo(version)))
	}
	if f.Cgroup != "v1" {
		return fatal, warn
	}
	if version != "" && minorNumber(version) >= cgroupV2Minor {
		fatal = append(fatal, "the host uses cgroup v1, where kubelet "+minorRepo(version)+
			" refuses to start; boot it with cgroup v2 (systemd.unified_cgroup_hierarchy=1) or install 1.34")
		return fatal, warn
	}
	return fatal, append(warn, "the host uses cgroup v1; kubelet 1.35 and newer need cgroup v2")
}

var rpmOS = map[string]bool{"rocky": true, "almalinux": true, "centos": true, "rhel": true, "ol": true}

func majorVersion(v string) int {
	head, _, _ := strings.Cut(strings.TrimSpace(v), ".")
	n, err := strconv.Atoi(head)
	if err != nil {
		return 0
	}
	return n
}

type showcaseRemote struct{ address string }

func showcaseDial(address string, _ int, _, _, _, _ string) (remoteSession, string, error) {
	return showcaseRemote{address: address}, "", nil
}

func (showcaseRemote) Close() error { return nil }

// Run answers the commands the runner parses and replays the progress lines of every other script.
func (remote showcaseRemote) Run(ctx context.Context, _, stdin string, w io.Writer) error {
	script, _ := decodeRootScript(stdin)
	switch {
	case strings.Contains(script, "kubeadm certs check-expiration"):
		now := time.Now().UTC()
		_, err := fmt.Fprintf(w, `{"certificates":[{"name":"apiserver","expirationDate":%q}],"certificateAuthorities":[{"name":"ca","expirationDate":%q}]}`, now.AddDate(1, 0, 0).Format(time.RFC3339), now.AddDate(10, 0, 0).Format(time.RFC3339))
		return err
	case strings.Contains(script, "os_version="):
		_, err := io.WriteString(w, "os=ubuntu\nos_version=24.04\narch=x86_64\nkernel=6.8.0\nhostname=showcase-"+
			strconv.FormatInt(time.Now().UnixNano()%100000, 10)+"\ncpus=4\nmem_mb=8192\nuid=0\nkube_config=no\npkg_mgr=apt\n"+
			"disk_var_mb=40960\ntime_sync=yes\nswap=off\nselinux=absent\nports_busy=\npkgs=ok\npkgs_repo=pkgs.k8s.io\npkgs_version=ok\ncgroup=v2\ninodes_free=4096\ninit_system=systemd\nipv4_forward=1\nbridge_filter=1\ndns_servers=192.0.2.53\n")
		return err
	case strings.Contains(script, "init phase upload-certs"):
		_, err := io.WriteString(w, "[upload-certs] Using certificate key:\nabcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789\n")
		return err
	case strings.Contains(script, "print-join-command"):
		_, err := io.WriteString(w, "kubeadm join 192.0.2.10:6443 --token abcdef.0123456789abcdef --discovery-token-ca-cert-hash sha256:1111111111111111111111111111111111111111111111111111111111111111\n")
		return err
	case strings.Contains(script, "cat /etc/kubernetes/admin.conf"):
		_, err := io.WriteString(w, "apiVersion: v1\nkind: Config\nclusters:\n- cluster:\n    server: https://192.0.2.10:6443\n  name: showcase\n")
		return err
	case strings.Contains(script, "kubectl get nodes -o wide") && !strings.Contains(script, "WANT="):
		_, err := fmt.Fprintf(w, "NAME STATUS ROLES AGE VERSION INTERNAL-IP EXTERNAL-IP OS-IMAGE KERNEL-VERSION CONTAINER-RUNTIME\nshowcase Ready control-plane 1m v1.32.2 %s <none> Ubuntu 6.8 containerd://1.7\n", remote.address)
		return err
	case strings.Contains(script, "cilikube-backup: path="):
		name := "etcd-00000000-000000"
		if m := backupNameRE.FindStringSubmatch(script); m != nil {
			name = m[1]
		}
		_, err := fmt.Fprintf(w, "showcase: etcd snapshot\ncilikube-backup: path=%s/%s.db\ncilikube-backup: sha256=%s\ncilikube-backup: size=1048576\n",
			backupDir, name, strings.Repeat("0", 64))
		return err
	}
	for _, line := range strings.Split(script, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, `echo "==>`) && !strings.HasPrefix(line, `echo "cilikube:`) {
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
		fmt.Fprintln(w, "showcase: "+strings.Trim(strings.TrimPrefix(line, "echo "), `"`))
	}
	return nil
}
