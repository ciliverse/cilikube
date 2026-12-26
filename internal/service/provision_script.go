package service

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const (
	defaultKubernetesVersion = "1.34.13"
	defaultPodCIDR           = "192.168.0.0/16"
	defaultServiceCIDR       = "10.96.0.0/12"
	defaultImageRepository   = "registry.aliyuncs.com/google_containers"
	defaultDNSDomain         = "cluster.local"
	defaultAPIPort           = 6443
	ciliumCLIVersion         = "0.16.24"
	ciliumVersion            = "1.16.5"
	kubeVIPImage             = "docker.io/plndr/kube-vip:v0.8.9"
)

// PlanSpec is the resolved install. Empty fields are filled by applyPlanDefaults.
type PlanSpec struct {
	Offline              *OfflineBundle
	ClusterName          string
	KubernetesVersion    string
	Topology             string // single | ha
	EndpointMode         string // node | vip | external
	ControlPlaneEndpoint string
	APIPort              int
	CNI                  string // calico | flannel | cilium
	Runtime              string
	PodCIDR              string
	ServiceCIDR          string
	ImageRepository      string
	CNIImageRepository   string
	DNSDomain            string
	ExtraSANs            []string
	VIPInterface         string
	AllowSchedule        bool
	KubeVIPImage         string
	HTTPProxy            string
	HTTPSProxy           string
	// NoProxy is the user value; specForHosts extends it with cluster addresses when a proxy is set.
	NoProxy       string
	PackageMirror string // replaces https://pkgs.k8s.io; empty uses it
	AptMirror     string // Ubuntu/Debian archive host such as mirrors.aliyun.com
}

const defaultPackageMirror = "https://pkgs.k8s.io"

func (s PlanSpec) packageMirror() string {
	if m := strings.TrimRight(strings.TrimSpace(s.PackageMirror), "/"); m != "" {
		return m
	}
	return defaultPackageMirror
}

func (s PlanSpec) packageMirrorHost() string {
	u, err := url.Parse(s.packageMirror())
	if err != nil {
		return ""
	}
	return u.Host
}

// Keep source comparison, version discovery and installation on the same mirror layouts.
func k8sRepoLayouts(base string) []string {
	const official, plain = "/core:/stable:/", "/core/stable/"
	switch base {
	case defaultPackageMirror:
		return []string{official}
	case aliyunPackageMirror:
		return []string{plain, official}
	default:
		return []string{official, plain}
	}
}

func (s PlanSpec) k8sRepoCandidates(flavor string) []string {
	base := s.packageMirror()
	var candidates []string
	for _, layout := range k8sRepoLayouts(base) {
		candidates = append(candidates, base+layout+minorRepo(s.KubernetesVersion)+"/"+flavor+"/")
	}
	return candidates
}

// k8sRepoProbe sets K8S_REPO to the first candidate whose signing key downloads, or to "".
func k8sRepoProbe(candidates []string, keyPath, indent string) string {
	quoted := make([]string, len(candidates))
	for i, c := range candidates {
		quoted[i] = shellQuote(c)
	}
	return indent + `K8S_REPO="" K8S_REPO_HTTP="" K8S_REPO_NET=""` + "\n" +
		indent + "for candidate in " + strings.Join(quoted, " ") + "; do\n" +
		indent + `  rc=0; code=$(curl -fsSL -w '%{http_code}' -o /dev/null -m 15 "${candidate}` + keyPath + `") || rc=$?` + "\n" +
		indent + `  if [ "$rc" = 0 ]; then K8S_REPO="$candidate"; break; fi` + "\n" +
		indent + `  if [ "$rc" = 22 ] && { [ "$code" = 404 ] || [ "$code" = 410 ]; }; then K8S_REPO_HTTP=1; else K8S_REPO_NET=1; fi` + "\n" +
		indent + `  if [ "$code" = 429 ]; then break; fi` + "\n" +
		indent + "done\n"
}

func (s PlanSpec) hasProxy() bool {
	return s.HTTPProxy != "" || s.HTTPSProxy != ""
}

// proxyExports sets both spellings of the proxy variables for curl, apt, and dnf.
func (s PlanSpec) proxyExports() string {
	if !s.hasProxy() {
		return ""
	}
	var b strings.Builder
	if s.HTTPProxy != "" {
		fmt.Fprintf(&b, "export http_proxy=%s HTTP_PROXY=%s\n", shellQuote(s.HTTPProxy), shellQuote(s.HTTPProxy))
	}
	if s.HTTPSProxy != "" {
		fmt.Fprintf(&b, "export https_proxy=%s HTTPS_PROXY=%s\n", shellQuote(s.HTTPSProxy), shellQuote(s.HTTPSProxy))
	}
	if s.NoProxy != "" {
		fmt.Fprintf(&b, "export no_proxy=%s NO_PROXY=%s\n", shellQuote(s.NoProxy), shellQuote(s.NoProxy))
	}
	return b.String()
}

// proxyEnv prefixes a single command with the proxy variables, for scripts that also talk to
// the API server and must not send that traffic through the proxy.
func (s PlanSpec) proxyEnv() string {
	if !s.hasProxy() {
		return ""
	}
	parts := []string{"env"}
	if s.HTTPProxy != "" {
		parts = append(parts, "http_proxy="+shellQuote(s.HTTPProxy))
	}
	if s.HTTPSProxy != "" {
		parts = append(parts, "https_proxy="+shellQuote(s.HTTPSProxy))
	}
	if s.NoProxy != "" {
		parts = append(parts, "no_proxy="+shellQuote(s.NoProxy))
	}
	return strings.Join(parts, " ") + " "
}

func (s PlanSpec) usesAliyun() bool {
	return strings.Contains(s.AptMirror, "aliyun") || strings.Contains(s.PackageMirror, "aliyun")
}

func (s PlanSpec) dockerRepoURL() string {
	if s.usesAliyun() {
		return "https://mirrors.aliyun.com/docker-ce/linux/centos/docker-ce.repo"
	}
	return "https://download.docker.com/linux/centos/docker-ce.repo"
}

