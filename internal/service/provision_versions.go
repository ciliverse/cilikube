package service

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http/httpproxy"
)

// builtinReleases is the latest patch of each minor on pkgs.k8s.io when this release was cut.
// It is used only when the package repository cannot be read from the API server.
var builtinReleases = []string{"1.37.3", "1.36.7", "1.35.11", "1.34.13", "1.33.13", "1.32.13", "1.31.14", "1.30.14", "1.29.15"}

const (
	// minListedMinor is the oldest minor offered; older ones are out of support.
	minListedMinor = 29
	// maxVerifiedMinor is the newest minor installed and upgraded end to end with the embedded
	// manifests. Newer minors are listed as unverified and are not the default.
	maxVerifiedMinor = 37
	versionCacheTTL  = 6 * time.Hour
	versionErrorTTL  = time.Minute
	maxIndexBytes    = 16 << 20
)

// layoutProbeMinors are read first to tell which directory layout a mirror uses; they are
// old enough that every mirror carries at least one of them.
var layoutProbeMinors = []int{maxVerifiedMinor, 34, 32}

// KubernetesRelease is one minor with its patches, newest first.
type KubernetesRelease struct {
	Minor    string   `json:"minor"`
	Latest   string   `json:"latest"`
	Patches  []string `json:"patches"`
	Verified bool     `json:"verified"`
}

// VersionsView lists the Kubernetes releases a package repository carries. Live is false when
// the repository could not be read and the built-in list is returned; Error then says why.
type VersionsView struct {
	Releases  []KubernetesRelease `json:"releases"`
	Default   string              `json:"default"`
	Source    string              `json:"source"`
	Live      bool                `json:"live"`
	Error     string              `json:"error,omitempty"`
	FetchedAt time.Time           `json:"fetched_at"`
}

// VersionsQuery selects the repository: Mirror replaces pkgs.k8s.io, Proxy is used for the
// request, and PlanID fills both from a saved plan (a masked Mirror keeps the stored password).
type VersionsQuery struct {
	Mirror     string `json:"mirror"`
	Proxy      string `json:"proxy"`
	NoProxy    string `json:"no_proxy"`
	PlanID     string `json:"plan_id"`
	Refresh    bool   `json:"refresh"`
	FormSource bool   `json:"form_source"`
}

type fetchFunc func(ctx context.Context, rawURL, proxy string) ([]byte, error)

type versionCache struct {
	mu      sync.Mutex
	entries map[string]cachedVersions
}

type cachedVersions struct {
	view    VersionsView
	expires time.Time
}

// KubernetesVersions reads the repository index for every minor from 1.29 and returns the
// patches it carries. Results are cached per repository and proxy.
func (s *ProvisionService) KubernetesVersions(ctx context.Context, q VersionsQuery) (VersionsView, error) {
	source, err := s.versionSource(q)
	if err != nil {
		return VersionsView{}, err
	}
	base, proxy := source.packageMirror(), source.HTTPSProxy
	key := base + "|" + proxy + "|" + source.NoProxy
	now := s.clock()
	if !q.Refresh {
		s.versions.mu.Lock()
		e, ok := s.versions.entries[key]
		s.versions.mu.Unlock()
		if ok && now.Before(e.expires) {
			return e.view, nil
		}
	}
	fetch := s.indexFetcher(source.NoProxy)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	view := VersionsView{Source: maskURLPassword(base), FetchedAt: now}
	releases, err := discoverReleases(ctx, base, proxy, fetch)
	ttl := versionCacheTTL
	if err != nil {
		view.Releases, view.Error, ttl = builtinReleaseList(), err.Error(), versionErrorTTL
	} else {
		view.Releases, view.Live = releases, true
	}
	view.Default = defaultRelease(view.Releases)
	s.versions.mu.Lock()
	if s.versions.entries == nil {
		s.versions.entries = map[string]cachedVersions{}
	}
	s.versions.entries[key] = cachedVersions{view: view, expires: now.Add(ttl)}
	s.versions.mu.Unlock()
	return view, nil
}

