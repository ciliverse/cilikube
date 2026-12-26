package service

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ciliverse/cilikube/pkg/k8s"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

type ServiceRoute struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Host  string `json:"host"`
	Path  string `json:"path"`
	Port  string `json:"port"`
	State string `json:"state"`
}
type PortMismatch struct {
	Slice    string `json:"slice"`
	Pod      string `json:"pod,omitempty"`
	Expected int32  `json:"expected"`
	Actual   int32  `json:"actual"`
}

type ServicePortCheck struct {
	Examples   []PortMismatch  `json:"examples,omitempty"`
	Name       string          `json:"name"`
	Protocol   corev1.Protocol `json:"protocol"`
	Port       int32           `json:"port"`
	Target     string          `json:"target"`
	Ready      int             `json:"ready"`
	Waiting    int             `json:"waiting"`
	Mismatch   int             `json:"mismatch"`
	Unverified int             `json:"unverified"`
}
type ServiceEndpoint struct {
	Slice   string `json:"slice"`
	Pod     string `json:"pod,omitempty"`
	Address string `json:"address"`
	State   string `json:"state"`
}
type NetworkSample struct {
	Source      string  `json:"source"`
	Destination string  `json:"destination"`
	Verdict     string  `json:"verdict"`
	Reason      string  `json:"reason,omitempty"`
	Rate        float64 `json:"rate"`
}
type NetworkDiagnosis struct {
	ClusterID       string             `json:"clusterId"`
	Namespace       string             `json:"namespace"`
	Name            string             `json:"name"`
	UID             string             `json:"uid"`
	ServiceType     string             `json:"serviceType"`
	ClusterIP       string             `json:"clusterIP"`
	PublishNotReady bool               `json:"publishNotReady"`
	Selector        string             `json:"selector"`
	CollectedAt     time.Time          `json:"collectedAt"`
	Sources         map[string]string  `json:"sources"`
	Routes          []ServiceRoute     `json:"routes"`
	Ports           []ServicePortCheck `json:"ports"`
	Slices          int                `json:"slices"`
	Endpoints       []ServiceEndpoint  `json:"endpoints"`
	SelectedPods    int                `json:"selectedPods"`
	ReadyPods       int                `json:"readyPods"`
	Unmatched       []string           `json:"unmatched"`
	Policies        []string           `json:"policies"`
	Flows           []NetworkSample    `json:"flows"`
}

func portState(svc *corev1.Service, name string, number int32) string {
	for _, p := range svc.Spec.Ports {
		if (name != "" && name == p.Name || number > 0 && number == p.Port) && p.Protocol != corev1.ProtocolUDP && p.Protocol != corev1.ProtocolSCTP {
			return "matched"
		}
	}
	return "badPort"
}
func ingressBackends(svc *corev1.Service, list *networkingv1.IngressList) []ServiceRoute {
	rows := []ServiceRoute{}
	for _, ing := range list.Items {
		add := func(host, path string, ref *networkingv1.IngressBackend) {
			if ref == nil || ref.Service == nil || ref.Service.Name != svc.Name {
				return
			}
			p := ref.Service.Port
			label := p.Name
			if label == "" {
				label = strconv.Itoa(int(p.Number))
			}
			rows = append(rows, ServiceRoute{"Ingress", ing.Name, host, path, label, portState(svc, p.Name, p.Number)})
		}
		add("*", "/", ing.Spec.DefaultBackend)
		for _, r := range ing.Spec.Rules {
			if r.HTTP == nil {
				continue
			}
			for _, p := range r.HTTP.Paths {
				add(r.Host, p.Path, &p.Backend)
			}
		}
	}
	return rows
}
func httpBackends(svc *corev1.Service, list *gatewayv1.HTTPRouteList) []ServiceRoute {
	rows := []ServiceRoute{}
	for _, route := range list.Items {
		hosts := []string{}
		for _, name := range route.Spec.Hostnames {
			hosts = append(hosts, string(name))
		}
		accepted := false
		for _, parent := range route.Status.Parents {
			ok, refs := false, false
			for _, cond := range parent.Conditions {
				if cond.ObservedGeneration != route.Generation || cond.Status != metav1.ConditionTrue {
					continue
				}
				if cond.Type == "Accepted" {
					ok = true
				}
				if cond.Type == "ResolvedRefs" {
					refs = true
				}
			}
			if ok && refs {
				accepted = true
			}
		}
		for _, rule := range route.Spec.Rules {
			paths := []string{}
			for _, m := range rule.Matches {
				if m.Path != nil && m.Path.Value != nil {
					paths = append(paths, *m.Path.Value)
				}
			}
			for _, ref := range rule.BackendRefs {
				if string(ref.Name) != svc.Name || ref.Group != nil && *ref.Group != "" || ref.Kind != nil && *ref.Kind != "Service" || ref.Namespace != nil && string(*ref.Namespace) != svc.Namespace {
					continue
				}
				number := int32(0)
				if ref.Port != nil {
					number = int32(*ref.Port)
				}
				state := portState(svc, "", number)
				if state == "matched" && !accepted {
					state = "pendingRoute"
				}
				if ref.Weight != nil && *ref.Weight == 0 {
					state = "disabled"
				}
				rows = append(rows, ServiceRoute{"HTTPRoute", route.Name, strings.Join(hosts, ", "), strings.Join(paths, ", "), strconv.Itoa(int(number)), state})
			}
		}
	}
	return rows
}

