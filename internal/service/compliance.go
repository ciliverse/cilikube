package service

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
)

type ComplianceReport struct {
	ClusterID   string            `json:"clusterId"`
	Namespace   string            `json:"namespace"`
	CollectedAt time.Time         `json:"collectedAt"`
	Sources     map[string]string `json:"sources"`
	Rows        []ComplianceRow   `json:"rows"`
}

type ReportOwner struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	UID  string `json:"uid,omitempty"`
}

type ExceptionDate struct {
	Name      string     `json:"name"`
	State     string     `json:"state"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

// Project controller summaries only. Raw result messages, image metadata,
// package details, policies, annotations and exception specs stay upstream.
type ComplianceRow struct {
	Source     string           `json:"source"`
	Namespace  string           `json:"namespace"`
	Name       string           `json:"name"`
	UID        string           `json:"uid"`
	Version    string           `json:"version"`
	CreatedAt  *time.Time       `json:"createdAt,omitempty"`
	ReportedAt *time.Time       `json:"reportedAt,omitempty"`
	Owner      ReportOwner      `json:"owner"`
	Workload   *ReportOwner     `json:"workload,omitempty"`
	Container  string           `json:"container,omitempty"`
	Severity   map[string]int64 `json:"severity"`
	Failed     int64            `json:"failed"`
	Warnings   int64            `json:"warnings"`
	Passed     int64            `json:"passed"`
	Errors     int64            `json:"errors"`
	Skipped    int64            `json:"skipped"`
	Policies   []string         `json:"policies,omitempty"`
	Exceptions []ExceptionDate  `json:"exceptions,omitempty"`
	Incomplete bool             `json:"incomplete,omitempty"`
}

var complianceAPIs = []struct {
	key      string
	resource schema.GroupVersionResource
}{
	{"trivyImages", schema.GroupVersionResource{Group: "aquasecurity.github.io", Version: "v1alpha1", Resource: "vulnerabilityreports"}},
	{"trivyConfig", schema.GroupVersionResource{Group: "aquasecurity.github.io", Version: "v1alpha1", Resource: "configauditreports"}},
	{"kyverno", schema.GroupVersionResource{Group: "wgpolicyk8s.io", Version: "v1alpha2", Resource: "policyreports"}},
}

var reportKinds = map[string]string{
	"Deployment": "apps/v1", "ReplicaSet": "apps/v1", "DaemonSet": "apps/v1", "StatefulSet": "apps/v1",
	"Pod": "v1", "Service": "v1", "ConfigMap": "v1", "PersistentVolumeClaim": "v1", "ReplicationController": "v1",
	"Job": "batch/v1", "CronJob": "batch/v1", "Ingress": "networking.k8s.io/v1", "NetworkPolicy": "networking.k8s.io/v1",
}

func reportOwner(kind, name, version, uid string) ReportOwner {
	expected, ok := reportKinds[kind]
	if !ok || len(validation.IsDNS1123Subdomain(name)) != 0 || version != "" && version != expected {
		return ReportOwner{}
	}
	// A naked name is useful for filtering, but never sufficient for a deep link.
	if version != expected || !reportID.MatchString(uid) {
		uid = ""
	}
	return ReportOwner{kind, name, uid}
}

func complianceOwner(item *unstructured.Unstructured, policy bool) (ReportOwner, bool) {
	if policy {
		if ns := reportField(item.Object, "scope", "namespace"); ns != "" && ns != item.GetNamespace() {
			return ReportOwner{}, false
		}
		if kind := reportField(item.Object, "scope", "kind"); kind != "" {
			return reportOwner(kind, reportField(item.Object, "scope", "name"), reportField(item.Object, "scope", "apiVersion"), reportField(item.Object, "scope", "uid")), true
		}
	}
	labels := item.GetLabels()
	if ns := labels["trivy-operator.resource.namespace"]; ns != "" && ns != item.GetNamespace() {
		return ReportOwner{}, false
	}
	if owner := metav1.GetControllerOf(item); owner != nil {
		return reportOwner(owner.Kind, owner.Name, owner.APIVersion, string(owner.UID)), true
	}
	if refs := item.GetOwnerReferences(); len(refs) == 1 {
		return reportOwner(refs[0].Kind, refs[0].Name, refs[0].APIVersion, string(refs[0].UID)), true
	}
	return reportOwner(labels["trivy-operator.resource.kind"], labels["trivy-operator.resource.name"], "", ""), true
}

var reportSeverities = []string{"critical", "high", "medium", "low", "unknown"}

func (r *ComplianceRow) trivy(item *unstructured.Unstructured) {
	if container := item.GetLabels()["trivy-operator.container.name"]; len(validation.IsDNS1123Label(container)) == 0 {
		r.Container = container
	}
	if ts, err := time.Parse(time.RFC3339, reportField(item.Object, "report", "updateTimestamp")); err == nil {
		r.ReportedAt = &ts
	}
	for _, s := range reportSeverities {
		count, ok, err := unstructured.NestedInt64(item.Object, "report", "summary", s+"Count")
		if err != nil || !ok || count < 0 || count > 100000000 {
			// Older ConfigAuditReports may omit an unknown bucket.
			if s != "unknown" || ok || err != nil {
				r.Incomplete = true
			}
			continue
		}
		r.Severity[s] = count
		r.Failed += count
	}
}

func (r *ComplianceRow) policy(item *unstructured.Unstructured) bool {
	managed := strings.EqualFold(item.GetLabels()["app.kubernetes.io/managed-by"], "kyverno")
	results, found, err := unstructured.NestedFieldNoCopy(item.Object, "results")
	entries, ok := results.([]any)
	if !found || err != nil || !ok || len(entries) == 0 {
		r.Incomplete = true
		return managed
	}

	var seen bool
	policies, exceptions := map[string]bool{}, map[string]bool{}
	for i, v := range entries {
		if i >= 1000 {
			r.Incomplete = true
			break
		}
		result, valid := v.(map[string]any)
		if !valid {
			r.Incomplete = true
			continue
		}
		provider := strings.ToLower(reportField(result, "source"))
		switch provider {
		case "kyverno", "kyvernovalidatingpolicy", "kyvernoimagevalidatingpolicy", "kyvernogeneratingpolicy", "kyvernomutatingpolicy", "kyvernodeletingpolicy":
		case "":
			if !managed {
				continue
			}
		default:
			continue
		}
		seen = true
		status := reportField(result, "result")
		switch status {
		case "fail", "warn":
			if status == "fail" {
				r.Failed++
			} else {
				r.Warnings++
			}
			sev := strings.ToLower(reportField(result, "severity"))
			switch sev {
			case "critical", "high", "medium", "low":
			default:
				sev = "unknown"
			}
			r.Severity[sev]++
		case "pass":
			r.Passed++
		case "error":
			r.Errors++
		case "skip":
			r.Skipped++
		default:
			r.Incomplete = true
			continue
		}
		if sec, ok, _ := unstructured.NestedInt64(result, "timestamp", "seconds"); ok && sec > 0 && sec < 253402300800 {
			ts := time.Unix(sec, 0).UTC()
			if r.ReportedAt == nil || r.ReportedAt.Before(ts) {
				r.ReportedAt = &ts
			}
		}
		if status == "fail" || status == "warn" || status == "error" {
			if name := reportField(result, "policy"); len(validation.IsDNS1123Subdomain(name)) == 0 && len(policies) < 10 && !policies[name] {
				r.Policies = append(r.Policies, name)
				policies[name] = true
			}
		}
		// Only an explicit exception reference establishes a link. A skipped
		// policy can have many other causes. Never follow a cross-namespace name.
		if refs := reportField(result, "properties", "exceptions"); refs != "" {
			for _, name := range strings.Split(refs, ",") {
				name = strings.TrimSpace(name)
				if ns, short, ok := strings.Cut(name, "/"); ok {
					if ns != r.Namespace {
						r.Incomplete = true
						continue
					}
					name = short
				}
				if len(validation.IsDNS1123Subdomain(name)) > 0 {
					r.Incomplete = true
					continue
				}
				if exceptions[name] {
					continue
				}
				if len(exceptions) >= 16 {
					r.Incomplete = true
					break
				}
				exceptions[name] = true
				r.Exceptions = append(r.Exceptions, ExceptionDate{Name: name, State: "unknown"})
			}
		}
	}
	if !seen && managed {
		r.Incomplete = true
	}
	return seen || managed
}

func projectCompliance(item *unstructured.Unstructured, source string) (ComplianceRow, bool) {
	r := ComplianceRow{Source: source, Name: item.GetName(), Namespace: item.GetNamespace(), UID: string(item.GetUID()), Version: item.GetResourceVersion(), Severity: map[string]int64{}}
	if len(validation.IsDNS1123Label(r.Namespace)) != 0 || len(validation.IsDNS1123Subdomain(r.Name)) != 0 ||
		!reportID.MatchString(r.UID) || !reportID.MatchString(r.Version) {
		return ComplianceRow{}, false
	}
	policy := source == "kyverno"
	owner, valid := complianceOwner(item, policy)
	if !valid {
		return ComplianceRow{}, false
	}
	r.Owner = owner
	if ts := item.GetCreationTimestamp().Time; !ts.IsZero() {
		r.CreatedAt = &ts
	}
	if policy {
		show := r.policy(item)
		return r, show
	}
	r.trivy(item)
	return r, true
}

var relativeCleanupTTL = regexp.MustCompile(`^[0-9]+[mhd]$`)

// Kyverno relative TTLs start when the controller observes the label. That
// instant is not necessarily creation time, so never manufacture a deadline.
func exceptionDate(item *unstructured.Unstructured) ExceptionDate {
	out := ExceptionDate{Name: item.GetName(), State: "unknown"}
	if raw := item.GetAnnotations()["cilikube.io/exception-expires-at"]; raw != "" {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			out.State = "declared"
			out.ExpiresAt = &t
		} else {
			out.State = "invalid"
		}
		return out
	}
	if raw := item.GetLabels()["cleanup.kyverno.io/ttl"]; raw != "" {
		for _, layout := range []string{"2006-01-02T150405Z", "2006-01-02"} {
			if t, err := time.Parse(layout, raw); err == nil {
				out.State = "cleanup"
				out.ExpiresAt = &t
				return out
			}
		}
		out.State = "invalid"
		if relativeCleanupTTL.MatchString(raw) {
			out.State = "relative"
		}
	}
	return out
}

func (report *ComplianceReport) resolveExceptions(ctx context.Context, client dynamic.Interface) {
	want := map[string]bool{}
	for _, r := range report.Rows {
		for _, ref := range r.Exceptions {
			want[r.Namespace+"/"+ref.Name] = true
		}
	}
	if len(want) == 0 {
		return
	}
	found := map[string]ExceptionDate{}
	state := "missing"
	for _, gvr := range []schema.GroupVersionResource{
		{Group: "policies.kyverno.io", Version: "v1", Resource: "policyexceptions"},
		{Group: "kyverno.io", Version: "v2", Resource: "policyexceptions"},
	} {
		read := func(item *unstructured.Unstructured) {
			key := item.GetNamespace() + "/" + item.GetName()
			if !want[key] {
				return
			}
			if _, ok := found[key]; ok {
				found[key] = ExceptionDate{Name: item.GetName(), State: "ambiguous"}
				return
			}
			found[key] = exceptionDate(item)
		}
		s := reportPages(ctx, client, gvr, report.Namespace, 50, 10, read)
		if s == "missing" && gvr.Group == "policies.kyverno.io" {
			gvr.Version = "v1beta1"
			s = reportPages(ctx, client, gvr, report.Namespace, 50, 10, read)
		}
		if s == "missing" {
			continue
		}
		if !usablePage(s) || s == "truncated" {
			state = s
			break
		}
		state = "ready"
	}
	if !usablePage(state) || state == "truncated" {
		found = nil
	}
	if state == "ready" && len(found) == 0 {
		state = "noData"
	}
	report.Sources["exceptions"] = state
	for i := range report.Rows {
		row := &report.Rows[i]
		for j, ref := range row.Exceptions {
			if date, ok := found[row.Namespace+"/"+ref.Name]; ok {
				row.Exceptions[j] = date
			}
		}
	}
}

func (report *ComplianceReport) resolveDeployment(ctx context.Context, client dynamic.Interface) {
	want := map[string]bool{}
	for _, r := range report.Rows {
		if r.Owner.Kind == "ReplicaSet" && r.Owner.UID != "" {
			want[r.Namespace+"/"+r.Owner.Name+"/"+r.Owner.UID] = true
		}
	}
	if len(want) == 0 {
		return
	}
	owners := map[string]ReportOwner{}
	gvr := schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "replicasets"}
	state := reportPages(ctx, client, gvr, report.Namespace, 100, 20, func(item *unstructured.Unstructured) {
		key := item.GetNamespace() + "/" + item.GetName() + "/" + string(item.GetUID())
		if !want[key] {
			return
		}
		if c := metav1.GetControllerOf(item); c != nil && c.Kind == "Deployment" {
			parent := reportOwner(c.Kind, c.Name, c.APIVersion, string(c.UID))
			if parent.UID != "" {
				owners[key] = parent
			}
		}
	})
	report.Sources["replicaSets"] = state
	if !usablePage(state) {
		return
	}
	for i := range report.Rows {
		r := &report.Rows[i]
		if r.Owner.Kind != "ReplicaSet" {
			continue
		}
		if parent, ok := owners[r.Namespace+"/"+r.Owner.Name+"/"+r.Owner.UID]; ok {
			r.Workload = &parent
		}
	}
}

func Compliance(ctx context.Context, client dynamic.Interface, id, ns string) ComplianceReport {
	ctx, cancel := context.WithTimeout(ctx, 11*time.Second)
	defer cancel()
	out := ComplianceReport{ClusterID: id, Namespace: ns, Sources: map[string]string{}, Rows: []ComplianceRow{}, CollectedAt: time.Now().UTC()}
	var wg sync.WaitGroup
	type sourceRows struct {
		rows  []ComplianceRow
		state string
	}
	sets := make([]sourceRows, len(complianceAPIs))
	for i, src := range complianceAPIs {
		wg.Go(func() {
			set := &sets[i]
			var invalid bool
			set.state = reportPages(ctx, client, src.resource, ns, 20, 15, func(item *unstructured.Unstructured) {
				row, ok := projectCompliance(item, src.key)
				if !ok {
					if row.Name == "" {
						invalid = true
					}
					return
				}
				set.rows = append(set.rows, row)
			})
			if !usablePage(set.state) {
				set.rows = nil
				return
			}
			if invalid {
				set.state = "incomplete"
			} else if len(set.rows) == 0 && set.state == "ready" {
				set.state = "noData"
			}
		})
	}
	wg.Wait()
	for i, src := range complianceAPIs {
		out.Sources[src.key] = sets[i].state
		out.Rows = append(out.Rows, sets[i].rows...)
	}
	out.resolveDeployment(ctx, client)
	out.resolveExceptions(ctx, client)
	sort.SliceStable(out.Rows, func(i, j int) bool {
		a, b := out.Rows[i], out.Rows[j]
		for _, s := range reportSeverities {
			if a.Severity[s] != b.Severity[s] {
				return a.Severity[s] > b.Severity[s]
			}
		}
		if a.Errors != b.Errors {
			return a.Errors > b.Errors
		}
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		return a.Name < b.Name
	})
	return out
}
