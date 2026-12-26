package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

func testDynamic(t *testing.T, serve http.HandlerFunc) dynamic.Interface {
	t.Helper()
	srv := httptest.NewServer(serve)
	t.Cleanup(srv.Close)
	client, err := dynamic.NewForConfig(&rest.Config{Host: srv.URL, QPS: 200, Burst: 200})
	require.NoError(t, err)
	return client
}

func TestComplianceReportsScopeAndLineage(t *testing.T) {
	const policy = `{"apiVersion":"wgpolicyk8s.io/v1alpha2","kind":"PolicyReport",
 "metadata":{"namespace":"shop","name":"order-policy","resourceVersion":"42","uid":"k-1"},
 "scope":{"kind":"Deployment","apiVersion":"apps/v1","name":"orders","uid":"d-1","namespace":"shop"},
 "results":[{"source":"KyvernoValidatingPolicy","result":"warn","severity":"medium","policy":"team-label","timestamp":{"seconds":1757770777}},
 {"source":"kyverno","result":"fail","severity":"high","policy":"limits","message":"private-body"},
 {"source":"kyverno","result":"error"},{"source":"kyverno","result":"pass"},
 {"source":"kyverno","result":"skip"},{"source":"kyverno","result":"skip","properties":{"exceptions":"present,shop/relative,other/private-exception"}},
 {"source":"unrelated","result":"fail","policy":"private-policy"}]}`
	const image = `{"apiVersion":"aquasecurity.github.io/v1alpha1","kind":"VulnerabilityReport",
 "metadata":{"namespace":"shop","name":"report","uid":"r-1","resourceVersion":"22","labels":{"trivy-operator.container.name":"api"},
 "ownerReferences":[{"kind":"ReplicaSet","apiVersion":"apps/v1","name":"orders-abc","uid":"rs-1","controller":true}]},
 "report":{"summary":{"criticalCount":1,"highCount":2,"mediumCount":0,"lowCount":0,"unknownCount":1},"artifact":{"repository":"private-repo"},"vulnerabilities":[{"message":"private"}]}}`
	for _, uid := range []string{"rs-1", "recreated"} {
		client := testDynamic(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || !strings.Contains(r.URL.Path, "/namespaces/shop/") || r.URL.Query().Get("limit") == "" {
				t.Errorf("scope %s %s", r.Method, r.URL)
			}
			w.Header().Set("Content-Type", "application/json")
			var items string
			switch {
			case strings.HasSuffix(r.URL.Path, "/vulnerabilityreports"):
				items = image
			case strings.HasSuffix(r.URL.Path, "/replicasets"):
				items = fmt.Sprintf(`{"metadata":{"namespace":"shop","name":"orders-abc","uid":"%s","ownerReferences":[{"kind":"Deployment","apiVersion":"apps/v1","name":"orders","uid":"d-1","controller":true}]}}`, uid)
			case strings.HasSuffix(r.URL.Path, "/policyreports"):
				items = policy
			case r.URL.Path == "/apis/policies.kyverno.io/v1/namespaces/shop/policyexceptions":
				items = `{"metadata":{"namespace":"shop","name":"present","labels":{"cleanup.kyverno.io/ttl":"2026-12-28T060000Z"}},"spec":{"private":"hidden"}},
    {"metadata":{"namespace":"shop","name":"relative","labels":{"cleanup.kyverno.io/ttl":"2d"}}}`
			default:
				w.WriteHeader(404)
				return
			}
			fmt.Fprintf(w, `{"kind":"List","apiVersion":"v1","items":[%s]}`, items)
		})
		data := Compliance(t.Context(), client, "a", "shop")
		require.Equal(t, "missing", data.Sources["trivyConfig"])
		require.Equal(t, "ready", data.Sources["exceptions"])
		require.Len(t, data.Rows, 2)
		a, b := data.Rows[0], data.Rows[1]
		require.Equal(t, "api", a.Container)
		require.EqualValues(t, 4, a.Failed)
		if uid == "rs-1" {
			require.Equal(t, &ReportOwner{Kind: "Deployment", Name: "orders", UID: "d-1"}, a.Workload)
		} else {
			require.Nil(t, a.Workload)
		}
		require.Equal(t, "orders-abc", a.Owner.Name)
		require.Equal(t, []int64{1, 1, 1, 1, 2}, []int64{b.Failed, b.Warnings, b.Errors, b.Passed, b.Skipped})
		require.Equal(t, []string{"team-label", "limits"}, b.Policies)
		require.EqualValues(t, 1, b.Severity["high"])
		require.True(t, b.Incomplete)
		require.Equal(t, int64(1757770777), b.ReportedAt.Unix())
		require.Len(t, b.Exceptions, 2)
		require.Equal(t, "2026-12-28T06:00:00Z", b.Exceptions[0].ExpiresAt.Format(time.RFC3339))
		require.Nil(t, b.Exceptions[1].ExpiresAt)
		require.Equal(t, "relative", b.Exceptions[1].State)
		raw, err := json.Marshal(data)
		require.NoError(t, err)
		require.NotContains(t, string(raw), "private")
	}
}