func isPodReady(p *corev1.Pod) bool {
	for _, cond := range p.Status.Conditions {
		if cond.Type == corev1.PodReady {
			return cond.Status == corev1.ConditionTrue && p.DeletionTimestamp == nil
		}
	}
	return false
}

func effectiveProtocol(protocol corev1.Protocol) corev1.Protocol {
	if protocol == "" {
		return corev1.ProtocolTCP
	}
	return protocol
}
func resolvedTarget(sp corev1.ServicePort, pod *corev1.Pod) (int32, bool) {
	if sp.TargetPort.Type == intstr.Int {
		if sp.TargetPort.IntVal == 0 {
			return sp.Port, true
		}
		return sp.TargetPort.IntVal, true
	}
	if pod == nil {
		return 0, false
	}
	for i, list := range [][]corev1.Container{pod.Spec.Containers, pod.Spec.InitContainers} {
		for _, container := range list {
			// One-shot init containers have exited before a Pod can serve traffic.
			if i == 1 && (container.RestartPolicy == nil || *container.RestartPolicy != corev1.ContainerRestartPolicyAlways) {
				continue
			}
			for _, port := range container.Ports {
				if port.Name == sp.TargetPort.StrVal && effectiveProtocol(port.Protocol) == effectiveProtocol(sp.Protocol) {
					return port.ContainerPort, true
				}
			}
		}
	}
	return 0, true
}
func slicePort(slice *discoveryv1.EndpointSlice, sp corev1.ServicePort) (int32, bool) {
	for _, p := range slice.Ports {
		name := ""
		if p.Name != nil {
			name = *p.Name
		}
		protocol := corev1.ProtocolTCP
		if p.Protocol != nil {
			protocol = *p.Protocol
		}
		if name == sp.Name && protocol == effectiveProtocol(sp.Protocol) {
			if p.Port == nil {
				return 0, false
			} // Unspecified port, e.g. a non-service endpoint.
			return *p.Port, true
		}
	}
	return 0, true
}

func endpointMatchesPod(addresses []string, p *corev1.Pod) bool {
	if p.Status.PodIP == "" && len(p.Status.PodIPs) == 0 {
		return true
	}
	for _, address := range addresses {
		if address == p.Status.PodIP {
			return true
		}
		for _, ip := range p.Status.PodIPs {
			if ip.IP == address {
				return true
			}
		}
	}
	return false
}

