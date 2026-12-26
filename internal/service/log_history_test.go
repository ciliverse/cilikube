package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ciliverse/cilikube/configs"
	"github.com/stretchr/testify/require"
)

func historyWindow() HistoryRequest {
	end := time.Now().UTC().Truncate(time.Second)
	return HistoryRequest{Start: end.Add(-time.Hour), End: end, Limit: 2}
}

func TestLogHistoryScopedLiteralAndTrace(t *testing.T) {
	q := historyWindow()
	q.App = "checkout"
	q.Pod = "api-deleted"
	q.Container = "web"
	q.Contains = `find " | json \ end`
	var called atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		query := r.URL.Query()
		if r.Method != "GET" || r.URL.Path != "/proxy/loki/api/v1/query_range" || r.Header.Get("X-Scope-OrgID") != "tenant1" || r.Header.Get("Authorization") != "Bearer local-only" ||
			query.Get("start") != strconv.FormatInt(q.Start.UnixNano(), 10) || query.Get("end") != strconv.FormatInt(q.End.UnixNano(), 10) ||
			query.Get("query") != `{k8s_namespace_name="shop",pod="api-deleted",container="web",app="checkout",cluster="blue"} |= "find \" | json \\ end"` ||
			query.Get("direction") != "backward" || query.Get("limit") != "2" {
			t.Error("unexpected upstream request")
		}
		stream := map[string]string{"k8s_namespace_name": "shop", "pod": "api-deleted", "container": "web", "app": "checkout", "cluster": "blue", "key": "hidden"}
		a := []any{strconv.FormatInt(q.Start.UnixNano(), 10), q.Contains + ` {"traceId":"ABCD1234abcd1234"}`}
		b := []any{strconv.FormatInt(q.End.UnixNano()-1, 10), q.Contains + strings.Repeat("长", 4000), map[string]string{"trace_id": "ffffffffffffffff0123456789abcdef", "url": "https://hidden.example"}}
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "streams", "result": []any{
			map[string]any{"stream": stream, "values": []any{a}}, map[string]any{"stream": stream, "values": []any{b}},
		}}})
	}))
	defer srv.Close()
	cfg := configs.LokiSource{URL: srv.URL + "/proxy", NamespaceLabel: "k8s_namespace_name", ClusterLabel: "cluster", ClusterValue: "blue", Tenant: "tenant1", TraceURL: "https://traces.example/trace/{traceId}"}
	other := cfg
	other.ClusterValue = "green"
	svc := NewLogHistory(map[string]configs.LokiSource{"blue": cfg, "green": other}, `{"blue":"local-only"}`)
	svc.client.Transport = srv.Client().Transport
	out, err := svc.Read(t.Context(), "blue", "shop", q)
	require.NoError(t, err)
	require.Equal(t, "ready", out.State)
	require.True(t, out.Limited)
	require.Len(t, out.Lines, 2)
	require.True(t, out.Lines[0].Shortened)
	require.LessOrEqual(t, len(out.Lines[0].Text), logLineBytes)
	require.True(t, utf8.ValidString(out.Lines[0].Text))
	require.Equal(t, q.End.Add(-time.Nanosecond), out.Lines[0].At)
	require.Equal(t, "https://traces.example/trace/ffffffffffffffff0123456789abcdef", out.Lines[0].TraceLink)
	require.Equal(t, "abcd1234abcd1234", out.Lines[1].TraceID)
	raw, err := json.Marshal(out)
	require.NoError(t, err)
	for _, word := range []string{"hidden", "local-only", "tenant1"} {
		require.NotContains(t, string(raw), word)
	}
	out, err = svc.Read(t.Context(), "unregistered", "shop", q)
	require.NoError(t, err)
	require.Equal(t, "unconfigured", out.State)
	require.EqualValues(t, 1, called.Load())
}

