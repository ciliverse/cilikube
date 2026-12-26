package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ciliverse/cilikube/configs"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestTrafficServiceTotals(t *testing.T) {
	t.Setenv("CILIKUBE_SHOWCASE", "0")
	client := fake.NewSimpleClientset()
	for _, ns := range []string{"blue", "green", "missing"} {
		labels := map[string]string{"app": "api"}
		if err := client.Tracker().Add(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}); err != nil {
			t.Fatal(err)
		}
		if err := client.Tracker().Add(&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: ns}, Spec: corev1.ServiceSpec{Selector: labels}}); err != nil {
			t.Fatal(err)
		}
		if err := client.Tracker().Add(&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod", Namespace: ns, Labels: labels}}); err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query().Get("query")
		if !strings.Contains(query, "namespace") {
			t.Error("missing namespace dimension")
		}
		if strings.Contains(query, "istio_requests_total") {
			fmt.Fprint(w, `{"status":"success","data":{"result":[{"metric":{"destination_service_namespace":"green","destination_service_name":"api.green.svc.cluster.local"},"value":[1,"2.75"]},{"metric":{"destination_service_namespace":"blue","destination_service_name":"api"},"value":[1,"9"]}]}}`)
		} else {
			fmt.Fprint(w, `{"status":"success","data":{"result":[{"metric":{"namespace":"blue","service":"api"},"value":[1,"0"]},{"metric":{"namespace":"missing","service":"api"},"value":[1,"NaN"]},{"metric":{"service":"api"},"value":[1,"99"]}]}}`)
		}
	}))
	defer server.Close()
	cfg := &configs.Config{}
	cfg.Prometheus.Enabled = true
	cfg.Prometheus.URL = server.URL
	for _, prom := range []*PrometheusService{nil, NewPrometheusService(cfg)} {
		result, err := NewTopologyService(prom).BuildTraffic(context.Background(), client, "all")
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Edges) != 3 || result.SampledAt.IsZero() {
			t.Fatalf("unexpected graph: %+v", result)
		}
		if _, err := json.Marshal(result); err != nil {
			t.Fatal(err)
		}
		want := map[string]float64{}
		if prom != nil {
			want = map[string]float64{"service/blue/api": 0, "service/green/api": 2.75}
		}
		for _, edge := range result.Edges {
			if rate, ok := want[edge.Source]; ok {
				if edge.Mode != "prometheus" || edge.RPS == nil || *edge.RPS != rate {
					t.Errorf("unexpected service rate: %+v", edge)
				}
			} else if edge.Mode != "unavailable" || edge.RPS != nil {
				t.Errorf("missing sample must be null: %+v", edge)
			}
		}
	}
	t.Setenv("CILIKUBE_SHOWCASE", "1")
	demo, err := NewTopologyService(NewPrometheusService(nil)).BuildTraffic(context.Background(), client, "blue")
	if err != nil || demo.Mode != "showcase" || len(demo.Edges) != 1 || demo.Edges[0].RPS == nil {
		t.Fatalf("demo: %+v, %v", demo, err)
	}
}
