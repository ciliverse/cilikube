package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/internal/models"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	kt "k8s.io/client-go/testing"
)

func TestDashboardCoverage(t *testing.T) {
	cs := fake.NewSimpleClientset()
	pods, events := 0, 0
	cs.PrependReactor("list", "pods", func(a kt.Action) (bool, runtime.Object, error) {
		pods++
		return true, &v1.PodList{ListMeta: metav1.ListMeta{Continue: fmt.Sprint(pods)}, Items: []v1.Pod{
			{ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "dev"}, Status: v1.PodStatus{Phase: v1.PodRunning}},
			{ObjectMeta: metav1.ObjectMeta{Name: "hidden", Namespace: "prod"}, Status: v1.PodStatus{Phase: v1.PodPending}},
		}}, nil
	})
	cs.PrependReactor("list", "events", func(a kt.Action) (bool, runtime.Object, error) {
		events++
		return true, &v1.EventList{ListMeta: metav1.ListMeta{Continue: fmt.Sprint(events)}, Items: []v1.Event{
			{ObjectMeta: metav1.ObjectMeta{Namespace: "dev"}, Type: "Warning"},
			{ObjectMeta: metav1.ObjectMeta{Namespace: "prod"}, Type: "Warning"},
		}}, nil
	})
	c := &models.FleetClusterCard{ID: "one"}
	collectFleetCounts(t.Context(), cs, c, AccessDecision{Grants: []store.AccessGrant{{ClusterID: "one", Namespace: "dev"}}})
	require.True(t, c.Reachable && c.PodsTruncated && c.EventsTruncated)
	require.Equal(t, 4, *c.Pods)
	require.Zero(t, *c.UnhealthyPods)
	require.Equal(t, 2, *c.WarningEvents)
	tl := NewTimelineService(nil)
	tl.db = nil
	resp, err := tl.Build(t.Context(), cs, TimelineQuery{ClusterID: "one"})
	require.NoError(t, err)
	require.True(t, resp.Coverage.PodsTruncated && resp.Coverage.EventsTruncated)
	require.False(t, resp.Coverage.CollectedAt.IsZero())
	tl.lastOK["other"] = time.Now()
	tl.lastErr["other"] = "unrelated"
	require.Empty(t, tl.Meta("one").LastOK)
	require.Empty(t, tl.Meta("one").LastError)
	cs.PrependReactor("list", "events", func(kt.Action) (bool, runtime.Object, error) { return true, nil, errors.New("denied") })
	resp, err = tl.Build(t.Context(), cs, TimelineQuery{ClusterID: "one"})
	require.NoError(t, err)
	require.True(t, resp.Coverage.EventsUnavailable)
}