// firewallPorts is every port a node may need, opened on all nodes so one script serves every role.
func (s PlanSpec) firewallPorts() []string {
	ports := []string{strconv.Itoa(s.APIPort) + "/tcp", "2379-2380/tcp", "10250/tcp", "10257/tcp", "10259/tcp", "30000-32767/tcp"}
	switch s.CNI {
	case "flannel":
		ports = append(ports, "8472/udp")
	case "cilium":
		ports = append(ports, "8472/udp", "4240/tcp", "4244/tcp")
	default:
		ports = append(ports, "179/tcp", "5473/tcp", "4789/udp")
	}
	return ports
}

// controlPlanePorts are the ports kubeadm needs free on a control plane; workers need only 10250.
func (s PlanSpec) controlPlanePorts() []int {
	api := s.APIPort
	if api == 0 {
		api = defaultAPIPort
	}
	return []int{api, 2379, 2380, 10250, 10257, 10259}
}

func minorRepo(version string) string {
	parts := strings.Split(strings.TrimPrefix(version, "v"), ".")
	if len(parts) < 2 {
		return "v1.32"
	}
	return "v" + parts[0] + "." + parts[1]
}

func minorNumber(version string) int {
	parts := strings.Split(strings.TrimPrefix(version, "v"), ".")
	if len(parts) < 2 {
		return 0
	}
	n, _ := strconv.Atoi(parts[1])
	return n
}

func (s PlanSpec) versionTag() string {
	return "v" + strings.TrimPrefix(s.KubernetesVersion, "v")
}

func (s PlanSpec) bareVersion() string {
	return strings.TrimPrefix(s.KubernetesVersion, "v")
}

func (s PlanSpec) endpoint() string {
	if s.ControlPlaneEndpoint == "" {
		return ""
	}
	return fmt.Sprintf("%s:%d", s.ControlPlaneEndpoint, s.APIPort)
}

// From 1.29 admin.conf has no rights until kubeadm init finishes, so kube-vip on the
// first control plane must start with super-admin.conf.
func (s PlanSpec) vipUsesSuperAdmin() bool {
	return minorNumber(s.KubernetesVersion) >= 29
}

// kubeadm v1.31 introduced v1beta4. Use it for current releases so plans do not
// depend on the deprecated v1beta3 API that newer kubeadm versions remove.
func (s PlanSpec) kubeadmAPIVersion() string {
	if minorNumber(s.KubernetesVersion) >= 31 {
		return "kubeadm.k8s.io/v1beta4"
	}
	return "kubeadm.k8s.io/v1beta3"
}

// cgroupFact prints cgroup=v2, v1, or unknown from the filesystem mounted at /sys/fs/cgroup.
const cgroupFact = `case "$(stat -fc %T /sys/fs/cgroup 2>/dev/null)" in
  cgroup2fs) echo "cgroup=v2" ;;
  tmpfs) echo "cgroup=v1" ;;
  *) echo "cgroup=unknown" ;;
esac`

// CgroupScript prints only the cgroup fact, for checking nodes before an upgrade.
func CgroupScript() string {
	return "#!/bin/bash\n" + cgroupFact + "\n"
}

const scriptHeader = `#!/bin/bash
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
`

// HostFactsScript prints key=value facts that the preflight check evaluates. It probes the
// Kubernetes package repository through the plan's mirror and proxy, and lists which
// control plane ports (spec.APIPort, etcd, kubelet, controller manager, scheduler) are in use.
func HostFactsScript(spec PlanSpec) string {
	ports := spec.controlPlanePorts()
	portList := make([]string, len(ports))
	for i, p := range ports {
		portList[i] = strconv.Itoa(p)
	}
	var b strings.Builder
	b.WriteString("#!/bin/bash\n")
	b.WriteString(spec.proxyExports())
	b.WriteString(`. /etc/os-release 2>/dev/null || true
echo "os=${ID:-unknown}"
echo "os_version=${VERSION_ID:-}"
echo "arch=$(uname -m)"
echo "kernel=$(uname -r)"
echo "hostname=$(hostname)"
echo "cpus=$(nproc 2>/dev/null || echo 0)"
echo "mem_mb=$(awk '/MemTotal/ {print int($2/1024)}' /proc/meminfo)"
echo "uid=$(id -u)"
echo "init_system=$(cat /proc/1/comm 2>/dev/null)"
echo "ipv4_forward=$(cat /proc/sys/net/ipv4/ip_forward 2>/dev/null)"
echo "bridge_filter=$(cat /proc/sys/net/bridge/bridge-nf-call-iptables 2>/dev/null)"
if [ -f /etc/kubernetes/admin.conf ] || [ -f /etc/kubernetes/kubelet.conf ]; then echo "kube_config=yes"; else echo "kube_config=no"; fi
if command -v apt-get >/dev/null 2>&1; then pkg_mgr=apt
elif command -v dnf >/dev/null 2>&1; then pkg_mgr=dnf
elif command -v yum >/dev/null 2>&1; then pkg_mgr=yum
else pkg_mgr=unknown; fi
echo "pkg_mgr=$pkg_mgr"
var_dir=/var/lib
[ -d "$var_dir" ] || var_dir=/
echo "disk_var_mb=$(df -Pm "$var_dir" 2>/dev/null | awk 'NR==2 {print $4}')"
echo "inodes_free=$(df -Pi "$var_dir" 2>/dev/null | awk 'NR==2 && $2+0 > 0 {print $4}')"
time_sync=unknown
if command -v timedatectl >/dev/null 2>&1; then
  case "$(timedatectl show -p NTPSynchronized --value 2>/dev/null)" in
    yes) time_sync=yes ;;
    no) time_sync=no ;;
  esac
fi
if [ "$time_sync" = unknown ] && command -v chronyc >/dev/null 2>&1; then
  if chronyc tracking 2>/dev/null | grep -Eq '^Leap status *: *Normal'; then time_sync=yes; else time_sync=no; fi
fi
if [ "$time_sync" = unknown ] && command -v ntpstat >/dev/null 2>&1; then
  if ntpstat >/dev/null 2>&1; then time_sync=yes; else time_sync=no; fi
fi
echo "time_sync=$time_sync"
if [ ! -r /proc/swaps ]; then echo "swap=unknown"; elif [ "$(wc -l </proc/swaps)" -gt 1 ]; then echo "swap=on"; else echo "swap=off"; fi
if command -v getenforce >/dev/null 2>&1; then echo "selinux=$(getenforce 2>/dev/null | tr 'A-Z' 'a-z')"; else echo "selinux=absent"; fi
` + cgroupFact + `
resolv=/etc/resolv.conf
if grep -Eq '^nameserver[[:space:]]+127\.0\.0\.53' "$resolv" 2>/dev/null && [ -r /run/systemd/resolve/resolv.conf ]; then
  resolv=/run/systemd/resolve/resolv.conf
fi
echo "dns_servers=$(awk '$1 == "nameserver" {print $2}' "$resolv" 2>/dev/null | paste -sd, -)"
echo "dns_loopback=$(awk '$1 == "nameserver" && ($2 ~ /^127\./ || $2 == "::1") {print $2; exit}' "$resolv" 2>/dev/null)"
if command -v ss >/dev/null 2>&1 && listeners=$(ss -ltnH 2>/dev/null); then
  listening=$(printf '%s\n' "$listeners" | awk '{n = split($4, a, ":"); print a[n]}' | sort -u)
  busy=""
  for p in ` + strings.Join(portList, " ") + `; do
    if echo "$listening" | grep -qx "$p"; then busy="${busy:+$busy,}$p"; fi
  done
  echo "ports_busy=$busy"
else
  echo "ports_busy=unknown"
fi
` + "\n")
	if spec.Offline == nil {
		b.WriteString(pkgsVersionFacts(spec))
	}
	return b.String()
}

