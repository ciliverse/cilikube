package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"golang.org/x/crypto/ssh"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func singleSpec() PlanSpec {
	return PlanSpec{
		ClusterName: "lab", KubernetesVersion: "1.32.2", Topology: "single", EndpointMode: "node",
		APIPort: 6443, CNI: "calico", Runtime: "containerd", PodCIDR: "192.168.0.0/16", ServiceCIDR: "10.96.0.0/12",
		ImageRepository: defaultImageRepository, DNSDomain: "cluster.local",
	}
}

func TestInitScriptPinsVersionAndCIDR(t *testing.T) {
	spec := singleSpec()
	script := InitScript(spec, "192.0.2.10")
	for _, want := range []string{
		"kubernetesVersion: v1.32.2",
		"podSubnet: 192.168.0.0/16",
		"serviceSubnet: 10.96.0.0/12",
		"imageRepository: " + defaultImageRepository,
		"kubeadm init --config /root/cilikube-kubeadm.yaml",
		"https://127.0.0.1:6443/readyz",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("init script missing %s", want)
		}
	}
	for _, banned := range []string{"controlPlaneEndpoint:", "--upload-certs", "kube-vip"} {
		if strings.Contains(script, banned) {
			t.Fatalf("single node init script should not contain %s", banned)
		}
	}
	prep := NodePrepScript(spec)
	for _, want := range []string{
		"pkgs.k8s.io/core:/stable:/v1.32/deb/",
		"'kubeadm=1.32.2-*'",
		"SystemdCgroup = true",
		"sandbox_image|sandbox",
		"--image-repository " + defaultImageRepository,
	} {
		if !strings.Contains(prep, want) {
			t.Fatalf("prep script missing %s", want)
		}
	}
	cni := CNIScript(spec)
	if !strings.Contains(cni, "==> apply calico") || strings.Contains(cni, "github.com") {
		t.Fatal("cni script should embed calico instead of downloading it")
	}
}

func TestHAScriptsStartVIPBeforeInit(t *testing.T) {
	spec := singleSpec()
	spec.Topology, spec.EndpointMode, spec.ControlPlaneEndpoint, spec.VIPInterface = "ha", "vip", "192.0.2.40", "eth0"
	script := InitScript(spec, "192.0.2.10")
	for _, want := range []string{"controlPlaneEndpoint: 192.0.2.40:6443", "--upload-certs", "super-admin.conf", "vip_address, value: \"192.0.2.40\""} {
		if !strings.Contains(script, want) {
			t.Fatalf("init script missing %s", want)
		}
	}
	if strings.Index(script, "kube-vip.yaml") > strings.Index(script, "kubeadm init --config") {
		t.Fatal("kube-vip must be written before kubeadm init so the VIP answers during init")
	}
	join := ControlPlaneJoinScript(spec, "kubeadm join 192.0.2.40:6443 --token abcdef.0123456789abcdef --discovery-token-ca-cert-hash sha256:aa",
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "192.0.2.11")
	for _, want := range []string{"--control-plane --certificate-key 0123456789abcdef", "--apiserver-bind-port 6443", "--apiserver-advertise-address 192.0.2.11", "kube-vip.yaml"} {
		if !strings.Contains(join, want) {
			t.Fatalf("join script missing %s", want)
		}
	}
	spec.KubernetesVersion = "1.28.9"
	if strings.Contains(InitScript(spec, ""), "super-admin.conf") {
		t.Fatal("super-admin.conf only exists from 1.29")
	}
}

func TestScriptsAreValidBash(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not installed")
	}
	ha := singleSpec()
	ha.Topology, ha.EndpointMode, ha.ControlPlaneEndpoint = "ha", "vip", "192.0.2.40"
	join := "kubeadm join 192.0.2.40:6443 --token abcdef.0123456789abcdef --discovery-token-ca-cert-hash sha256:aa"
	scripts := map[string]string{
		"facts":       HostFactsScript(singleSpec()),
		"facts-proxy": HostFactsScript(proxySpec()),
		"prep":        NodePrepScript(singleSpec()),
		"prep-proxy":  NodePrepScript(proxySpec()),
		"prep-flannel": NodePrepScript(func() PlanSpec {
			s := proxySpec()
			s.CNI, s.HTTPProxy, s.AptMirror = "flannel", "", ""
			return s
		}()),
		"cni-cilium-proxy":   CNIScript(func() PlanSpec { s := proxySpec(); s.CNI = "cilium"; return s }()),
		"init":               InitScript(singleSpec(), "192.0.2.10"),
		"init-ha":            InitScript(ha, ""),
		"init-sched":         InitScript(func() PlanSpec { s := singleSpec(); s.AllowSchedule = true; return s }(), "192.0.2.10"),
		"join-cp":            ControlPlaneJoinScript(ha, join, "abcdef0123456789abcdef0123456789", "192.0.2.11"),
		"join-worker":        WorkerJoinScript(join),
		"verify":             VerifyScript(3),
		"drain":              DrainNodeScript("worker-a"),
		"reset":              ResetNodeScript(),
		"nodes":              NodesWideScript(),
		"upgrade-plan":       UpgradePlanScript(proxySpec()),
		"upgrade-apply":      UpgradeKubeadmScript(singleSpec(), true),
		"upgrade-node":       UpgradeKubeadmScript(proxySpec(), false),
		"upgrade-kubelet":    UpgradeKubeletScript(proxySpec(), false),
		"upgrade-kubelet-cp": UpgradeKubeletScript(proxySpec(), true),
		"cordon-drain":       CordonDrainScript("worker-a"),
		"uncordon":           UncordonScript("worker-a"),
		"etcd-backup":        EtcdBackupScript("etcd-cp", "etcd-20261130-153000"),
		"backup-file":        BackupFileScript("/var/lib/cilikube/backups/etcd-20261130-153000.db"),
		"backup-delete":      BackupDeleteScript("/var/lib/cilikube/backups/etcd-20261130-153000.db"),
		"etcd-restore":       EtcdRestoreScript("/var/lib/cilikube/backups/etcd-20261130-153000.db", strings.Repeat("ab", 32), 6443, "20261130-160000"),
		"api-probe":          LocalAPIProbeScript(6443),
		"etcd-cleanup":       EtcdMemberCleanupScript("etcd-cp", "192.0.2.11", "cp-2"),
		"etcd-cleanup-v6":    EtcdMemberCleanupScript("etcd-cp", "2001:db8::11", ""),
		"addons-all":         AddonsScript(singleSpec(), supportedAddons),
		"addons-upstream": AddonsScript(func() PlanSpec { s := singleSpec(); s.ImageRepository = "registry.k8s.io"; return s }(),
			[]string{"metrics-server"}),
	}
	for _, cni := range []string{"calico", "flannel", "cilium"} {
		spec := singleSpec()
		spec.CNI = cni
		scripts["cni-"+cni] = CNIScript(spec)
	}
	for name, script := range scripts {
		cmd := exec.Command(bash, "-n")
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", name, err, out)
		}
	}
}

func TestKubeadmConfigUsesCurrentAPI(t *testing.T) {
	spec := singleSpec()
	if got := KubeadmInitConfig(spec, "192.0.2.10"); strings.Count(got, "kubeadm.k8s.io/v1beta4") != 2 {
		t.Fatalf("1.32 config must use v1beta4:\n%s", got)
	}
	spec.KubernetesVersion = "1.30.9"
	if got := KubeadmInitConfig(spec, "192.0.2.10"); strings.Count(got, "kubeadm.k8s.io/v1beta3") != 2 {
		t.Fatalf("1.30 config must use v1beta3:\n%s", got)
	}
}

func TestValidatePlanRejectsTwoControlPlanes(t *testing.T) {
	in := ProvisionDefaults()
	in.Name = "lab"
	in.ControlPlaneHostIDs = []string{"a", "b"}
	applyPlanDefaults(&in)
	err := validatePlanShape(in)
	if err == nil || !strings.Contains(err.Error(), "exactly 1 control plane") {
		t.Fatalf("err=%v", err)
	}
}

func TestValidatePlanAcceptsHA(t *testing.T) {
	in := ProvisionDefaults()
	in.Name = "lab"
	in.Topology = "ha"
	in.EndpointMode = "vip"
	in.ControlPlaneEndpoint = "192.0.2.40"
	in.ControlPlaneHostIDs = []string{"a", "b", "c"}
	applyPlanDefaults(&in)
	if err := validatePlanShape(in); err != nil {
		t.Fatal(err)
	}
}

func evaluateFacts(f hostFacts, role string, firstRun bool) ([]string, []string) {
	return preflightReport(f, role, firstRun, PlanSpec{}, nil).problems()
}

func TestEvaluateFacts(t *testing.T) {
	small := hostFacts{OS: "ubuntu", Arch: "x86_64", UID: 0, CPUs: 1, MemoryMB: 1024, Pkgs: "ok", DiskVarMB: 40960}
	if fatal, _ := evaluateFacts(small, "control-plane", true); len(fatal) == 0 {
		t.Fatal("a 1 CPU control plane should be rejected")
	}
	if fatal, _ := evaluateFacts(small, "worker", true); len(fatal) != 0 {
		t.Fatalf("small worker should only warn: %v", fatal)
	}
	used := hostFacts{OS: "debian", Arch: "aarch64", UID: 0, CPUs: 4, MemoryMB: 8192, Pkgs: "ok", KubeConfig: true, DiskVarMB: 40960}
	if fatal, _ := evaluateFacts(used, "worker", true); len(fatal) == 0 {
		t.Fatal("first run must refuse a host that already has Kubernetes config")
	}
	if fatal, _ := evaluateFacts(used, "worker", false); len(fatal) != 0 {
		t.Fatalf("retry should accept its own config: %v", fatal)
	}
	if fatal, _ := evaluateFacts(hostFacts{OS: "alpine", Arch: "x86_64", UID: 1000, CPUs: 4, MemoryMB: 8192, Pkgs: "fail", DiskVarMB: 40960}, "worker", true); len(fatal) != 3 {
		t.Fatalf("fatal=%v", fatal)
	}
}

func goodFacts(os string) hostFacts {
	return hostFacts{
		OS: os, OSVersion: "9.4", Arch: "x86_64", UID: 0, CPUs: 4, MemoryMB: 8192, Pkgs: "ok",
		DiskVarMB: 40960, TimeSync: "yes", Swap: "off", SELinux: "disabled", PkgMgr: "dnf",
	}
}

func hasMsg(msgs []string, sub string) bool {
	for _, m := range msgs {
		if strings.Contains(m, sub) {
			return true
		}
	}
	return false
}

