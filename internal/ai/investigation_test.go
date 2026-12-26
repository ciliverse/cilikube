package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	ktesting "k8s.io/client-go/testing"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/pkg/k8s"
)

func sampleInvestigation() (*ChatRequest, *appsv1.Deployment, *appsv1.ReplicaSet, *corev1.Pod) {
	controller := true
	labels := map[string]string{"app": "api"}
	d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{
		Namespace: "pay", Name: "api", UID: "d-live", ResourceVersion: "18", Generation: 3,
	}, Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: labels}},
		Status: appsv1.DeploymentStatus{ObservedGeneration: 3, UnavailableReplicas: 1}}
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{
		Namespace: "pay", Name: "api-abc", UID: "r-live", Labels: labels,
		OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", Name: d.Name, UID: d.UID, Controller: &controller}},
	}}
	p := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Namespace: "pay", Name: "api-abc-123", UID: "p-live", ResourceVersion: "19", Labels: labels,
		OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: rs.Name, UID: rs.UID, Controller: &controller}},
	}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "api"}}}, Status: corev1.PodStatus{Phase: corev1.PodPending}}
	return &ChatRequest{ClusterID: "one", Namespace: "pay", Messages: []ChatMessage{{Role: "user", Content: "prior-private-message"}},
		Investigate: &InvestigationTarget{Kind: "Deployment", Namespace: "pay", Name: "api", UID: d.UID}}, d, rs, p
}

func TestInvestigationOwnershipAndWindow(t *testing.T) {
	req, d, rs, p := sampleInvestigation()
	other := p.DeepCopy()
	other.Name, other.UID, other.OwnerReferences[0].UID = "other", "excluded", "r-previous"
	otherSet := rs.DeepCopy()
	otherSet.Name, otherSet.UID, otherSet.OwnerReferences[0].UID = "unrelated", "r-previous", "d-deleted"
	other.OwnerReferences[0].Name = otherSet.Name
	event := &corev1.Event{ObjectMeta: metav1.ObjectMeta{Name: "warning-1", Namespace: "pay"}, Type: "Warning", Reason: "FailedCreate", Message: "never-forward-event-message",
		InvolvedObject: corev1.ObjectReference{Kind: "Deployment", Namespace: "pay", Name: "api", UID: d.UID},
		LastTimestamp:  metav1.NewTime(time.Now().Add(-time.Hour)), Series: &corev1.EventSeries{Count: 4, LastObservedTime: metav1.NewMicroTime(time.Now().Add(-time.Minute))}}
	old := event.DeepCopy()
	old.Name, old.Series, old.Reason = "old", nil, "Expired"
	stale := event.DeepCopy()
	stale.Name, stale.InvolvedObject.UID, stale.Reason = "stale", "old-uid", "Recreated"
	cs := fake.NewSimpleClientset(d, rs, p, otherSet, other, event, old, stale)
	report := investigate(context.Background(), cs, req)
	require.Equal(t, "one", report.ClusterID)
	require.True(t, report.Review)
	require.Equal(t, "18", report.Version)
	require.Len(t, report.Findings, 6)
	require.Equal(t, "warning", report.Findings[0].State)
	require.Contains(t, report.Findings[1].Summary, "Verified 1 owned pods")
	require.Contains(t, report.Findings[2].Summary, "1 warning records")
	require.Contains(t, report.Findings[2].Summary, "FailedCreate")
	require.Equal(t, "empty", report.Findings[4].State)
	require.Equal(t, p.UID, report.Findings[5].Target.UID)
	require.Equal(t, investigationWindow, report.Findings[5].At.Sub(*report.Findings[5].From))
	raw, err := json.Marshal(report)
	require.NoError(t, err)
	for _, forbidden := range []string{"never-forward", "Expired", "Recreated", "excluded", "unrelated"} {
		require.NotContains(t, string(raw), forbidden)
	}
	for _, action := range cs.Actions() {
		require.Contains(t, []string{"list", "get"}, action.GetVerb())
	}
}

