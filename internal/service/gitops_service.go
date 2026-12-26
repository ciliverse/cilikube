package service

import (
	"context"
	"net/url"
	"sort"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
)

type GitSource struct {
	Repository string `json:"repository,omitempty"`
	Path       string `json:"path,omitempty"`
	Target     string `json:"target,omitempty"`
	Revision   string `json:"revision,omitempty"`
	Deployed   string `json:"deployed,omitempty"`
}
type GitResource struct {
	Group     string `json:"group,omitempty"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Sync      string `json:"sync"`
	Health    string `json:"health"`
	Prune     bool   `json:"prune"`
}
type GitApplication struct {
	Namespace    string        `json:"namespace"`
	Name         string        `json:"name"`
	Project      string        `json:"project"`
	Destination  string        `json:"destination"`
	Local        bool          `json:"local"`
	Sync         string        `json:"sync"`
	Health       string        `json:"health"`
	ReconciledAt string        `json:"reconciledAt,omitempty"`
	Sources      []GitSource   `json:"sources"`
	Resources    []GitResource `json:"resources"`
	Truncated    bool          `json:"truncated,omitempty"`
}
type GitInventory struct {
	Namespace    string           `json:"namespace"`
	ClusterID    string           `json:"clusterId"`
	CollectedAt  time.Time        `json:"collectedAt"`
	State        string           `json:"state"`
	Applications []GitApplication `json:"applications"`
	Truncated    bool             `json:"truncated"`
}

// Only return browser-safe HTTPS repository links. Drop user info, query,
// fragment and transport details. Do not return inline Helm/Kustomize values.
func repositoryLink(raw string) string {
	if strings.HasPrefix(raw, "git@") {
		host, path, ok := strings.Cut(strings.TrimPrefix(raw, "git@"), ":")
		if !ok || strings.ContainsAny(host, "/@") {
			return ""
		}
		raw = "https://" + host + "/" + path
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || strings.ContainsAny(u.Host, "\\@") {
		return ""
	}
	return (&url.URL{Scheme: "https", Host: u.Host, Path: strings.TrimSuffix(u.Path, ".git")}).String()
}

// A compared revision may be newer than the last deployment. Use only
// the latest history entry and require the same source identity at that
// position. Old entries without source identity cannot establish a match.
func deployedRevision(last, source map[string]any, index int, multiple bool) string {
	if last == nil || reportField(source, "repoURL") == "" {
		return ""
	}
	var previous map[string]any
	var revision string
	if multiple {
		sources, _, _ := unstructured.NestedFieldNoCopy(last, "sources")
		values, _ := sources.([]any)
		revisions, _, _ := unstructured.NestedStringSlice(last, "revisions")
		if index >= len(values) || index >= len(revisions) {
			return ""
		}
		previous, _ = values[index].(map[string]any)
		revision = revisions[index]
	} else {
		previous, _, _ = unstructured.NestedMap(last, "source")
		revision = reportField(last, "revision")
	}
	for _, key := range []string{"repoURL", "path", "chart", "ref"} {
		if reportField(previous, key) != reportField(source, key) {
			return ""
		}
	}
	if len(revision) > 256 {
		return ""
	}
	return revision
}

func projectApplication(obj *unstructured.Unstructured, full bool, allows func(string) bool) *GitApplication {
	raw := obj.Object
	dest := reportField(raw, "spec", "destination", "namespace")
	server := reportField(raw, "spec", "destination", "server")
	clusterName := reportField(raw, "spec", "destination", "name")
	local := server == "https://kubernetes.default.svc" && clusterName == "" || clusterName == "in-cluster" && server == ""
	if !allows(obj.GetNamespace()) || (!full && (!local || len(validation.IsDNS1123Label(dest)) != 0 || !allows(dest))) {
		return nil
	}
	app := &GitApplication{Name: obj.GetName(), Namespace: obj.GetNamespace(), Project: reportField(raw, "spec", "project"), Destination: dest, Local: local,
		Sync: reportField(raw, "status", "sync", "status"), Health: reportField(raw, "status", "health", "status"), ReconciledAt: reportField(raw, "status", "reconciledAt"),
		Sources: []GitSource{}, Resources: []GitResource{}}
	sources, _, _ := unstructured.NestedSlice(raw, "spec", "sources")
	multiple := len(sources) > 0
	history, _, _ := unstructured.NestedFieldNoCopy(raw, "status", "history")
	var last map[string]any
	if values, ok := history.([]any); ok && len(values) > 0 {
		last, _ = values[len(values)-1].(map[string]any)
	}
	if !multiple {
		source, _, _ := unstructured.NestedMap(raw, "spec", "source")
		sources = []any{source}
	}
	revisions, _, _ := unstructured.NestedStringSlice(raw, "status", "sync", "revisions")
	for i, value := range sources {
		if i >= 8 {
			app.Truncated = true
			break
		}
		src, ok := value.(map[string]any)
		if !ok || src == nil {
			continue
		}
		revision := reportField(raw, "status", "sync", "revision")
		if i < len(revisions) {
			revision = revisions[i]
		} else if len(sources) > 1 {
			revision = ""
		}
		if len(revision) > 256 {
			revision = ""
		}
		path := reportField(src, "path")
		if path == "" {
			path = reportField(src, "chart")
		}
		app.Sources = append(app.Sources, GitSource{
			Repository: repositoryLink(reportField(src, "repoURL")), Path: path, Target: reportField(src, "targetRevision"),
			Revision: revision, Deployed: deployedRevision(last, src, i, multiple),
		})
	}
	resources, _, _ := unstructured.NestedSlice(raw, "status", "resources")
	for _, v := range resources {
		ref, ok := v.(map[string]any)
		if !ok {
			continue
		}
		ns := reportField(ref, "namespace")
		if !full && (len(validation.IsDNS1123Label(ns)) != 0 || !allows(ns)) {
			continue
		}
		prune, _, _ := unstructured.NestedBool(ref, "requiresPruning")
		app.Resources = append(app.Resources, GitResource{Group: reportField(ref, "group"), Kind: reportField(ref, "kind"), Namespace: ns, Name: reportField(ref, "name"),
			Sync: reportField(ref, "status"), Health: reportField(ref, "health", "status"), Prune: prune})
	}
	// Keep drifted entries visible when the application has hundreds of objects.
	sort.SliceStable(app.Resources, func(i, j int) bool {
		a, b := app.Resources[i], app.Resources[j]
		return (a.Prune || a.Sync == "OutOfSync") && !(b.Prune || b.Sync == "OutOfSync")
	})
	if len(app.Resources) > 200 {
		app.Resources = app.Resources[:200]
		app.Truncated = true
	}
	return app
}

func ArgoApplications(ctx context.Context, client dynamic.Interface, id, ns string, full bool, allows func(string) bool) GitInventory {
	out := GitInventory{ClusterID: id, Namespace: ns, State: "missing", Applications: []GitApplication{}, CollectedAt: time.Now().UTC()}
	if client == nil {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	apps := client.Resource(schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}).Namespace(ns)
	opts := metav1.ListOptions{Limit: 50}
	for page := 0; page < 5; page++ {
		list, err := apps.List(ctx, opts)
		if err != nil {
			out.State = capabilityState(err, false)
			out.Applications = []GitApplication{}
			return out
		}
		for i := range list.Items {
			if ns != "" && list.Items[i].GetNamespace() != ns {
				continue
			}
			if app := projectApplication(&list.Items[i], full, allows); app != nil {
				out.Applications = append(out.Applications, *app)
			}
		}
		if list.GetContinue() == "" {
			break
		}
		if page == 4 || list.GetContinue() == opts.Continue {
			out.Truncated = true
			break
		}
		opts.Continue = list.GetContinue()
	}
	out.State = "ready"
	if len(out.Applications) == 0 {
		out.State = "noData"
	}
	return out
}