func (s *ProvisionService) versionSource(q VersionsQuery) (PlanSpec, error) {
	mirror := strings.TrimRight(strings.TrimSpace(q.Mirror), "/")
	proxy, noProxy := strings.TrimSpace(q.Proxy), strings.TrimSpace(q.NoProxy)
	if q.PlanID != "" {
		if err := s.ready(); err != nil {
			return PlanSpec{}, err
		}
		var plan struct {
			PackageMirror, HTTPProxy, HTTPSProxy, NoProxy string
		}
		if err := s.db.Table("provision_plans").Select("package_mirror, http_proxy, https_proxy, no_proxy").
			Where("id = ?", q.PlanID).Take(&plan).Error; err != nil {
			return PlanSpec{}, fmt.Errorf("plan not found")
		}
		if mirror == "" && !q.FormSource {
			mirror = plan.PackageMirror
		} else {
			mirror = unmaskURL(mirror, plan.PackageMirror)
		}
		stored := plan.HTTPSProxy
		if stored == "" {
			stored = plan.HTTPProxy
		}
		if !q.FormSource && noProxy == "" {
			noProxy = plan.NoProxy
		}
		if proxy == "" && !q.FormSource {
			proxy = stored
		} else {
			proxy = unmaskURL(unmaskURL(proxy, stored), plan.HTTPProxy)
		}
	}
	if err := validateHTTPURL("package mirror", mirror); err != nil {
		return PlanSpec{}, err
	}
	if err := validateHTTPURL("proxy", proxy); err != nil {
		return PlanSpec{}, err
	}
	for _, entry := range splitSANs(noProxy) {
		if !noProxyRE.MatchString(entry) {
			return PlanSpec{}, fmt.Errorf("invalid no_proxy entry")
		}
	}
	return PlanSpec{PackageMirror: mirror, HTTPSProxy: proxy, NoProxy: noProxy}, nil
}

// discoverReleases finds which repository layout base uses, then reads the deb index of each
// minor. Minors are probed in parallel up to a few past the built-in list and then one at a
// time until the repository stops answering, so new releases show up without a code change.
func discoverReleases(ctx context.Context, base, proxy string, fetch fetchFunc) ([]KubernetesRelease, error) {
	var layout string
	var first []byte
	var probe int
	var lastErr error
	for _, path := range k8sRepoLayouts(base) {
		l := path + "v1.%d/deb/Packages"
		for _, m := range layoutProbeMinors {
			body, err := fetch(ctx, base+fmt.Sprintf(l, m), proxy)
			if err == nil && len(parseDebPatches(body, m)) == 0 {
				err = fmt.Errorf("no kubeadm packages in %s", maskURLPassword(base)+fmt.Sprintf(l, m))
			}
			if err == nil {
				layout, first, probe = l, body, m
				break
			}
			lastErr = err
		}
		if layout != "" {
			break
		}
	}
	if layout == "" {
		return nil, lastErr
	}
	patches := map[int][]string{probe: parseDebPatches(first, probe)}
	var mu sync.Mutex
	var wg sync.WaitGroup
	// Avoid bursts of requests to public mirrors while discovering the version list.
	slots := make(chan struct{}, 3)
	builtinMax := minorNumber(builtinReleases[0])
	for m := minListedMinor; m <= builtinMax+3; m++ {
		if m == probe {
			continue
		}
		wg.Add(1)
		go func(m int) {
			defer wg.Done()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return
			}
			body, err := fetch(ctx, base+fmt.Sprintf(layout, m), proxy)
			if err != nil {
				return
			}
			if p := parseDebPatches(body, m); len(p) > 0 {
				mu.Lock()
				patches[m] = p
				mu.Unlock()
			}
		}(m)
	}
	wg.Wait()
	for m := builtinMax + 4; len(patches[m-1]) > 0; m++ {
		body, err := fetch(ctx, base+fmt.Sprintf(layout, m), proxy)
		if err != nil {
			break
		}
		p := parseDebPatches(body, m)
		if len(p) == 0 {
			break
		}
		patches[m] = p
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("reading the package index from %s timed out", maskURLPassword(base))
	}
	var out []KubernetesRelease
	for m, p := range patches {
		if len(p) == 0 {
			continue
		}
		out = append(out, KubernetesRelease{
			Minor: fmt.Sprintf("1.%d", m), Latest: p[0], Patches: p, Verified: m <= maxVerifiedMinor,
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the package index at %s lists no kubeadm versions", maskURLPassword(base))
	}
	sort.Slice(out, func(i, j int) bool { return minorNumber(out[i].Minor) > minorNumber(out[j].Minor) })
	return out, nil
}

// parseDebPatches returns the kubeadm versions of minor 1.<minor> in a deb Packages index,
// newest first, without the package revision.
func parseDebPatches(index []byte, minor int) []string {
	seen := map[int]bool{}
	pkg := ""
	sc := bufio.NewScanner(bytes.NewReader(index))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			pkg = ""
			continue
		}
		if v, ok := strings.CutPrefix(line, "Package: "); ok {
			pkg = strings.TrimSpace(v)
			continue
		}
		v, ok := strings.CutPrefix(line, "Version: ")
		if !ok || pkg != "kubeadm" {
			continue
		}
		v, _, _ = strings.Cut(strings.TrimSpace(v), "-")
		parsed, ok := parseK8sVersion(v)
		if ok && parsed.minor == minor {
			seen[parsed.patch] = true
		}
	}
	nums := make([]int, 0, len(seen))
	for p := range seen {
		nums = append(nums, p)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(nums)))
	out := make([]string, len(nums))
	for i, p := range nums {
		out[i] = fmt.Sprintf("1.%d.%d", minor, p)
	}
	return out
}

