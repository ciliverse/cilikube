package service

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ciliverse/cilikube/configs"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

const sampleHours = 7 * 24

type ResourceTrend struct {
	P95     *float64 `json:"p95"`
	Samples int      `json:"samples"`
	Advice  string   `json:"advice"`
}
type CostAllocation struct {
	Total  float64  `json:"total"`
	Shared *float64 `json:"shared"`
}
type NamespaceUsage struct {
	Namespace   string          `json:"namespace"`
	Project     string          `json:"project"`
	Pods        int             `json:"pods"`
	Requested   Capacity        `json:"requested"`
	UnsetCPU    int             `json:"unsetCPU"`
	UnsetMemory int             `json:"unsetMemory"`
	CPU         ResourceTrend   `json:"cpu"`
	Memory      ResourceTrend   `json:"memory"`
	Cost        *CostAllocation `json:"cost"`
}
type EfficiencyReport struct {
	ClusterID   string            `json:"clusterId"`
	Namespace   string            `json:"namespace"`
	CollectedAt time.Time         `json:"collectedAt"`
	End         time.Time         `json:"end"`
	Hours       int               `json:"hours"`
	Sources     map[string]string `json:"sources"`
	Rows        []*NamespaceUsage `json:"rows"`
	Idle        *float64          `json:"idle"`
	SharedPool  *float64          `json:"sharedPool"`
	Unallocated *float64          `json:"unallocated"`
}

func trendAdvice(t ResourceTrend, request int64, unset int, complete bool) string {
	switch {
	case !complete:
		return "incomplete"
	case t.P95 == nil || t.Samples*100 < 80*sampleHours:
		return "lowCoverage"
	case unset > 0 || request == 0:
		return "noRequest"
	case *t.P95 > float64(request):
		return "under"
	case *t.P95 < float64(request)*0.5:
		return "over"
	default:
		return "balanced"
	}
}

func usageSeries(ctx context.Context, prom *PrometheusService, ns string, end time.Time, cpu bool) (map[string]ResourceTrend, string) {
	if state := metricSource(prom); state != "ready" {
		return nil, state
	}
	scope := `namespace!=""`
	if ns != "" {
		scope = "namespace=" + strconv.Quote(ns)
	}
	matcher := "{" + scope + `,pod!="",container!="",container!="POD"}`
	expr := "container_memory_working_set_bytes" + matcher
	if cpu {
		expr = "rate(container_cpu_usage_seconds_total" + matcher + "[5m])"
	}
	start := end.Add(-(sampleHours - 1) * time.Hour)
	res, err := prom.QueryRange(ctx, "sum by (namespace) ("+expr+")", start, end, "1h")
	rows, parseErr := metricData(res, "matrix")
	if err != nil || parseErr != nil {
		return nil, "unavailable"
	}
	usage := map[string]ResourceTrend{}
	for _, series := range rows {
		name := series.Metric["namespace"]
		if len(validation.IsDNS1123Label(name)) != 0 || ns != "" && name != ns {
			continue
		}
		// Duplicated or misaligned samples cannot increase coverage.
		samples := make(map[int64]float64, sampleHours)
		for _, pair := range series.Values {
			ts, value, ok := metricPoint(pair)
			if !ok || ts < start.Unix() || ts > end.Unix() || (ts-start.Unix())%3600 != 0 {
				continue
			}
			if cpu {
				value *= 1000
			}
			if !math.IsInf(value, 0) {
				samples[ts] = value
			}
		}
		if _, duplicate := usage[name]; duplicate {
			return nil, "invalid"
		}
		if len(samples) == 0 {
			continue
		}
		values := make([]float64, 0, len(samples))
		for _, v := range samples {
			values = append(values, v)
		}
		sort.Float64s(values)
		p95 := values[int(math.Ceil(float64(len(values))*0.95))-1]
		usage[name] = ResourceTrend{P95: &p95, Samples: len(values)}
	}
	if len(usage) == 0 {
		return nil, "noData"
	}
	return usage, "ready"
}

type openCostRow struct {
	Properties struct {
		Namespace string `json:"namespace"`
	} `json:"properties"`
	Total  *float64 `json:"totalCost"`
	Shared *float64 `json:"sharedCost"`
}

