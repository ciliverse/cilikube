package service

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/internal/models"
	"github.com/ciliverse/cilikube/pkg/database"
	"github.com/ciliverse/cilikube/pkg/k8s"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type InspectionEvidence struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	Value     string `json:"value,omitempty"`
}
type InspectionCheck struct {
	Key      string               `json:"key"`
	State    string               `json:"state"`
	Reason   string               `json:"reason,omitempty"`
	Total    int                  `json:"total"`
	Affected int                  `json:"affected"`
	Weight   int                  `json:"weight"`
	Evidence []InspectionEvidence `json:"evidence"`
}
type Capacity struct {
	CPUMilli    int64 `json:"cpuMilli"`
	MemoryBytes int64 `json:"memoryBytes"`
}
type Inspection struct {
	ClusterID   string            `json:"clusterId"`
	CollectedAt time.Time         `json:"collectedAt"`
	Current     string            `json:"current"`
	Target      string            `json:"target"`
	Score       *int              `json:"score"`
	Coverage    int               `json:"coverage"`
	Blockers    int               `json:"blockers"`
	Checks      []InspectionCheck `json:"checks"`
	Allocatable Capacity          `json:"allocatable"`
	Requested   Capacity          `json:"requested"`
}

func check(key string, weight int) InspectionCheck {
	return InspectionCheck{Key: key, State: "pass", Weight: weight, Evidence: []InspectionEvidence{}}
}
func (c *InspectionCheck) sample(kind, ns, name, value string) {
	if len(c.Evidence) < 12 {
		c.Evidence = append(c.Evidence, InspectionEvidence{kind, ns, name, value})
	}
}
func (c *InspectionCheck) incomplete(reason string) {
	c.Reason = reason
	if c.State != "blocked" {
		c.State = "unknown"
	}
}

// Score only known signals. Unknown inputs reduce coverage independently.
// Even a single hard blocker is shown separately from the weighted score.
func (r *Inspection) summarize() {
	r.Score, r.Coverage, r.Blockers = nil, 0, 0
	available, points := 0, 0
	total := 0
	for _, c := range r.Checks {
		total += c.Weight
		switch c.State {
		case "blocked":
			r.Blockers++
		case "warn":
			points += c.Weight
		case "pass":
			points += c.Weight * 2
		default:
			continue
		}
		available += c.Weight
	}
	if total > 0 {
		r.Coverage = available * 100 / total
	}
	if available > 0 {
		v := int(math.Round(float64(points) * 50 / float64(available)))
		r.Score = &v
	}
}

var minorPattern = regexp.MustCompile(`^v?1\.([0-9]{1,3})(?:\.[0-9]+)?(?:[-+].*)?$`)

func minorOf(raw string) int {
	m := minorPattern.FindStringSubmatch(raw)
	if m == nil {
		return 0
	}
	v, _ := strconv.Atoi(m[1])
	return v
}

// Use client-go's authenticated transport and original trust settings for a
// single request to the configured server. Do not follow redirects.
func probeControlPlane(ctx context.Context, cfg *rest.Config) (string, *x509.Certificate) {
	if cfg == nil || k8s.IsShowcaseConfig(cfg) {
		return "", nil
	}
	host, err := url.Parse(cfg.Host)
	if err != nil || host.Host == "" {
		return "", nil
	}
	host.Path = strings.TrimRight(host.Path, "/") + "/version"
	client, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return "", nil
	}
	hc := *client
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, host.String(), nil)
	if err != nil {
		return "", nil
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", nil
	}
	defer resp.Body.Close()
	var cert *x509.Certificate
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		cert = resp.TLS.PeerCertificates[0]
	}
	var version struct {
		GitVersion string `json:"gitVersion"`
	}
	if resp.StatusCode == 200 {
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&version)
	}
	return version.GitVersion, cert
}

func certificateCheck(cert *x509.Certificate, now time.Time, insecure bool) InspectionCheck {
	c := check("certificate", 10)
	if cert == nil {
		c.incomplete("unavailable")
		return c
	}
	c.Total = 1
	c.sample("TLS", "", "API Server", cert.NotAfter.UTC().Format(time.RFC3339))
	switch {
	case now.Before(cert.NotBefore) || !cert.NotAfter.After(now):
		c.State = "blocked"
		c.Reason = "invalidCert"
	case cert.NotAfter.Before(now.Add(30 * 24 * time.Hour)):
		c.State = "warn"
		c.Reason = "expiring"
	case insecure:
		c.State = "warn"
		c.Reason = "insecure"
	}
	if c.State != "pass" {
		c.Affected = 1
	}
	return c
}

