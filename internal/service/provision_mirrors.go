package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/pkg/k8s"
)

type PackageMirrorPreset struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

const aliyunPackageMirror = "https://mirrors.aliyun.com/kubernetes-new"

var packageMirrorPresets = []PackageMirrorPreset{
	{"aliyun", aliyunPackageMirror},
	{"tuna", "https://mirrors.tuna.tsinghua.edu.cn/kubernetes"},
	{"huawei", "https://mirrors.huaweicloud.com/kubernetes-new"},
	{"nju", "https://mirror.nju.edu.cn/kubernetes"},
}

type PackageMirrorCheckInput struct {
	MirrorID string `json:"mirror_id"`
	Version  string `json:"version"`
	HostID   string `json:"host_id"`
	PlanID   string `json:"plan_id"`
	Proxy    string `json:"proxy"`
	NoProxy  string `json:"no_proxy"`
}

type PackageMirrorResult struct {
	Status    string `json:"status"`
	Format    string `json:"format,omitempty"`
	ElapsedMS int64  `json:"elapsed_ms"`
	Detail    string `json:"detail,omitempty"`
}

// CheckPackageMirror reads the signing key endpoint and the target minor's kubeadm
// package index. The API server uses the DEB index. Nodes use their package manager.
func (s *ProvisionService) CheckPackageMirror(ctx context.Context, in PackageMirrorCheckInput) (PackageMirrorResult, error) {
	idx := slices.IndexFunc(packageMirrorPresets, func(m PackageMirrorPreset) bool { return m.ID == in.MirrorID })
	version := strings.TrimPrefix(strings.TrimSpace(in.Version), "v")
	_, validVersion := parseK8sVersion(version)
	if idx < 0 || !validVersion || !k8sVersionRE.MatchString(version) {
		return PackageMirrorResult{}, fmt.Errorf("select a known package mirror and a full Kubernetes version")
	}
	spec, err := s.versionSource(VersionsQuery{Mirror: packageMirrorPresets[idx].URL, Proxy: in.Proxy, NoProxy: in.NoProxy, PlanID: in.PlanID, FormSource: true})
	if err != nil {
		return PackageMirrorResult{}, err
	}
	spec.KubernetesVersion = version
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result PackageMirrorResult
	if in.HostID == "" {
		result = checkServerMirror(ctx, spec, s.indexFetcher(spec.NoProxy))
	} else {
		if err := s.ready(); err != nil {
			return PackageMirrorResult{}, err
		}
		host, err := s.loadHost(in.HostID)
		if err != nil {
			return PackageMirrorResult{}, err
		}
		if k8s.IsShowcase() {
			return PackageMirrorResult{Status: "simulated"}, nil
		}
		out, err := s.captureRootSensitive(ctx, host, RepoVersionScript(spec))
		if err != nil {
			result = PackageMirrorResult{Status: "host_error", Detail: err.Error()}
		} else {
			result = nodeMirrorResult(repoVersionFacts(out))
		}
	}
	if ctx.Err() == context.DeadlineExceeded {
		result.Status, result.Detail = "timeout", ""
	}
	result.ElapsedMS = time.Since(start).Milliseconds()
	return result, nil
}

func checkServerMirror(ctx context.Context, spec PlanSpec, fetch fetchFunc) PackageMirrorResult {
	result := PackageMirrorResult{Status: "unavailable", Format: "DEB"}
	v, _ := parseK8sVersion(spec.KubernetesVersion)
	var failures []string
	allMissing := true
	for _, dir := range spec.k8sRepoCandidates("deb") {
		key, err := fetch(ctx, dir+"Release.key", spec.HTTPSProxy)
		if err != nil {
			var status *repoStatusError
			if errors.As(err, &status) && status.code == http.StatusTooManyRequests {
				return PackageMirrorResult{Status: "rate_limited", Format: "DEB", Detail: err.Error()}
			}
			if !errors.As(err, &status) || (status.code != http.StatusNotFound && status.code != http.StatusGone) {
				allMissing = false
			}
			failures = append(failures, err.Error())
			continue
		}
		if !bytes.Contains(key, []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----")) {
			allMissing = false
			failures = append(failures, dir+"Release.key did not return a public key")
			continue
		}
		index, err := fetch(ctx, dir+"Packages", spec.HTTPSProxy)
		if err != nil {
			result.Status, result.Detail = "unknown", err.Error()
			var status *repoStatusError
			if errors.As(err, &status) && status.code == http.StatusTooManyRequests {
				result.Status = "rate_limited"
			}
			return result
		}
		patches := parseDebPatches(index, v.minor)
		switch {
		case slices.Contains(patches, spec.KubernetesVersion):
			result.Status = "available"
		case len(patches) > 0:
			result.Status = "missing"
		default:
			result.Status = "unknown"
		}
		return result
	}
	if allMissing {
		result.Status = "missing"
	}
	result.Detail = strings.Join(failures, " / ")
	return result
}

func repoVersionFacts(out string) hostFacts {
	var f hostFacts
	for _, line := range strings.Split(out, "\n") {
		key, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "pkg_mgr":
			f.PkgMgr = v
		case "pkgs":
			f.Pkgs = v
		case "pkgs_version":
			f.PkgsVersion = v
		case "pkgs_repo":
			f.PkgsRepo = v
		case "pkgs_http":
			f.PkgsHTTP = v
		}
	}
	return f
}

func nodeMirrorResult(f hostFacts) PackageMirrorResult {
	r := PackageMirrorResult{Status: "unknown"}
	switch f.PkgMgr {
	case "apt":
		r.Format = "DEB"
	case "dnf", "yum":
		r.Format = "RPM"
	default:
		return r
	}
	if f.PkgsHTTP != "" && f.PkgsHTTP != "000" {
		r.Detail = "HTTP " + f.PkgsHTTP
	}
	switch {
	case f.PkgsHTTP == "429":
		r.Status = "rate_limited"
	case f.Pkgs == "fail":
		r.Status = "unavailable"
	case f.Pkgs == "ok" && f.PkgsVersion == "ok":
		r.Status = "available"
	case f.Pkgs == "ok" && (f.PkgsVersion == "missing" || f.PkgsVersion == "nominor"):
		r.Status = "missing"
	}
	return r
}