func TestComplianceMissingInvalidOrRevoked(t *testing.T) {
	for _, status := range []int{403, 404, 500, 200} {
		client := testDynamic(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if !strings.HasSuffix(r.URL.Path, "/configauditreports") {
				w.WriteHeader(404)
				return
			}
			if r.URL.Query().Get("continue") != "" {
				w.WriteHeader(status)
				if status == 200 {
					fmt.Fprint(w, `{"apiVersion":"v1","kind":"List","items":[{"metadata":{"namespace":"other"}}]}`)
				}
				return
			}
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"List","metadata":{"continue":"next"},"items":[{"metadata":{"name":"a","uid":"a","resourceVersion":"1","namespace":"shop"}}]}`)
		})
		report := Compliance(t.Context(), client, "a", "shop")
		require.Empty(t, report.Rows)
		require.Equal(t, map[int]string{403: "forbidden", 404: "unavailable", 500: "unavailable", 200: "invalid"}[status], report.Sources["trivyConfig"])
	}
	obj := &unstructured.Unstructured{}
	require.NoError(t, obj.UnmarshalJSON([]byte(`{"kind":"ConfigAuditReport","apiVersion":"aquasecurity.github.io/v1alpha1","metadata":{"namespace":"shop","name":"a","uid":"a","resourceVersion":"1"},"report":{"summary":{"criticalCount":-2,"highCount":2}}}`)))
	row, ok := projectCompliance(obj, "trivyConfig")
	require.True(t, ok)
	require.True(t, row.Incomplete)
	require.EqualValues(t, 2, row.Failed)
	obj.Object["scope"] = map[string]any{"namespace": "private", "kind": "Deployment", "name": "somewhere"}
	_, ok = projectCompliance(obj, "kyverno")
	require.False(t, ok)
	obj.SetAnnotations(map[string]string{"cilikube.io/exception-expires-at": "2026-12-26T10:00:00+08:00"})
	require.Equal(t, "declared", exceptionDate(obj).State)
	require.Equal(t, 2, exceptionDate(obj).ExpiresAt.UTC().Hour())
	obj.SetAnnotations(map[string]string{"cilikube.io/exception-expires-at": "not-a-date"})
	require.Equal(t, "invalid", exceptionDate(obj).State)
	require.Nil(t, exceptionDate(obj).ExpiresAt)
}

func TestUnattributedPolicyReportsAreNotKyverno(t *testing.T) {
	item := &unstructured.Unstructured{}
	for _, data := range []any{nil, []any{}, []any{"bad"}, []any{map[string]any{"source": "kyverno-other", "result": "fail"}}} {
		item.Object = map[string]any{"results": data}
		var row ComplianceRow
		require.False(t, row.policy(item))
	}
	item.SetLabels(map[string]string{"app.kubernetes.io/managed-by": "Kyverno"})
	item.Object["results"] = []any{}
	var row ComplianceRow
	require.True(t, row.policy(item))
	require.True(t, row.Incomplete)
}

func TestExceptionDateLabel(t *testing.T) {
	for value, want := range map[string]string{
		"5m": "relative", "4h": "relative", "1d": "relative", "unrecognized": "invalid",
		"2026-02-31": "invalid", "2026-12-25": "cleanup", "": "unknown",
	} {
		obj := &unstructured.Unstructured{}
		obj.SetLabels(map[string]string{"cleanup.kyverno.io/ttl": value})
		res := exceptionDate(obj)
		require.Equal(t, want, res.State, value)
		require.Equal(t, want == "cleanup", res.ExpiresAt != nil)
	}
}

func TestComplianceExceptionAPIs(t *testing.T) {
	for _, tc := range []struct{ scenario, source, state string }{
		{"absent", "missing", "unknown"}, {"empty", "noData", "unknown"},
		{"fallback", "ready", "cleanup"}, {"ambiguous", "ready", "ambiguous"},
		{"interrupted", "unavailable", "unknown"}, {"forbidden", "forbidden", "unknown"},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			client := testDynamic(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Query().Get("continue") != "" {
					w.WriteHeader(404)
					return
				}
				path := strings.TrimSuffix(r.URL.Path, "/namespaces/demo/policyexceptions")
				beta := path == "/apis/policies.kyverno.io/v1beta1"
				legacy := path == "/apis/kyverno.io/v2"
				if tc.scenario == "interrupted" && beta {
					t.Error("a failed second page triggered version fallback")
				}
				if tc.scenario == "forbidden" && legacy {
					w.WriteHeader(403)
					return
				}
				if tc.scenario == "absent" || (tc.scenario == "fallback" && !beta) || (legacy && tc.scenario != "ambiguous") {
					w.WriteHeader(404)
					return
				}
				token, item := "", `{"metadata":{"namespace":"demo","name":"one","labels":{"cleanup.kyverno.io/ttl":"2026-12-25"}}}`
				if tc.scenario == "empty" {
					item = ""
				}
				if tc.scenario == "interrupted" {
					token = "next"
				}
				fmt.Fprintf(w, `{"apiVersion":"v1","kind":"List","metadata":{"continue":%q},"items":[%s]}`, token, item)
			})
			report := ComplianceReport{Namespace: "demo", Sources: map[string]string{}, Rows: []ComplianceRow{
				{Namespace: "demo", Exceptions: []ExceptionDate{{Name: "one", State: "unknown"}}},
			}}
			report.resolveExceptions(t.Context(), client)
			require.Equal(t, tc.source, report.Sources["exceptions"])
			require.Equal(t, tc.state, report.Rows[0].Exceptions[0].State)
			require.Equal(t, tc.state == "cleanup", report.Rows[0].Exceptions[0].ExpiresAt != nil)
		})
	}
}
