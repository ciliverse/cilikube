package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestServerPackageMirrorChecksTargetAndRejectsFallbacks(t *testing.T) {
	for _, tc := range []struct {
		name, index, status string
		httpCode            int
	}{
		{"matching kubeadm", "Package: kubeadm\nVersion: 1.37.4-1.1\n", "available", 0},
		{"only kubectl matches", "Package: kubectl\nVersion: 1.37.4-1.1\n\nPackage: kubeadm\nVersion: 1.37.3-1.1\n", "missing", 0},
		{"HTML index", "<html>try again</html>", "unknown", 0},
		{"missing minor", "", "missing", http.StatusNotFound},
		{"access denied", "", "unavailable", http.StatusForbidden},
		{"rate limited", "", "rate_limited", http.StatusTooManyRequests},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &ProvisionService{fetchIndex: func(_ context.Context, url, proxy string) ([]byte, error) {
				if proxy != "http://proxy.example.com:8080" {
					t.Fatal("plan proxy was ignored")
				}
				if tc.httpCode != 0 {
					return nil, &repoStatusError{url: url, code: tc.httpCode}
				}
				if strings.Contains(url, "core:/stable:") {
					return nil, errors.New("unsupported layout")
				}
				switch {
				case strings.HasSuffix(url, "/v1.37/deb/Release.key"):
					return []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----"), nil
				case strings.HasSuffix(url, "/v1.37/deb/Packages"):
					return []byte(tc.index), nil
				default:
					t.Fatalf("unexpected repository endpoint: %s", url)
					return nil, nil
				}
			}}
			result, err := s.CheckPackageMirror(context.Background(), PackageMirrorCheckInput{MirrorID: "aliyun", Version: "v1.37.4", Proxy: "http://proxy.example.com:8080"})
			if err != nil || result.Status != tc.status || result.Format != "DEB" {
				t.Fatalf("%+v, %v", result, err)
			}
		})
	}
	if _, err := (&ProvisionService{}).CheckPackageMirror(context.Background(), PackageMirrorCheckInput{MirrorID: "unknown", Version: "1.37.4"}); err == nil {
		t.Fatal("unknown mirror accepted")
	}
}

func TestNodePackageMirrorCheckUsesDraftProxyAndNodePackageManager(t *testing.T) {
	node := newFakeCluster()
	s := newTestProvision(t, openProvisionDB(t), node)
	plan := createTestPlan(t, s, 0)
	in := PlanInput{Name: plan.Name, ControlPlaneHostIDs: plan.ControlPlaneIDs, HTTPProxy: "http://proxy:secret@proxy.example.com", PackageMirror: packageMirrorPresets[0].URL}
	saved, err := s.UpdatePlan(plan.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	q := PackageMirrorCheckInput{HostID: plan.ControlPlaneIDs[0], PlanID: plan.ID, Version: "1.37.4", MirrorID: "tuna", Proxy: saved.HTTPProxy, NoProxy: "internal.example.com"}
	for _, tc := range []struct{ facts, format, status string }{
		{"pkg_mgr=dnf\npkgs=ok\npkgs_version=ok", "RPM", "available"},
		{"pkg_mgr=apt\npkgs=ok\npkgs_version=missing", "DEB", "missing"},
		{"pkg_mgr=apt\npkgs=fail", "DEB", "unavailable"},
		{"pkg_mgr=unknown", "", "unknown"},
		{"pkg_mgr=apt\npkgs=fail\npkgs_http=429", "DEB", "rate_limited"},
	} {
		node.replies["pkgs_version=unknown"] = tc.facts
		r, err := s.CheckPackageMirror(context.Background(), q)
		if err != nil || r.Status != tc.status || r.Format != tc.format {
			t.Fatalf("%+v %v", r, err)
		}
	}
	if node.count("https_proxy='http://proxy:secret@proxy.example.com'") == 0 || node.count("no_proxy='internal.example.com'") == 0 || node.count("mirrors.tuna.tsinghua.edu.cn/kubernetes") == 0 || node.count("apt-get install") != 0 {
		t.Fatal("node probe must use the requested mirror and proxy without installing packages")
	}
	source, err := s.versionSource(VersionsQuery{PlanID: plan.ID, FormSource: true})
	if err != nil || source.HTTPSProxy != "" || source.packageMirror() != defaultPackageMirror {
		t.Fatal("cleared form settings must not restore the saved mirror or proxy")
	}
}