func nodeChecks(list *corev1.NodeList, err error, current, target int) (InspectionCheck, InspectionCheck, Capacity, Capacity) {
	health, skew := check("nodes", 20), check("skew", 15)
	var capacity, largest Capacity
	if err != nil {
		state := capabilityState(err, false)
		health.incomplete(state)
		skew.incomplete(state)
		return health, skew, capacity, largest
	}
	if len(list.Items) == 0 {
		health.State = "blocked"
		health.Reason = "empty"
		skew.incomplete("empty")
	}
	if current == 0 || target == 0 {
		skew.incomplete("noVersion")
	} else if target < current || target > current+1 {
		skew.State = "blocked"
		skew.Reason = "skipVersion"
	}
	health.Total = len(list.Items)
	skew.Total = health.Total
	for _, node := range list.Items {
		ready := false
		issue := ""
		for _, cond := range node.Status.Conditions {
			switch cond.Type {
			case corev1.NodeReady:
				ready = cond.Status == corev1.ConditionTrue
			case corev1.NodeDiskPressure, corev1.NodeMemoryPressure, corev1.NodePIDPressure, corev1.NodeNetworkUnavailable:
				if cond.Status == corev1.ConditionTrue {
					issue = string(cond.Type)
				}
			}
		}
		if !ready {
			issue = "NotReady"
			health.State = "blocked"
		}
		if issue != "" {
			health.Affected++
			health.sample("Node", "", node.Name, issue)
			if health.State == "pass" {
				health.State = "warn"
			}
		}
		if ready && !node.Spec.Unschedulable {
			cpu, mem := node.Status.Allocatable.Cpu().MilliValue(), node.Status.Allocatable.Memory().Value()
			capacity.CPUMilli += cpu
			capacity.MemoryBytes += mem
			largest.CPUMilli = max(largest.CPUMilli, cpu)
			largest.MemoryBytes = max(largest.MemoryBytes, mem)
		}
		version := node.Status.NodeInfo.KubeletVersion
		minor := minorOf(version)
		maxLag := 3
		if minor < 25 {
			maxLag = 2
		}
		if minor == 0 {
			skew.incomplete("noVersion")
		} else if current > 0 && target > 0 && (minor > current || target-minor > maxLag) {
			skew.State = "blocked"
			skew.Affected++
			skew.sample("Node", "", node.Name, version)
		}
	}
	if list.Continue != "" {
		health.incomplete("truncated")
		skew.incomplete("truncated")
	}
	return health, skew, capacity, largest
}

func checkPDBs(ctx context.Context, cs kubernetes.Interface) InspectionCheck {
	c := check("pdb", 10)
	list, err := cs.PolicyV1().PodDisruptionBudgets("").List(ctx, metav1.ListOptions{Limit: 1000})
	if err != nil {
		c.incomplete(capabilityState(err, false))
		return c
	}
	c.Total = len(list.Items)
	for _, p := range list.Items {
		if p.Status.ObservedGeneration < p.Generation {
			c.incomplete("pendingStatus")
			c.sample("PodDisruptionBudget", p.Namespace, p.Name, "Pending")
			continue
		}
		if p.Status.ExpectedPods > 0 && p.Status.DisruptionsAllowed == 0 {
			c.State = "blocked"
			c.Affected++
			c.sample("PodDisruptionBudget", p.Namespace, p.Name, fmt.Sprintf("%d / %d", p.Status.CurrentHealthy, p.Status.DesiredHealthy))
		}
	}
	if list.Continue != "" {
		c.incomplete("truncated")
	}
	return c
}

func checkBackup(ctx context.Context, id string, now time.Time) InspectionCheck {
	c := check("backup", 5)
	if database.DB == nil {
		c.incomplete("unavailable")
		return c
	}
	var row models.ResourceBackup
	query := database.DB.WithContext(ctx).Select("created_at", "namespace", "name").Where("cluster_id = ?", id).Order("created_at DESC").Limit(1).Find(&row)
	if query.Error != nil {
		c.incomplete("unavailable")
		return c
	}
	if query.RowsAffected == 0 {
		c.State = "warn"
		c.Reason = "empty"
		return c
	}
	c.Total = 1
	c.sample("Backup", row.Namespace, row.Name, row.CreatedAt.UTC().Format(time.RFC3339))
	if now.Sub(row.CreatedAt) > 24*time.Hour {
		c.State = "warn"
		c.Affected = 1
		c.Reason = "oldBackup"
	}
	return c
}