// pkgsVersionFacts prints pkgs (whether the Kubernetes package repository answers),
// pkgs_version (ok, missing, nominor, or unknown for spec's version), and pkgs_repo. nominor
// means every repository candidate returned HTTP 404 or 410 for the version's minor, which
// is what pkgs.k8s.io and its mirrors do for a minor they do not carry. It expects pkg_mgr.
func pkgsVersionFacts(spec PlanSpec) string {
	var b strings.Builder
	b.WriteString(`pkgs_version=unknown
V=` + shellQuote(spec.bareVersion()) + `
if command -v curl >/dev/null 2>&1; then
  case "$pkg_mgr" in
    dnf|yum)
`)
	b.WriteString(k8sRepoProbe(spec.k8sRepoCandidates("rpm"), "repodata/repomd.xml.key", "      "))
	b.WriteString(`      if [ -n "$K8S_REPO" ]; then
        primary=$(curl -fsSL -m 15 "${K8S_REPO}repodata/repomd.xml" 2>/dev/null | grep -o 'repodata/[^"]*primary\.xml\.gz' | head -n1)
        idx=""
        if [ -n "$primary" ]; then
          idx=$(set -o pipefail; curl -fsSL -m 60 "${K8S_REPO}${primary}" 2>/dev/null | gzip -dc 2>/dev/null) || idx=""
        fi
        if [[ "$idx" == *"<package"* ]]; then
          if printf '%s\n' "$idx" | awk -v want="$V" 'BEGIN { RS="</package>" } /<name>kubeadm<\/name>/ && match($0, /<version[[:space:]][^>]*>/) { if (index(substr($0,RSTART,RLENGTH), " ver=\"" want "\"")) found=1 } END { exit !found }'; then pkgs_version=ok; else pkgs_version=missing; fi
        fi
      fi
      ;;
    *)
`)
	b.WriteString(k8sRepoProbe(spec.k8sRepoCandidates("deb"), "Release.key", "      "))
	b.WriteString(`      if [ -n "$K8S_REPO" ]; then
        idx=$(curl -fsSL -m 60 "${K8S_REPO}Packages" 2>/dev/null) || idx=""
        if [[ "$idx" == *"Package: "* ]]; then
          if printf '%s\n' "$idx" | awk -v want="$V" '/^Package:/ { pkg=$2 } /^Version:/ && pkg=="kubeadm" && index($2,want "-")==1 { found=1 } /^$/ { pkg="" } END { exit !found }'; then pkgs_version=ok; else pkgs_version=missing; fi
        fi
      fi
      ;;
  esac
  if [ -z "$K8S_REPO" ]; then echo "pkgs_http=${code:-}"; fi
  if [ -n "$K8S_REPO" ]; then
    echo "pkgs=ok"
  elif [ -n "$K8S_REPO_HTTP" ] && [ -z "$K8S_REPO_NET" ]; then
    echo "pkgs=ok"
    pkgs_version=nominor
  else
    echo "pkgs=fail"
  fi
else
  echo "pkgs=unknown"
fi
echo "pkgs_version=$pkgs_version"
`)
	fmt.Fprintf(&b, "echo \"pkgs_repo=%s\"\n", spec.packageMirrorHost())
	return b.String()
}

// RepoVersionScript checks, without changing the host, that the package repository carries
// spec's version. An upgrade runs it before it points the host's package source at the target.
func RepoVersionScript(spec PlanSpec) string {
	var b strings.Builder
	b.WriteString("#!/bin/bash\n")
	b.WriteString(spec.proxyExports())
	b.WriteString(`if command -v apt-get >/dev/null 2>&1; then pkg_mgr=apt
elif command -v dnf >/dev/null 2>&1; then pkg_mgr=dnf
elif command -v yum >/dev/null 2>&1; then pkg_mgr=yum
else pkg_mgr=unknown; fi
echo "pkg_mgr=$pkg_mgr"
if [ "$pkg_mgr" = unknown ]; then echo "pkgs=unknown"; exit 0; fi
`)
	b.WriteString(pkgsVersionFacts(spec))
	return b.String()
}