func TestInvestigationNoFallbackOnChangedOrMissingTarget(t *testing.T) {
	req, d, _, _ := sampleInvestigation()
	req.Investigate.UID = "old"
	cs := fake.NewSimpleClientset(d)
	result := investigate(context.Background(), cs, req)
	require.Len(t, cs.Actions(), 1)
	require.False(t, result.Review)
	require.Empty(t, result.Version)
	require.Equal(t, "changed", result.Findings[0].State)
	req.Investigate.Name = "missing"
	result = investigate(context.Background(), cs, req)
	require.Len(t, result.Findings, 1)
	require.Equal(t, "unavailable", result.Findings[0].State)
	require.False(t, result.Review)
	for _, target := range []InvestigationTarget{
		{Kind: "Secret", Name: "api", Namespace: "pay"},
		{Kind: "Pod", Name: "../api", Namespace: "pay"},
		{Kind: "Deployment", Name: "api", Namespace: "other"},
		{Kind: "Pod", Name: "api", Namespace: ""},
		{Kind: "Pod", Name: "api", Namespace: "pay", UID: "deleted?revision=5"},
	} {
		require.False(t, target.valid("pay"))
	}
}

func TestInvestigationMissingSourcesAndGitOwnership(t *testing.T) {
	req, d, _, _ := sampleInvestigation()
	req.Language = "zh"
	d.Annotations = map[string]string{"argocd.argoproj.io/tracking-id": "storefront:apps/Deployment:pay/api"}
	d.Status.ObservedGeneration = 1
	cs := fake.NewSimpleClientset(d)
	cs.PrependReactor("list", "events", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "events"}, "private", io.EOF)
	})
	r := investigate(context.Background(), cs, req)
	require.False(t, r.Review)
	require.Equal(t, "storefront", r.GitOps)
	require.Contains(t, r.summary(true), "Git")
	require.Equal(t, "partial", r.Findings[0].State)
	require.Equal(t, "empty", r.Findings[1].State)
	require.Equal(t, "unavailable", r.Findings[2].State)
	require.NotContains(t, r.Findings[2].Summary, "private")
	for _, mode := range []string{"paused", "deleting", "healthy"} {
		next := d.DeepCopy()
		next.Annotations = nil
		next.Status = appsv1.DeploymentStatus{ObservedGeneration: 3, ReadyReplicas: 1, AvailableReplicas: 1, UpdatedReplicas: 1}
		switch mode {
		case "paused":
			next.Spec.Paused = true
		case "deleting":
			now := metav1.Now()
			next.DeletionTimestamp = &now
		}
		result := investigate(context.Background(), fake.NewSimpleClientset(next), req)
		require.False(t, result.Review, mode)
	}
}

func TestInvestigationRolloutConditionsRequireObservedGeneration(t *testing.T) {
	_, d, _, _ := sampleInvestigation()
	d.Status = appsv1.DeploymentStatus{ObservedGeneration: 3, AvailableReplicas: 1, ReadyReplicas: 1, UpdatedReplicas: 1}
	for _, c := range []appsv1.DeploymentCondition{
		{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse, Reason: "ProgressDeadlineExceeded"},
		{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse},
		{Type: appsv1.DeploymentReplicaFailure, Status: corev1.ConditionTrue},
	} {
		d.Status.Conditions = []appsv1.DeploymentCondition{c}
		d.Status.ObservedGeneration = 3
		report := investigation{Version: d.ResourceVersion}
		report.deploymentStatus(d, false)
		require.Equal(t, "warning", report.Findings[0].State)
		d.Status.ObservedGeneration = 2
		report.deploymentStatus(d, false)
		require.Equal(t, "partial", report.Findings[1].State)
		require.Contains(t, report.Findings[1].Summary, "has not observed")
	}
	d.Status.ObservedGeneration, d.Status.Conditions, d.Status.Replicas = 3, nil, 2
	report := investigation{}
	report.deploymentStatus(d, false)
	require.Equal(t, "partial", report.Findings[0].State)
}

