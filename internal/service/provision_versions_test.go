package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRepo serves deb Packages indexes for the minors in patches under one directory layout.
type fakeRepo struct {
	mu      sync.Mutex
	layout  string
	patches map[int][]int
	calls   []string
	proxies []string
}

func (f *fakeRepo) fetch(_ context.Context, rawURL, proxy string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, rawURL)
	f.proxies = append(f.proxies, proxy)
	for m, ps := range f.patches {
		if strings.HasSuffix(rawURL, fmt.Sprintf(f.layout, m)) {
			var b strings.Builder
			for _, p := range ps {
				fmt.Fprintf(&b, "Package: kubelet\nVersion: 1.%d.%d-1.1\n\nPackage: kubeadm\nVersion: 1.%d.%d-1.1\n\n", m, p+50, m, p)
			}
			b.WriteString("Package: kubeadm\nVersion: 1.99.0-1.1\n\nPackage: kubeadm\nVersion: 1.20.0~rc.1-1.1\n")
			return []byte(b.String()), nil
		}
	}
	return nil, fmt.Errorf("%s returned 404 Not Found", rawURL)
}

func (f *fakeRepo) count(substr string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.Contains(c, substr) {
			n++
		}
	}
	return n
}

func TestKubernetesVersionsReadsRepositoryAndFindsNewMinors(t *testing.T) {
	svc := NewProvisionService(openProvisionDB(t), "test-key", nil)
	repo := &fakeRepo{layout: "/core:/stable:/v1.%d/deb/Packages", patches: map[int][]int{
		29: {15}, 33: {0, 13, 2}, 34: {13}, 37: {3}, 38: {0, 1}, 39: {0}, 40: {2}, 41: {0},
	}}
	svc.fetchIndex = repo.fetch
	view, err := svc.KubernetesVersions(context.Background(), VersionsQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if !view.Live || view.Error != "" || view.Source != "https://pkgs.k8s.io" {
		t.Fatalf("view=%+v", view)
	}
	var minors []string
	for _, r := range view.Releases {
		minors = append(minors, r.Minor+"="+r.Latest)
	}
	if got, want := strings.Join(minors, ","), "1.41=1.41.0,1.40=1.40.2,1.39=1.39.0,1.38=1.38.1,1.37=1.37.3,1.34=1.34.13,1.33=1.33.13,1.29=1.29.15"; got != want {
		t.Fatalf("minors=%s\nwant   %s", got, want)
	}
	for _, r := range view.Releases {
		if r.Minor == "1.33" && strings.Join(r.Patches, ",") != "1.33.13,1.33.2,1.33.0" {
			t.Fatalf("1.33 patches=%v", r.Patches)
		}
		if want := minorNumber(r.Minor) <= maxVerifiedMinor; r.Verified != want {
			t.Fatalf("%s verified=%v", r.Minor, r.Verified)
		}
	}
	if view.Default != "1.37.3" {
		t.Fatalf("default=%s, want the newest verified minor", view.Default)
	}
	if repo.count("/v1.42/") != 1 || repo.count("/v1.43/") != 0 {
		t.Fatalf("probing must stop after the first missing minor past the parallel range: %v", repo.calls)
	}

	before := len(repo.calls)
	if _, err := svc.KubernetesVersions(context.Background(), VersionsQuery{}); err != nil || len(repo.calls) != before {
		t.Fatalf("a second call within the TTL must use the cache: err=%v calls=%d->%d", err, before, len(repo.calls))
	}
	if _, err := svc.KubernetesVersions(context.Background(), VersionsQuery{Refresh: true}); err != nil || len(repo.calls) == before {
		t.Fatalf("refresh must read the repository again: err=%v", err)
	}
}

func TestKubernetesVersionsMirrorLayoutProxyAndFallback(t *testing.T) {
	db := openProvisionDB(t)
	svc := NewProvisionService(db, "test-key", nil)
	clock := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	svc.now = func() time.Time { return clock }
	repo := &fakeRepo{layout: "/core/stable/v1.%d/deb/Packages", patches: map[int][]int{32: {13}, 34: {13}}}
	svc.fetchIndex = repo.fetch

	view, err := svc.KubernetesVersions(context.Background(), VersionsQuery{
		Mirror: "https://user:pw@mirrors.example.com/kubernetes-new/", Proxy: "http://10.0.0.2:3128",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !view.Live || len(view.Releases) != 2 || view.Default != "1.34.13" {
		t.Fatalf("view=%+v", view)
	}
	if strings.Contains(view.Source, "pw") || !strings.HasPrefix(view.Source, "https://user:") {
		t.Fatalf("source must mask the password: %s", view.Source)
	}
	if repo.count("mirrors.example.com/kubernetes-new/core:/stable:/") == 0 || repo.proxies[0] != "http://10.0.0.2:3128" {
		t.Fatalf("calls=%v proxies=%v", repo.calls, repo.proxies)
	}

	down := &fakeRepo{layout: "/nothing/%d"}
	svc.fetchIndex = down.fetch
	view, err = svc.KubernetesVersions(context.Background(), VersionsQuery{Mirror: "https://down.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if view.Live || !strings.Contains(view.Error, "down.example.com") || len(view.Releases) != len(builtinReleases) ||
		view.Default != defaultRelease(builtinReleaseList()) {
		t.Fatalf("fallback view=%+v", view)
	}
	calls := len(down.calls)
	if _, err := svc.KubernetesVersions(context.Background(), VersionsQuery{Mirror: "https://down.example.com"}); err != nil || len(down.calls) != calls {
		t.Fatalf("a failure is cached briefly: err=%v", err)
	}
	clock = clock.Add(versionErrorTTL + time.Second)
	if _, err := svc.KubernetesVersions(context.Background(), VersionsQuery{Mirror: "https://down.example.com"}); err != nil || len(down.calls) == calls {
		t.Fatalf("a failure is retried after its TTL: err=%v", err)
	}

	if _, err := svc.KubernetesVersions(context.Background(), VersionsQuery{Mirror: "ftp://x"}); err == nil {
		t.Fatal("a non-HTTP mirror must be refused")
	}
	if _, err := svc.KubernetesVersions(context.Background(), VersionsQuery{PlanID: "missing"}); err == nil {
		t.Fatal("an unknown plan must be refused")
	}
}

func TestKubernetesVersionsUsesPlanMirrorAndProxy(t *testing.T) {
	db := openProvisionDB(t)
	svc := newTestProvision(t, db, newFakeCluster())
	cp, err := svc.CreateHost(HostInput{Name: "cp", Address: "192.0.2.10", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := svc.CreatePlan(PlanInput{
		Name: "lab", KubernetesVersion: "1.34.13", ControlPlaneHostIDs: []string{cp.ID},
		PackageMirror: "https://u:secret@mirrors.example.com/k8s", HTTPProxy: "http://p:pw@10.0.0.2:3128",
	})
	if err != nil {
		t.Fatal(err)
	}
	repo := &fakeRepo{layout: "/core:/stable:/v1.%d/deb/Packages", patches: map[int][]int{34: {13}, 35: {11}}}
	svc.fetchIndex = repo.fetch
	view, err := svc.KubernetesVersions(context.Background(), VersionsQuery{PlanID: plan.ID, Mirror: plan.PackageMirror})
	if err != nil {
		t.Fatal(err)
	}
	if !view.Live || view.Releases[0].Latest != "1.35.11" {
		t.Fatalf("view=%+v", view)
	}
	if !strings.HasPrefix(repo.calls[0], "https://u:secret@mirrors.example.com/k8s/") || repo.proxies[0] != "http://p:pw@10.0.0.2:3128" {
		t.Fatalf("the masked mirror must resolve to the stored one: calls=%v proxies=%v", repo.calls, repo.proxies)
	}
}

func TestParseDebPatches(t *testing.T) {
	idx := []byte("Package: kubeadm\nVersion: 1.35.2-1.1\n\nPackage: kubeadm\nVersion: 1.35.11-1.1\n\nPackage: kubeadm\nVersion: 1.35.2-1.1\n\nPackage: kubeadm\nVersion: 1.35.0~rc.1-1.1\n\nPackage: kubeadm\nVersion: 1.34.9-1.1\n")
	if got := strings.Join(parseDebPatches(idx, 35), ","); got != "1.35.11,1.35.2" {
		t.Fatalf("patches=%s", got)
	}
	if got := parseDebPatches([]byte("garbage"), 35); len(got) != 0 {
		t.Fatalf("patches=%v", got)
	}
}