// NodePrepScript installs containerd and a pinned kubelet, kubeadm, and kubectl.
// Ubuntu and Debian use apt; Rocky, AlmaLinux, CentOS Stream, RHEL, and Oracle Linux use dnf or yum.
func NodePrepScript(spec PlanSpec) string {
	v := spec.bareVersion()
	var b strings.Builder
	b.WriteString(scriptHeader)
	b.WriteString(spec.proxyExports())
	b.WriteString(`. /etc/os-release
case "${ID:-}" in
  ubuntu|debian) PKG=apt ;;
  rocky|almalinux|centos|rhel|ol)
    if command -v dnf >/dev/null 2>&1; then PKG=dnf
    elif command -v yum >/dev/null 2>&1; then PKG=yum
    else echo "cilikube: dnf or yum is required" >&2; exit 1; fi
    ;;
  *)
    echo "cilikube: unsupported OS ${ID:-unknown}; use Ubuntu, Debian, Rocky, AlmaLinux, CentOS Stream, RHEL, or Oracle Linux" >&2
    exit 1
    ;;
esac
echo "==> disable swap"
swapoff -a || true
sed -i '/ swap / s/^/#/' /etc/fstab || true
if [ "$(wc -l </proc/swaps)" -gt 1 ]; then
  echo "cilikube: swap is still on after swapoff -a ($(awk 'NR > 1 {print $1}' /proc/swaps | paste -sd, -)); kubelet refuses to start with swap on, so turn it off on this host (a zram device or a swap file another service manages, for example) and resume" >&2
  exit 1
fi
echo "==> kernel modules and sysctl"
modprobe overlay || true
modprobe br_netfilter || true
cat >/etc/modules-load.d/k8s.conf <<'EOF'
overlay
br_netfilter
EOF
cat >/etc/sysctl.d/k8s.conf <<'EOF'
net.bridge.bridge-nf-call-iptables = 1
net.bridge.bridge-nf-call-ip6tables = 1
net.ipv4.ip_forward = 1
EOF
sysctl --system >/dev/null
`)
	if spec.Offline != nil {
		b.WriteString(offlinePackagesScript(spec.Offline))
	} else {
		b.WriteString("if [ \"$PKG\" = apt ]; then\n")
		b.WriteString(aptPrep(spec, v))
		b.WriteString("else\n")
		b.WriteString(rpmPrep(spec, v))
		b.WriteString("fi\n")
		if spec.CNI != "cilium" {
			b.WriteString(ensureCRITools)
		}
		b.WriteString(containerdProxyDropIn(spec))
	}
	b.WriteString(`echo "==> configure containerd"
mkdir -p /etc/containerd
containerd config default >/etc/containerd/config.toml
sed -i 's/SystemdCgroup = false/SystemdCgroup = true/' /etc/containerd/config.toml
cat >/etc/crictl.yaml <<'EOF'
runtime-endpoint: unix:///var/run/containerd/containerd.sock
image-endpoint: unix:///var/run/containerd/containerd.sock
EOF
systemctl daemon-reload
systemctl enable containerd
systemctl restart containerd
`)
	b.WriteString(firewallScript(spec))
	b.WriteString(fmt.Sprintf(`systemctl enable kubelet
echo "==> pin the sandbox image to the chosen repository"
PAUSE=$(kubeadm config images list --kubernetes-version %s --image-repository %s 2>/dev/null | grep '/pause:' | head -n1 || true)
if [ -n "$PAUSE" ]; then
  sed -i -E "s#^([[:space:]]*)(sandbox_image|sandbox) = .*#\1\2 = \"$PAUSE\"#" /etc/containerd/config.toml
  systemctl restart containerd
  echo "sandbox image $PAUSE"
fi
`, spec.versionTag(), spec.ImageRepository))
	if spec.Offline != nil {
		b.WriteString(offlineImagesScript(spec))
		return b.String()
	}
	b.WriteString(fmt.Sprintf(`echo "==> pull control plane images"
pulled=""
for attempt in 1 2 3; do
  if kubeadm config images pull --kubernetes-version %s --image-repository %s --cri-socket unix:///var/run/containerd/containerd.sock; then
    pulled=yes
    break
  fi
  [ "$attempt" = 3 ] || { echo "image pull attempt $attempt failed, retrying in 10s"; sleep 10; }
done
if [ -z "$pulled" ]; then
  echo "cilikube: cannot pull the %s images from %s; the repository may not carry this version yet, so pick another image repository (registry.k8s.io, or your own mirror) or another version" >&2
  exit 1
fi
echo "cilikube: node prepared"
`, spec.versionTag(), spec.ImageRepository, spec.versionTag(), spec.ImageRepository))
	return b.String()
}

func repoUnreachable(spec PlanSpec, indent string) string {
	return indent + `if [ -z "$K8S_REPO" ]; then` + "\n" +
		indent + `  echo "cilikube: cannot reach the Kubernetes package repository at ` + spec.packageMirror() + `; check DNS, proxy, or firewall" >&2` + "\n" +
		indent + "  exit 1\n" +
		indent + "fi\n"
}

// aptPrep is the Ubuntu/Debian branch. An apt mirror rewrites the archive and security hosts
// in sources.list and the deb822 .sources files, keeping the first original as .bak.
func aptPrep(spec PlanSpec, v string) string {
	var b strings.Builder
	if spec.AptMirror != "" {
		fmt.Fprintf(&b, `  echo "==> point apt at %[1]s"
  for f in /etc/apt/sources.list /etc/apt/sources.list.d/*.sources; do
    [ -f "$f" ] || continue
    if grep -Eq '(archive|security|ports)\.ubuntu\.com|(deb|security)\.debian\.org' "$f"; then
      [ -f "$f.bak" ] || cp "$f" "$f.bak"
      sed -i -E -e 's#https?://([a-z0-9-]+\.)?archive\.ubuntu\.com#http://%[1]s#g' \
        -e 's#https?://(security|ports)\.ubuntu\.com#http://%[1]s#g' \
        -e 's#https?://(deb|security)\.debian\.org#http://%[1]s#g' "$f"
    fi
  done
`, spec.AptMirror)
	}
	b.WriteString(`  echo "==> install containerd"
  apt-get update -q
  apt-get install -y -q containerd apt-transport-https ca-certificates curl gpg conntrack socat
`)
	b.WriteString(aptK8sRepo(spec))
	fmt.Fprintf(&b, `  echo "==> install kubelet kubeadm kubectl %[1]s"
  apt-get update -q
  apt-mark unhold kubelet kubeadm kubectl >/dev/null 2>&1 || true
  apt-get install -y -q --allow-downgrades 'kubelet=%[1]s-*' 'kubeadm=%[1]s-*' 'kubectl=%[1]s-*'
  apt-mark hold kubelet kubeadm kubectl
`, v)
	return b.String()
}