func (r *NetworkDiagnosis) mapEndpoints(svc *corev1.Service, slices []discoveryv1.EndpointSlice, pods []corev1.Pod) {
	selected := map[string]*corev1.Pod{}
	for i := range pods {
		p := &pods[i]
		selected[p.Name] = p
		if isPodReady(p) {
			r.ReadyPods++
		}
	}
	r.SelectedPods = len(selected)
	r.Slices = len(slices)
	for _, p := range svc.Spec.Ports {
		target := p.TargetPort.String()
		if target == "0" {
			target = strconv.Itoa(int(p.Port))
		}
		r.Ports = append(r.Ports, ServicePortCheck{Name: p.Name, Protocol: effectiveProtocol(p.Protocol), Port: p.Port, Target: target})
	}
	seen := map[string]bool{}
	for i := range slices {
		slice := &slices[i]
		owner := metav1.GetControllerOf(slice)
		stale := owner != nil && owner.Kind == "Service" && owner.UID != svc.UID
		for _, e := range slice.Endpoints {
			state := "ready"
			if e.Conditions.Ready == nil {
				state = "unknown"
			} else if !*e.Conditions.Ready {
				state = "waiting"
			}
			if e.Conditions.Terminating != nil && *e.Conditions.Terminating {
				state = "terminating"
			}
			name := ""
			var pod *corev1.Pod
			if ref := e.TargetRef; len(svc.Spec.Selector) > 0 && ref != nil && ref.Kind == "Pod" && (ref.Namespace == "" || ref.Namespace == svc.Namespace) {
				p := selected[ref.Name]
				if !stale && p != nil && ref.UID != "" && ref.UID == p.UID && endpointMatchesPod(e.Addresses, p) {
					pod = p
					name = p.Name
					seen[name] = true
					if !isPodReady(p) && state == "ready" {
						state = "podNotReady"
					}
				} else if r.Sources["pods"] == "ready" && ref.UID != "" {
					state = "stale"
				} else {
					state = "unknown"
				}
			} else if len(svc.Spec.Selector) > 0 {
				state = "unknown"
			}
			if stale {
				state = "stale"
				name = ""
			}
			if len(r.Endpoints) < 200 {
				r.Endpoints = append(r.Endpoints, ServiceEndpoint{slice.Name, name, strings.Join(e.Addresses, ", "), state})
			} else {
				r.Sources["endpoints"] = "truncated"
			}
			for j, sp := range svc.Spec.Ports {
				port := &r.Ports[j]
				expected, known := resolvedTarget(sp, pod)
				actual, specified := slicePort(slice, sp)
				// Selectorless Services can point to manually managed ports that
				// intentionally differ from targetPort. The slice is authoritative.
				if len(svc.Spec.Selector) == 0 {
					expected, known = actual, true
				}
				switch {
				case !specified || state == "stale":
					port.Unverified++
				case actual == 0 || known && expected != actual:
					port.Mismatch++
					if len(port.Examples) < 8 {
						port.Examples = append(port.Examples, PortMismatch{slice.Name, name, expected, actual})
					}
				case !known || state == "unknown":
					port.Unverified++
				case state != "ready":
					port.Waiting++
				default:
					port.Ready++
				}
			}
		}
	}
	if r.Sources["endpoints"] == "ready" {
		for _, p := range pods {
			if !seen[p.Name] {
				r.Unmatched = append(r.Unmatched, p.Name)
			}
		}
	}
}

func diagnoseFlows(ctx context.Context, prom *PrometheusService, ns string, pods []corev1.Pod, full bool) ([]NetworkSample, string) {
	if !full {
		return nil, "forbidden"
	}
	if state := metricSource(prom); state != "ready" {
		return nil, state
	}
	if len(pods) == 0 {
		return nil, "noData"
	}
	names := map[string]bool{}
	regex := []string{}
	size := 0
	truncated := false
	for _, pod := range pods {
		if names[pod.Name] || pod.DeletionTimestamp != nil || pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
			continue
		}
		quoted := regexp.QuoteMeta(pod.Name)
		if len(regex) >= 60 || size+len(quoted) > 2048 {
			truncated = true
			break
		}
		size += len(quoted) + 1
		regex = append(regex, quoted)
		names[pod.Name] = true
	}
	if len(regex) == 0 {
		return nil, "noData"
	}
	match := "{destination_namespace=" + strconv.Quote(ns) + ",destination_pod=~" + strconv.Quote(strings.Join(regex, "|")) + "}"
	// Require Hubble's explicit destination pod/namespace labels. Aggregated
	// node counters cannot reliably be attributed to this service's Pods.
	query := "sum by (source_namespace,source_pod,destination_namespace,destination_pod,verdict) (rate(hubble_flows_processed_total" + match + "[5m])) or sum by (source_namespace,source_pod,destination_namespace,destination_pod,reason) (rate(hubble_drop_total" + match + "[5m]))"
	res, err := prom.Query(ctx, query, nil)
	series, parseErr := metricData(res, "vector")
	if err != nil || parseErr != nil {
		return nil, "unavailable"
	}
	flows := []NetworkSample{}
	for _, item := range series {
		m := item.Metric
		_, value, ok := metricPoint(item.Value)
		if !ok || m["destination_namespace"] != ns || !names[m["destination_pod"]] {
			continue
		}
		source := strings.Trim(m["source_namespace"]+"/"+m["source_pod"], "/")
		verdict := m["verdict"]
		if m["reason"] != "" {
			verdict = "DROPPED"
		}
		flows = append(flows, NetworkSample{source, m["destination_pod"], verdict, m["reason"], value})
	}
	sort.Slice(flows, func(i, j int) bool { return flows[i].Rate > flows[j].Rate })
	if len(flows) > 100 || truncated {
		return flows[:min(len(flows), 100)], "truncated"
	}
	if len(flows) == 0 {
		return flows, "noData"
	}
	return flows, "ready"
}