func TestLogHistoryRejectsMixedOrInvalidStreams(t *testing.T) {
	q := historyWindow()
	q.Pod = "worker"
	start := q.Start.UnixNano()
	for _, tt := range []struct {
		name, ns, cluster, pod string
		at                     int64
	}{
		{"namespace", "other", "a", "worker", start}, {"cluster", "shop", "b", "worker", start}, {"pod", "shop", "a", "other", start},
		{"absent", "shop", "", "worker", start}, {"old", "shop", "a", "worker", start - 1}, {"end", "shop", "a", "worker", q.End.UnixNano()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"status":"success","data":{"resultType":"streams","result":[
    {"stream":{"namespace":"shop","pod":"worker","cluster":"a"},"values":[["%d","sensitive"]]},
    {"stream":{"namespace":"%s","pod":"%s","cluster":"%s"},"values":[["%d","hidden"]]}]}}`, start, tt.ns, tt.pod, tt.cluster, tt.at)
			}))
			defer srv.Close()
			svc := NewLogHistory(map[string]configs.LokiSource{"a": {URL: srv.URL, ClusterLabel: "cluster", ClusterValue: "a"}}, "")
			out, err := svc.Read(t.Context(), "a", "shop", q)
			require.NoError(t, err)
			require.Equal(t, "invalid", out.State)
			require.Empty(t, out.Lines)
		})
	}
}

func TestLogHistoryBoundariesAndTransport(t *testing.T) {
	q := historyWindow()
	require.True(t, q.Valid(time.Now()))
	for _, change := range []func(*HistoryRequest){
		func(r *HistoryRequest) { r.App = "other/label" }, func(r *HistoryRequest) { r.Limit = 501 }, func(r *HistoryRequest) { r.Start = r.End },
		func(r *HistoryRequest) { r.Start = r.End.Add(-25 * time.Hour) }, func(r *HistoryRequest) { r.End = r.End.Add(time.Hour) },
		func(r *HistoryRequest) { r.Pod = "bad/" }, func(r *HistoryRequest) { r.Container = "invalid.name" }, func(r *HistoryRequest) { r.Contains = "bad\nline" },
	} {
		input := q
		change(&input)
		_, err := NewLogHistory(nil, "").Read(t.Context(), "a", "shop", input)
		require.ErrorIs(t, err, ErrHistoryQuery)
	}
	for _, ns := range []string{"", "*", "invalid/ns"} {
		_, err := NewLogHistory(nil, "").Read(t.Context(), "a", ns, q)
		require.ErrorIs(t, err, ErrHistoryQuery)
	}
	for code, state := range map[int]string{200: "noData", 302: "unavailable", 401: "forbidden", 403: "forbidden", 429: "throttled", 500: "unavailable", 201: "unavailable", 1: "tooLarge", 2: "invalid"} {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts.Add(1)
			switch code {
			case 1:
				fmt.Fprint(w, strings.Repeat("x", logResponseBytes+1))
			case 2:
				fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
			case 200:
				fmt.Fprint(w, `{"status":"success","data":{"resultType":"streams","result":[]}}`)
			default:
				w.Header().Set("Location", "/unexpected")
				w.WriteHeader(code)
				fmt.Fprint(w, "private")
			}
		}))
		svc := NewLogHistory(map[string]configs.LokiSource{"a": {URL: srv.URL}}, "")
		out, err := svc.Read(t.Context(), "a", "shop", q)
		srv.Close()
		require.NoError(t, err)
		require.Equal(t, state, out.State)
		require.Empty(t, out.Lines)
		require.EqualValues(t, 1, attempts.Load())
	}
}

func TestLogHistoryInvalidConfiguration(t *testing.T) {
	cfg := configs.LokiSource{URL: "http://127.0.0.1:2"}
	for _, tt := range []struct {
		source    configs.LokiSource
		tokens    string
		duplicate bool
	}{
		{cfg, "invalid", false}, {cfg, `{"a":"secret"}`, false}, {cfg, "", true},
		{configs.LokiSource{URL: "https://user:pwd@example.invalid"}, "", false},
		{configs.LokiSource{URL: "https://example.invalid:65536"}, "", false},
		{configs.LokiSource{URL: "https://example.invalid"}, `{"a":"invalid\u0001"}`, false},
		{configs.LokiSource{URL: cfg.URL, TraceURL: "https://example.invalid:0/t/{traceId}"}, "", false},
		{configs.LokiSource{URL: cfg.URL, ClusterLabel: "namespace", ClusterValue: "one"}, "", false},
		{configs.LokiSource{URL: cfg.URL, PodLabel: "namespace"}, "", false},
		{configs.LokiSource{URL: cfg.URL, Tenant: "blue|green"}, "", false},
		{configs.LokiSource{URL: cfg.URL, TraceURL: "https://{traceId}.example.org/"}, "", false},
	} {
		sources := map[string]configs.LokiSource{"a": tt.source}
		if tt.duplicate {
			sources["b"] = configs.LokiSource{URL: cfg.URL + "/"}
		}
		result, err := NewLogHistory(sources, tt.tokens).Read(t.Context(), "a", "shop", historyWindow())
		require.NoError(t, err)
		require.Equal(t, "invalid", result.State)
	}
	require.Empty(t, logTrace("traceId=0000000000000000", nil, nil))
	require.Empty(t, logTrace("traceID=short", nil, nil))
	require.Equal(t, "123456789abcdef123456789abcdef12", logTrace("traceparent=00-123456789abcdef123456789abcdef12-feedabcdef123456-01", nil, nil))
	require.Empty(t, traceLink("javascript:{traceId}", "0123456789abcdef"))
}

func TestHistoryNullLineIsNotAnEmptyMessage(t *testing.T) {
	q := historyWindow()
	q.Contains = ""
	labels, _ := lokiLabels(configs.LokiSource{})
	for _, line := range []string{`null`, `"ok",null`} {
		result := HistoryResult{Namespace: "shop", State: "invalid"}
		data := fmt.Sprintf(`{"status":"success","data":{"resultType":"streams","result":[{"stream":{"namespace":"shop"},"values":[["%d",%s]]}]}}`, q.Start.UnixNano(), line)
		result.decode([]byte(data), configs.LokiSource{}, labels, q)
		require.Equal(t, "invalid", result.State)
		require.Empty(t, result.Lines)
	}
}

func TestHistoryPodUIDAndLabelMigration(t *testing.T) {
	q := historyWindow()
	q.Pod, q.PodUID = "orders", "uid-1"
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		selector := r.URL.Query().Get("query")
		if selector != `{namespace="shop",pod="orders",k8s_pod_uid="uid-1"}` {
			t.Errorf("unexpected selector %s", selector)
		}
		stream := func(uid string) map[string]any {
			return map[string]any{"stream": map[string]string{"namespace": "shop", "pod": "orders", "k8s_pod_uid": uid},
				"values": [][]string{{strconv.FormatInt(q.Start.UnixNano(), 10), "sample"}}}
		}
		results := []any{stream("uid-1")}
		switch n {
		case 2:
			results = append(results, stream("uid-2"))
		case 3:
			results = []any{}
		case 4:
			results = []any{stream("")}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "streams", "result": results}})
	}))
	defer srv.Close()
	for _, item := range []struct{ label, state string }{
		{"", "identityUnavailable"}, {"namespace", "invalid"}, {"pod", "invalid"}, {"__name__", "invalid"},
		{"k8s_pod_uid", "ready"}, {"k8s_pod_uid", "invalid"}, {"k8s_pod_uid", "noData"}, {"k8s_pod_uid", "invalid"},
	} {
		s := NewLogHistory(map[string]configs.LokiSource{"fleet": {URL: srv.URL, PodUIDLabel: item.label}}, "")
		data, err := s.Read(t.Context(), "fleet", "shop", q)
		require.NoError(t, err)
		require.Equal(t, item.state, data.State)
		require.Equal(t, q.PodUID, data.PodUID)
		if item.state != "ready" {
			require.Empty(t, data.Lines)
		}
	}
	require.EqualValues(t, 4, calls.Load())
	for _, uid := range []string{" ", "../", "\"", strings.Repeat("a", 65)} {
		q.PodUID = uid
		require.False(t, q.Valid(time.Now()))
	}
	q.PodUID, q.Pod = "uid-1", ""
	require.False(t, q.Valid(time.Now()))
}