func TestInvestigationPartialPagesKeepVerifiedWarnings(t *testing.T) {
	req, d, rs, p := sampleInvestigation()
	cs := fake.NewSimpleClientset(d, rs)
	page := metav1.ListMeta{Continue: "more"}
	cs.PrependReactor("list", "pods", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, &corev1.PodList{ListMeta: page, Items: []corev1.Pod{*p}}, nil
	})
	recent := corev1.Event{
		Type: "Warning", Reason: "FailedCreate", LastTimestamp: metav1.NewTime(time.Now().Add(-time.Minute)),
		InvolvedObject: corev1.ObjectReference{Kind: "Deployment", Name: d.Name, Namespace: d.Namespace, UID: d.UID},
	}
	cs.PrependReactor("list", "events", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, &corev1.EventList{ListMeta: page, Items: []corev1.Event{recent}}, nil
	})
	r := investigate(context.Background(), cs, req)
	require.Len(t, r.Findings, 6)
	for _, f := range r.Findings[1:3] {
		require.True(t, f.Incomplete)
		require.Equal(t, "warning", f.State)
		require.Contains(t, r.summary(false), "["+f.ID+"]")
		require.Contains(t, r.summary(true), "["+f.ID+"]")
	}
	require.Contains(t, r.Findings[2].Summary, "FailedCreate")
	// The same page has no warning for this Pod. Do not infer a negative
	// result from the incomplete page, or cite it as another warning.
	require.True(t, r.Findings[4].Incomplete)
	require.Equal(t, "partial", r.Findings[4].State)
	require.NotContains(t, r.summary(false), "[E5]")
	cs.PrependReactor("list", "replicasets", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, &appsv1.ReplicaSetList{ListMeta: page}, nil
	})
	skipped := investigate(context.Background(), cs, req)
	require.Len(t, skipped.Findings, 3)
	require.Equal(t, "partial", skipped.Findings[1].State)
	require.True(t, skipped.Findings[1].Incomplete)
	require.Contains(t, skipped.Findings[1].Summary, "first page")
}

func TestInvestigationLogLimitAndIdentityRecheck(t *testing.T) {
	for _, mode := range []string{"stable", "replaced", "restart", "container-id", "line-limit", "byte-limit", "beyond-tail"} {
		req, _, _, pod := sampleInvestigation()
		target := podTarget(pod)
		req.Investigate = &target
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "api", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff", Message: "private-message"}},
			LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1}}}}
		pod.Status.InitContainerStatuses = []corev1.ContainerStatus{
			{Name: "initial", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}}},
		}
		gets := 0
		var query string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method != "GET" {
				http.Error(w, "reads only", 405)
				return
			}
			switch r.URL.Path {
			case "/api/v1/namespaces/pay/pods/api-abc-123":
				gets++
				copy := pod.DeepCopy()
				if gets > 1 {
					switch mode {
					case "replaced":
						copy.UID = "new-pod"
					case "restart":
						copy.Status.ContainerStatuses[0].RestartCount++
					case "container-id":
						copy.Status.ContainerStatuses[0].LastTerminationState.Terminated.ContainerID = "new-instance"
					}
				}
				json.NewEncoder(w).Encode(copy)
			case "/api/v1/namespaces/pay/events":
				json.NewEncoder(w).Encode(corev1.EventList{})
			case "/api/v1/namespaces/pay/pods/api-abc-123/log":
				query = r.URL.RawQuery
				w.Header().Set("Content-Type", "text/plain")
				switch mode {
				case "line-limit":
					io.WriteString(w, strings.Repeat("normal\n", 79)+"fatal private-log\n")
				case "byte-limit":
					io.WriteString(w, "error private-log"+strings.Repeat("x", 16384))
				case "beyond-tail":
					io.WriteString(w, "panic outside tail\n"+strings.Repeat("normal\n", 80))
				default:
					io.WriteString(w, "normal\nfatal private-log\nerror private-log\n")
				}
			default:
				http.NotFound(w, r)
			}
		}))
		cs, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
		require.NoError(t, err)
		r := investigate(context.Background(), cs, req)
		server.Close()
		require.Len(t, r.Findings, 3)
		require.Contains(t, r.summary(false), "last exit code")
		require.Contains(t, r.summary(true), "退出码")
		for _, param := range []string{"tailLines=80", "limitBytes=16384", "previous=true", "container=api", "sinceTime="} {
			require.Contains(t, query, param)
		}
		raw, _ := json.Marshal(r)
		require.NotContains(t, string(raw), "private")
		params, err := url.ParseQuery(query)
		require.NoError(t, err)
		require.Equal(t, r.Findings[2].From.Format(time.RFC3339), params.Get("sinceTime"))
		switch mode {
		case "line-limit", "byte-limit":
			require.True(t, r.Findings[2].Incomplete, mode)
			require.Equal(t, "warning", r.Findings[2].State, mode)
			require.Contains(t, r.Findings[2].Summary, "1 contained", mode)
			require.Contains(t, r.Findings[2].Summary, "Sample limit reached", mode)
			require.Contains(t, r.summary(false), "[E3]", mode)
		case "beyond-tail":
			require.True(t, r.Findings[2].Incomplete)
			require.Equal(t, "partial", r.Findings[2].State)
			require.Contains(t, r.Findings[2].Summary, "80 lines. 0 contained")
			require.NotContains(t, r.summary(false), "[E3]")
		case "replaced", "restart", "container-id":
			require.Equal(t, "changed", r.Findings[2].State)
			require.NotContains(t, r.Findings[2].Summary, "3 lines")
		case "stable":
			require.False(t, r.Findings[2].Incomplete)
			require.Equal(t, "warning", r.Findings[2].State)
			require.Contains(t, r.Findings[2].Summary, "3 lines. 2 contained")
		}
	}
}

