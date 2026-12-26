package ai

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/ciliverse/cilikube/pkg/k8s"
)

func TestAIConfigSummaryOmitsKeysValuesAndMetadataCopies(t *testing.T) {
	meta := metav1.ObjectMeta{
		Namespace: "shop", Name: "settings", Labels: map[string]string{"label": "private-label"},
		Annotations:   map[string]string{"kubectl.kubernetes.io/last-applied-configuration": "private-copy"},
		ManagedFields: []metav1.ManagedFieldsEntry{{Manager: "private-manager"}},
	}
	client := &k8s.Client{Clientset: fake.NewSimpleClientset(
		&corev1.Secret{ObjectMeta: meta, Data: map[string][]byte{"private-key": []byte("private")},
			StringData: map[string]string{"extra": "private-text"}},
		&corev1.ConfigMap{ObjectMeta: meta, Data: map[string]string{"private-key": "private-text"},
			BinaryData: map[string][]byte{"extra": []byte("private")}},
		&corev1.Pod{ObjectMeta: meta},
	)}
	for _, kind := range []string{"Secret", "ConfigMap", "Pod"} {
		res, err := executeTool(context.Background(), client, nil, "get_resource", map[string]interface{}{
			"kind": kind, "name": meta.Name, "namespace": meta.Namespace,
		}, "en")
		require.NoError(t, err)
		if kind != "Pod" {
			require.YAMLEq(t, "kind: "+kind+"\nmetadata:\n  name: settings\n  namespace: shop\nentryCount: 2\n", res.Text)
		}
		for _, ref := range res.Resources {
			require.Contains(t, []string{"", "logs"}, ref.Console)
		}
	}
}

func TestListPodsPhasesClusterWideIgnoresDefaultTrap(t *testing.T) {
	client := k8s.NewShowcaseClientAt(
		k8s.ShowcaseStagingAPIHost,
		k8s.ShowcaseStagingVersion,
		k8s.ShowcaseStagingSeedObjects()...,
	)
	// Same trap as the bad screenshot: UI namespace=default while Pending lives in preview.
	res, err := executeTool(context.Background(), client, nil, "list_resources", map[string]interface{}{
		"kind":      "pods",
		"namespace": "default",
		"phases":    "Pending,Failed,Unknown",
		"limit":     20,
	}, "en")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "no items") {
		t.Fatalf("expected empty in default ns, got %q", res.Text)
	}

	res, err = executeTool(context.Background(), client, nil, "list_resources", map[string]interface{}{
		"kind":   "pods",
		"phases": "Pending,Failed,Unknown",
		"limit":  20,
	}, "en")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "feature-x-pr42-eee05") || !strings.Contains(res.Text, "Pending") {
		t.Fatalf("expected pending pod cluster-wide, got %q", res.Text)
	}
}

func TestListWarningEventsClusterWide(t *testing.T) {
	client := k8s.NewShowcaseClientAt(
		k8s.ShowcaseStagingAPIHost,
		k8s.ShowcaseStagingVersion,
		k8s.ShowcaseStagingSeedObjects()...,
	)
	res, err := executeTool(context.Background(), client, nil, "list_resources", map[string]interface{}{
		"kind":        "events",
		"event_types": "Warning,Error",
		"limit":       30,
	}, "en")
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(res.Text, "no items") {
		t.Fatalf("expected warning events, got %q", res.Text)
	}
	if !strings.Contains(res.Text, "[Warning]") {
		t.Fatalf("expected Warning lines, got %q", res.Text)
	}
}
