package service

import (
	"context"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/pkg/k8s"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	clienttesting "k8s.io/client-go/testing"
)

func TestInspectionScoreExcludesUnknownAndKeepsBlockers(t *testing.T) {
	r := Inspection{Checks: []InspectionCheck{
		{State: "pass", Weight: 20}, {State: "warn", Weight: 10}, {State: "unknown", Weight: 10}, {State: "blocked", Weight: 10},
	}}
	for range 2 {
		r.summarize()
		if r.Score == nil || *r.Score != 63 || r.Coverage != 80 || r.Blockers != 1 {
			t.Fatalf("wrong report: %+v", r)
		}
	}
	r.Checks = r.Checks[2:3]
	r.summarize()
	if r.Score != nil || r.Coverage != 0 || r.Blockers != 0 {
		t.Fatalf("stale score: %+v", r)
	}
}

func inspectionNode(name, version string) corev1.Node {
	return corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name}, Status: corev1.NodeStatus{
		Allocatable: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"), corev1.ResourceMemory: resource.MustParse("4Gi")},
		NodeInfo:    corev1.NodeSystemInfo{KubeletVersion: version},
		Conditions:  []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
	}}
}

func TestInspectionSkewAndNodeCapacity(t *testing.T) {
	for _, tt := range []struct {
		version         string
		current, target int
		want            string
	}{
		{"v1.33.1-gke.1", 36, 37, "blocked"}, {"v1.34.2", 36, 37, "pass"}, {"1.24.9", 26, 27, "blocked"},
		{"v1.37.0", 36, 37, "blocked"}, {"", 36, 37, "unknown"}, {"v1.36.1", 0, 37, "unknown"},
		{"v1.36.2", 36, 38, "blocked"}, {"v1.36", 36, 35, "blocked"},
	} {
		node := inspectionNode("node", tt.version)
		_, skew, _, _ := nodeChecks(&corev1.NodeList{Items: []corev1.Node{node}}, nil, tt.current, tt.target)
		if skew.State != tt.want {
			t.Errorf("%+v got %s", tt, skew.State)
		}
	}
	a, b := inspectionNode("a", "v1.36"), inspectionNode("b", "v1.36")
	b.Spec.Unschedulable = true
	a.Status.Conditions = append(a.Status.Conditions, corev1.NodeCondition{Type: corev1.NodeMemoryPressure, Status: corev1.ConditionTrue})
	health, _, alloc, maxNode := nodeChecks(&corev1.NodeList{Items: []corev1.Node{a, b}}, nil, 36, 37)
	if health.State != "warn" || health.Affected != 1 || alloc != maxNode || alloc.CPUMilli != 2000 {
		t.Fatalf("node availability: %+v %+v", health, alloc)
	}
	b.Status.Conditions = nil
	health, _, _, _ = nodeChecks(&corev1.NodeList{Items: []corev1.Node{b}}, nil, 36, 37)
	if health.State != "blocked" {
		t.Fatal("not ready node passed")
	}
}

func TestInspectionPDBHeadroomAndPartialScan(t *testing.T) {
	node := inspectionNode("node", "v1.36.2")
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "ns"}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m")}}}}}}
	pdb := &policyv1.PodDisruptionBudget{ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "ns", Generation: 2}, Status: policyv1.PodDisruptionBudgetStatus{ExpectedPods: 2, ObservedGeneration: 1}}
	cs := fake.NewSimpleClientset(&node, pod, pdb)
	if c := checkPDBs(t.Context(), cs); c.State != "unknown" || c.Reason != "pendingStatus" {
		t.Fatalf("stale PDB %+v", c)
	}
	pdb.Status.ObservedGeneration = 2
	if _, err := cs.PolicyV1().PodDisruptionBudgets("ns").UpdateStatus(t.Context(), pdb, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if c := checkPDBs(t.Context(), cs); c.State != "blocked" || c.Affected != 1 {
		t.Fatalf("blocked PDB %+v", c)
	}
	read := func() InspectionCheck {
		r := InspectCluster(t.Context(), &k8s.Client{Clientset: cs}, "test", 37, nil, nil)
		for _, c := range r.Checks {
			if c.Key == "capacity" {
				return c
			}
		}
		t.Fatal("missing capacity")
		return InspectionCheck{}
	}
	if c := read(); c.State != "warn" || c.Reason != "headroom" {
		t.Fatalf("single node %+v", c)
	}
	cs.PrependReactor("list", "pods", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, &corev1.PodList{ListMeta: metav1.ListMeta{Continue: "repeat"}, Items: []corev1.Pod{*pod}}, nil
	})
	if c := read(); c.State != "unknown" {
		t.Fatalf("truncated pods %+v", c)
	}
}

func TestInspectionCompatibilityIsExplicitAndInclusive(t *testing.T) {
	images := []addonImage{{"DaemonSet", "agent", "repo/agent:v1"}}
	src := check("addons", 10)
	ranges := map[string]configs.AddonRange{"repo/agent:v1": {Min: "1.35", Max: "1.36"}}
	for target, want := range map[int]string{34: "blocked", 35: "pass", 36: "pass", 37: "blocked", 0: "unknown"} {
		if c := checkCompatibility(images, src, target, ranges); c.State != want {
			t.Errorf("%d: %+v", target, c)
		}
	}
	if c := checkCompatibility(images, src, 36, nil); c.State != "unknown" || c.Reason != "noRule" {
		t.Fatalf("missing range %+v", c)
	}
	ranges["repo/agent:v1"] = configs.AddonRange{Min: "1.36.0", Max: "1.35"}
	if c := checkCompatibility(images, src, 36, ranges); c.State != "unknown" || c.Reason != "invalid" {
		t.Fatalf("bad range %+v", c)
	}
}

func TestInspectionCertificateValidityAndRedirect(t *testing.T) {
	now := time.Now()
	cert := &x509.Certificate{NotBefore: now.Add(-time.Hour), NotAfter: now.Add(60 * 24 * time.Hour)}
	if certificateCheck(cert, now, false).State != "pass" || certificateCheck(cert, now, true).Reason != "insecure" || certificateCheck(nil, now, false).State != "unknown" {
		t.Fatal("bad trust result")
	}
	cert.NotAfter = now.Add(2 * time.Hour)
	if certificateCheck(cert, now, false).Reason != "expiring" || certificateCheck(cert, cert.NotAfter, false).State != "blocked" {
		t.Fatal("bad expiration")
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/proxy/version" {
			t.Errorf("unexpected redirected request %s", r.URL.Path)
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer s.Close()
	if v, _ := probeControlPlane(context.Background(), &rest.Config{Host: s.URL + "/proxy"}); v != "" {
		t.Fatalf("unexpected redirect version %q", v)
	}
}