func TestInvestigationPrefersFailingRunAndRecognizesReadiness(t *testing.T) {
	req, d, rs, pending := sampleInvestigation()
	failed := pending.DeepCopy()
	failed.Name, failed.UID = "worker", "crashed"
	failed.Status.ContainerStatuses = []corev1.ContainerStatus{
		{Name: "api", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1}}},
	}
	report := investigate(context.Background(), fake.NewSimpleClientset(d, rs, pending, failed), req)
	require.Equal(t, failed.UID, report.Findings[3].Target.UID)
	require.Contains(t, report.Findings[3].Summary, "Error")
	require.Contains(t, report.summary(false), "[E4]")
	require.Equal(t, "warning", report.Findings[3].State)
	failed.Status = corev1.PodStatus{
		Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionFalse}},
		ContainerStatuses: []corev1.ContainerStatus{{Name: "worker", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}},
	}
	name, previous, _ := logTarget(failed)
	require.Equal(t, "worker", name)
	require.False(t, previous)
	reason, _, bad := podIssue(failed)
	require.True(t, bad)
	require.Equal(t, "NotReady", reason)
}

func TestInvestigationProviderHasNoToolsAndCannotSupplyTargets(t *testing.T) {
	req, d, _, _ := sampleInvestigation()
	d.Spec.Template.Spec.Containers = []corev1.Container{{Name: "api", Env: []corev1.EnvVar{{Name: "PASSWORD", Value: "secret-env"}}}}
	for _, id := range []string{"E1", "E2", "E99"} {
		var payload []byte
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			payload, _ = io.ReadAll(r.Body)
			response, _ := json.Marshal(map[string]string{"id": id, "advice": "Review recent changes.", "href": "https://invalid.example", "target": "wrong-cluster"})
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": oaiMsg{Content: string(response)}}}})
		}))
		cfg := &configs.Config{AI: configs.AIConfig{Enabled: true, Provider: "openai", BaseURL: server.URL, APIKey: "local-only"}}
		var events []string
		var output strings.Builder
		client := &k8s.Client{Clientset: fake.NewSimpleClientset(d)}
		ProcessChat(context.Background(), cfg, client, nil, req, func(ev SSEEvent) {
			events = append(events, ev.Event)
			output.WriteString(MarshalSSE(ev))
		})
		server.Close()
		require.Equal(t, []string{"investigation", "message", "done"}, events)
		require.Contains(t, string(payload), "Ready 0/1")
		var body map[string]any
		require.NoError(t, json.Unmarshal(payload, &body))
		require.Equal(t, "gpt-6-luna", body["model"])
		require.NotContains(t, body, "temperature")
		require.NotContains(t, body, "reasoning_effort")
		require.NotContains(t, body, "tool_choice")
		for _, private := range []string{"secret-env", "tools", "d-live", "prior-private-message", "E2"} {
			require.NotContains(t, string(payload), private)
		}
		for _, private := range []string{"secret-env", "invalid.example", "wrong-cluster"} {
			require.NotContains(t, output.String(), private)
		}
		if id == "E1" {
			require.Contains(t, output.String(), "Model suggestion (unverified)")
		} else {
			require.NotContains(t, output.String(), "Review recent changes")
			require.Contains(t, output.String(), "No cited model suggestion")
		}
	}
}