// rpmPrep is the dnf/yum branch. SELinux goes to permissive. containerd comes from the distro
// when it ships one, otherwise containerd.io from the Docker CE repository.
func rpmPrep(spec PlanSpec, v string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `  echo "==> SELinux permissive"
  if command -v setenforce >/dev/null 2>&1; then setenforce 0 || true; fi
  if [ -f /etc/selinux/config ]; then sed -i 's/^SELINUX=enforcing/SELINUX=permissive/' /etc/selinux/config; fi
  echo "==> install containerd"
  $PKG install -y -q curl ca-certificates tar conntrack-tools socat
  $PKG install -y -q iproute-tc >/dev/null 2>&1 || true
  if rpm -q containerd.io >/dev/null 2>&1 || rpm -q containerd >/dev/null 2>&1; then
    echo "containerd is already installed"
  elif $PKG -q list available containerd >/dev/null 2>&1; then
    $PKG install -y -q containerd
  else
    curl -fsSL -o /etc/yum.repos.d/docker-ce.repo %s
    $PKG install -y -q containerd.io
  fi
`, shellQuote(spec.dockerRepoURL()))
	b.WriteString(rpmK8sRepo(spec))
	fmt.Fprintf(&b, `  echo "==> install kubelet kubeadm kubectl %[1]s"
  $PKG install -y -q --disableexcludes=kubernetes kubelet-%[1]s kubeadm-%[1]s kubectl-%[1]s ||
    $PKG downgrade -y -q --disableexcludes=kubernetes kubelet-%[1]s kubeadm-%[1]s kubectl-%[1]s
`, v)
	return b.String()
}

// aptK8sRepo points apt at the Kubernetes repository for spec's minor version. The output is
// indented for the apt branch of a script and expects curl and gpg.
func aptK8sRepo(spec PlanSpec) string {
	var b strings.Builder
	b.WriteString("  echo \"==> kubernetes package repository " + minorRepo(spec.KubernetesVersion) + "\"\n")
	b.WriteString(k8sRepoProbe(spec.k8sRepoCandidates("deb"), "Release.key", "  "))
	b.WriteString(repoUnreachable(spec, "  "))
	b.WriteString(`  install -m 0755 -d /etc/apt/keyrings
  rm -f /etc/apt/keyrings/kubernetes-apt-keyring.gpg
  curl -fsSL "${K8S_REPO}Release.key" | gpg --dearmor -o /etc/apt/keyrings/kubernetes-apt-keyring.gpg
  echo "deb [signed-by=/etc/apt/keyrings/kubernetes-apt-keyring.gpg] ${K8S_REPO} /" >/etc/apt/sources.list.d/kubernetes.list
`)
	return b.String()
}

// rpmK8sRepo writes the dnf/yum Kubernetes repository for spec's minor version. The packages are
// excluded so a plain update cannot move them; installs pass --disableexcludes=kubernetes.
func rpmK8sRepo(spec PlanSpec) string {
	var b strings.Builder
	b.WriteString("  echo \"==> kubernetes package repository " + minorRepo(spec.KubernetesVersion) + "\"\n")
	b.WriteString(k8sRepoProbe(spec.k8sRepoCandidates("rpm"), "repodata/repomd.xml.key", "  "))
	b.WriteString(repoUnreachable(spec, "  "))
	b.WriteString(`  cat >/etc/yum.repos.d/kubernetes.repo <<EOF
[kubernetes]
name=Kubernetes
baseurl=${K8S_REPO}
enabled=1
gpgcheck=1
gpgkey=${K8S_REPO}repodata/repomd.xml.key
exclude=kubelet kubeadm kubectl cri-tools kubernetes-cni
EOF
`)
	return b.String()
}

const containerdProxyConf = "/etc/systemd/system/containerd.service.d/http-proxy.conf"

// containerdProxyDropIn gives containerd the plan proxy so image pulls use it. Without a proxy
// it removes a drop-in that cilikube wrote earlier and leaves any other file alone.
func containerdProxyDropIn(spec PlanSpec) string {
	if !spec.hasProxy() {
		return fmt.Sprintf("if grep -qs 'managed by cilikube' %[1]s; then rm -f %[1]s; fi\n", containerdProxyConf)
	}
	// systemd expands %; the values are validated to contain no quotes or $.
	esc := func(v string) string { return strings.ReplaceAll(v, "%", "%%") }
	var b strings.Builder
	fmt.Fprintf(&b, "echo \"==> containerd proxy\"\nmkdir -p /etc/systemd/system/containerd.service.d\ncat >%s <<'EOF'\n# managed by cilikube\n[Service]\n", containerdProxyConf)
	if spec.HTTPProxy != "" {
		fmt.Fprintf(&b, "Environment=\"HTTP_PROXY=%s\"\n", esc(spec.HTTPProxy))
	}
	if spec.HTTPSProxy != "" {
		fmt.Fprintf(&b, "Environment=\"HTTPS_PROXY=%s\"\n", esc(spec.HTTPSProxy))
	}
	if spec.NoProxy != "" {
		fmt.Fprintf(&b, "Environment=\"NO_PROXY=%s\"\n", esc(spec.NoProxy))
	}
	b.WriteString("EOF\n")
	return b.String()
}

// firewallScript opens the cluster ports when firewalld or ufw is active instead of turning
// the firewall off. ufw also needs routed traffic allowed or pod traffic between nodes drops.
func firewallScript(spec PlanSpec) string {
	ipip := ""
	ufwNote := ""
	if spec.CNI == "calico" {
		ipip = "  firewall-cmd --permanent --add-protocol=ipencap >/dev/null || true\n"
		ufwNote = "  echo \"cilikube: warning: ufw does not pass Calico IP-in-IP by default; allow protocol 4 in /etc/ufw/before.rules if pods cannot reach other nodes\"\n"
	}
	return fmt.Sprintf(`FW_PORTS=%s
if command -v firewall-cmd >/dev/null 2>&1 && systemctl is-active --quiet firewalld; then
  echo "==> open Kubernetes ports in firewalld"
  for p in $FW_PORTS; do firewall-cmd --permanent --add-port="$p" >/dev/null; done
%s  firewall-cmd --reload >/dev/null
fi
if command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q '^Status: active'; then
  echo "==> open Kubernetes ports in ufw"
  for p in $FW_PORTS; do ufw allow "${p/-/:}" >/dev/null; done
  ufw default allow routed >/dev/null
%sfi
`, shellQuote(strings.Join(spec.firewallPorts(), " ")), ipip, ufwNote)
}