func TestEvaluateFactsDiskPortsAndOS(t *testing.T) {
	ubuntu := goodFacts("ubuntu")
	ubuntu.OSVersion, ubuntu.PkgMgr = "24.04", "apt"
	if fatal, warn := evaluateFacts(ubuntu, "control-plane", true); len(fatal) != 0 || len(warn) != 0 {
		t.Fatalf("healthy host fatal=%v warn=%v", fatal, warn)
	}

	disk := ubuntu
	disk.DiskVarMB = 8000
	if fatal, _ := evaluateFacts(disk, "control-plane", true); !hasMsg(fatal, "/var/lib") {
		t.Fatalf("8 GB control plane should be fatal: %v", fatal)
	}
	if fatal, warn := evaluateFacts(disk, "worker", true); len(fatal) != 0 || !hasMsg(warn, "/var/lib") {
		t.Fatalf("8 GB worker should warn: fatal=%v warn=%v", fatal, warn)
	}
	disk.DiskVarMB = 15000
	if fatal, warn := evaluateFacts(disk, "control-plane", true); len(fatal) != 0 || !hasMsg(warn, "recommended") {
		t.Fatalf("15 GB control plane should warn: fatal=%v warn=%v", fatal, warn)
	}
	disk.DiskVarMB = 4000
	if fatal, _ := evaluateFacts(disk, "worker", true); !hasMsg(fatal, "/var/lib") {
		t.Fatalf("4 GB worker should be fatal: %v", fatal)
	}
	disk.DiskVarMB = -1
	if fatal, warn := evaluateFacts(disk, "worker", true); len(fatal) != 0 || !hasMsg(warn, "not checked") {
		t.Fatalf("unknown disk should warn: fatal=%v warn=%v", fatal, warn)
	}

	ports := ubuntu
	ports.PortsBusy = []string{"6443", "2379"}
	if fatal, _ := evaluateFacts(ports, "control-plane", true); !hasMsg(fatal, "6443,2379") {
		t.Fatalf("busy ports must be fatal on a first run: %v", fatal)
	}
	if fatal, warn := evaluateFacts(ports, "control-plane", false); len(fatal) != 0 || !hasMsg(warn, "6443,2379") {
		t.Fatalf("busy ports on a retry should warn: fatal=%v warn=%v", fatal, warn)
	}
	if fatal, warn := evaluateFacts(ports, "worker", true); len(fatal) != 0 || hasMsg(warn, "ports") {
		t.Fatalf("a worker only cares about 10250: fatal=%v warn=%v", fatal, warn)
	}
	ports.PortsBusy = []string{"10250"}
	if fatal, _ := evaluateFacts(ports, "worker", true); !hasMsg(fatal, "10250") {
		t.Fatalf("busy kubelet port must be fatal for a worker: %v", fatal)
	}

	rocky := goodFacts("rocky")
	if fatal, warn := evaluateFacts(rocky, "control-plane", true); len(fatal) != 0 || len(warn) != 0 {
		t.Fatalf("rocky should be accepted: fatal=%v warn=%v", fatal, warn)
	}
	rocky.SELinux = "enforcing"
	if fatal, warn := evaluateFacts(rocky, "worker", true); len(fatal) != 0 || !hasMsg(warn, "SELinux") {
		t.Fatalf("enforcing SELinux should warn: fatal=%v warn=%v", fatal, warn)
	}
	old := goodFacts("centos")
	old.OSVersion, old.PkgMgr = "7", "yum"
	if fatal, _ := evaluateFacts(old, "worker", true); !hasMsg(fatal, "8 or newer") {
		t.Fatalf("CentOS 7 should be refused: %v", fatal)
	}
	for _, id := range []string{"almalinux", "rhel", "ol", "centos"} {
		if fatal, _ := evaluateFacts(goodFacts(id), "worker", true); len(fatal) != 0 {
			t.Fatalf("%s should be accepted: %v", id, fatal)
		}
	}
	if fatal, _ := evaluateFacts(goodFacts("arch"), "worker", true); !hasMsg(fatal, "found arch") {
		t.Fatalf("unknown OS must be fatal: %v", fatal)
	}
	noDnf := goodFacts("rocky")
	noDnf.PkgMgr = "unknown"
	if fatal, _ := evaluateFacts(noDnf, "worker", true); !hasMsg(fatal, "dnf or yum") {
		t.Fatalf("missing dnf must be fatal: %v", fatal)
	}

	drift := ubuntu
	drift.TimeSync, drift.Swap = "no", "on"
	if fatal, warn := evaluateFacts(drift, "worker", true); len(fatal) != 0 || !hasMsg(warn, "NTP") || !hasMsg(warn, "swap") {
		t.Fatalf("time sync and swap should warn: fatal=%v warn=%v", fatal, warn)
	}
	mirror := ubuntu
	mirror.Pkgs, mirror.PkgsRepo = "fail", "mirrors.aliyun.com"
	if fatal, _ := evaluateFacts(mirror, "worker", true); !hasMsg(fatal, "mirrors.aliyun.com") {
		t.Fatalf("unreachable mirror should name the mirror: %v", fatal)
	}
}

func TestEvaluateParseFactsNewKeys(t *testing.T) {
	f, err := parseFacts("os=rocky\nos_version=9.4\npkg_mgr=dnf\ndisk_var_mb=12345\ntime_sync=no\nswap=on\nselinux=enforcing\nports_busy=6443,10250\npkgs=ok\npkgs_repo=mirrors.aliyun.com\n")
	if err != nil {
		t.Fatal(err)
	}
	if f.PkgMgr != "dnf" || f.DiskVarMB != 12345 || f.TimeSync != "no" || f.Swap != "on" || f.SELinux != "enforcing" ||
		strings.Join(f.PortsBusy, ",") != "6443,10250" || f.PkgsRepo != "mirrors.aliyun.com" {
		t.Fatalf("facts=%+v", f)
	}
	f, err = parseFacts("os=ubuntu\nports_busy=unknown\ndisk_var_mb=\n")
	if err != nil {
		t.Fatal(err)
	}
	if !f.PortsUnknown || len(f.PortsBusy) != 0 || f.DiskVarMB != -1 || f.DNSLoopback != "" {
		t.Fatalf("facts=%+v", f)
	}
	f, err = parseFacts("os=ubuntu\nos_version=24.04\narch=x86_64\nuid=0\ncpus=4\nmem_mb=8192\npkg_mgr=apt\npkgs=ok\ndns_loopback=127.0.0.11\n")
	if err != nil || f.DNSLoopback != "127.0.0.11" {
		t.Fatalf("facts=%+v err=%v", f, err)
	}
	if _, warn := evaluateFacts(f, "worker", true); !strings.Contains(strings.Join(warn, ";"), "loopback nameserver 127.0.0.11") {
		t.Fatalf("warn=%v", warn)
	}
}

func TestEvaluateVersionFacts(t *testing.T) {
	f, err := parseFacts("os=ubuntu\ncgroup=v1\npkgs_version=ok\n")
	if err != nil || f.Cgroup != "v1" || f.PkgsVersion != "ok" {
		t.Fatalf("facts=%+v err=%v", f, err)
	}
	for _, tc := range []struct {
		version     string
		fatal, warn int
	}{{"", 0, 1}, {"1.34.13", 0, 1}, {"1.35.0", 1, 0}, {"v1.36.7", 1, 0}} {
		fatal, warn := evaluateVersionFacts(f, tc.version)
		if len(fatal) != tc.fatal || len(warn) != tc.warn {
			t.Fatalf("%q: fatal=%v warn=%v", tc.version, fatal, warn)
		}
	}
	for _, cg := range []string{"v2", "unknown", ""} {
		if fatal, warn := evaluateVersionFacts(hostFacts{Cgroup: cg}, "1.35.0"); len(fatal)+len(warn) != 0 {
			t.Fatalf("cgroup %q: fatal=%v warn=%v", cg, fatal, warn)
		}
	}
	missing := hostFacts{Cgroup: "v2", PkgsVersion: "missing", PkgsRepo: "mirrors.example.com"}
	if fatal, _ := evaluateVersionFacts(missing, "v1.34.99"); len(fatal) != 1 ||
		!strings.Contains(fatal[0], "1.34.99 is not in the package repository mirrors.example.com") {
		t.Fatalf("fatal=%v", fatal)
	}
	if fatal, _ := evaluateVersionFacts(missing, ""); len(fatal) != 0 {
		t.Fatalf("a standalone host check has no version to look up: %v", fatal)
	}
	for _, state := range []string{"ok", "unknown", ""} {
		if fatal, _ := evaluateVersionFacts(hostFacts{PkgsVersion: state}, "1.34.13"); len(fatal) != 0 {
			t.Fatalf("pkgs_version %q: fatal=%v", state, fatal)
		}
	}
	out, err := exec.Command("bash", "-c", CgroupScript()).CombinedOutput()
	if got := string(out); err != nil || (got != "cgroup=v1\n" && got != "cgroup=v2\n" && got != "cgroup=unknown\n") {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

// Prepare must stop when swap survives swapoff -a; kubelet would otherwise crash-loop and
// kubeadm init would fail minutes later with an unrelated timeout.
func TestNodePrepStopsWhenSwapStaysOn(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}
	script := NodePrepScript(singleSpec())
	start := strings.Index(script, "swapoff -a || true")
	end := strings.Index(script[start:], "\nfi\n")
	if start < 0 || end < 0 {
		t.Fatal("swap check missing from the prepare script")
	}
	snippet := script[start : start+end+4]
	dir := t.TempDir()
	run := func(swaps string) (string, error) {
		_ = os.WriteFile(filepath.Join(dir, "swaps"), []byte(swaps), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "fstab"), []byte(""), 0o644)
		body := strings.NewReplacer("swapoff -a || true", "true", "/proc/swaps", filepath.Join(dir, "swaps"),
			"/etc/fstab", filepath.Join(dir, "fstab")).Replace(snippet)
		out, err := exec.Command(bash, "-c", body).CombinedOutput()
		return string(out), err
	}
	header := "Filename\tType\tSize\tUsed\tPriority\n"
	if out, err := run(header); err != nil {
		t.Fatalf("no swap: %v %s", err, out)
	}
	out, err := run(header + "/swapfile file 4194304 0 -2\n/dev/zram0 partition 1024 0 100\n")
	if err == nil || !strings.Contains(out, "cilikube: swap is still on after swapoff -a (/swapfile,/dev/zram0)") {
		t.Fatalf("err=%v out=%s", err, out)
	}
}

// The facts script looks the plan's version up in the deb or rpm index of the repository it
// found, and reports unknown rather than missing when the index cannot be read.
func TestHostFactsScriptChecksVersionInRepo(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}
	spec := singleSpec()
	spec.KubernetesVersion = "1.34.13"
	script := HostFactsScript(spec)
	start := strings.Index(script, "pkgs_version=unknown")
	end := strings.Index(script, `echo "pkgs_version=$pkgs_version"`)
	if start < 0 || end < start {
		t.Fatal("version check missing from the facts script")
	}
	snippet := script[start : end+len(`echo "pkgs_version=$pkgs_version"`)]
	run := func(pkgMgr string, files map[string][]byte, version string) string {
		t.Helper()
		dir := t.TempDir()
		for name, body := range files {
			_ = os.WriteFile(filepath.Join(dir, name), body, 0o644)
		}
		stub := `curl() { local u="${@: -1}" f; f="` + dir + `/${u##*/}"; [ -f "$f" ] || return 22; case " $* " in *" -o "*) ;; *) cat "$f" ;; esac; }` + "\n"
		body := stub + "pkg_mgr=" + pkgMgr + "\n" + strings.Replace(snippet, "V='1.34.13'", "V='"+version+"'", 1)
		out, err := exec.Command(bash, "-c", body).CombinedOutput()
		if err != nil {
			t.Fatalf("%v %s", err, out)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return lines[len(lines)-1]
	}
	deb := map[string][]byte{
		"Release.key": []byte("key"),
		"Packages":    []byte("Package: kubectl\nVersion: 1.34.99-1.1\n\nPackage: kubeadm\nVersion: 1.34.13-1.1\n"),
	}
	if got := run("apt", deb, "1.34.13"); got != "pkgs_version=ok" {
		t.Fatalf("deb listed: %q", got)
	}
	if got := run("apt", deb, "1.34.99"); got != "pkgs_version=missing" {
		t.Fatalf("kubectl at this version must not count as kubeadm: %q", got)
	}
	if got := run("apt", deb, "1.34.1"); got != "pkgs_version=missing" {
		t.Fatalf("deb prefix of a listed version: %q", got)
	}
	if got := run("apt", map[string][]byte{"Release.key": []byte("key")}, "1.34.13"); got != "pkgs_version=unknown" {
		t.Fatalf("deb without an index: %q", got)
	}
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte(`<package><name>kubeadm</name><version epoch="0" ver="1.34.13" rel="150500.1.1"/></package>`))
	_ = zw.Close()
	rpm := map[string][]byte{
		"repomd.xml.key":     []byte("key"),
		"repomd.xml":         []byte(`<data type="primary"><location href="repodata/abc-primary.xml.gz"/></data>`),
		"abc-primary.xml.gz": gz.Bytes(),
	}
	if got := run("dnf", rpm, "1.34.13"); got != "pkgs_version=ok" {
		t.Fatalf("rpm listed: %q", got)
	}
	if got := run("dnf", rpm, "1.34.12"); got != "pkgs_version=missing" {
		t.Fatalf("rpm unlisted: %q", got)
	}
	rpm["abc-primary.xml.gz"] = []byte("not gzip")
	if got := run("dnf", rpm, "1.34.13"); got != "pkgs_version=unknown" {
		t.Fatalf("rpm with a broken index: %q", got)
	}
}