type addonImage struct{ kind, name, image string }

func checkCompatibility(images []addonImage, source InspectionCheck, target int, ranges map[string]configs.AddonRange) InspectionCheck {
	c := check("compatibility", 10)
	if target == 0 {
		c.incomplete("noVersion")
		return c
	}
	if source.Reason != "" {
		c.incomplete(source.Reason)
	}
	if len(images) == 0 {
		if c.Reason == "" {
			c.incomplete("empty")
		}
		return c
	}
	// Prioritize unsupported images over missing evidence and supported images.
	var blocked, unknown, supported []InspectionEvidence
	for _, img := range images {
		c.Total++
		rule, found := ranges[img.image]
		low, high := minorOf(rule.Min), minorOf(rule.Max)
		ev := InspectionEvidence{img.kind, "kube-system", img.name, img.image}
		switch {
		case !found:
			if c.Reason == "" {
				c.incomplete("noRule")
			}
			unknown = append(unknown, ev)
		case low == 0 || high < low || rule.Min != fmt.Sprintf("1.%d", low) || rule.Max != fmt.Sprintf("1.%d", high):
			c.incomplete("invalid")
			unknown = append(unknown, ev)
		default:
			ev.Value += " · " + rule.Min + " – " + rule.Max
			if target < low || target > high {
				c.Affected++
				c.State = "blocked"
				blocked = append(blocked, ev)
			} else {
				supported = append(supported, ev)
			}
		}
	}
	for _, list := range [][]InspectionEvidence{blocked, unknown, supported} {
		for _, e := range list {
			c.sample(e.Kind, e.Namespace, e.Name, e.Value)
		}
	}
	return c
}

func checkAddons(ctx context.Context, cs kubernetes.Interface) (InspectionCheck, []addonImage) {
	var inventory []addonImage
	c := check("addons", 10)
	add := func(kind, name string, containers []corev1.Container, ready bool) {
		c.Total++
		images := []string{}
		for _, container := range containers {
			images = append(images, container.Image)
			inventory = append(inventory, addonImage{kind, name, container.Image})
		}
		c.sample(kind, "kube-system", name, strings.Join(images, ", "))
		if !ready {
			c.State = "blocked"
			c.Affected++
		}
	}
	ds, err := cs.AppsV1().DaemonSets("kube-system").List(ctx, metav1.ListOptions{Limit: 100})
	if err != nil {
		c.incomplete(capabilityState(err, false))
	} else {
		for _, d := range ds.Items {
			add("DaemonSet", d.Name, d.Spec.Template.Spec.Containers, d.Status.ObservedGeneration >= d.Generation && d.Status.DesiredNumberScheduled > 0 && d.Status.NumberReady >= d.Status.DesiredNumberScheduled && d.Status.UpdatedNumberScheduled >= d.Status.DesiredNumberScheduled)
		}
		if ds.Continue != "" {
			c.incomplete("truncated")
		}
	}
	deps, err := cs.AppsV1().Deployments("kube-system").List(ctx, metav1.ListOptions{Limit: 100})
	if err != nil {
		c.incomplete(capabilityState(err, false))
	} else {
		for _, d := range deps.Items {
			if d.Spec.Replicas != nil && *d.Spec.Replicas == 0 {
				continue
			}
			add("Deployment", d.Name, d.Spec.Template.Spec.Containers, d.Status.ObservedGeneration >= d.Generation && d.Spec.Replicas != nil && d.Status.AvailableReplicas >= *d.Spec.Replicas && d.Status.UpdatedReplicas >= *d.Spec.Replicas)
		}
		if deps.Continue != "" {
			c.incomplete("truncated")
		}
	}
	if c.Total == 0 && c.State == "pass" {
		c.incomplete("empty")
	}
	return c, inventory
}