// KubeadmInitConfig renders InitConfiguration and ClusterConfiguration.
func KubeadmInitConfig(spec PlanSpec, advertiseAddress string) string {
	pullPolicy := ""
	if spec.Offline != nil {
		pullPolicy = "  imagePullPolicy: Never\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, `apiVersion: %s
kind: InitConfiguration
localAPIEndpoint:
  advertiseAddress: %s
  bindPort: %d
nodeRegistration:
  criSocket: unix:///var/run/containerd/containerd.sock
%s---
apiVersion: %s
kind: ClusterConfiguration
clusterName: %s
kubernetesVersion: %s
networking:
  podSubnet: %s
  serviceSubnet: %s
  dnsDomain: %s
imageRepository: %s
`, spec.kubeadmAPIVersion(), advertiseAddress, spec.APIPort, pullPolicy, spec.kubeadmAPIVersion(), spec.ClusterName,
		spec.versionTag(), spec.PodCIDR, spec.ServiceCIDR, spec.DNSDomain, spec.ImageRepository)
	if ep := spec.endpoint(); ep != "" {
		fmt.Fprintf(&b, "controlPlaneEndpoint: %s\n", ep)
	}
	sans := spec.ExtraSANs
	if spec.ControlPlaneEndpoint != "" {
		sans = append([]string{spec.ControlPlaneEndpoint}, sans...)
	}
	if len(sans) > 0 {
		b.WriteString("apiServer:\n  certSANs:\n")
		seen := map[string]bool{}
		for _, san := range sans {
			if san == "" || seen[san] {
				continue
			}
			seen[san] = true
			fmt.Fprintf(&b, "  - %s\n", san)
		}
	}
	return b.String()
}

// kubeadm uses the lower-case local hostname as the Node name for init and join.
func controlPlaneWorkerScript(spec PlanSpec) string {
	if !spec.AllowSchedule {
		return ""
	}
	return `export KUBECONFIG=/etc/kubernetes/admin.conf
NODE=$(hostname | tr '[:upper:]' '[:lower:]')
echo "==> enable the worker role on $NODE"
taints=$(kubectl get node "$NODE" -o 'jsonpath={.spec.taints[?(@.effect=="NoSchedule")].key}')
for key in $taints; do
  case "$key" in
    node-role.kubernetes.io/control-plane|node-role.kubernetes.io/master)
      kubectl taint node "$NODE" "$key:NoSchedule-"
      ;;
  esac
done
kubectl label node "$NODE" node-role.kubernetes.io/worker= --overwrite
`
}

// InitScript runs kubeadm init on the first control plane. A half-finished init is reset
// first; an API server that already answers is left alone so the step can be retried.
func InitScript(spec PlanSpec, advertiseAddress string) string {
	upload := ""
	if spec.Topology == "ha" {
		upload = " --upload-certs"
	}
	vipBefore, vipAfter := "", ""
	if spec.EndpointMode == "vip" {
		conf := "/etc/kubernetes/admin.conf"
		if spec.vipUsesSuperAdmin() {
			conf = "/etc/kubernetes/super-admin.conf"
			vipAfter = "sed -i 's#/etc/kubernetes/super-admin.conf#/etc/kubernetes/admin.conf#' /etc/kubernetes/manifests/kube-vip.yaml || true\n"
		}
		vipBefore = "KV_CONF=" + conf + "\n" + kubeVIPManifestScript(spec)
		vipAfter += "if [ ! -f /etc/kubernetes/manifests/kube-vip.yaml ]; then\nKV_CONF=/etc/kubernetes/admin.conf\n" + kubeVIPManifestScript(spec) + "fi\n"
	}
	return scriptHeader + fmt.Sprintf(`ADVERTISE=%s
if [ -z "$ADVERTISE" ]; then
  ADVERTISE=$(ip -4 route get 1.1.1.1 | awk '{for (i = 1; i < NF; i++) if ($i == "src") {print $(i + 1); exit}}')
fi
echo "==> advertise address $ADVERTISE"
cat >/root/cilikube-kubeadm.yaml <<EOF
%sEOF
if curl -ksf -m 5 https://127.0.0.1:%d/readyz >/dev/null 2>&1; then
  echo "cilikube: API server already running, skipping kubeadm init"
else
if [ -f /etc/kubernetes/manifests/kube-apiserver.yaml ] || [ -f /etc/kubernetes/admin.conf ]; then
  echo "==> a previous kubeadm init did not finish, resetting this node"
  kubeadm reset -f
fi
%secho "==> kubeadm init"
kubeadm init --config /root/cilikube-kubeadm.yaml%s
fi
%smkdir -p /root/.kube
cp /etc/kubernetes/admin.conf /root/.kube/config
export KUBECONFIG=/etc/kubernetes/admin.conf
echo "==> waiting for the API server"
for i in $(seq 1 60); do
  if kubectl get --raw=/readyz >/dev/null 2>&1; then
    echo "cilikube: control plane ready"
%s    exit 0
  fi
  sleep 5
done
echo "cilikube: the API server did not answer through the cluster endpoint after kubeadm init" >&2
exit 1
`, shellSingle(advertiseAddress), KubeadmInitConfig(spec, "$ADVERTISE"), spec.APIPort, vipBefore, upload, vipAfter, controlPlaneWorkerScript(spec))
}

// CNIScript installs the selected network plugin from the first control plane.
// Calico and flannel are embedded. Cilium still downloads its CLI, with a GitHub mirror fallback.
func CNIScript(spec PlanSpec) string {
	var body string
	switch spec.CNI {
	case "flannel":
		body = embeddedManifestScript(
			"flannel",
			networkManifest(flannelManifest, spec.CNIImageRepository),
			fmt.Sprintf("'s#10.244.0.0/16#%s#'", spec.PodCIDR),
		)
	case "cilium":
		body = fmt.Sprintf(`if ! kubectl get ds -n kube-system cilium >/dev/null 2>&1; then
  arch=$(uname -m)
  case "$arch" in
    aarch64|arm64) cilium_arch=arm64 ;;
    *) cilium_arch=amd64 ;;
  esac
  echo "==> install cilium CLI %[1]s"
  cilium_url="https://github.com/cilium/cilium-cli/releases/download/v%[2]s/cilium-linux-${cilium_arch}.tar.gz"
  %[6]scurl -fsSL -o /tmp/cilium.tar.gz "$cilium_url" || %[6]scurl -fsSL -o /tmp/cilium.tar.gz "https://ghproxy.net/${cilium_url}"
  tar -C /usr/local/bin -xzf /tmp/cilium.tar.gz
  echo "==> cilium install %[3]s"
  cilium install --version %[4]s --set ipam.operator.clusterPoolIPv4PodCIDRList=%[5]s