// The facts script must skip the systemd-resolved stub (kubeadm points kubelet at the real
// upstream file) and report any other loopback nameserver.
func TestHostFactsScriptDetectsLoopbackDNS(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}
	script := HostFactsScript(singleSpec())
	start := strings.Index(script, "resolv=/etc/resolv.conf")
	end := strings.Index(script, "if command -v ss")
	if start < 0 || end < start {
		t.Fatal("dns check missing from the facts script")
	}
	snippet := script[start:end]
	dir := t.TempDir()
	run := func(resolv, upstream string) string {
		t.Helper()
		_ = os.WriteFile(filepath.Join(dir, "resolv.conf"), []byte(resolv), 0o644)
		up := filepath.Join(dir, "upstream.conf")
		_ = os.Remove(up)
		if upstream != "" {
			_ = os.WriteFile(up, []byte(upstream), 0o644)
		}
		body := strings.ReplaceAll(snippet, "/etc/resolv.conf", filepath.Join(dir, "resolv.conf"))
		body = strings.ReplaceAll(body, "/run/systemd/resolve/resolv.conf", up)
		out, err := exec.Command(bash, "-c", body).CombinedOutput()
		if err != nil {
			t.Fatalf("%v %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if got := run("nameserver 127.0.0.53\n", "nameserver 10.0.0.2\n"); got != "dns_servers=10.0.0.2\ndns_loopback=" {
		t.Fatalf("resolved stub: %q", got)
	}
	if got := run("nameserver 127.0.0.53\n", ""); got != "dns_servers=127.0.0.53\ndns_loopback=127.0.0.53" {
		t.Fatalf("stub without upstream file: %q", got)
	}
	if got := run("# local cache\nnameserver 127.0.0.1\nnameserver 8.8.8.8\n", ""); got != "dns_servers=127.0.0.1,8.8.8.8\ndns_loopback=127.0.0.1" {
		t.Fatalf("dnsmasq: %q", got)
	}
	if got := run("nameserver 192.168.1.1\n", ""); got != "dns_servers=192.168.1.1\ndns_loopback=" {
		t.Fatalf("upstream: %q", got)
	}
}

func proxySpec() PlanSpec {
	spec := singleSpec()
	spec.HTTPProxy = "http://proxy.example:3128"
	spec.HTTPSProxy = "http://proxy.example:3128"
	spec.NoProxy = "10.0.0.0/8"
	spec.PackageMirror = "https://mirrors.aliyun.com/kubernetes-new"
	spec.AptMirror = "mirrors.aliyun.com"
	spec.NoProxy = mergeNoProxy(spec, []string{"192.0.2.10"})
	return spec
}

func TestPrepScriptProxyAndMirror(t *testing.T) {
	prep := NodePrepScript(proxySpec())
	for _, want := range []string{
		"export https_proxy='http://proxy.example:3128'",
		"/etc/systemd/system/containerd.service.d/http-proxy.conf",
		`Environment="HTTPS_PROXY=http://proxy.example:3128"`,
		`Environment="NO_PROXY=10.0.0.0/8,`,
		"# managed by cilikube",
		"https://mirrors.aliyun.com/kubernetes-new/core:/stable:/v1.32/deb/",
		"https://mirrors.aliyun.com/kubernetes-new/core/stable/v1.32/deb/",
		"https://mirrors.aliyun.com/kubernetes-new/core/stable/v1.32/rpm/",
		"gpgkey=${K8S_REPO}repodata/repomd.xml.key",
		"exclude=kubelet kubeadm kubectl cri-tools kubernetes-cni",
		"--disableexcludes=kubernetes kubelet-1.32.2 kubeadm-1.32.2 kubectl-1.32.2",
		"https://mirrors.aliyun.com/docker-ce/linux/centos/docker-ce.repo",
		"setenforce 0",
		"SELINUX=permissive",
		"http://mirrors.aliyun.com#g",
		`cp "$f" "$f.bak"`,
		"firewall-cmd --permanent --add-port",
		"ufw allow",
		"'kubeadm=1.32.2-*'",
		"SystemdCgroup = true",
	} {
		if !strings.Contains(prep, want) {
			t.Fatalf("prep script missing %s", want)
		}
	}
	for _, banned := range []string{"pkgs.k8s.io", "/etc/environment", "download.docker.com"} {
		if strings.Contains(prep, banned) {
			t.Fatalf("prep script should not contain %s", banned)
		}
	}
	if strings.Index(prep, "http-proxy.conf <<") > strings.Index(prep, "systemctl restart containerd") {
		t.Fatal("the proxy drop-in must be written before containerd restarts")
	}

	plain := NodePrepScript(singleSpec())
	for _, want := range []string{"https://pkgs.k8s.io/core:/stable:/v1.32/rpm/", "download.docker.com", "rm -f " + containerdProxyConf} {
		if !strings.Contains(plain, want) {
			t.Fatalf("default prep script missing %s", want)
		}
	}
	for _, banned := range []string{"Environment=", "export http", "core/stable", "point apt at"} {
		if strings.Contains(plain, banned) {
			t.Fatalf("default prep script should not contain %s", banned)
		}
	}

	cilium := proxySpec()
	cilium.CNI = "cilium"
	script := CNIScript(cilium)
	if !strings.Contains(script, "env http_proxy='http://proxy.example:3128'") || strings.Contains(script, "export http") {
		t.Fatal("cilium download should use the proxy for curl only")
	}
}

func TestPrepFactsScriptUsesMirrorAndPorts(t *testing.T) {
	spec := proxySpec()
	spec.APIPort = 7443
	facts := HostFactsScript(spec)
	for _, want := range []string{
		"for p in 7443 2379 2380 10250 10257 10259; do",
		"ss -ltnH",
		"export https_proxy='http://proxy.example:3128'",
		"https://mirrors.aliyun.com/kubernetes-new/core/stable/v1.32/rpm/",
		"https://mirrors.aliyun.com/kubernetes-new/core/stable/v1.32/deb/",
		"repodata/repomd.xml.key",
		"pkgs_repo=mirrors.aliyun.com",
		"timedatectl show -p NTPSynchronized --value",
		"df -Pm",
		"getenforce",
	} {
		if !strings.Contains(facts, want) {
			t.Fatalf("facts script missing %s", want)
		}
	}
	if !strings.Contains(HostFactsScript(singleSpec()), "pkgs_repo=pkgs.k8s.io") {
		t.Fatal("default facts script should probe pkgs.k8s.io")
	}
}

func TestProxyNoProxyAutoAppend(t *testing.T) {
	spec := singleSpec()
	spec.ControlPlaneEndpoint = "192.0.2.40"
	if got := mergeNoProxy(spec, []string{"192.0.2.10"}); got != "" {
		t.Fatalf("no proxy means no_proxy stays as entered: %q", got)
	}
	spec.HTTPSProxy = "http://proxy.example:3128"
	spec.NoProxy = "corp.example,10.0.0.0/8"
	got := mergeNoProxy(spec, []string{"192.0.2.10", "192.0.2.11", "192.0.2.10"})
	want := "corp.example,10.0.0.0/8,192.168.0.0/16,10.96.0.0/12,192.0.2.10,192.0.2.11,192.0.2.40,localhost,127.0.0.1,.svc,.cluster.local"
	if got != want {
		t.Fatalf("no_proxy=%q\nwant      %q", got, want)
	}

	db := openProvisionDB(t)
	svc := newTestProvision(t, db, newFakeCluster())
	cp, err := svc.CreateHost(HostInput{Name: "cp", Address: "192.0.2.10", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := svc.CreatePlan(PlanInput{
		Name: "proxied", ControlPlaneHostIDs: []string{cp.ID}, HTTPProxy: " http://proxy.example:3128 ",
		NoProxy: "corp.example", PackageMirror: "https://mirrors.aliyun.com/kubernetes-new/", AptMirror: "https://mirrors.aliyun.com/",
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.HTTPProxy != "http://proxy.example:3128" || plan.NoProxy != "corp.example" ||
		plan.PackageMirror != "https://mirrors.aliyun.com/kubernetes-new" || plan.AptMirror != "mirrors.aliyun.com" {
		t.Fatalf("plan=%+v", plan)
	}
	var row store.ProvisionPlan
	if err := db.First(&row, "id = ?", plan.ID).Error; err != nil {
		t.Fatal(err)
	}
	h, err := svc.loadHost(cp.ID)
	if err != nil {
		t.Fatal(err)
	}
	resolved := specForHosts(&row, []loadedHost{h})
	if !strings.HasPrefix(resolved.NoProxy, "corp.example,192.168.0.0/16,10.96.0.0/12,192.0.2.10,localhost") {
		t.Fatalf("resolved no_proxy=%q", resolved.NoProxy)
	}
	for _, bad := range []PlanInput{
		{Name: "b1", ControlPlaneHostIDs: []string{cp.ID}, HTTPProxy: "proxy.example:3128"},
		{Name: "b2", ControlPlaneHostIDs: []string{cp.ID}, HTTPSProxy: "http://proxy.example:3128/$(id)"},
		{Name: "b3", ControlPlaneHostIDs: []string{cp.ID}, PackageMirror: "ftp://mirror.example"},
		{Name: "b4", ControlPlaneHostIDs: []string{cp.ID}, AptMirror: "mirrors.aliyun.com/ubuntu"},
		{Name: "b5", ControlPlaneHostIDs: []string{cp.ID}, HTTPProxy: "http://p:1", NoProxy: "a'b"},
	} {
		if _, err := svc.CreatePlan(bad); err == nil {
			t.Fatalf("plan %s should be rejected", bad.Name)
		}
	}
}

type concurrency struct {
	mu     sync.Mutex
	active int
	peak   int
}

type countingSession struct {
	scriptedSession
	c *concurrency
}

func (s countingSession) Run(ctx context.Context, cmd, stdin string, w io.Writer) error {
	s.c.mu.Lock()
	s.c.active++
	if s.c.active > s.c.peak {
		s.c.peak = s.c.active
	}
	s.c.mu.Unlock()
	defer func() {
		s.c.mu.Lock()
		s.c.active--
		s.c.mu.Unlock()
	}()
	time.Sleep(30 * time.Millisecond)
	return s.scriptedSession.Run(ctx, cmd, stdin, w)
}

func TestParallelCapLimitsSessions(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	svc.parallelCap = 2
	c := &concurrency{}
	svc.dial = func(address string, _ int, _, _, _, _ string) (remoteSession, string, error) {
		return countingSession{scriptedSession: scriptedSession{address: address, node: node}, c: c}, "SHA256:test", nil
	}
	plan := createTestPlan(t, svc, 5)
	if err := svc.Start(plan.ID, "check"); err != nil {
		t.Fatal(err)
	}
	detail := waitPlan(t, svc, plan.ID)
	if detail.Status != "checked" || len(detail.Steps) != 6 {
		t.Fatalf("status=%s steps=%d log=%s", detail.Status, len(detail.Steps), detail.Log)
	}
	c.mu.Lock()
	peak := c.peak
	c.mu.Unlock()
	if peak > 2 || peak < 2 {
		t.Fatalf("peak concurrent sessions=%d, want 2", peak)
	}
	if maxParallelHosts != 10 {
		t.Fatalf("default cap=%d", maxParallelHosts)
	}
}

func TestCheckModeThenFreshRun(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	svc.importKubeconfig = func(string, string) (string, error) { return "cluster-1", nil }
	plan := createTestPlan(t, svc, 1)

	node.failOnce("os_version=")
	if err := svc.Start(plan.ID, "check"); err != nil {
		t.Fatal(err)
	}
	failed := waitPlan(t, svc, plan.ID)
	if failed.Status != "failed" || failed.Attempt != 0 {
		t.Fatalf("status=%s attempt=%d", failed.Status, failed.Attempt)
	}
	hosts, err := svc.ListHosts()
	if err != nil {
		t.Fatal(err)
	}
	var failures int
	for _, host := range hosts {
		if host.CheckStatus == "fail" && host.SSHConnected != nil && *host.SSHConnected && host.CheckedAt != nil {
			failures++
		}
	}
	if failures != 1 {
		t.Fatalf("expected one connected host with a failed preflight, got %d", failures)
	}
	if err := svc.StartUninstall(plan.ID, true); err == nil {
		t.Fatal("a failed check installed nothing and must not uninstall")
	}

	if err := svc.Start(plan.ID, "check"); err != nil {
		t.Fatal(err)
	}
	checked := waitPlan(t, svc, plan.ID)
	if checked.Status != "checked" || checked.Attempt != 0 || len(checked.Steps) != 2 {
		t.Fatalf("status=%s attempt=%d steps=%d log=%s", checked.Status, checked.Attempt, len(checked.Steps), checked.Log)
	}
	for _, step := range checked.Steps {
		if reportItem(t, step.CheckReport, "disk").Status != "pass" || step.CheckReport.Role == "" {
			t.Fatalf("missing role-specific step report: %+v", step.CheckReport)
		}
		if step.Phase != "preflight" || step.Status != "succeeded" {
			t.Fatalf("step %s phase=%s status=%s", step.Key, step.Phase, step.Status)
		}
	}
	if node.count("install containerd") != 0 || len(checked.ControlPlaneIDs) != 1 || len(checked.WorkerIDs) != 1 {
		t.Fatal("a check must not prepare hosts or change topology")
	}

	if err := svc.Start(plan.ID, "resume"); err != nil {
		t.Fatal(err)
	}
	done := waitPlan(t, svc, plan.ID)
	if done.Status != "succeeded" || done.Attempt != 1 || len(done.Steps) != 9 {
		t.Fatalf("status=%s attempt=%d steps=%d log=%s", done.Status, done.Attempt, len(done.Steps), done.Log)
	}
	if strings.Contains(done.Log, "resuming") {
		t.Fatal("resume from checked should run as a fresh deploy")
	}
	if err := svc.Start(plan.ID, "check"); err == nil || !strings.Contains(err.Error(), "succeeded") {
		t.Fatalf("check after install err=%v", err)
	}
}

func TestUpdateHostClearsFingerprint(t *testing.T) {
	db := openProvisionDB(t)
	svc := newTestProvision(t, db, newFakeCluster())
	h, err := svc.CreateHost(HostInput{Name: "cp", Address: "192.0.2.10", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateHost(HostInput{Name: "other", Address: "192.0.2.20", User: "root", AuthKind: "password", Secret: "s3cret"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := db.Model(&store.ProvisionHost{}).Where("id = ?", h.ID).Updates(map[string]any{
		"host_key_fingerprint": "SHA256:abc", "check_status": "ok", "check_message": "fine", "checked_at": now,
	}).Error; err != nil {
		t.Fatal(err)
	}

	view, err := svc.UpdateHost(h.ID, HostInput{Name: "cp-renamed", Address: "192.0.2.10", User: "root", AuthKind: "password"})
	if err != nil {
		t.Fatal(err)
	}
	if view.Name != "cp-renamed" || view.HostKeyFingerprint != "SHA256:abc" || view.CheckStatus != "ok" || view.SSHConnected == nil || !*view.SSHConnected {
		t.Fatalf("rename should keep the host key: %+v", view)
	}
	if loaded, err := svc.loadHost(h.ID); err != nil || loaded.secret != "s3cret" {
		t.Fatalf("empty secret must keep the old one: %v", err)
	}

	view, err = svc.UpdateHost(h.ID, HostInput{Name: "cp-renamed", Address: "192.0.2.15", User: "root", AuthKind: "password"})
	if err != nil {
		t.Fatal(err)
	}
	if view.HostKeyFingerprint != "" || view.CheckStatus != "" || view.CheckMessage != "" || view.CheckedAt != nil || view.SSHConnected != nil {
		t.Fatalf("address change must clear host key and check: %+v", view)
	}

	if _, err := svc.UpdateHost(h.ID, HostInput{Name: "other", Address: "192.0.2.15", User: "root"}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("duplicate name err=%v", err)
	}
	if _, err := svc.UpdateHost(h.ID, HostInput{Name: "cp-renamed", Address: "192.0.2.15", User: "root", AuthKind: "key"}); err == nil || !strings.Contains(err.Error(), "secret") {
		t.Fatalf("auth kind change without secret err=%v", err)
	}
	if _, err := svc.UpdateHost(h.ID, HostInput{Name: "cp-renamed", Address: "192.0.2.15", User: "root", Secret: "n3w"}); err != nil {
		t.Fatal(err)
	}
	if loaded, _ := svc.loadHost(h.ID); loaded.secret != "n3w" {
		t.Fatalf("secret=%q", loaded.secret)
	}

	if err := db.Create(&store.ProvisionPlan{
		ID: "p-run", Name: "running", ClusterName: "k", KubernetesVersion: "1.32.2", Topology: "single",
		EndpointMode: "node", APIPort: 6443, CNI: "calico", Runtime: "containerd", PodCIDR: "192.168.0.0/16",
		ServiceCIDR: "10.96.0.0/12", ImageRepository: "registry.k8s.io", DNSDomain: "cluster.local", Status: "running",
		ControlPlaneIDs: `["` + h.ID + `"]`,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateHost(h.ID, HostInput{Name: "cp-renamed", Address: "192.0.2.16", User: "root"}); err == nil || !strings.Contains(err.Error(), "running") {
		t.Fatalf("running plan err=%v", err)
	}
}

func TestUpdatePlanRefusesInstalledPlan(t *testing.T) {
	db := openProvisionDB(t)
	svc := newTestProvision(t, db, newFakeCluster())
	plan := createTestPlan(t, svc, 1)
	if _, err := svc.CreatePlan(PlanInput{Name: "taken", ControlPlaneHostIDs: plan.ControlPlaneIDs}); err != nil {
		t.Fatal(err)
	}
	edit := PlanInput{
		Name: "lab", ClusterName: "edited", ControlPlaneHostIDs: plan.ControlPlaneIDs, WorkerHostIDs: plan.WorkerIDs,
		HTTPSProxy: "http://proxy.example:3128", PackageMirror: "https://mirrors.aliyun.com/kubernetes-new",
	}
	updated, err := svc.UpdatePlan(plan.ID, edit)
	if err != nil {
		t.Fatal(err)
	}
	if updated.ClusterName != "edited" || updated.HTTPSProxy != "http://proxy.example:3128" || updated.Status != "draft" {
		t.Fatalf("updated=%+v", updated)
	}
	dup := edit
	dup.Name = "taken"
	if _, err := svc.UpdatePlan(plan.ID, dup); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("duplicate name err=%v", err)
	}
	bad := edit
	bad.ControlPlaneHostIDs = nil
	if _, err := svc.UpdatePlan(plan.ID, bad); err == nil {
		t.Fatal("validation must run on edit")
	}

	set := func(status string, attempt int) {
		t.Helper()
		if err := db.Model(&store.ProvisionPlan{}).Where("id = ?", plan.ID).Updates(map[string]any{
			"status": status, "attempt": attempt,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	set("checked", 0)
	db.Create(&store.ProvisionStep{PlanID: plan.ID, Seq: 1, Key: "preflight:x", Phase: "preflight", Status: "succeeded"})
	again, err := svc.UpdatePlan(plan.ID, edit)
	if err != nil {
		t.Fatal(err)
	}
	if again.Status != "draft" {
		t.Fatalf("an edited checked plan returns to draft: %s", again.Status)
	}
	if detail, _ := svc.GetPlan(plan.ID); len(detail.Steps) != 0 {
		t.Fatalf("edit should clear old steps: %d", len(detail.Steps))
	}
	set("failed", 0)
	if _, err := svc.UpdatePlan(plan.ID, edit); err != nil {
		t.Fatalf("a failed check is editable: %v", err)
	}
	for _, tc := range []struct {
		status  string
		attempt int
	}{{"succeeded", 1}, {"failed", 1}, {"canceled", 2}, {"uninstalled", 2}, {"running", 1}} {
		set(tc.status, tc.attempt)
		if _, err := svc.UpdatePlan(plan.ID, edit); err == nil {
			t.Fatalf("status %s attempt %d must not be editable", tc.status, tc.attempt)
		}
	}
}

func TestRootCommandUsesSudoForOtherUsers(t *testing.T) {
	cmd, stdin := rootCommand("ubuntu", "password", "pw", "echo hi\n")
	if !strings.HasPrefix(cmd, "sudo -S -p '' ") || !strings.HasPrefix(stdin, "pw\n") {
		t.Fatalf("cmd=%q stdin=%q", cmd, stdin)
	}
	if script, ok := decodeRootScript(stdin); !ok || script != "echo hi\n" {
		t.Fatalf("script=%q ok=%v", script, ok)
	}
	cmd, stdin = rootCommand("ubuntu", "key", "", "true")
	if !strings.HasPrefix(cmd, "sudo -n ") || strings.Contains(stdin, "pw") {
		t.Fatalf("cmd=%q", cmd)
	}
	cmd, _ = rootCommand("root", "password", "pw", "true")
	if strings.Contains(cmd, "sudo") {
		t.Fatalf("root should not use sudo: %q", cmd)
	}
}

// The script travels on stdin, so its size is not bound by the exec argument limit, and a
// password that sudo did not read must be dropped rather than run.
func TestRootCommandRunsLargeScriptFromStdin(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}
	payload := strings.Repeat("x", 600*1024)
	script := "set -e\nP='" + payload + "'\necho len=${#P}\nif read -r line; then echo leaked=$line; fi\necho done\n"
	for _, user := range []string{"root", "ubuntu"} {
		cmd, stdin := rootCommand(user, "password", "hunter2", script)
		cmd = strings.TrimPrefix(cmd, "sudo -S -p '' ")
		c := exec.Command(bash, "-c", cmd)
		c.Stdin = strings.NewReader(stdin)
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", user, err, trimText(string(out), 300))
		}
		got := string(out)
		if got != "len=614400\ndone\n" {
			t.Fatalf("%s: output %q", user, trimText(got, 300))
		}
	}
}

// A new kubelet recreates the static pods, so a control plane waits for its API server before
// the next node is drained. Workers have no admin.conf and must not wait.
func TestUpgradeKubeletWaitsForAPIOnControlPlane(t *testing.T) {
	if cp := UpgradeKubeletScript(singleSpec(), true); !strings.Contains(cp, "wait_api 10") || !strings.Contains(cp, "auth can-i list pods") {
		t.Fatal("control plane kubelet upgrade must wait for the API server")
	}
	if wk := UpgradeKubeletScript(singleSpec(), false); strings.Contains(wk, "wait_api") || strings.Contains(wk, "admin.conf") {
		t.Fatal("worker kubelet upgrade must not use admin.conf")
	}
}

func TestStepFailureUsesScriptReason(t *testing.T) {
	exit := errors.New("Process exited with status 1")
	out := "nodes ready 0/2\ncilikube: system pods are failing, nodes will not become Ready:\n  kube-system/kube-proxy-x CrashLoopBackOff\n"
	if got := stepFailure(exit, out); got != "system pods are failing, nodes will not become Ready: kube-system/kube-proxy-x CrashLoopBackOff (process exited with status 1)" {
		t.Fatalf("got %q", got)
	}
	if got := stepFailure(exit, "E: Unable to locate package kubeadm\n\n"); got != "E: Unable to locate package kubeadm (process exited with status 1)" {
		t.Fatalf("got %q", got)
	}
	if got := stepFailure(exit, ""); got != exit.Error() {
		t.Fatalf("got %q", got)
	}
	other := errors.New("ssh root@h:22: dial tcp: timeout")
	if got := stepFailure(other, "cilikube: x\n"); got != other.Error() {
		t.Fatalf("got %q", got)
	}
}

func TestRedactSecrets(t *testing.T) {
	got := redactSecrets("kubeadm join 1.2.3.4:6443 --token abc.def --discovery-token-ca-cert-hash sha256:11 --certificate-key ffff")
	if strings.Contains(got, "abc.def") || strings.Contains(got, "ffff") || !strings.Contains(got, "sha256:11") {
		t.Fatalf("got=%q", got)
	}
}

func TestSensitiveCaptureDoesNotEchoPartialOutputInError(t *testing.T) {
	db := openProvisionDB(t)
	svc := newTestProvision(t, db, newFakeCluster())
	host, err := svc.CreateHost(HostInput{Name: "cp", Address: "192.0.2.10", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	svc.dial = func(string, int, string, string, string, string) (remoteSession, string, error) {
		return failingOutputSession{output: "client-certificate-data: TOP-SECRET\n"}, "SHA256:test", nil
	}
	loaded, err := svc.loadHost(host.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.captureRootSensitive(context.Background(), loaded, "cat /etc/kubernetes/admin.conf\n")
	if err == nil || strings.Contains(err.Error(), "TOP-SECRET") {
		t.Fatalf("err=%v", err)
	}
}

func TestProvisionRunTracksEveryStep(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	var imported string
	svc.importKubeconfig = func(name, kubeconfig string) (string, error) {
		imported = name + "\n" + kubeconfig
		return "cluster-1", nil
	}
	plan := createTestPlan(t, svc, 1)
	if err := svc.Start(plan.ID, ""); err != nil {
		t.Fatal(err)
	}
	detail := waitPlan(t, svc, plan.ID)
	if detail.Status != "succeeded" {
		t.Fatalf("status=%s log=%s", detail.Status, detail.Log)
	}
	if len(detail.Steps) != 9 || detail.Progress.Done != 9 {
		t.Fatalf("steps=%d done=%d", len(detail.Steps), detail.Progress.Done)
	}
	for _, step := range detail.Steps {
		if step.StartedAt == nil || step.FinishedAt == nil {
			t.Fatalf("step %s has no timing", step.Key)
		}
	}
	if !strings.HasPrefix(imported, "lab\n") || !strings.Contains(imported, "server: https://192.0.2.10:6443") {
		t.Fatalf("imported=%q", imported)
	}
	if detail.ClusterID != "cluster-1" {
		t.Fatalf("cluster id=%q", detail.ClusterID)
	}
	if node.count("kubeadm init --config") != 1 || node.count("kubeadm join as worker") != 1 {
		t.Fatalf("init=%d join=%d", node.count("kubeadm init --config"), node.count("kubeadm join as worker"))
	}
	hosts, _ := svc.ListHosts()
	for _, h := range hosts {
		if item := reportItem(t, h.CheckReport, "inodes"); item.Value != "4096" || item.Status != "pass" {
			t.Fatalf("host report missing measured inodes: %+v", item)
		}
		if h.CPUs != 4 || h.CheckStatus != "ok" || h.SSHConnected == nil || !*h.SSHConnected || h.HostKeyFingerprint != "SHA256:test" {
			t.Fatalf("host facts not stored: %+v", h)
		}
	}
}

func TestProvisionResumeSkipsFinishedSteps(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	node.failOnce("apply calico")
	svc := newTestProvision(t, db, node)
	svc.importKubeconfig = func(string, string) (string, error) { return "cluster-1", nil }
	plan := createTestPlan(t, svc, 1)
	if err := svc.Start(plan.ID, ""); err != nil {
		t.Fatal(err)
	}
	first := waitPlan(t, svc, plan.ID)
	if first.Status != "failed" || first.Progress.StepKey != "network" {
		t.Fatalf("status=%s progress=%+v", first.Status, first.Progress)
	}
	if err := svc.Start(plan.ID, "resume"); err != nil {
		t.Fatal(err)
	}
	second := waitPlan(t, svc, plan.ID)
	if second.Status != "succeeded" || second.Attempt != 2 {
		t.Fatalf("status=%s attempt=%d log=%s", second.Status, second.Attempt, second.Log)
	}
	if n := node.count("kubeadm init --config"); n != 1 {
		t.Fatalf("resume reran kubeadm init %d times", n)
	}
	if n := node.count("install containerd"); n != 2 {
		t.Fatalf("resume reran node prep: %d", n)
	}
}

func TestProvisionCancelStopsTheRun(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	node.block = "install containerd"
	svc := newTestProvision(t, db, node)
	plan := createTestPlan(t, svc, 0)
	if err := svc.Start(plan.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.Start(plan.ID, ""); err == nil {
		t.Fatal("a second start must be refused while running")
	}
	deadline := time.Now().Add(3 * time.Second)
	for node.count("install containerd") == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if err := svc.Cancel(plan.ID); err != nil {
		t.Fatal(err)
	}
	detail := waitPlan(t, svc, plan.ID)
	if detail.Status != "canceled" {
		t.Fatalf("status=%s", detail.Status)
	}
	if err := svc.Cancel(plan.ID); err == nil {
		t.Fatal("cancel after finish should fail")
	}
}

func TestProvisionRejectsRedeployOfInstalledCluster(t *testing.T) {
	db := openProvisionDB(t)
	svc := newTestProvision(t, db, newFakeCluster())
	plan := createTestPlan(t, svc, 0)
	if err := db.Model(&store.ProvisionPlan{}).Where("id = ?", plan.ID).
		Updates(map[string]any{"status": "succeeded", "attempt": 1, "cluster_id": "cluster-1"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.Start(plan.ID, "fresh"); err == nil || !strings.Contains(err.Error(), "uninstall") {
		t.Fatalf("redeploy err=%v", err)
	}
	if err := svc.Start(plan.ID, "bogus"); err == nil || !strings.Contains(err.Error(), "run mode") {
		t.Fatalf("mode err=%v", err)
	}
}

func TestProvisionRecoversStepPanic(t *testing.T) {
	db := openProvisionDB(t)
	svc := newTestProvision(t, db, newFakeCluster())
	plan := createTestPlan(t, svc, 0)
	svc.dial = func(string, int, string, string, string, string) (remoteSession, string, error) {
		panic("dial exploded")
	}
	if err := svc.Start(plan.ID, "check"); err != nil {
		t.Fatal(err)
	}
	detail := waitPlan(t, svc, plan.ID)
	if detail.Status != "failed" || len(detail.Steps) != 1 || detail.Steps[0].Status != "failed" ||
		!strings.Contains(detail.Steps[0].Message, "internal panic") {
		t.Fatalf("detail=%+v", detail)
	}
}

func TestRecoverInterruptedMarksRunsFailed(t *testing.T) {
	db := openProvisionDB(t)
	db.Create(&store.ProvisionPlan{ID: "p1", Name: "p1", ClusterName: "k", KubernetesVersion: "1.32.2", Topology: "single",
		EndpointMode: "node", APIPort: 6443, CNI: "calico", Runtime: "containerd", PodCIDR: "192.168.0.0/16",
		ServiceCIDR: "10.96.0.0/12", ImageRepository: "registry.k8s.io", DNSDomain: "cluster.local", Status: "running"})
	db.Create(&store.ProvisionStep{PlanID: "p1", Seq: 1, Key: "init", Phase: "init", Status: "running"})
	svc := NewProvisionService(db, "k", nil)
	detail, err := svc.GetPlan("p1")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Status != "failed" || detail.Steps[0].Status != "failed" || !strings.Contains(detail.Log, "interrupted") {
		t.Fatalf("detail=%+v", detail)
	}
}

func TestDeleteHostRefusesHostsInPlans(t *testing.T) {
	db := openProvisionDB(t)
	svc := newTestProvision(t, db, newFakeCluster())
	plan := createTestPlan(t, svc, 0)
	if err := svc.DeleteHost(plan.ControlPlaneIDs[0]); err == nil || !strings.Contains(err.Error(), "plan lab") {
		t.Fatalf("err=%v", err)
	}
}

func TestDeletePlanRefusesTrackedBackupFiles(t *testing.T) {
	db := openProvisionDB(t)
	svc := newTestProvision(t, db, newFakeCluster())
	plan := createTestPlan(t, svc, 0)
	if err := db.Create(&store.ProvisionBackup{
		ID: "b1", PlanID: plan.ID, Name: "etcd-20261130-153000", HostID: plan.ControlPlaneIDs[0],
		RemotePath: "/var/lib/cilikube/backups/etcd-20261130-153000.db", Status: "succeeded",
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.DeletePlan(plan.ID); err == nil || !strings.Contains(err.Error(), "delete its backups") {
		t.Fatalf("err=%v", err)
	}
}

func TestDualRoleScriptTargetsOnlyLocalControlPlane(t *testing.T) {
	spec := singleSpec()
	if controlPlaneWorkerScript(spec) != "" {
		t.Fatal("control-plane-only node must retain kubeadm's scheduling taint")
	}
	spec.AllowSchedule = true
	// Run the generated commands against a shell stub, including an unrelated taint.
	cmd := exec.Command("bash", "-c", scriptHeader+`hostname() { echo CP-1; }
kubectl() {
  case "$*" in
    "get node cp-1 -o "*) printf '%s' "node-role.kubernetes.io/control-plane keep-me" ;;
    *) echo "$*" ;;
  esac
}
`+controlPlaneWorkerScript(spec))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got := string(out); got != "==> enable the worker role on cp-1\ntaint node cp-1 node-role.kubernetes.io/control-plane:NoSchedule-\nlabel node cp-1 node-role.kubernetes.io/worker= --overwrite\n" {
		t.Fatalf("unexpected role commands: %s", got)
	}
}

func TestProvisionMixedControlPlaneRoles(t *testing.T) {
	node := newFakeCluster()
	svc := newTestProvision(t, openProvisionDB(t), node)
	svc.importKubeconfig = func(string, string) (string, error) { return "cluster-id", nil }
	plan, cps, worker := createHAPlan(t, svc)
	in := PlanInput{Name: plan.Name, Topology: "ha", EndpointMode: "external", ControlPlaneEndpoint: plan.ControlPlaneEndpoint,
		ControlPlaneHostIDs: cps, WorkerHostIDs: []string{worker}}
	for _, invalid := range [][]string{{worker}, {cps[0], cps[0]}} {
		in.DualRoleHostIDs = invalid
		if _, err := svc.UpdatePlan(plan.ID, in); err == nil {
			t.Fatalf("accepted invalid dual roles: %v", invalid)
		}
	}
	in.DualRoleHostIDs = []string{cps[0], cps[2]}
	if _, err := svc.UpdatePlan(plan.ID, in); err != nil {
		t.Fatal(err)
	}
	if err := svc.Start(plan.ID, ""); err != nil {
		t.Fatal(err)
	}
	detail := waitPlan(t, svc, plan.ID)
	if detail.Status != "succeeded" || !slices.Equal(detail.DualRoleHostIDs, in.DualRoleHostIDs) {
		t.Fatalf("mixed-role install: status=%s roles=%v", detail.Status, detail.DualRoleHostIDs)
	}
	if got := node.addresses("node-role.kubernetes.io/worker= --overwrite"); !slices.Equal(got, []string{"192.0.2.10", "192.0.2.12"}) {
		t.Fatalf("unexpected dual-role nodes: %v", got)
	}
	if got := node.addresses("kubeadm join as worker"); !slices.Equal(got, []string{"192.0.2.21"}) {
		t.Fatalf("unexpected worker joins: %v", got)
	}
}

func TestAllowScheduleDefaultsForSingleNode(t *testing.T) {
	db := openProvisionDB(t)
	svc := newTestProvision(t, db, newFakeCluster())
	plan := createTestPlan(t, svc, 0)
	if !plan.AllowSchedule || !slices.Equal(plan.ControlPlaneIDs, plan.DualRoleHostIDs) || len(plan.WorkerIDs) != 0 {
		t.Fatal("single node with no workers should allow scheduling")
	}
	off := false
	kept, err := svc.CreatePlan(PlanInput{
		Name: "pinned", ControlPlaneHostIDs: plan.ControlPlaneIDs, AllowSchedule: &off,
	})
	if err != nil {
		t.Fatal(err)
	}
	if kept.AllowSchedule || len(kept.DualRoleHostIDs) != 0 {
		t.Fatal("explicit false must be kept")
	}
	wk, err := svc.CreateHost(HostInput{Name: "wk", Address: "192.0.2.11", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	withWorker, err := svc.CreatePlan(PlanInput{
		Name: "with-worker", ControlPlaneHostIDs: plan.ControlPlaneIDs, WorkerHostIDs: []string{wk.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if withWorker.AllowSchedule {
		t.Fatal("workers present should not auto-allow scheduling")
	}
	_, err = svc.CreatePlan(PlanInput{
		Name: "badimg", ControlPlaneHostIDs: plan.ControlPlaneIDs, KubeVIPImage: "not an image",
	})
	if err == nil || !strings.Contains(err.Error(), "kube-vip") {
		t.Fatalf("err=%v", err)
	}
}

func TestHAKubeVIPImageOverride(t *testing.T) {
	spec := singleSpec()
	spec.Topology, spec.EndpointMode, spec.ControlPlaneEndpoint = "ha", "vip", "192.0.2.40"
	script := InitScript(spec, "192.0.2.10")
	if !strings.Contains(script, "image: docker.io/plndr/kube-vip:v0.8.9") {
		t.Fatal("default kube-vip image missing")
	}
	spec.KubeVIPImage = "registry.example.com/kube-vip:v1"
	script = InitScript(spec, "192.0.2.10")
	if !strings.Contains(script, "image: registry.example.com/kube-vip:v1") || strings.Contains(script, "plndr/kube-vip") {
		t.Fatal("kube-vip image override was not applied")
	}
}

func TestCNIScriptEmbedsManifests(t *testing.T) {
	spec := singleSpec()
	calico := CNIScript(spec)
	if strings.Contains(calico, "github.com") || strings.Contains(calico, "curl ") {
		t.Fatal("calico must not be downloaded")
	}
	if !strings.Contains(calico, "==> apply calico") || !strings.Contains(calico, "s#192.168.0.0/16#192.168.0.0/16#") {
		t.Fatal("calico script missing embedded apply")
	}
	raw := decodeEmbeddedManifest(t, calico)
	if !strings.Contains(raw, "calico-node") || !strings.Contains(raw, "CALICO_IPV4POOL_CIDR") {
		t.Fatal("embedded calico manifest missing")
	}
	spec.CNI = "flannel"
	spec.PodCIDR = "10.20.0.0/16"
	flannel := CNIScript(spec)
	if strings.Contains(flannel, "github.com") {
		t.Fatal("flannel must not be downloaded")
	}
	if !strings.Contains(flannel, "==> apply flannel") || !strings.Contains(flannel, "s#10.244.0.0/16#10.20.0.0/16#") {
		t.Fatal("flannel script missing embedded apply")
	}
	raw = decodeEmbeddedManifest(t, flannel)
	if !strings.Contains(raw, "10.244.0.0/16") || !strings.Contains(raw, "kube-flannel") {
		t.Fatal("embedded flannel manifest missing")
	}
	spec.CNI = "cilium"
	cilium := CNIScript(spec)
	github := "https://github.com/cilium/cilium-cli/releases/download/v" + ciliumCLIVersion
	if !strings.Contains(cilium, github) || !strings.Contains(cilium, "https://ghproxy.net/${cilium_url}") {
		t.Fatal("cilium CLI should try GitHub and then ghproxy")
	}
}

func TestHAControlPlaneJoinResetsHalfFinishedNode(t *testing.T) {
	spec := singleSpec()
	spec.Topology, spec.EndpointMode, spec.ControlPlaneEndpoint = "ha", "external", "192.0.2.40"
	script := ControlPlaneJoinScript(spec, "kubeadm join 192.0.2.40:6443 --token abcdef.0123456789abcdef --discovery-token-ca-cert-hash sha256:aa",
		"abcdef0123456789abcdef0123456789", "192.0.2.11")
	if !strings.Contains(script, "kubeadm reset -f") || !strings.Contains(script, "warning:") {
		t.Fatal("half-finished join should reset and warn")
	}
	if strings.Contains(script, "exit 1") {
		t.Fatal("half-finished join should continue instead of failing")
	}
}

func TestCheckHostKey(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	fp := ssh.FingerprintSHA256(key)
	got, err := checkHostKey("", key)
	if err != nil || got != fp {
		t.Fatalf("tofu fp=%q err=%v", got, err)
	}
	if _, err := checkHostKey(fp, key); err != nil {
		t.Fatal(err)
	}
	_, err = checkHostKey("SHA256:different", key)
	if err == nil || !strings.Contains(err.Error(), fp) || !strings.Contains(err.Error(), "SHA256:different") {
		t.Fatalf("err=%v", err)
	}
}

func TestProvisionHostConnectionAndReadiness(t *testing.T) {
	svc := newTestProvision(t, openProvisionDB(t), newFakeCluster())
	h, err := svc.CreateHost(HostInput{Name: "cp", Address: "192.0.2.10", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil || h.SSHConnected != nil {
		t.Fatalf("new host: %+v, %v", h, err)
	}
	for _, tc := range []struct {
		name      string
		connected bool
	}{
		{"login failure", false},
		{"command failure after login", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc.dial = func(string, int, string, string, string, string) (remoteSession, string, error) {
				if !tc.connected {
					return nil, "", errors.New("login failed")
				}
				return failingOutputSession{output: "sudo unavailable"}, "SHA256:test", nil
			}
			result, err := svc.CheckHost(context.Background(), h.ID)
			if err != nil || result.SSHConnected == nil || *result.SSHConnected != tc.connected || result.CheckStatus != "fail" || result.CheckedAt == nil {
				t.Fatalf("checked host: %+v, %v", result, err)
			}
		})
	}
	result, err := svc.UpdateHost(h.ID, HostInput{Name: h.Name, Address: h.Address, User: "ubuntu", AuthKind: "password"})
	if err != nil || result.SSHConnected != nil || result.CheckedAt != nil || result.CheckStatus != "" {
		t.Fatalf("changed login: %+v, %v", result, err)
	}
}

func TestPlanViewAlwaysIncludesNodeLists(t *testing.T) {
	for _, stored := range []string{"", "null", "[]"} {
		view := toPlanView(store.ProvisionPlan{ControlPlaneIDs: `["cp"]`, WorkerIDs: stored}, nil)
		if view.WorkerIDs == nil || len(view.WorkerIDs) != 0 || len(view.ControlPlaneIDs) != 1 {
			t.Fatalf("stored %q produced control planes %v, workers %#v", stored, view.ControlPlaneIDs, view.WorkerIDs)
		}
	}
}

func TestCheckHostRemembersHostKey(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	svc.dial = func(address string, port int, user, authKind, secret, expected string) (remoteSession, string, error) {
		if expected == "SHA256:other" {
			return nil, "SHA256:first", fmt.Errorf("host key mismatch: expected SHA256:other, got SHA256:first")
		}
		return scriptedSession{address: address, node: node}, "SHA256:first", nil
	}
	h, err := svc.CreateHost(HostInput{Name: "cp", Address: "192.0.2.10", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	view, err := svc.CheckHost(context.Background(), h.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.HostKeyFingerprint != "SHA256:first" {
		t.Fatalf("fingerprint=%q message=%s", view.HostKeyFingerprint, view.CheckMessage)
	}
	if err := db.Model(&store.ProvisionHost{}).Where("id = ?", h.ID).Update("host_key_fingerprint", "SHA256:other").Error; err != nil {
		t.Fatal(err)
	}
	view, err = svc.CheckHost(context.Background(), h.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(view.CheckMessage, "host key mismatch") || !strings.Contains(view.CheckMessage, "SHA256:other") || !strings.Contains(view.CheckMessage, "SHA256:first") {
		t.Fatalf("message=%q", view.CheckMessage)
	}
}

func TestForgetHostKey(t *testing.T) {
	db := openProvisionDB(t)
	svc := newTestProvision(t, db, newFakeCluster())
	h, err := svc.CreateHost(HostInput{Name: "cp", Address: "192.0.2.10", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&store.ProvisionHost{}).Where("id = ?", h.ID).Update("host_key_fingerprint", "SHA256:abc").Error; err != nil {
		t.Fatal(err)
	}
	plan := store.ProvisionPlan{
		ID: "p-run", Name: "running", ClusterName: "k", KubernetesVersion: "1.32.2", Topology: "single",
		EndpointMode: "node", APIPort: 6443, CNI: "calico", Runtime: "containerd", PodCIDR: "192.168.0.0/16",
		ServiceCIDR: "10.96.0.0/12", ImageRepository: "registry.k8s.io", DNSDomain: "cluster.local", Status: "running",
		ControlPlaneIDs: `["` + h.ID + `"]`,
	}
	if err := db.Create(&plan).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.ForgetHostKey(h.ID); err == nil || !strings.Contains(err.Error(), "running") {
		t.Fatalf("err=%v", err)
	}
	if _, err := svc.CheckHost(context.Background(), h.ID); err == nil || !strings.Contains(err.Error(), "running") {
		t.Fatalf("check during run err=%v", err)
	}
	if err := db.Model(&store.ProvisionPlan{}).Where("id = ?", plan.ID).Update("status", "failed").Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.ForgetHostKey(h.ID); err != nil {
		t.Fatal(err)
	}
	var row store.ProvisionHost
	if err := db.First(&row, "id = ?", h.ID).Error; err != nil {
		t.Fatal(err)
	}
	if row.HostKeyFingerprint != "" {
		t.Fatalf("fingerprint=%q", row.HostKeyFingerprint)
	}
}

func TestScaleMatchNodeName(t *testing.T) {
	wide := `NAME STATUS ROLES AGE VERSION INTERNAL-IP EXTERNAL-IP OS-IMAGE KERNEL-VERSION CONTAINER-RUNTIME
cp Ready control-plane 10m v1.32.2 192.0.2.10 <none> Ubuntu 24.04.1 LTS 6.8 containerd://1.7.22
worker-a Ready <none> 9m v1.32.2 192.0.2.11 <none> Ubuntu 24.04.1 LTS 6.8 containerd://1.7.22
`
	name, err := matchNodeName(wide, "worker-a", "192.0.2.99")
	if err != nil || name != "worker-a" {
		t.Fatalf("hostname match name=%q err=%v", name, err)
	}
	name, err = matchNodeName(wide, "missing", "192.0.2.11")
	if err != nil || name != "worker-a" {
		t.Fatalf("address match name=%q err=%v", name, err)
	}
	name, err = matchNodeName(wide, "", "192.0.2.11")
	if err != nil || name != "worker-a" {
		t.Fatalf("ip match name=%q err=%v", name, err)
	}
	if _, err := matchNodeName(wide, "nope", "192.0.2.50"); err == nil {
		t.Fatal("expected a missing node")
	}
}

func TestScaleRejectsInvalidRequests(t *testing.T) {
	db := openProvisionDB(t)
	svc := newTestProvision(t, db, newFakeCluster())
	plan := createTestPlan(t, svc, 1)
	if err := svc.StartScale(plan.ID, nil, nil); err == nil || !strings.Contains(err.Error(), "finished") {
		t.Fatalf("draft err=%v", err)
	}
	if err := db.Model(&store.ProvisionPlan{}).Where("id = ?", plan.ID).Updates(map[string]any{
		"status": "failed", "cluster_id": "",
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.StartScale(plan.ID, nil, []string{plan.WorkerIDs[0]}); err == nil {
		t.Fatal("failed install without a cluster must not scale")
	}
	if err := db.Model(&store.ProvisionPlan{}).Where("id = ?", plan.ID).Updates(map[string]any{
		"status": "succeeded", "cluster_id": "cluster-1",
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.StartScale(plan.ID, nil, nil); err == nil || !strings.Contains(err.Error(), "at least one") {
		t.Fatalf("empty err=%v", err)
	}
	if err := svc.StartScale(plan.ID, []string{plan.ControlPlaneIDs[0]}, nil); err == nil || !strings.Contains(err.Error(), "control plane") {
		t.Fatalf("add cp err=%v", err)
	}
	if err := svc.StartScale(plan.ID, nil, []string{plan.ControlPlaneIDs[0]}); err == nil || !strings.Contains(err.Error(), "control plane") {
		t.Fatalf("remove cp err=%v", err)
	}
	if err := svc.StartScale(plan.ID, []string{plan.WorkerIDs[0]}, nil); err == nil || !strings.Contains(err.Error(), "already a worker") {
		t.Fatalf("add worker err=%v", err)
	}
	if err := svc.StartScale(plan.ID, []string{plan.WorkerIDs[0]}, []string{plan.WorkerIDs[0]}); err == nil || !strings.Contains(err.Error(), "added and removed") {
		t.Fatalf("overlap err=%v", err)
	}
	if err := db.Model(&store.ProvisionPlan{}).Where("id = ?", plan.ID).Update("status", "uninstalled").Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.StartScale(plan.ID, nil, []string{plan.WorkerIDs[0]}); err == nil || !strings.Contains(err.Error(), "finished install") {
		t.Fatalf("uninstalled plan with a retained cluster id must not scale: %v", err)
	}
}

func TestScaleAddsWorkerUpdatesWorkerIDs(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	svc.importKubeconfig = func(string, string) (string, error) { return "cluster-1", nil }
	plan := createTestPlan(t, svc, 0)
	if err := svc.Start(plan.ID, ""); err != nil {
		t.Fatal(err)
	}
	if done := waitPlan(t, svc, plan.ID); done.Status != "succeeded" {
		t.Fatalf("install status=%s log=%s", done.Status, done.Log)
	}
	first, err := svc.CreateHost(HostInput{Name: "wk-a", Address: "192.0.2.12", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.CreateHost(HostInput{Name: "wk-b", Address: "192.0.2.13", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.StartScale(plan.ID, []string{first.ID, second.ID}, nil); err != nil {
		t.Fatal(err)
	}
	scaled := waitPlan(t, svc, plan.ID)
	if scaled.Status != "succeeded" || scaled.Attempt != 2 {
		t.Fatalf("status=%s attempt=%d log=%s", scaled.Status, scaled.Attempt, scaled.Log)
	}
	if strings.Join(scaled.WorkerIDs, ",") != first.ID+","+second.ID {
		t.Fatalf("workers=%v", scaled.WorkerIDs)
	}
	if node.count("kubeadm join as worker") != 2 {
		t.Fatalf("joins=%d", node.count("kubeadm join as worker"))
	}
	if node.count("WANT=3") != 1 {
		t.Fatalf("verify count=%d", node.count("WANT=3"))
	}
	var keys []string
	for _, step := range scaled.Steps {
		keys = append(keys, step.Key)
		if step.Status != "succeeded" {
			t.Fatalf("step %s status=%s", step.Key, step.Status)
		}
	}
	if strings.Join(keys, ",") != strings.Join([]string{
		"preflight:" + first.ID, "preflight:" + second.ID,
		"prepare:" + first.ID, "prepare:" + second.ID,
		"join-worker:" + first.ID, "join-worker:" + second.ID,
		"verify",
	}, ",") {
		t.Fatalf("steps=%v", keys)
	}
}

func TestScaleJoinFailureLeavesWorkerIDs(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	svc.importKubeconfig = func(string, string) (string, error) { return "cluster-1", nil }
	plan := createTestPlan(t, svc, 0)
	if err := svc.Start(plan.ID, ""); err != nil {
		t.Fatal(err)
	}
	if done := waitPlan(t, svc, plan.ID); done.Status != "succeeded" {
		t.Fatalf("install status=%s log=%s", done.Status, done.Log)
	}
	extra, err := svc.CreateHost(HostInput{Name: "wk-new", Address: "192.0.2.12", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	node.failOnce("kubeadm join as worker")
	if err := svc.StartScale(plan.ID, []string{extra.ID}, nil); err != nil {
		t.Fatal(err)
	}
	failed := waitPlan(t, svc, plan.ID)
	if failed.Status != "failed" || len(failed.WorkerIDs) != 0 {
		t.Fatalf("status=%s workers=%v log=%s", failed.Status, failed.WorkerIDs, failed.Log)
	}
}

func TestScaleRemovesWorker(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	svc.importKubeconfig = func(string, string) (string, error) { return "cluster-1", nil }
	plan := createTestPlan(t, svc, 2)
	if err := svc.Start(plan.ID, ""); err != nil {
		t.Fatal(err)
	}
	if done := waitPlan(t, svc, plan.ID); done.Status != "succeeded" {
		t.Fatalf("install status=%s log=%s", done.Status, done.Log)
	}
	removeID := plan.WorkerIDs[0]
	keepID := plan.WorkerIDs[1]
	if err := svc.StartScale(plan.ID, nil, []string{removeID}); err != nil {
		t.Fatal(err)
	}
	scaled := waitPlan(t, svc, plan.ID)
	if scaled.Status != "succeeded" {
		t.Fatalf("status=%s log=%s", scaled.Status, scaled.Log)
	}
	if len(scaled.WorkerIDs) != 1 || scaled.WorkerIDs[0] != keepID {
		t.Fatalf("workers=%v keep=%s", scaled.WorkerIDs, keepID)
	}
	if node.count("kubectl drain") != 1 || node.count("NODE='node-192.0.2.11'") != 1 {
		t.Fatalf("drain=%d node=%d", node.count("kubectl drain"), node.count("NODE='node-192.0.2.11'"))
	}
	if addresses := node.addresses("cilikube: node reset"); len(addresses) != 1 || addresses[0] != "192.0.2.11" {
		t.Fatalf("reset addresses=%v", addresses)
	}
	if node.count("WANT=2") != 1 {
		t.Fatalf("verify count=%d", node.count("WANT=2"))
	}
	if err := svc.DeleteHost(keepID); err == nil {
		t.Fatal("remaining worker must stay in the plan")
	}
	if err := svc.DeleteHost(removeID); err != nil {
		t.Fatalf("removed worker should be free to delete: %v", err)
	}
}

func TestScaleRemoveFailureKeepsWorker(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	svc.importKubeconfig = func(string, string) (string, error) { return "cluster-1", nil }
	plan := createTestPlan(t, svc, 1)
	if err := svc.Start(plan.ID, ""); err != nil {
		t.Fatal(err)
	}
	if done := waitPlan(t, svc, plan.ID); done.Status != "succeeded" {
		t.Fatalf("install status=%s log=%s", done.Status, done.Log)
	}
	node.failOnce("cilikube: node reset")
	if err := svc.StartScale(plan.ID, nil, []string{plan.WorkerIDs[0]}); err != nil {
		t.Fatal(err)
	}
	failed := waitPlan(t, svc, plan.ID)
	if failed.Status != "failed" || len(failed.WorkerIDs) != 1 || failed.WorkerIDs[0] != plan.WorkerIDs[0] {
		t.Fatalf("status=%s workers=%v log=%s", failed.Status, failed.WorkerIDs, failed.Log)
	}
	if failed.ClusterID != "cluster-1" {
		t.Fatalf("cluster id=%q", failed.ClusterID)
	}
	node.mu.Lock()
	node.wide = `NAME STATUS ROLES AGE VERSION INTERNAL-IP EXTERNAL-IP OS-IMAGE KERNEL-VERSION CONTAINER-RUNTIME
node-192.0.2.10 Ready control-plane 10m v1.32.2 192.0.2.10 <none> Ubuntu 6.8 containerd://1.7.22
`
	node.mu.Unlock()
	if err := svc.StartScale(plan.ID, nil, []string{plan.WorkerIDs[0]}); err != nil {
		t.Fatal(err)
	}
	retried := waitPlan(t, svc, plan.ID)
	if retried.Status != "succeeded" || len(retried.WorkerIDs) != 0 {
		t.Fatalf("retry status=%s workers=%v log=%s", retried.Status, retried.WorkerIDs, retried.Log)
	}
}

func TestUninstallResetsHostsAndClearsClusterID(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	svc.importKubeconfig = func(string, string) (string, error) { return "cluster-1", nil }
	var deleted []string
	svc.deleteCluster = func(id string) error {
		deleted = append(deleted, id)
		return nil
	}
	plan := createTestPlan(t, svc, 1)
	if err := svc.StartUninstall(plan.ID, true); err == nil || !strings.Contains(err.Error(), "draft") {
		t.Fatalf("draft err=%v", err)
	}
	if err := svc.Start(plan.ID, ""); err != nil {
		t.Fatal(err)
	}
	if done := waitPlan(t, svc, plan.ID); done.Status != "succeeded" || done.ClusterID != "cluster-1" {
		t.Fatalf("install status=%s cluster=%s log=%s", done.Status, done.ClusterID, done.Log)
	}
	if err := svc.StartUninstall(plan.ID, true); err != nil {
		t.Fatal(err)
	}
	done := waitPlan(t, svc, plan.ID)
	if done.Status != "uninstalled" {
		t.Fatalf("status=%s log=%s", done.Status, done.Log)
	}
	if done.ClusterID != "" {
		t.Fatalf("cluster id=%q", done.ClusterID)
	}
	if strings.Join(deleted, ",") != "cluster-1" {
		t.Fatalf("deleted=%v", deleted)
	}
	resets := node.addresses("cilikube: node reset")
	if len(resets) != 2 || resets[0] != "192.0.2.11" || resets[1] != "192.0.2.10" {
		t.Fatalf("reset order=%v", resets)
	}
	if _, err := svc.GetPlan(plan.ID); err != nil {
		t.Fatal(err)
	}
	hosts, err := svc.ListHosts()
	if err != nil || len(hosts) != 2 {
		t.Fatalf("hosts=%v err=%v", hosts, err)
	}
	if err := svc.DeleteHost(plan.ControlPlaneIDs[0]); err == nil || !strings.Contains(err.Error(), "plan lab") {
		t.Fatalf("err=%v", err)
	}
	if err := svc.DeleteHost(plan.WorkerIDs[0]); err == nil {
		t.Fatal("uninstalled plan must still hold its hosts")
	}
}

func TestUninstallContinuesAfterResetFailure(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	svc.importKubeconfig = func(string, string) (string, error) { return "cluster-1", nil }
	deleted := false
	svc.deleteCluster = func(string) error {
		deleted = true
		return nil
	}
	plan := createTestPlan(t, svc, 1)
	if err := svc.Start(plan.ID, ""); err != nil {
		t.Fatal(err)
	}
	if done := waitPlan(t, svc, plan.ID); done.Status != "succeeded" {
		t.Fatalf("install status=%s log=%s", done.Status, done.Log)
	}
	node.failOnce("cilikube: node reset")
	if err := svc.StartUninstall(plan.ID, true); err != nil {
		t.Fatal(err)
	}
	done := waitPlan(t, svc, plan.ID)
	if done.Status != "failed" || done.ClusterID != "cluster-1" || deleted {
		t.Fatalf("status=%s cluster=%s deleted=%v log=%s", done.Status, done.ClusterID, deleted, done.Log)
	}
	if resets := node.addresses("cilikube: node reset"); len(resets) != 2 {
		t.Fatalf("resets=%v", resets)
	}
}

func TestUninstallCanKeepImportedCluster(t *testing.T) {
	db := openProvisionDB(t)
	node := newFakeCluster()
	svc := newTestProvision(t, db, node)
	svc.importKubeconfig = func(string, string) (string, error) { return "cluster-1", nil }
	var deleted []string
	svc.deleteCluster = func(id string) error {
		deleted = append(deleted, id)
		return nil
	}
	plan := createTestPlan(t, svc, 0)
	if err := svc.Start(plan.ID, ""); err != nil {
		t.Fatal(err)
	}
	if done := waitPlan(t, svc, plan.ID); done.Status != "succeeded" {
		t.Fatalf("install status=%s log=%s", done.Status, done.Log)
	}
	if err := svc.StartUninstall(plan.ID, false); err != nil {
		t.Fatal(err)
	}
	done := waitPlan(t, svc, plan.ID)
	if done.Status != "uninstalled" || done.ClusterID != "cluster-1" || len(deleted) != 0 {
		t.Fatalf("status=%s cluster=%s deleted=%v log=%s", done.Status, done.ClusterID, deleted, done.Log)
	}
}

func decodeEmbeddedManifest(t *testing.T, script string) string {
	t.Helper()
	const start = "<<'CILIKUBE_MANIFEST'\n"
	i := strings.Index(script, start)
	if i < 0 {
		t.Fatal("manifest payload missing")
	}
	rest := script[i+len(start):]
	j := strings.Index(rest, "\nCILIKUBE_MANIFEST\n")
	if j < 0 {
		t.Fatal("manifest payload not terminated")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rest[:j]))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// fakeCluster answers the scripts the runner sends and records every decoded script.
type fakeCluster struct {
	mu      sync.Mutex
	scripts []string
	fails   map[string]bool
	block   string
	// wide replaces the kubectl get nodes -o wide answer when set.
	wide string
	// replies answers any script containing the key with the value.
	replies map[string]string
	// pruned is reported by the next backup script as removed by retention.
	pruned []string
}

func newFakeCluster() *fakeCluster {
	return &fakeCluster{fails: map[string]bool{}, replies: map[string]string{}}
}

// index is the position of the first recorded script containing every marker, or -1.
func (f *fakeCluster) index(markers ...string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, s := range f.scripts {
		all := true
		for _, m := range markers {
			if !strings.Contains(s, m) {
				all = false
				break
			}
		}
		if all {
			return i
		}
	}
	return -1
}

func (f *fakeCluster) failOnce(marker string) {
	f.mu.Lock()
	f.fails[marker] = true
	f.mu.Unlock()
}

func (f *fakeCluster) count(marker string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, s := range f.scripts {
		if strings.Contains(s, marker) {
			n++
		}
	}
	return n
}

func (f *fakeCluster) addresses(marker string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, script := range f.scripts {
		if !strings.Contains(script, marker) {
			continue
		}
		out = append(out, strings.SplitN(script, "\n", 2)[0])
	}
	return out
}

func (f *fakeCluster) answer(ctx context.Context, address, script string) (string, error) {
	f.mu.Lock()
	f.scripts = append(f.scripts, address+"\n"+script)
	for marker := range f.fails {
		if strings.Contains(script, marker) {
			delete(f.fails, marker)
			f.mu.Unlock()
			return "boom\n", errors.New("exit status 1")
		}
	}
	block := f.block != "" && strings.Contains(script, f.block)
	wide := f.wide
	for marker, reply := range f.replies {
		if strings.Contains(script, marker) {
			f.mu.Unlock()
			return reply, nil
		}
	}
	pruned := f.pruned
	if strings.Contains(script, "cilikube-backup: path=") {
		f.pruned = nil
	}
	f.mu.Unlock()
	if block {
		<-ctx.Done()
		return "", ctx.Err()
	}
	switch {
	case wide != "" && strings.Contains(script, "kubectl get nodes -o wide") && !strings.Contains(script, "WANT="):
		return wide, nil
	case strings.Contains(script, "cilikube-backup: path="):
		m := backupNameRE.FindStringSubmatch(script)
		if m == nil {
			return "", errors.New("backup script has no NAME")
		}
		out := "Snapshot saved\ncilikube-backup: path=/var/lib/cilikube/backups/" + m[1] + ".db\n" +
			"cilikube-backup: sha256=" + strings.Repeat("ab", 32) + "\ncilikube-backup: size=4096\n"
		for _, p := range pruned {
			out += "cilikube-backup: pruned=" + p + "\n"
		}
		return out, nil
	case strings.Contains(script, `cat -- "$F"`):
		return "SNAPSHOT-BYTES", nil
	case strings.Contains(script, "os_version="):
		return "os=ubuntu\nos_version=24.04\narch=x86_64\nkernel=6.8\nhostname=node-" + address + "\ncpus=4\nmem_mb=8192\nuid=0\nkube_config=no\n" +
			"pkg_mgr=apt\ndisk_var_mb=40960\ntime_sync=yes\nswap=off\nselinux=absent\nports_busy=\npkgs=ok\npkgs_repo=pkgs.k8s.io\npkgs_version=ok\ncgroup=v2\ninodes_free=4096\ninit_system=systemd\nipv4_forward=1\nbridge_filter=1\ndns_servers=192.0.2.53\n", nil
	case strings.Contains(script, "init phase upload-certs"):
		return "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789\n", nil
	case strings.Contains(script, "print-join-command"):
		return "kubeadm join 192.0.2.10:6443 --token abcdef.0123456789abcdef --discovery-token-ca-cert-hash sha256:11\n", nil
	case strings.Contains(script, "cat /etc/kubernetes/admin.conf"):
		return "apiVersion: v1\nkind: Config\nclusters:\n- cluster:\n    server: https://10.0.0.5:6443\n", nil
	case strings.Contains(script, "kubectl get nodes -o wide") && !strings.Contains(script, "WANT="):
		return `NAME STATUS ROLES AGE VERSION INTERNAL-IP EXTERNAL-IP OS-IMAGE KERNEL-VERSION CONTAINER-RUNTIME
node-192.0.2.10 Ready control-plane 10m v1.32.2 192.0.2.10 <none> Ubuntu 6.8 containerd://1.7.22
node-192.0.2.11 Ready <none> 9m v1.32.2 192.0.2.11 <none> Ubuntu 6.8 containerd://1.7.22
node-192.0.2.12 Ready <none> 1m v1.32.2 192.0.2.12 <none> Ubuntu 6.8 containerd://1.7.22
node-192.0.2.21 Ready <none> 9m v1.32.2 192.0.2.21 <none> Ubuntu 6.8 containerd://1.7.22
`, nil
	default:
		return "ok\n", nil
	}
}

type scriptedSession struct {
	address string
	node    *fakeCluster
}

func (s scriptedSession) Run(ctx context.Context, cmd, stdin string, w io.Writer) error {
	script, ok := decodeRootScript(stdin)
	if !ok {
		script = cmd
	}
	out, err := s.node.answer(ctx, s.address, script)
	_, _ = io.WriteString(w, out)
	return err
}

func (scriptedSession) Close() error { return nil }

type failingOutputSession struct{ output string }

func (s failingOutputSession) Run(_ context.Context, _, _ string, w io.Writer) error {
	_, _ = io.WriteString(w, s.output)
	return errors.New("exit status 1")
}

func (failingOutputSession) Close() error { return nil }

func newTestProvision(t *testing.T, db *gorm.DB, node *fakeCluster) *ProvisionService {
	t.Helper()
	svc := NewProvisionService(db, "test-key", nil)
	svc.dial = func(address string, port int, user, authKind, secret, _ string) (remoteSession, string, error) {
		if secret != "s3cret" {
			t.Errorf("secret=%q", secret)
		}
		return scriptedSession{address: address, node: node}, "SHA256:test", nil
	}
	return svc
}

func createTestPlan(t *testing.T, svc *ProvisionService, workers int) *PlanView {
	t.Helper()
	cp, err := svc.CreateHost(HostInput{Name: "cp", Address: "192.0.2.10", User: "root", AuthKind: "password", Secret: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	var workerIDs []string
	for i := 0; i < workers; i++ {
		wk, err := svc.CreateHost(HostInput{Name: "wk" + string(rune('a'+i)), Address: "192.0.2." + string(rune('1'+i)) + "1", User: "root", AuthKind: "password", Secret: "s3cret"})
		if err != nil {
			t.Fatal(err)
		}
		workerIDs = append(workerIDs, wk.ID)
	}
	plan, err := svc.CreatePlan(PlanInput{Name: "lab", KubernetesVersion: "1.32.2", ControlPlaneHostIDs: []string{cp.ID}, WorkerHostIDs: workerIDs})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func waitPlan(t *testing.T, svc *ProvisionService, id string) *PlanDetail {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		detail, err := svc.GetPlan(id)
		if err != nil {
			t.Fatal(err)
		}
		svc.mu.Lock()
		idle := svc.runningID == ""
		svc.mu.Unlock()
		if detail.Status != "running" && idle {
			return detail
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("plan did not finish")
	return nil
}

func openProvisionDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "provision.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if err := db.AutoMigrate(&store.ProvisionHost{}, &store.ProvisionPlan{}, &store.ProvisionStep{}, &store.ProvisionBackup{}, &store.ProvisionSchedule{}, &store.UpgradeRollout{}, &store.RolloutEvent{}, &store.Cluster{}, &store.Environment{}); err != nil {
		t.Fatal(err)
	}
	return db
}
