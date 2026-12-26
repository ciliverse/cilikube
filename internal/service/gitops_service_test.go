package service

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

func TestGitOpsProjectionEnforcesBothNamespacesAndHidesSecrets(t *testing.T) {
	source := map[string]any{"repoURL": "https://token:password@example.org/demo.git?key=private#ref", "path": "teams/web", "targetRevision": "main", "helm": map[string]any{"values": "sensitive"}}
	dest := map[string]any{"namespace": "shop", "server": "https://kubernetes.default.svc"}
	obj := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": "shop", "namespace": "argocd"},
		"spec":     map[string]any{"project": "demo", "destination": dest, "source": source},
		"status": map[string]any{"sync": map[string]any{"revision": "compared", "status": "OutOfSync"},
			"history":    []any{map[string]any{"source": source, "revision": "deployed"}},
			"conditions": []any{map[string]any{"message": "private"}},
			"resources": []any{map[string]any{"name": "web", "kind": "Deployment", "namespace": "shop", "status": "OutOfSync"},
				map[string]any{"kind": "Secret", "namespace": "other", "name": "private"},
				map[string]any{"kind": "ClusterRole", "name": "hidden"}},
		},
	}}
	for _, ns := range []string{"argocd", "shop"} {
		if projectApplication(obj, false, func(n string) bool { return n == ns }) != nil {
			t.Fatalf("missing second grant with %s", ns)
		}
	}
	allowed := func(n string) bool { return n == "argocd" || n == "shop" }
	app := projectApplication(obj, false, allowed)
	if app == nil || !app.Local || len(app.Resources) != 1 || len(app.Sources) != 1 || app.Resources[0].Name != "web" {
		t.Fatalf("scope %+v", app)
	}
	src := app.Sources[0]
	if src.Target != "main" || src.Revision != "compared" || src.Deployed != "deployed" || src.Repository != "https://example.org/demo" {
		t.Fatalf("source %+v", src)
	}
	raw, err := json.Marshal(app)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"private", "sensitive", "password", "hidden", "token:"} {
		if strings.Contains(string(raw), token) {
			t.Fatalf("leak: %s", token)
		}
	}
	dest["server"] = "https://remote.example.org"
	if projectApplication(obj, false, allowed) != nil || projectApplication(obj, true, allowed).Local {
		t.Fatal("remote application exposed as local")
	}
	if repositoryLink("git@code.example.org:org/team.git") != "https://code.example.org/org/team" || repositoryLink("javascript:alert(1)") != "" || repositoryLink("file:///etc/passwd") != "" {
		t.Fatal("repository link sanitization")
	}
}

func TestGitOpsMultisourceAndDriftFirst(t *testing.T) {
	a := map[string]any{"repoURL": "https://example.org/repo", "path": "a"}
	b := map[string]any{"repoURL": "https://example.org/repo", "path": "b"}
	refs := []any{}
	for i := range 202 {
		refs = append(refs, map[string]any{"kind": "Service", "name": fmt.Sprintf("item-%d", i), "namespace": "test", "requiresPruning": i == 201})
	}
	history := map[string]any{"sources": []any{b, a}, "revisions": []any{"old-b", "old-a"}}
	obj := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"namespace": "argocd", "name": "test"},
		"spec":     map[string]any{"sources": []any{a, b}},
		"status":   map[string]any{"history": []any{history}, "sync": map[string]any{"revisions": []any{"new-a", "new-b"}}, "resources": refs},
	}}
	project := func() *GitApplication { return projectApplication(obj, true, func(string) bool { return true }) }
	app := project()
	if len(app.Sources) != 2 || app.Sources[1].Revision != "new-b" || app.Sources[1].Deployed != "" {
		t.Fatalf("reordered history %+v", app.Sources)
	}
	if !app.Truncated || len(app.Resources) != 200 || !app.Resources[0].Prune {
		t.Fatal("drift not prioritized")
	}
	history["sources"] = []any{a, b}
	history["revisions"] = []any{"old-a", "old-b"}
	if app = project(); app.Sources[1].Deployed != "old-b" {
		t.Fatal("deployed revision not mapped")
	}
}

func TestGitOpsFailuresAreDistinct(t *testing.T) {
	for status, want := range map[int]string{200: "noData", 403: "forbidden", 404: "missing", 500: "unavailable"} {
		t.Run(want, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/apis/argoproj.io/v1alpha1/namespaces/argocd/applications" {
					t.Errorf("wrong request %s %s", r.Method, r.URL)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				if status == 200 {
					io.WriteString(w, `{"apiVersion":"argoproj.io/v1alpha1","kind":"ApplicationList","items":[]}`)
				}
			}))
			defer s.Close()
			client, err := dynamic.NewForConfig(&rest.Config{Host: s.URL})
			if err != nil {
				t.Fatal(err)
			}
			out := ArgoApplications(t.Context(), client, "cluster", "argocd", true, func(string) bool { return true })
			if out.State != want || len(out.Applications) != 0 {
				t.Fatalf("got %s", out.State)
			}
		})
	}
}