else
  echo "cilikube: cilium already installed"
fi
`, ciliumCLIVersion, ciliumCLIVersion, ciliumVersion, ciliumVersion, spec.PodCIDR, spec.proxyEnv())
	default:
		body = embeddedManifestScript(
			"calico",
			networkManifest(calicoManifest, spec.CNIImageRepository),
			fmt.Sprintf("-e 's/# - name: CALICO_IPV4POOL_CIDR/- name: CALICO_IPV4POOL_CIDR/' -e 's/#   value:/  value:/' -e 's#192.168.0.0/16#%s#'", spec.PodCIDR),
		)
	}
	return scriptHeader + "export KUBECONFIG=/etc/kubernetes/admin.conf\n" + body + "echo \"cilikube: network plugin applied\"\n"
}

// embeddedManifestScript writes a base64 manifest to a temp file, rewrites its pod CIDR, and applies it.
func embeddedManifestScript(label, manifest, sedArgs string) string {
	payload := base64.StdEncoding.EncodeToString([]byte(manifest))
	return fmt.Sprintf(`echo "==> apply %s"
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
base64 -d >"$tmp" <<'CILIKUBE_MANIFEST'
%s
CILIKUBE_MANIFEST
sed -i %s "$tmp"
kubectl apply -f "$tmp"
`, label, payload, sedArgs)
}

// ControlPlaneJoinScript joins another control plane and starts kube-vip when that mode is selected.
// If kubelet.conf exists but the local API is not ready, the node is reset and the join continues.
// A node that had already joined etcd may still need its old member removed by hand.
func ControlPlaneJoinScript(spec PlanSpec, joinCommand, certKey, advertiseAddress string) string {
	extra := fmt.Sprintf(" --control-plane --certificate-key %s --apiserver-bind-port %d", certKey, spec.APIPort)
	if advertiseAddress != "" {
		extra += " --apiserver-advertise-address " + advertiseAddress
	}
	vip := ""
	if spec.EndpointMode == "vip" {
		vip = "if [ ! -f /etc/kubernetes/manifests/kube-vip.yaml ]; then\nKV_CONF=/etc/kubernetes/admin.conf\n" + kubeVIPManifestScript(spec) + "fi\n"
	}
	return scriptHeader + fmt.Sprintf(`if curl -ksf -m 5 https://127.0.0.1:%d/readyz >/dev/null 2>&1; then
  echo "cilikube: this control plane is already running, skipping join"
else
  if [ -f /etc/kubernetes/kubelet.conf ]; then
    echo "cilikube: warning: kubelet.conf exists but the API is not ready; running kubeadm reset -f before join" >&2
    kubeadm reset -f
  fi
  echo "==> kubeadm join as control plane"
  %s%s
fi
%s%secho "cilikube: control plane joined"
`, spec.APIPort, joinCommand, extra, vip, controlPlaneWorkerScript(spec))
}

// WorkerJoinScript joins a worker. A node that already has kubelet.conf is treated as joined.
func WorkerJoinScript(joinCommand string) string {
	return scriptHeader + fmt.Sprintf(`if [ -f /etc/kubernetes/kubelet.conf ]; then
  echo "cilikube: this node already joined, skipping"
else
  echo "==> kubeadm join as worker"
  %s
fi
echo "cilikube: worker joined"
`, joinCommand)
}

// NodesWideScript lists nodes so a scale can match a host to its Node name.
func NodesWideScript() string {
	return scriptHeader + `export KUBECONFIG=/etc/kubernetes/admin.conf
kubectl get nodes -o wide
`
}

// DrainNodeScript cordons, drains, and deletes one node from the first control plane.
func DrainNodeScript(nodeName string) string {
	return scriptHeader + "export KUBECONFIG=/etc/kubernetes/admin.conf\n" + waitAPIFunc + fmt.Sprintf(`NODE=%s
wait_api 3
echo "==> cordon $NODE"
kubectl cordon "$NODE"
echo "==> drain $NODE"
kubectl drain "$NODE" --ignore-daemonsets --delete-emptydir-data --force --timeout=10m
echo "==> delete node $NODE"
kubectl delete node "$NODE"
echo "cilikube: node drained"
`, shellQuote(nodeName))
}

// ResetNodeScript wipes kubeadm state on one host. kubeadm reset removes cluster iptables
// rules; the filter table is left alone so a flush cannot drop SSH. A reboot may still be
// required before veth and CNI interfaces disappear.
func ResetNodeScript() string {
	return scriptHeader + `echo "==> kubeadm reset"
kubeadm reset -f
echo "==> remove kubernetes and cni state"
rm -rf /etc/cni/net.d /var/lib/etcd /etc/kubernetes
ip link delete cni0 2>/dev/null || true
ip link delete flannel.1 2>/dev/null || true
echo "cilikube: warning: reboot this host if veth interfaces remain"
echo "cilikube: node reset"
`
}

// VerifyScript waits for every node to be Ready and CoreDNS to become available. After five
// minutes it stops early when system pods fail in a way that does not heal by waiting.
func VerifyScript(nodes int) string {
	return fmt.Sprintf(`#!/bin/bash
