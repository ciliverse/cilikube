package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/k8s"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type rolloutProbe func(ctx context.Context, source rolloutSource, target, phase string) (store.RolloutGate, string)

func (g *rolloutRun) sample(ctx context.Context, index int, source rolloutSource, phase string) store.RolloutGate {
	row := g.row
	t := &row.Targets[index]
	var gate store.RolloutGate
	var uid string
	switch {
	case row.Simulation:
		now := time.Now().UTC()
		gate = store.RolloutGate{Version: row.TargetVersion, Score: 100, Coverage: 100, Nodes: 3}
		uid = source.ClusterID
		if phase == "preflight" {
			gate.Version = t.Version
			backup := now.Add(-time.Hour)
			gate.BackupAt = &backup
		}
		if index == 0 && t.Attempts == 1 && row.Scenario == phase {
			gate.Score = 55
			gate.Blocked = []string{"nodes"}
		}
	case g.service.rolloutProbe != nil && !k8s.IsShowcase():
		gate, uid = g.service.rolloutProbe(ctx, source, row.TargetVersion, phase)
	default:
		gate.Blocked = []string{"unavailable"}
	}
	gate.Phase, gate.At, gate.Samples = phase, time.Now().UTC(), 1
	if uid == "" || (t.SystemUID != "" && t.SystemUID != uid) || slices.ContainsFunc(row.Targets, func(other store.RolloutTarget) bool {
		return other.ClusterID != t.ClusterID && other.SystemUID == uid
	}) {
		gate.Blocked = append(gate.Blocked, "identity")
	} else {
		t.SystemUID = uid
	}
	if gate.Score < row.MinScore {
		gate.Blocked = append(gate.Blocked, "score")
	}
	if gate.Coverage < row.MinCoverage {
		gate.Blocked = append(gate.Blocked, "coverage")
	}
	if gate.Nodes < 1 {
		gate.Blocked = append(gate.Blocked, "nodeSet")
	}
	if phase == "preflight" && gate.BackupAt == nil {
		gate.Blocked = append(gate.Blocked, "etcdBackup")
	}
	if !validRolloutVersion(gate.Version, t.Version, row.TargetVersion, phase, source.plan.TargetVersion != "") {
		gate.Blocked = append(gate.Blocked, "version")
	}
	return gate
}

func validRolloutVersion(version, from, to, phase string, resuming bool) bool {
	version = strings.TrimPrefix(version, "v")
	if phase != "preflight" {
		return version == to
	}
	return version == from || resuming && version == to
}

func evaluateInspection(checks Inspection, minorChange bool) store.RolloutGate {
	gate := store.RolloutGate{Coverage: checks.Coverage}
	if checks.Score != nil {
		gate.Score = *checks.Score
	}
	if k8sVersionRE.MatchString(strings.TrimPrefix(checks.Current, "v")) {
		gate.Version = strings.TrimPrefix(checks.Current, "v")
	}
	required := map[string]bool{"nodes": true, "skew": true, "pdb": true, "pods": true, "capacity": true, "addons": true, "certificate": true}
	if minorChange {
		required["compatibility"] = true
	}
	for _, c := range checks.Checks {
		if c.Key == "nodes" {
			gate.Nodes = c.Total
		}
		switch c.State {
		case "pass":
		case "blocked":
			gate.Blocked = append(gate.Blocked, c.Key)
		case "warn":
			gate.Warnings = append(gate.Warnings, c.Key)
			if c.Key == "nodes" || c.Key == "skew" || c.Key == "certificate" {
				gate.Blocked = append(gate.Blocked, c.Key)
			}
		default:
			gate.Unknown = append(gate.Unknown, c.Key)
			if required[c.Key] {
				gate.Blocked = append(gate.Blocked, c.Key)
			}
		}
		delete(required, c.Key)
	}
	for key := range required {
		gate.Blocked = append(gate.Blocked, key)
	}
	slices.Sort(gate.Blocked)
	return gate
}

// Every installed host must map to exactly one live node. Refuse an
// unexpected worker, a conflicting address and hostname, or a partial list.
func matchRolloutNodes(list *corev1.NodeList, source rolloutSource, target, phase string) bool {
	if list == nil || list.Continue != "" || len(list.Items) != len(source.hosts) || len(list.Items) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, node := range list.Items {
		if node.Spec.Unschedulable || !validRolloutVersion(node.Status.NodeInfo.KubeletVersion, source.Version, target, phase, source.plan.TargetVersion != "") {
			return false
		}
		matched := ""
		for _, h := range source.hosts {
			if node.Name == h.Hostname || node.Name == h.Address || slices.ContainsFunc(node.Status.Addresses, func(addr corev1.NodeAddress) bool {
				return addr.Type == corev1.NodeInternalIP && addr.Address == h.Address
			}) {
				if matched != "" {
					return false
				}
				matched = h.ID
			}
		}
		if matched == "" || seen[matched] {
			return false
		}
		seen[matched] = true
	}
	return true
}

