package service

import (
	"io"
	"net/http"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

func TestNamedServicePortsSkipOneShotInitAndCheckProtocol(t *testing.T) {
	sp := corev1.ServicePort{TargetPort: intstr.FromString("api")}
	pod := &corev1.Pod{Spec: corev1.PodSpec{InitContainers: []corev1.Container{{Ports: []corev1.ContainerPort{{Name: "api", ContainerPort: 8080}}}}}}
	if port, known := resolvedTarget(sp, pod); !known || port != 0 {
		t.Fatal("one-shot init is not a serving container")
	}
	always := corev1.ContainerRestartPolicyAlways
	pod.Spec.InitContainers[0].RestartPolicy = &always
	if port, known := resolvedTarget(sp, pod); !known || port != 8080 {
		t.Fatal("restartable sidecar missing")
	}
	sp.Protocol = corev1.ProtocolUDP
	if port, _ := resolvedTarget(sp, pod); port != 0 {
		t.Fatal("protocol mismatch ignored")
	}
	if _, known := resolvedTarget(sp, nil); known {
		t.Fatal("missing pod treated as known")
	}
}

func TestNetworkDiagnosisEndpointOwnershipAndReadiness(t *testing.T) {
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "ns", UID: "service"}, Spec: corev1.ServiceSpec{
		Selector: map[string]string{"app": "api"}, Ports: []corev1.ServicePort{{Port: 80, TargetPort: intstr.FromInt(8080)}},
	}}
	pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "api-1", Namespace: "ns", UID: "pod"}, Status: corev1.PodStatus{PodIP: "192.0.2.2", Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
	port := int32(8080)
	yes := true
	endpoint := discoveryv1.Endpoint{Addresses: []string{"192.0.2.2"}, Conditions: discoveryv1.EndpointConditions{Ready: &yes}, TargetRef: &corev1.ObjectReference{Kind: "Pod", Namespace: "ns", Name: pod.Name, UID: pod.UID}}
	slice := discoveryv1.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Name: "slice"}, Ports: []discoveryv1.EndpointPort{{Port: &port}}, Endpoints: []discoveryv1.Endpoint{endpoint}}
	check := func() NetworkDiagnosis {
		report := NetworkDiagnosis{Sources: map[string]string{"pods": "ready", "endpoints": "ready"}}
		report.mapEndpoints(svc, []discoveryv1.EndpointSlice{slice}, []corev1.Pod{pod})
		return report
	}
	if r := check(); r.Ports[0].Ready != 1 || r.Endpoints[0].Pod != pod.Name || len(r.Unmatched) != 0 {
		t.Fatalf("ready %+v", r)
	}
	pod.Status.Conditions = nil
	if r := check(); r.Ports[0].Waiting != 1 || r.Endpoints[0].State != "podNotReady" {
		t.Fatalf("not ready %+v", r)
	}
	port = 9000
	if r := check(); r.Ports[0].Mismatch != 1 || len(r.Ports[0].Examples) != 1 || r.Ports[0].Examples[0].Actual != 9000 || r.Ports[0].Examples[0].Expected != 8080 {
		t.Fatalf("bad port %+v", r)
	}
	slice.OwnerReferences = []metav1.OwnerReference{{Kind: "Service", UID: "old", Controller: &yes}}
	if r := check(); r.Endpoints[0].State != "stale" || r.Endpoints[0].Pod != "" || len(r.Unmatched) != 1 || r.Ports[0].Unverified != 1 {
		t.Fatalf("stale owner %+v", r)
	}
	slice.OwnerReferences = nil
	endpoint.TargetRef.UID = "old"
	if r := check(); r.Endpoints[0].State != "stale" || r.Endpoints[0].Pod != "" {
		t.Fatalf("wrong UID %+v", r)
	}
	endpoint.TargetRef.UID = pod.UID
	pod.Status.PodIP = "192.0.2.3"
	if r := check(); r.Endpoints[0].State != "stale" {
		t.Fatalf("wrong address %+v", r)
	}
	svc.Spec.Selector = nil
	if r := check(); r.Ports[0].Ready != 1 || r.Ports[0].Mismatch != 0 {
		t.Fatalf("manual endpoint %+v", r)
	}
}

func TestHTTPRouteRequiresCurrentAcceptedAndResolvedParent(t *testing.T) {
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "ns"}, Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 80}}}}
	port := gatewayv1.PortNumber(80)
	route := gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Name: "entry", Namespace: "ns", Generation: 3}}
	route.Spec.Rules = []gatewayv1.HTTPRouteRule{{BackendRefs: []gatewayv1.HTTPBackendRef{{BackendRef: gatewayv1.BackendRef{BackendObjectReference: gatewayv1.BackendObjectReference{Name: "api", Port: &port}}}}}}
	route.Status.Parents = []gatewayv1.RouteParentStatus{{Conditions: []metav1.Condition{
		{Type: "Accepted", Status: metav1.ConditionTrue, ObservedGeneration: 3},
		{Type: "ResolvedRefs", Status: metav1.ConditionTrue, ObservedGeneration: 2},
	}}}
	check := func() []ServiceRoute {
		return httpBackends(svc, &gatewayv1.HTTPRouteList{Items: []gatewayv1.HTTPRoute{route}})
	}
	if check()[0].State != "pendingRoute" {
		t.Fatal("accepted stale refs")
	}
	route.Status.Parents[0].Conditions[1].ObservedGeneration = 3
	if check()[0].State != "matched" {
		t.Fatal("did not recognize healthy route")
	}
	port = 8000
	if check()[0].State != "badPort" {
		t.Fatal("wrong port accepted")
	}
	other := gatewayv1.Namespace("foreign")
	route.Spec.Rules[0].BackendRefs[0].Namespace = &other
	if len(check()) > 0 {
		t.Fatal("foreign service included")
	}
}

func TestHubbleFlowScope(t *testing.T) {
	prom := testPromSource(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		if !strings.Contains(q, `destination_namespace="ns"`) || !strings.Contains(q, `destination_pod=~"api-1"`) || !strings.Contains(q, "[5m]") {
			t.Errorf("bad flow scope %s", q)
		}
		io.WriteString(w, `{"status":"success","data":{"resultType":"vector","result":[
   {"metric":{"destination_namespace":"ns","destination_pod":"api-1","reason":"POLICY_DENIED"},"value":[100,"0.5"]},
   {"metric":{"destination_namespace":"other","destination_pod":"api-1"},"value":[100,"10"]},
   {"metric":{"destination_namespace":"ns","destination_pod":"other"},"value":[100,"80"]},
   {"metric":{"destination_namespace":"ns","destination_pod":"api-1"},"value":[100,"NaN"]}
  ]}}`)
	})
	pods := []corev1.Pod{{ObjectMeta: metav1.ObjectMeta{Name: "api-1"}}}
	if rows, state := diagnoseFlows(t.Context(), prom, "ns", pods, false); state != "forbidden" || len(rows) != 0 {
		t.Fatal("unexpected flows without cluster access")
	}
	rows, state := diagnoseFlows(t.Context(), prom, "ns", pods, true)
	if state != "ready" || len(rows) != 1 || rows[0].Rate != 0.5 || rows[0].Verdict != "DROPPED" || rows[0].Reason != "POLICY_DENIED" {
		t.Fatalf("flows %v %s", rows, state)
	}
}
