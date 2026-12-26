package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	ErrRolloutInput   = errors.New("invalid rollout, batch, version or health policy")
	ErrRolloutScope   = errors.New("only eligible managed clusters can participate and the first batch must contain only test clusters")
	ErrRolloutChanged = errors.New("rollout changed, action unavailable or deployment slot busy")
	ErrRolloutConfirm = errors.New("confirm the rollout name, version, mode and remote state before proceeding")
)

type RolloutCandidate struct {
	PlanID      string `json:"planId"`
	ClusterID   string `json:"clusterId"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Environment string `json:"environment"`
	Pilot       bool   `json:"pilot"`
}

type RolloutInventory struct {
	Candidates []RolloutCandidate `json:"candidates"`
	Excluded   int                `json:"excluded"`
	Simulation bool               `json:"simulation"`
}

type RolloutInput struct {
	Name          string     `json:"name"`
	TargetVersion string     `json:"targetVersion"`
	Simulation    *bool      `json:"simulation"`
	Scenario      string     `json:"scenario"`
	Batches       [][]string `json:"batches"`
	MinScore      int        `json:"minScore"`
	MinCoverage   int        `json:"minCoverage"`
	StableSeconds int        `json:"stableSeconds"`
}

type rolloutSource struct {
	RolloutCandidate
	binding string
	plan    store.ProvisionPlan
	hosts   []store.ProvisionHost
}

// The sandbox is a closed set. No lookup of plans, clusters or credentials
// may be made from a simulated identifier, even if a DB row has that ID.
func simulatedSources() []rolloutSource {
	var out []rolloutSource
	for _, item := range []struct {
		key, env string
		pilot    bool
	}{
		{"lab", "test", true}, {"qa", "staging", true}, {"east", "production", false}, {"west", "production", false},
	} {
		id := "sim-" + item.key
		out = append(out, rolloutSource{
			RolloutCandidate: RolloutCandidate{id, id, id, "1.35.1", item.env, item.pilot},
			binding:          id,
		})
	}
	return out
}

func pilotEnvironment(env string) bool {
	switch strings.ToLower(strings.TrimSpace(env)) {
	case "development", "dev", "test", "testing", "staging", "qa", "lab":
		return true
	}
	return false
}

// Bind all installation inputs, including fields intentionally omitted from
// JSON, without exposing the encrypted credentials in a rollout or event.
func rolloutBinding(p store.ProvisionPlan, cluster store.Cluster, envs []store.Environment, hosts []store.ProvisionHost) string {
	p.Log, p.Status, p.KubernetesVersion, p.TargetVersion, p.Attempt = "", "", "", "", 0
	p.UpdatedAt, p.StartedAt, p.FinishedAt = p.CreatedAt, nil, nil
	p.BundleBuildMessage, p.BundleBuildStatus, p.BuiltBundleID = "", "", ""
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	_ = enc.Encode([]any{p, p.ControlPlaneIDs, p.WorkerIDs, p.DualRoleIDs, cluster.ID, cluster.Name, cluster.Environment, cluster.Provider, cluster.KubeconfigData})
	for _, e := range envs {
		_ = enc.Encode([]string{e.ID, e.Namespace, e.Purpose})
	}
	for _, h := range hosts {
		_ = enc.Encode([]any{h.ID, h.Address, h.Port, h.Hostname, h.User, h.AuthKind, h.Secret, h.HostKeyFingerprint})
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// One bounded set of queries for the picker. When rechecking a target, read
// only that cluster and reject ambiguous ownership, even on a second plan.
func rolloutSources(db *gorm.DB, simulation bool, clusterID string) ([]rolloutSource, int, error) {
	if simulation {
		return simulatedSources(), 0, nil
	}
	if k8s.IsShowcase() {
		return nil, 0, nil
	}
	var clusters []store.Cluster
	var envs []store.Environment
	var plans []store.ProvisionPlan
	var hosts []store.ProvisionHost
	filter := func(field string) *gorm.DB {
		if clusterID != "" {
			return db.Where(field+" = ?", clusterID)
		}
		return db
	}
	if err := filter("id").Order("name,id").Find(&clusters).Error; err != nil {
		return nil, 0, err
	}
	if err := filter("cluster_id").Select("id", "cluster_id", "namespace", "purpose").Order("id").Find(&envs).Error; err != nil {
		return nil, 0, err
	}
	if err := filter("cluster_id").Omit("log", "bundle_build_progress").Where("cluster_id <> ''").Find(&plans).Error; err != nil {
		return nil, 0, err
	}
	byCluster := map[string][]store.ProvisionPlan{}
	byEnv := map[string][]store.Environment{}
	byID := map[string]store.ProvisionHost{}
	var ids []string
	for _, e := range envs {
		byEnv[e.ClusterID] = append(byEnv[e.ClusterID], e)
	}
	for _, p := range plans {
		byCluster[p.ClusterID] = append(byCluster[p.ClusterID], p)
		ids = append(ids, decodeIDs(p.ControlPlaneIDs)...)
		ids = append(ids, decodeIDs(p.WorkerIDs)...)
	}
	if len(ids) > 0 {
		query := db.Omit("check_report", "check_message")
		if clusterID != "" {
			query = query.Where("id IN ?", ids)
		}
		if err := query.Find(&hosts).Error; err != nil {
			return nil, 0, err
		}
		for _, h := range hosts {
			byID[h.ID] = h
		}
	}
	var sources []rolloutSource
	for _, c := range clusters {
		if c.ID == "" || c.Provider != "kubeadm" || len(c.KubeconfigData) == 0 || len(byCluster[c.ID]) != 1 || !strings.EqualFold(c.Status, "active") {
			continue
		}
		p := byCluster[c.ID][0]
		control := decodeIDs(p.ControlPlaneIDs)
		if p.ID == "" || strings.HasPrefix(p.ID, "sim-") || p.Attempt < 1 || len(control) == 0 || p.OfflineBundleID != "" || p.BundleBuildStatus == "building" {
			continue
		}
		if !k8sVersionRE.MatchString(p.KubernetesVersion) {
			continue
		}
		all := append(control, decodeIDs(p.WorkerIDs)...)
		seen := map[string]bool{}
		var bound []store.ProvisionHost
		for _, id := range all {
			h, ok := byID[id]
			if !ok || h.HostKeyFingerprint == "" || len(h.Secret) == 0 || seen[id] {
				break
			}
			seen[id] = true
			bound = append(bound, h)
		}
		if len(bound) != len(all) {
			continue
		}
		pilot := pilotEnvironment(c.Environment)
		for _, env := range byEnv[c.ID] {
			if !pilotEnvironment(env.Purpose) {
				pilot = false
			}
		}
		sources = append(sources, rolloutSource{
			RolloutCandidate: RolloutCandidate{p.ID, c.ID, c.Name, p.KubernetesVersion, c.Environment, pilot},
			plan:             p, hosts: bound, binding: rolloutBinding(p, c, byEnv[c.ID], bound),
		})
	}
	return sources, len(clusters) - len(sources), nil
}

func (r rolloutSource) eligible(simulated bool) bool {
	return simulated || r.plan.Status == "succeeded" && r.plan.TargetVersion == ""
}

func (s *ProvisionService) RolloutCandidates(ctx context.Context, simulation bool) (RolloutInventory, error) {
	out := RolloutInventory{Candidates: []RolloutCandidate{}, Simulation: simulation}
	if err := s.ready(); err != nil {
		return out, err
	}
	sources, excluded, err := rolloutSources(s.db.WithContext(ctx), simulation, "")
	if err != nil {
		return out, err
	}
	out.Excluded = excluded
	for _, src := range sources {
		if !src.eligible(simulation) {
			out.Excluded++
			continue
		}
		out.Candidates = append(out.Candidates, src.RolloutCandidate)
	}
	return out, nil
}

func buildRollout(db *gorm.DB, actor uint, in RolloutInput) (store.UpgradeRollout, error) {
	var row store.UpgradeRollout
	name := strings.TrimSpace(in.Name)
	target := strings.TrimPrefix(strings.TrimSpace(in.TargetVersion), "v")
	if actor == 0 || name == "" || utf8.RuneCountInString(name) > 80 || strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 ||
		in.Simulation == nil || len(in.Batches) < 2 || len(in.Batches) > 12 || len(target) > 16 || !k8sVersionRE.MatchString(target) {
		return row, ErrRolloutInput
	}
	if _, ok := parseK8sVersion(target); !ok {
		return row, ErrRolloutInput
	}
	if in.MinScore == 0 {
		in.MinScore = 90
	}
	if in.MinCoverage == 0 {
		in.MinCoverage = 80
	}
	if in.StableSeconds == 0 {
		in.StableSeconds = 60
	}
	if in.MinScore < 80 || in.MinScore > 100 || in.MinCoverage < 70 || in.MinCoverage > 100 || in.StableSeconds < 30 || in.StableSeconds > 900 {
		return row, ErrRolloutInput
	}
	if *in.Simulation {
		if in.Scenario == "" {
			in.Scenario = "success"
		}
		if !slices.Contains([]string{"success", "preflight", "upgrade", "health"}, in.Scenario) {
			return row, ErrRolloutInput
		}
	} else if in.Scenario != "" {
		return row, ErrRolloutInput
	}
	sources, _, err := rolloutSources(db, *in.Simulation, "")
	if err != nil {
		return row, err
	}
	byID := map[string]rolloutSource{}
	for _, src := range sources {
		if src.eligible(*in.Simulation) {
			byID[src.PlanID] = src
		}
	}
	row = store.UpgradeRollout{ID: uuid.NewString(), Name: name, TargetVersion: target, Simulation: *in.Simulation, Scenario: in.Scenario,
		MinScore: in.MinScore, MinCoverage: in.MinCoverage, StableSeconds: in.StableSeconds, Batch: 1, Batches: len(in.Batches),
		Status: "draft", Revision: 1, CreatedBy: actor, UpdatedBy: actor}
	usedHosts := map[string]bool{}
	for n, group := range in.Batches {
		if len(group) == 0 || len(group)+len(row.Targets) > 24 {
			return row, ErrRolloutInput
		}
		for _, id := range group {
			src, ok := byID[id]
			if !ok || n == 0 && !src.Pilot {
				return row, ErrRolloutScope
			}
			if validateUpgradeVersion(src.Version, target) != nil {
				return row, ErrRolloutInput
			}
			delete(byID, id)
			for _, h := range src.hosts {
				if usedHosts[h.ID] {
					return row, ErrRolloutScope
				}
				usedHosts[h.ID] = true
			}
			row.Targets = append(row.Targets, store.RolloutTarget{PlanID: id, ClusterID: src.ClusterID, Name: src.Name, Version: src.Version, Environment: src.Environment, Batch: n + 1, Status: "pending"})
			row.Bindings = append(row.Bindings, src.binding)
		}
	}
	return row, nil
}

func (s *ProvisionService) boundSource(ctx context.Context, row *store.UpgradeRollout, index int) (rolloutSource, error) {
	t := &row.Targets[index]
	if len(row.Bindings) != len(row.Targets) || t.ClusterID == "" {
		return rolloutSource{}, ErrRolloutScope
	}
	items, _, err := rolloutSources(s.db.WithContext(ctx), row.Simulation, t.ClusterID)
	if err != nil {
		return rolloutSource{}, err
	}
	for _, src := range items {
		if src.PlanID != t.PlanID || src.ClusterID != t.ClusterID || t.Batch == 1 && !src.Pilot || row.Bindings[index] != src.binding {
			continue
		}
		if row.Simulation {
			return src, nil
		}
		p := src.plan
		if t.Dispatched && p.KubernetesVersion == row.TargetVersion && src.eligible(false) {
			return src, nil
		}
		if !t.Upgraded && p.KubernetesVersion == t.Version && (src.eligible(false) || t.Dispatched && p.TargetVersion == row.TargetVersion && (p.Status == "failed" || p.Status == "canceled" || p.Status == "succeeded")) {
			return src, nil
		}
	}
	return rolloutSource{}, ErrRolloutScope
}