// Probe the actual file and the cluster seen through admin.conf on the
// pinned first control plane before permitting the SSH upgrade. A resource
// YAML export, an old backup row and a snapshot on a different host cannot
// satisfy this gate. The digest and SSH output stay out of rollout events.
func (s *ProvisionService) checkedSnapshot(ctx context.Context, src rolloutSource, uid string) *time.Time {
	if len(src.hosts) == 0 || uid == "" {
		return nil
	}
	now := s.clock().UTC()
	hostID := src.hosts[0].ID
	var backup store.ProvisionBackup
	res := s.db.WithContext(ctx).Where("plan_id = ? AND host_id = ? AND status = ? AND kubernetes_version = ? AND created_at BETWEEN ? AND ?",
		src.PlanID, hostID, "succeeded", src.Version, now.Add(-24*time.Hour), now).
		Order("created_at DESC").Limit(1).Find(&backup)
	if res.Error != nil || res.RowsAffected != 1 || backup.SizeBytes <= 0 || !backupPathRE.MatchString(backup.RemotePath) || !sha256RE.MatchString(backup.SHA256) {
		return nil
	}
	h, err := s.loadHost(hostID)
	if err != nil || h.row.HostKeyFingerprint == "" || h.row.HostKeyFingerprint != src.hosts[0].HostKeyFingerprint {
		return nil
	}
	script := scriptHeader + fmt.Sprintf(`export KUBECONFIG=/etc/kubernetes/admin.conf
F=%s
test -f "$F" && test ! -L "$F" || exit 1
test "$(stat -c %%s -- "$F")" = "%d"
test "$(sha256sum -- "$F" | awk '{print $1}')" = %s
kubectl --request-timeout=8s get namespace kube-system -o jsonpath='{.metadata.uid}'
`, shellQuote(backup.RemotePath), backup.SizeBytes, shellQuote(backup.SHA256))
	out, err := s.captureRootSensitive(ctx, h, script)
	if err != nil || strings.TrimSpace(out) != uid {
		return nil
	}
	return &backup.CreatedAt
}

// ConfigureRolloutChecks is called during service initialization before
// workers or routes start. Explicit IDs are mandatory for every lookup.
func (s *ProvisionService) ConfigureRolloutChecks(prom *PrometheusService, ranges map[string]configs.AddonRange) {
	s.rolloutProbe = func(ctx context.Context, src rolloutSource, target, phase string) (store.RolloutGate, string) {
		bad := store.RolloutGate{Blocked: []string{"unavailable"}}
		if s.clusters == nil || s.clusters.k8sManager == nil || src.ClusterID == "" {
			return bad, ""
		}
		manager := s.clusters.k8sManager
		client, err := manager.GetClientByID(src.ClusterID)
		if err != nil || client == nil || client.Config == nil || client.Config.Insecure || !strings.HasPrefix(client.Config.Host, "https://") || k8s.IsShowcaseConfig(client.Config) {
			return bad, ""
		}
		rctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		ns, err := client.Clientset.CoreV1().Namespaces().Get(rctx, "kube-system", metav1.GetOptions{})
		if err != nil || ns.UID == "" || ns.DeletionTimestamp != nil {
			return bad, ""
		}
		uid := string(ns.UID)
		report := InspectCluster(rctx, client, src.ClusterID, minorOf(target), prom.ForCluster(src.ClusterID, manager), ranges)
		gate := evaluateInspection(report, minorOf(src.Version) != minorOf(target) && phase == "preflight")
		list, err := client.Clientset.CoreV1().Nodes().List(rctx, metav1.ListOptions{Limit: 1000})
		if err != nil || !matchRolloutNodes(list, src, target, phase) {
			gate.Blocked = append(gate.Blocked, "nodeSet")
		}
		if phase == "preflight" && len(gate.Blocked) == 0 {
			bctx, stop := context.WithTimeout(ctx, 2*time.Minute)
			gate.BackupAt = s.checkedSnapshot(bctx, src, uid)
			stop()
		}
		return gate, uid
	}
}