func builtinReleaseList() []KubernetesRelease {
	out := make([]KubernetesRelease, 0, len(builtinReleases))
	for _, v := range builtinReleases {
		m := minorNumber(v)
		out = append(out, KubernetesRelease{
			Minor: fmt.Sprintf("1.%d", m), Latest: v, Patches: []string{v}, Verified: m <= maxVerifiedMinor,
		})
	}
	return out
}

// defaultRelease is the latest patch of the newest verified minor, or of the newest minor.
func defaultRelease(releases []KubernetesRelease) string {
	for _, r := range releases {
		if r.Verified {
			return r.Latest
		}
	}
	if len(releases) > 0 {
		return releases[0].Latest
	}
	return defaultKubernetesVersion
}

func (s *ProvisionService) indexFetcher(noProxy string) fetchFunc {
	if s.fetchIndex != nil {
		return s.fetchIndex
	}
	return func(ctx context.Context, rawURL, proxy string) ([]byte, error) {
		return httpFetch(ctx, rawURL, proxy, noProxy)
	}
}

type repoStatusError struct {
	url  string
	code int
}

func (e *repoStatusError) Error() string {
	return fmt.Sprintf("%s returned %d %s", e.url, e.code, http.StatusText(e.code))
}

func httpFetch(ctx context.Context, rawURL, proxy, noProxy string) ([]byte, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	defer tr.CloseIdleConnections()
	if proxy != "" || noProxy != "" {
		config := httpproxy.FromEnvironment()
		if proxy != "" {
			config.HTTPProxy, config.HTTPSProxy = proxy, proxy
		}
		if noProxy != "" {
			config.NoProxy = noProxy
		}
		resolve := config.ProxyFunc()
		tr.Proxy = func(req *http.Request) (*url.URL, error) { return resolve(req.URL) }
	}
	client := &http.Client{Transport: tr, Timeout: 20 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("%s: %v", maskURLPassword(rawURL), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &repoStatusError{url: maskURLPassword(rawURL), code: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxIndexBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxIndexBytes {
		return nil, fmt.Errorf("package index at %s exceeds the size limit", maskURLPassword(rawURL))
	}
	return body, nil
}