func checkDeprecated(ctx context.Context, prom *PrometheusService, target int) InspectionCheck {
	c := check("deprecated", 10)
	if source := metricSource(prom); source != "ready" {
		c.incomplete(source)
		return c
	}
	if target == 0 {
		c.incomplete("noVersion")
		return c
	}
	// The gauge is latched until apiserver restarts. A missing gauge is not
	// evidence that no deprecated APIs have been used.
	data, err := prom.Query(ctx, `max by (group,version,resource,removed_release) (apiserver_requested_deprecated_apis)`, nil)
	rows, parseErr := metricData(data, "vector")
	if err != nil || parseErr != nil {
		c.incomplete("unavailable")
		return c
	}
	if len(rows) == 0 {
		c.incomplete("noData")
		return c
	}
	for _, row := range rows {
		_, val, ok := metricPoint(row.Value)
		if !ok {
			c.incomplete("noData")
			continue
		}
		c.Total++
		if val == 0 {
			continue
		}
		m := row.Metric
		removed := minorOf(m["removed_release"])
		c.Affected++
		c.sample("API", "", strings.Join([]string{m["group"], m["version"], m["resource"]}, "/"), m["removed_release"])
		if removed > 0 && removed <= target {
			c.State = "blocked"
		} else if c.State == "pass" {
			c.State = "warn"
		}
	}
	return c
}

func InspectCluster(ctx context.Context, client *k8s.Client, id string, target int, prom *PrometheusService, ranges map[string]configs.AddonRange) Inspection {
	ctx, cancel := context.WithTimeout(ctx, 11*time.Second)
	defer cancel()
	report := Inspection{ClusterID: id, CollectedAt: time.Now().UTC()}
	cs := client.Clientset
	var wg sync.WaitGroup
	var pdb, addons, backup, deprecated InspectionCheck
	var addonImages []addonImage
	var nodeList *corev1.NodeList
	var nodeErr error
	pods := check("pods", 10)
	var requested Capacity
	wg.Go(func() { nodeList, nodeErr = cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{Limit: 1000}) })
	wg.Go(func() { pdb = checkPDBs(ctx, cs) })
	wg.Go(func() { addons, addonImages = checkAddons(ctx, cs) })
	wg.Go(func() { backup = checkBackup(ctx, id, report.CollectedAt) })
	wg.Go(func() {
		state := scanActivePods(ctx, cs, "", func(p *corev1.Pod) {
			pods.Total++
			budget := BudgetForPod(p)
			requested.CPUMilli += budget.CPURequest
			requested.MemoryBytes += budget.MemoryRequest
			ready := false
			for _, cond := range p.Status.Conditions {
				if cond.Type == corev1.PodReady && cond.Status == corev1.ConditionTrue {
					ready = true
				}
			}
			if !ready && p.DeletionTimestamp == nil {
				pods.Affected++
				pods.State = "warn"
				pods.sample("Pod", p.Namespace, p.Name, string(p.Status.Phase))
			}
		})
		if state != "ready" {
			pods.incomplete(state)
		}
	})
	version, cert := probeControlPlane(ctx, client.Config)
	report.Current = version
	current := minorOf(version)
	if target == 0 && current > 0 {
		target = current + 1
	}
	if target > 0 {
		report.Target = fmt.Sprintf("v1.%d", target)
	}
	wg.Go(func() { deprecated = checkDeprecated(ctx, prom, target) })
	wg.Wait()
	nodes, skew, alloc, largest := nodeChecks(nodeList, nodeErr, current, target)
	report.Requested, report.Allocatable = requested, alloc
	capacity := check("capacity", 20)
	switch {
	case pods.State == "unknown" || nodes.State == "unknown" || nodes.Reason == "truncated":
		capacity.incomplete("incomplete")
	case alloc.CPUMilli == 0 || alloc.MemoryBytes == 0:
		capacity.incomplete("empty")
	case requested.CPUMilli > alloc.CPUMilli || requested.MemoryBytes > alloc.MemoryBytes:
		capacity.State = "blocked"
		capacity.Reason = "overCapacity"
	case requested.CPUMilli > alloc.CPUMilli-largest.CPUMilli || requested.MemoryBytes > alloc.MemoryBytes-largest.MemoryBytes:
		capacity.State = "warn"
		capacity.Reason = "headroom"
	}
	report.Checks = []InspectionCheck{nodes, skew, capacity, pods, pdb, addons, checkCompatibility(addonImages, addons, target, ranges), deprecated, certificateCheck(cert, report.CollectedAt, client.Config != nil && client.Config.Insecure), backup}
	report.summarize()
	return report
}