set -uo pipefail
export KUBECONFIG=/etc/kubernetes/admin.conf
WANT=%d
diagnose() {
  echo "==> pod $1/$2"
  kubectl -n "$1" describe pod "$2" 2>/dev/null | sed -n '/^Events:/,$p' | tail -n 12 || true
  kubectl -n "$1" logs "$2" --all-containers --tail=15 2>&1 | tail -n 30 || true
}
# Columns: NAMESPACE NAME READY STATUS RESTARTS; RESTARTS may continue with "(2m ago)".
report_pods() {
  BAD=$(kubectl get pods -A --no-headers 2>/dev/null | awk '$4 !~ /^(Running|Completed|Succeeded)$/ {print "  "$1"/"$2" "$4" restarts="$5}')
  if [ -n "$BAD" ]; then
    echo "pods not running:"
    echo "$BAD"
  fi
}
fail_if_stuck() {
  [ "$SECONDS" -ge 300 ] || return 0
  STUCK=$(kubectl get pods -A --no-headers 2>/dev/null | awk '($4 ~ /CrashLoopBackOff/ && $5+0 >= 5) || $4 ~ /ImagePullBackOff|ErrImagePull|InvalidImageName|CreateContainerError|CreateContainerConfigError|RunContainerError/ {print $1" "$2" "$4}')
  [ -n "$STUCK" ] || return 0
  kubectl get nodes -o wide || true
  echo "$STUCK" | head -n 3 | while read -r ns name _; do diagnose "$ns" "$name"; done
  echo "cilikube: system pods are failing, $1:" >&2
  echo "$STUCK" | awk '{print "  "$1"/"$2" "$3}' >&2
  exit 1
}
LAST=""
for i in $(seq 1 90); do
  READY=$(kubectl get nodes --no-headers 2>/dev/null | awk '$2 ~ /^Ready/ {c++} END {print c+0}')
  TOTAL=$(kubectl get nodes --no-headers 2>/dev/null | wc -l)
  LINE="nodes ready ${READY}/${WANT}, registered ${TOTAL}"
  if [ "$LINE" != "$LAST" ]; then
    echo "$LINE"
    LAST=$LINE
  fi
  if [ "$READY" -ge "$WANT" ]; then
    break
  fi
  if [ $((i %% 6)) -eq 0 ]; then
    echo "$LINE"
    report_pods
  fi
  fail_if_stuck "nodes will not become Ready"
  if [ "$i" -eq 90 ]; then
    kubectl get nodes -o wide || true
    report_pods
    echo "cilikube: nodes did not become Ready within 15 minutes" >&2
    exit 1
  fi
  sleep 10
done
kubectl get nodes -o wide
echo "==> waiting for CoreDNS"
# The Available condition, not "rollout status": that fails at once when slow nodes pushed
# the deployment past its progress deadline, even though the pods are about to start.
for i in $(seq 1 30); do
  AVAIL=$(kubectl -n kube-system get deployment coredns -o jsonpath='{.status.conditions[?(@.type=="Available")].status}' 2>/dev/null || true)
  if [ "$AVAIL" = "True" ]; then
    break
  fi
  if [ $((i %% 6)) -eq 0 ]; then
    report_pods
  fi
  fail_if_stuck "CoreDNS cannot start"
  if [ "$i" -eq 30 ]; then
    kubectl -n kube-system get pods -o wide || true
    for p in $(kubectl -n kube-system get pods -l k8s-app=kube-dns --no-headers 2>/dev/null | awk '$2 !~ /^1\/1$/ {print $1}' | head -n 2); do
      diagnose kube-system "$p"
    done
    echo "cilikube: CoreDNS did not become available within 5 minutes" >&2
    exit 1
  fi
  sleep 10
done
kubectl get pods -A -o wide
echo "cilikube: cluster is healthy"
`, nodes)
}

// kubeVIPManifestScript writes the kube-vip static pod. The caller sets KV_CONF.
func kubeVIPManifestScript(spec PlanSpec) string {
	return fmt.Sprintf(`IFACE=%s
if [ -z "$IFACE" ]; then
  IFACE=$(ip -4 route show default | awk '{print $5; exit}')
fi
echo "==> kube-vip %s on $IFACE"
mkdir -p /etc/kubernetes/manifests
cat >/etc/kubernetes/manifests/kube-vip.yaml <<EOF
apiVersion: v1
kind: Pod
metadata:
  name: kube-vip
  namespace: kube-system
spec:
  hostNetwork: true
  hostAliases:
  - hostnames: [kubernetes]
    ip: 127.0.0.1
  containers:
  - name: kube-vip
    image: %s
    imagePullPolicy: IfNotPresent
    args: ["manager"]
    env:
    - {name: vip_arp, value: "true"}
    - {name: port, value: "%d"}
    - {name: vip_interface, value: "$IFACE"}
    - {name: vip_address, value: "%s"}
    - {name: vip_cidr, value: "32"}
    - {name: cp_enable, value: "true"}
    - {name: cp_namespace, value: kube-system}
    - {name: vip_leaderelection, value: "true"}
    - {name: vip_leaseduration, value: "5"}
    - {name: vip_renewdeadline, value: "3"}
    - {name: vip_retryperiod, value: "1"}
    securityContext:
      capabilities:
        add: ["NET_ADMIN", "NET_RAW"]
    volumeMounts:
    - {mountPath: /etc/kubernetes/admin.conf, name: kubeconfig}
  volumes:
  - name: kubeconfig
    hostPath: {path: $KV_CONF}
EOF
`, shellSingle(spec.VIPInterface), spec.ControlPlaneEndpoint, spec.kubeVIPImageRef(), spec.APIPort, spec.ControlPlaneEndpoint)
}

func (s PlanSpec) kubeVIPImageRef() string {
	if img := strings.TrimSpace(s.KubeVIPImage); img != "" {
		return img
	}
	return kubeVIPImage
}

func shellSingle(s string) string {
	if s == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(s, "'", "") + "'"
}