func TestCapabilitiesSanitizedStates(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != "GET" {
			t.Errorf("unexpected method %s", r.Method)
		}
		switch r.URL.Path {
		case "/apis/metrics.k8s.io/v1beta1/nodes":
			fmt.Fprint(w, `{"kind":"NodeMetricsList","apiVersion":"metrics.k8s.io/v1beta1","items":[{"metadata":{"name":"private-node"}}]}`)
		case "/apis/networking.k8s.io/v1/ingressclasses":
			w.WriteHeader(403)
		case "/apis/gateway.networking.k8s.io/v1/gatewayclasses":
			w.WriteHeader(404)
		case "/apis/storage.k8s.io/v1/storageclasses":
			fmt.Fprint(w, `{"kind":"StorageClassList","apiVersion":"storage.k8s.io/v1","items":[]}`)
		case "/apis/storage.k8s.io/v1/csidrivers":
			w.WriteHeader(503)
		case "/api/v1/status/buildinfo":
			w.WriteHeader(401)
			fmt.Fprint(w, "private upstream message")
		default:
			t.Errorf("unexpected %s", r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	client, err := dynamic.NewForConfig(&rest.Config{Host: server.URL})
	require.NoError(t, err)
	prom := NewPrometheusService(&configs.Config{Prometheus: configs.PrometheusConfig{Enabled: true, URL: server.URL}})
	checks := CheckCapabilities(t.Context(), &k8s.Client{DynamicClient: client}, prom)
	require.Equal(t, []Capability{{"metrics", "ready"}, {"ingress", "forbidden"}, {"gateway", "missing"}, {"storage", "unconfigured"}, {"csi", "unavailable"}, {"prometheus", "forbidden"}}, checks)
	require.Equal(t, "unconfigured", CheckCapabilities(t.Context(), nil, nil)[5].State)
}

func TestShowcaseFleetCapabilities(t *testing.T) {
	t.Setenv("CILIKUBE_SHOWCASE", "1")
	prom := NewPrometheusService(&configs.Config{})
	for _, p := range k8s.ShowcaseProfiles() {
		t.Run(p.ID, func(t *testing.T) {
			client := k8s.NewShowcaseClientAt(p.APIHost, p.Version, p.Seed()...)
			checks := CheckCapabilities(t.Context(), client, prom)
			require.Len(t, checks, 6)
			require.Equal(t, Capability{"metrics", "demo"}, checks[0])
			require.Equal(t, Capability{"gateway", "ready"}, checks[2])
			require.Equal(t, Capability{"prometheus", "demo"}, checks[5])
		})
	}
}

func TestSummaryCountAndNodeRequests(t *testing.T) {
	read := countResources(func(ctx context.Context, opts metav1.ListOptions) (*v1.PodList, error) {
		list := &v1.PodList{Items: []v1.Pod{{}}}
		if opts.Continue == "" {
			require.EqualValues(t, 1, opts.Limit)
			list.Continue = "next"
		} else {
			require.Equal(t, "next", opts.Continue)
			require.EqualValues(t, 250, opts.Limit)
		}
		return list, nil
	})
	n, err := read(t.Context())
	require.NoError(t, err)
	require.Equal(t, 2, n)
	cs := fake.NewSimpleClientset()
	i := 0
	cs.PrependReactor("list", "pods", func(kt.Action) (bool, runtime.Object, error) {
		i++
		pod := v1.Pod{Spec: v1.PodSpec{NodeName: "worker", Containers: []v1.Container{{Resources: v1.ResourceRequirements{Requests: v1.ResourceList{v1.ResourceCPU: resource.MustParse("250m")}}}}}}
		done := pod
		done.Status.Phase = v1.PodSucceeded
		page := &v1.PodList{Items: []v1.Pod{pod, done}}
		if i == 1 {
			page.Continue = "next"
		}
		return true, page, nil
	})
	totals, err := nodeResourceTotals(t.Context(), cs)
	require.NoError(t, err)
	total := totals["worker"]
	require.EqualValues(t, 500, total.cpuRequests.MilliValue())
}

func TestNewestWarningsAcrossPages(t *testing.T) {
	cs := fake.NewSimpleClientset()
	at := time.Now().UTC().Truncate(time.Second)
	page := 0
	cs.PrependReactor("list", "events", func(a kt.Action) (bool, runtime.Object, error) {
		page++
		opts := a.(kt.ListActionImpl).GetListOptions()
		require.EqualValues(t, 500, opts.Limit)
		require.Equal(t, "type=Warning", opts.FieldSelector)
		if page == 1 {
			return true, &v1.EventList{ListMeta: metav1.ListMeta{Continue: "next"}, Items: []v1.Event{
				{Type: "Warning", LastTimestamp: metav1.NewTime(at.Add(-time.Minute))},
				{Type: "Warning", EventTime: metav1.NewMicroTime(at.Add(-time.Second))},
			}}, nil
		}
		require.Equal(t, "next", opts.Continue)
		return true, &v1.EventList{Items: []v1.Event{
			{Type: "Warning", EventTime: metav1.NewMicroTime(at.Add(-time.Hour)),
				Series: &v1.EventSeries{Count: 4, LastObservedTime: metav1.NewMicroTime(at)}},
			{Type: "Normal", LastTimestamp: metav1.NewTime(at.Add(time.Second))},
		}}, nil
	})
	svc := NewEventService(cs, func(string) bool { return true })
	out, err := svc.ListEvents(t.Context(), models.EventListRequest{Type: "Warning", Limit: 1, Since: at.Add(-10 * time.Second).Format(time.RFC3339)})
	require.NoError(t, err)
	require.Equal(t, 2, page)
	require.Equal(t, 2, out.Total)
	require.Len(t, out.Events, 1)
	require.EqualValues(t, 4, out.Events[0].Count)
	require.Equal(t, at, out.Events[0].LastTime)
	require.Equal(t, at.Add(-time.Hour), out.Events[0].FirstTime)
}