func DiagnoseService(ctx context.Context, cs kubernetes.Interface, prom *PrometheusService, id, ns, name string, full bool) (*NetworkDiagnosis, error) {
	ctx, cancel := context.WithTimeout(ctx, 11*time.Second)
	defer cancel()
	svc, err := cs.CoreV1().Services(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	r := &NetworkDiagnosis{ClusterID: id, Namespace: ns, Name: name, UID: string(svc.UID), CollectedAt: time.Now().UTC(), ServiceType: string(svc.Spec.Type),
		ClusterIP: svc.Spec.ClusterIP, PublishNotReady: svc.Spec.PublishNotReadyAddresses, Selector: labels.SelectorFromSet(svc.Spec.Selector).String(),
		Routes: []ServiceRoute{}, Endpoints: []ServiceEndpoint{}, Ports: []ServicePortCheck{}, Policies: []string{}, Unmatched: []string{}, Sources: map[string]string{}}
	var wg sync.WaitGroup
	var ingresses *networkingv1.IngressList
	var routes *gatewayv1.HTTPRouteList
	var pods *corev1.PodList
	var slices *discoveryv1.EndpointSliceList
	var policies *networkingv1.NetworkPolicyList
	var ingErr, routeErr, podErr, sliceErr, policyErr error
	wg.Go(func() { ingresses, ingErr = cs.NetworkingV1().Ingresses(ns).List(ctx, metav1.ListOptions{Limit: 250}) })
	wg.Go(func() {
		gw, e := k8s.GatewayClientFor(cs)
		if e != nil {
			routeErr = e
			return
		}
		routes, routeErr = gw.GatewayV1().HTTPRoutes(ns).List(ctx, metav1.ListOptions{Limit: 250})
	})
	wg.Go(func() {
		slices, sliceErr = cs.DiscoveryV1().EndpointSlices(ns).List(ctx, metav1.ListOptions{
			Limit: 100, LabelSelector: labels.SelectorFromSet(labels.Set{discoveryv1.LabelServiceName: name}).String()})
	})
	if len(svc.Spec.Selector) > 0 {
		wg.Go(func() {
			pods, podErr = cs.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{Limit: 500, LabelSelector: r.Selector})
		})
		wg.Go(func() {
			policies, policyErr = cs.NetworkingV1().NetworkPolicies(ns).List(ctx, metav1.ListOptions{Limit: 250})
		})
	}
	wg.Wait()
	for key, err := range map[string]error{"ingress": ingErr, "httpRoutes": routeErr, "endpoints": sliceErr, "pods": podErr, "policies": policyErr} {
		r.Sources[key] = capabilityState(err, true)
	}
	if ingErr == nil {
		r.Routes = append(r.Routes, ingressBackends(svc, ingresses)...)
		if ingresses.Continue != "" {
			r.Sources["ingress"] = "truncated"
		}
	}
	if routeErr == nil {
		r.Routes = append(r.Routes, httpBackends(svc, routes)...)
		if routes.Continue != "" {
			r.Sources["httpRoutes"] = "truncated"
		}
	}
	if len(r.Routes) > 250 {
		ingressOverflow := r.Routes[250].Kind == "Ingress"
		httpOverflow := r.Routes[len(r.Routes)-1].Kind == "HTTPRoute"
		r.Routes = r.Routes[:250]
		if ingressOverflow && r.Sources["ingress"] == "ready" {
			r.Sources["ingress"] = "truncated"
		}
		if httpOverflow && r.Sources["httpRoutes"] == "ready" {
			r.Sources["httpRoutes"] = "truncated"
		}
	}
	var candidates []corev1.Pod
	if len(svc.Spec.Selector) == 0 {
		r.Sources["pods"] = "noSelector"
		r.Sources["policies"] = "noSelector"
	} else if podErr == nil {
		candidates = pods.Items
		if pods.Continue != "" {
			r.Sources["pods"] = "truncated"
			if policyErr == nil {
				r.Sources["policies"] = "incomplete"
			}
		}
		if policyErr == nil {
			if policies.Continue != "" {
				r.Sources["policies"] = "truncated"
			}
			for i := range policies.Items {
				policy := &policies.Items[i]
				selector, err := metav1.LabelSelectorAsSelector(&policy.Spec.PodSelector)
				if err != nil {
					continue
				}
				for _, pod := range candidates {
					if selector.Matches(labels.Set(pod.Labels)) {
						r.Policies = append(r.Policies, policy.Name)
						break
					}
				}
			}
		}
	} else {
		r.Sources["policies"] = "incomplete"
	}
	var endpoints []discoveryv1.EndpointSlice
	if sliceErr == nil {
		endpoints = slices.Items
		if slices.Continue != "" {
			r.Sources["endpoints"] = "truncated"
		}
	}
	r.mapEndpoints(svc, endpoints, candidates)
	r.Flows, r.Sources["hubble"] = diagnoseFlows(ctx, prom, ns, candidates, full)
	if r.Sources["pods"] == "truncated" && r.Sources["hubble"] == "ready" {
		r.Sources["hubble"] = "truncated"
	}
	if r.Flows == nil {
		r.Flows = []NetworkSample{}
	}
	return r, nil
}
