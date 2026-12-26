package service

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const daoCloudMirror = "m.daocloud.io/"

var registryPathRE = regexp.MustCompile(`^(/[a-z0-9]+([._-]+[a-z0-9]+)*)*$`)

func validateCNIRepository(cni, repo string) error {
	if repo == "" {
		return nil
	}
	if cni != "calico" && cni != "flannel" {
		return errors.New("a network plugin image repository is supported for Calico and Flannel")
	}
	u, err := url.Parse("https://" + repo)
	if err == nil && len(repo) <= 255 && repo == u.Host+u.Path && registryPathRE.MatchString(u.Path) {
		host := u.Hostname()
		port := u.Port()
		validPort := port == "" && !strings.HasSuffix(u.Host, ":")
		if n, err := strconv.Atoi(port); err == nil && n > 0 && n <= 65535 {
			validPort = true
		}
		if validPort && (host == "localhost" || dnsRE.MatchString(host) || net.ParseIP(host) != nil || (port != "" && clusterNameRE.MatchString(host))) {
			return nil
		}
	}
	return errors.New("network plugin image repository must be a registry host with an optional port and namespace, without a scheme, credentials, tag or query")
}

func cniRepositories(spec PlanSpec) []string {
	if spec.CNIImageRepository != "" {
		return []string{spec.CNIImageRepository}
	}
	if spec.CNI == "flannel" {
		return []string{daoCloudMirror + "ghcr.io/flannel-io", "ghcr.io/flannel-io"}
	}
	return []string{daoCloudMirror + "docker.io/calico", "quay.io/calico", "docker.io/calico"}
}

// Keep upstream multi-architecture digests on public mirrors. Private registries may
// republish a tag as a single-platform manifest with a different digest.
func networkManifest(manifest, repo string) string {
	if repo == "" {
		return manifest
	}
	return imageLineRE.ReplaceAllStringFunc(manifest, func(line string) string {
		parts := imageLineRE.FindStringSubmatch(line)
		upstream, image, _ := strings.Cut(parts[2], "/")
		namespace, name, _ := strings.Cut(image, "/")
		origin := upstream + "/" + namespace
		if repo != origin && repo != daoCloudMirror+origin && !(origin == "docker.io/calico" && repo == "quay.io/calico") {
			name, _, _ = strings.Cut(name, "@")
		}
		return parts[1] + repo + "/" + name
	})
}

// Provisioned nodes use the same CRI image service as kubelet. Older plans may
// have installed kubeadm without cri-tools and skip node preparation on resume.
const ensureCRITools = `if ! command -v crictl >/dev/null 2>&1; then
  echo "==> install cri-tools for crictl"
  if command -v apt-get >/dev/null 2>&1; then
    install_cri_tools() {
      apt-get install -y -q --no-install-recommends cri-tools ||
        { apt-get update -q && apt-get install -y -q --no-install-recommends cri-tools; }
    }
  elif command -v dnf >/dev/null 2>&1; then
    install_cri_tools() { dnf -y -q --disableexcludes=kubernetes install cri-tools; }
  elif command -v yum >/dev/null 2>&1; then
    install_cri_tools() { yum -y -q --disableexcludes=kubernetes install cri-tools; }
  else
    echo "cilikube: crictl is missing and no supported package manager was found; install cri-tools on this node" >&2
    exit 1
  fi
  if ! install_cri_tools || ! command -v crictl >/dev/null 2>&1; then
    echo "cilikube: crictl is missing and installation of cri-tools failed; check the configured Kubernetes package source and package manager output" >&2
    exit 1
  fi
fi
`

const checkCRIImageService = `if ! command -v timeout >/dev/null 2>&1; then
  echo "cilikube: timeout from coreutils is missing on this node" >&2
  exit 1
fi
if detail=$(timeout 20s crictl images -q 2>&1 >/dev/null); then
  echo "cilikube: crictl can reach the containerd image service"
else
  rc=$?
  echo "cilikube: cannot list images through the containerd image service (exit $rc): ${detail:-no response within 20s}; check containerd and /etc/crictl.yaml on this node" >&2
  exit 1
fi
`

func cniPullScript(manifest string) string {
	var refs []string
	for _, m := range imageLineRE.FindAllStringSubmatch(manifest, -1) {
		if !slices.Contains(refs, m[2]) {
			refs = append(refs, m[2])
		}
	}
	return scriptHeader + "for image in " + strings.Join(refs, " ") + `; do
  echo "==> CNI image $image"
  if crictl inspecti "$image" >/dev/null 2>&1; then
    echo "cilikube: already cached"
    continue
  fi
  if detail=$(timeout 180s crictl pull "$image" 2>&1); then
    echo "cilikube: pulled $image"
  else
    rc=$?
    if [ "$rc" -eq 124 ]; then
      echo "cilikube: timed out after 180s pulling $image" >&2
    else
      echo "cilikube: failed to pull $image (exit $rc): ${detail##*$'\n'}" >&2
    fi
    exit 1
  fi
done
`
}

// Keep the command's diagnosis in the failure summary as well as streaming it to the step log.
func (r *provisionRun) checkCNIHost(h loadedHost, script string, w io.Writer) error {
	var output bytes.Buffer
	err := r.s.runRoot(r.ctx, h, script, io.MultiWriter(w, &output))
	if err == nil {
		return nil
	}
	var connErr *sshConnectError
	if errors.As(err, &connErr) || r.ctx.Err() != nil {
		return err
	}
	return errors.New(stepFailure(err, output.String()))
}

// Select a repository that every planned node can use before changing any workload.
func (r *provisionRun) installNetwork(w io.Writer) error {
	spec := r.spec
	first := r.cps[0]
	if spec.Offline != nil {
		return r.s.runRoot(r.ctx, first, CNIScript(spec), w)
	}
	if spec.CNI == "cilium" {
		return r.s.runRoot(r.ctx, first, CNIScript(spec), w)
	}
	manifest := calicoManifest
	if spec.CNI == "flannel" {
		manifest = flannelManifest
	}
	hosts := slices.Concat(r.cps, r.workers)
	checkRuntime := scriptHeader + spec.proxyExports() + ensureCRITools + checkCRIImageService
	for _, host := range hosts {
		fmt.Fprintf(w, "==> checking containerd image service on %s\n", host.row.Name)
		if err := r.checkCNIHost(host, checkRuntime, w); err != nil {
			return fmt.Errorf("%s: %w", host.row.Name, err)
		}
	}
	var failures []string
repositories:
	for _, repo := range cniRepositories(spec) {
		pull := cniPullScript(networkManifest(manifest, repo))
		for _, host := range hosts {
			fmt.Fprintf(w, "==> %s: testing %s on %s\n", spec.CNI, repo, host.row.Name)
			if err := r.checkCNIHost(host, pull, w); err != nil {
				if r.ctx.Err() != nil {
					return r.ctx.Err()
				}
				var connErr *sshConnectError
				if errors.As(err, &connErr) {
					return err
				}
				failures = append(failures, fmt.Sprintf("%s on %s (%v)", repo, host.row.Name, err))
				continue repositories
			}
		}
		spec.CNIImageRepository = repo
		fmt.Fprintf(w, "==> applying %s with images from %s\n", spec.CNI, repo)
		return r.s.runRoot(r.ctx, first, CNIScript(spec), w)
	}
	return fmt.Errorf("could not pull all %s images: %s. See the image pull output and select a reachable network plugin image repository before resuming", spec.CNI, strings.Join(failures, "; "))
}