// Read only the accumulated window from an operator-supplied endpoint.
// Refuse redirects and omit arbitrary allocation metadata from the report.
func allocations(ctx context.Context, endpoint, ns string) (map[string]CostAllocation, string) {
	if endpoint == "" {
		return nil, "unconfigured"
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, "invalid"
	}
	q := url.Values{"window": {"7d"}, "aggregate": {"namespace"}, "accumulate": {"true"}, "includeIdle": {"true"}, "shareIdle": {"false"}}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "invalid"
	}
	hc := http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, "unavailable"
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return nil, "forbidden"
	}
	if resp.StatusCode != 200 {
		return nil, "unavailable"
	}
	var data struct {
		Code int                      `json:"code"`
		Data []map[string]openCostRow `json:"data"`
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (8<<20)+1))
	if err != nil || len(raw) > 8<<20 || json.Unmarshal(raw, &data) != nil || data.Code != 200 {
		return nil, "unavailable"
	}
	if len(data.Data) == 0 {
		return nil, "noData"
	}
	if len(data.Data) != 1 {
		return nil, "invalid"
	}
	costs := map[string]CostAllocation{}
	for key, row := range data.Data[0] {
		if row.Total == nil {
			continue
		}
		name := row.Properties.Namespace
		if name == "" {
			name = key
		}
		if ns != "" && name != ns {
			continue
		}
		if name != "__idle__" && name != "__shared__" && name != "__unallocated__" && len(validation.IsDNS1123Label(name)) != 0 {
			continue
		}
		if _, duplicate := costs[name]; duplicate {
			return nil, "invalid"
		}
		costs[name] = CostAllocation{*row.Total, row.Shared}
	}
	if len(costs) == 0 {
		return nil, "noData"
	}
	return costs, "ready"
}

func ResourceEfficiency(ctx context.Context, cs kubernetes.Interface, prom *PrometheusService, cfg configs.OpenCostConfig, id, ns string) EfficiencyReport {
	now := time.Now().UTC()
	r := EfficiencyReport{ClusterID: id, Namespace: ns, CollectedAt: now, End: now.Truncate(time.Hour), Hours: sampleHours, Rows: []*NamespaceUsage{}}
	ctx, cancel := context.WithTimeout(ctx, 11*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	var cpu, mem map[string]ResourceTrend
	var costs map[string]CostAllocation
	var cpuState, memState, costState string
	wg.Go(func() { cpu, cpuState = usageSeries(ctx, prom, ns, r.End, true) })
	wg.Go(func() { mem, memState = usageSeries(ctx, prom, ns, r.End, false) })
	wg.Go(func() { costs, costState = allocations(ctx, cfg.AllocationURLs[id], ns) })
	rows := map[string]*NamespaceUsage{}
	get := func(name string) *NamespaceUsage {
		if rows[name] == nil {
			rows[name] = &NamespaceUsage{Namespace: name, Project: strings.TrimSpace(cfg.NamespaceProjects[id][name])}
		}
		return rows[name]
	}
	pods := scanActivePods(ctx, cs, ns, func(p *corev1.Pod) {
		v := get(p.Namespace)
		v.Pods++
		b := BudgetForPod(p)
		v.Requested.CPUMilli += b.CPURequest
		v.Requested.MemoryBytes += b.MemoryRequest
		if b.CPURequest == 0 {
			v.UnsetCPU++
		}
		if b.MemoryRequest == 0 {
			v.UnsetMemory++
		}
	})
	wg.Wait()
	r.Sources = map[string]string{"pods": pods, "cpu": cpuState, "memory": memState, "opencost": costState}
	for name, trend := range cpu {
		get(name).CPU = trend
	}
	for name, trend := range mem {
		get(name).Memory = trend
	}
	for name, amount := range costs {
		switch name {
		case "__idle__":
			r.Idle = &amount.Total
		case "__shared__":
			r.SharedPool = &amount.Total
		case "__unallocated__":
			r.Unallocated = &amount.Total
		default:
			get(name).Cost = &amount
		}
	}
	for _, row := range rows {
		usable := pods == "ready" && row.Pods > 0
		row.CPU.Advice = trendAdvice(row.CPU, row.Requested.CPUMilli, row.UnsetCPU, usable)
		row.Memory.Advice = trendAdvice(row.Memory, row.Requested.MemoryBytes, row.UnsetMemory, usable)
		r.Rows = append(r.Rows, row)
	}
	sort.Slice(r.Rows, func(i, j int) bool { return r.Rows[i].Namespace < r.Rows[j].Namespace })
	return r
}
