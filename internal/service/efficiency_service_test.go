package service

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/configs"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func testPromSource(t *testing.T, h http.HandlerFunc) *PrometheusService {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return NewPrometheusService(&configs.Config{Prometheus: configs.PrometheusConfig{URL: s.URL, Enabled: true}})
}

func TestInsightPodBudgetIncludesInitSidecarPodLevelAndOverhead(t *testing.T) {
	cpu := func(m string) corev1.ResourceList {
		return corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(m)}
	}
	container := func(value string) corev1.Container {
		return corev1.Container{Resources: corev1.ResourceRequirements{Requests: cpu(value), Limits: cpu(value)}}
	}
	always := corev1.ContainerRestartPolicyAlways
	sidecar := container("100m")
	sidecar.RestartPolicy = &always
	pod := &corev1.Pod{Spec: corev1.PodSpec{
		Containers:     []corev1.Container{container("500m"), container("200m")},
		InitContainers: []corev1.Container{sidecar, container("900m")},
		Overhead:       cpu("50m"),
	}}
	if budget := BudgetForPod(pod); budget.CPURequest != 1050 || budget.CPULimit != 1050 {
		t.Fatalf("init peak %+v", budget)
	}
	pod.Spec.Resources = &corev1.ResourceRequirements{Requests: cpu("2"), Limits: cpu("3")}
	if budget := BudgetForPod(pod); budget.CPURequest != 2050 || budget.CPULimit != 3050 {
		t.Fatalf("pod level %+v", budget)
	}
}

func TestUsageSeriesIsScopedAndMeasuresUniqueHourlySamples(t *testing.T) {
	end := time.Now().UTC().Truncate(time.Hour)
	start := end.Unix() - 167*3600
	prom := testPromSource(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("step") != "1h" || q.Get("start") != fmt.Sprint(start) || q.Get("end") != fmt.Sprint(end.Unix()) || !strings.Contains(q.Get("query"), `namespace="alpha"`) {
			t.Errorf("bad query %s", r.URL)
		}
		values := []any{}
		for i := 0; i < 140; i++ {
			values = append(values, []any{start + int64(i)*3600, fmt.Sprint(i + 1)})
		}
		for _, v := range []any{[]any{start, "1"}, []any{start + 3, "1234"}, []any{start - 3600, "2"}, []any{end.Unix(), "NaN"}, []any{end.Unix() - 3600, "-1"}, []any{end.Unix() - 7200, "+Inf"}} {
			values = append(values, v)
		}
		rows := []any{}
		for _, ns := range []string{"alpha", "foreign"} {
			rows = append(rows, map[string]any{"metric": map[string]string{"namespace": ns}, "values": values})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": rows}})
	})
	for _, cpu := range []bool{true, false} {
		rows, state := usageSeries(t.Context(), prom, "alpha", end, cpu)
		trend := rows["alpha"]
		expected := 133.0
		if cpu {
			expected *= 1000
		}
		if state != "ready" || len(rows) != 1 || trend.Samples != 140 || trend.P95 == nil || *trend.P95 != expected {
			t.Errorf("samples %+v state %s", trend, state)
		}
	}
}

func TestTrendAdviceCoverageThresholds(t *testing.T) {
	for _, c := range []struct {
		p95            float64
		samples, unset int
		complete       bool
		want           string
	}{
		{101, 134, 0, true, "lowCoverage"}, {101, 135, 0, true, "under"}, {50, 168, 0, true, "balanced"}, {49, 168, 0, true, "over"},
		{0, 168, 0, true, "over"}, {70, 168, 1, true, "noRequest"}, {70, 168, 0, false, "incomplete"},
	} {
		if got := trendAdvice(ResourceTrend{P95: &c.p95, Samples: c.samples}, 100, c.unset, c.complete); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func TestAllocationScopeNoRedirectsAndNoDoubleCounting(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("aggregate") != "namespace" || q.Get("window") != "7d" || q.Get("accumulate") != "true" || q.Get("shareIdle") != "false" || q.Get("includeIdle") != "true" {
			t.Errorf("invalid allocation request %s", r.URL)
		}
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/unexpected", http.StatusFound)
		case "/duplicate":
			io.WriteString(w, `{"code":200,"data":[{"ns":{"totalCost":2},"dup":{"properties":{"namespace":"ns"},"totalCost":1}}]}`)
		case "/forbidden":
			w.WriteHeader(403)
		case "/partial":
			io.WriteString(w, `{"code":200,"data":[{},{}]}`)
		case "/allocation":
			io.WriteString(w, `{"code":200,"data":[{"ns":{"totalCost":12,"sharedCost":4},"other":{"totalCost":0},"unknown":{"sharedCost":3},"__idle__":{"totalCost":1},"__shared__":{"totalCost":2},"__unallocated__":{"totalCost":3}}]}`)
		default:
			t.Error("unexpected redirect")
		}
	}))
	defer server.Close()
	for suffix, want := range map[string]string{"/redirect": "unavailable", "/duplicate": "invalid", "/forbidden": "forbidden", "/partial": "invalid", "/?secret=x": "invalid"} {
		if rows, state := allocations(t.Context(), server.URL+suffix, ""); state != want || rows != nil {
			t.Errorf("%s: %s", suffix, state)
		}
	}
	conf := configs.OpenCostConfig{AllocationURLs: map[string]string{"cluster": server.URL + "/allocation"}, NamespaceProjects: map[string]map[string]string{"cluster": {"ns": "platform"}}}
	cs := fake.NewSimpleClientset(&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "done", Namespace: "ns"}, Status: corev1.PodStatus{Phase: corev1.PodSucceeded}})
	report := ResourceEfficiency(t.Context(), cs, nil, conf, "cluster", "ns")
	if len(report.Rows) != 1 || report.Idle != nil || report.Unallocated != nil || report.SharedPool != nil {
		t.Fatalf("scope: %+v", report)
	}
	row := report.Rows[0]
	if row.Pods != 0 || row.Project != "platform" || row.Cost == nil || row.Cost.Total != 12 || row.Cost.Shared == nil || *row.Cost.Shared != 4 || row.CPU.Advice != "incomplete" {
		t.Fatalf("allocation: %+v", row)
	}
	all := ResourceEfficiency(t.Context(), cs, nil, conf, "cluster", "")
	if len(all.Rows) != 2 || all.Rows[1].Cost == nil || all.Rows[1].Cost.Total != 0 || *all.Idle != 1 || *all.SharedPool != 2 || *all.Unallocated != 3 {
		t.Fatalf("cost pools %+v", all)
	}
	missing := ResourceEfficiency(t.Context(), cs, nil, conf, "other", "")
	if len(missing.Rows) > 0 || missing.Sources["opencost"] != "unconfigured" {
		t.Fatal("reused other cluster endpoint")
	}
}
