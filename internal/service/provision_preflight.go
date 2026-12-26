package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

// A report is a snapshot from one SSH probe, with the criteria of that host's role and plan.
type PreflightReport struct {
	Role    string           `json:"role,omitempty"`
	Version string           `json:"version,omitempty"`
	Items   []PreflightCheck `json:"items"`
}

type PreflightCheck struct {
	Key      string `json:"key"`
	Status   string `json:"status"`
	Value    string `json:"value,omitempty"`
	Expected string `json:"expected,omitempty"`
	Message  string `json:"message,omitempty"`
}

func (r *PreflightReport) add(key, value, expected string) *PreflightCheck {
	status := "pass"
	if value == "" || value == "unknown" {
		status = "unknown"
	}
	r.Items = append(r.Items, PreflightCheck{Key: key, Status: status, Value: trimText(value, 512), Expected: expected})
	return &r.Items[len(r.Items)-1]
}

func (c *PreflightCheck) result(status, message string) {
	c.Status, c.Message = status, message
}

func (c *PreflightCheck) issues(fatal, warn []string) {
	if len(fatal) > 0 {
		c.result("fail", strings.Join(fatal, "; "))
	} else if len(warn) > 0 {
		c.result("warn", strings.Join(warn, "; "))
	}
}

func (r PreflightReport) problems() (fatal, warn []string) {
	for _, c := range r.Items {
		switch c.Status {
		case "fail":
			fatal = append(fatal, c.Message)
		case "warn":
			warn = append(warn, c.Message)
		case "unknown":
			if c.Message != "" {
				warn = append(warn, c.Message)
			}
		}
	}
	return
}

func (r PreflightReport) notice(warnings []string) string {
	missing := 0
	for _, item := range r.Items {
		if item.Status == "unknown" {
			missing++
		}
	}
	if missing > 0 {
		warnings = append(warnings, fmt.Sprintf("%d checks could not be verified", missing))
	}
	return strings.Join(warnings, "; ")
}

func (r PreflightReport) encoded() string {
	data, _ := json.Marshal(r)
	return string(data)
}

func decodePreflight(data string) *PreflightReport {
	var report PreflightReport
	if data == "" || json.Unmarshal([]byte(data), &report) != nil || len(report.Items) == 0 {
		return nil
	}
	return &report
}

func preflightReport(f hostFacts, role string, firstRun bool, spec PlanSpec, probeErr error) PreflightReport {
	r := PreflightReport{Role: role, Version: spec.KubernetesVersion}
	r.add("ssh", "connected", "")
	r.add("collect", "complete", "")
	r.platformChecks(f)
	r.capacityChecks(f, role)
	r.networkChecks(f, role, firstRun, spec)
	r.kubernetesChecks(f, role, firstRun, spec)
	if probeErr != nil {
		failed := 1 // SSH connected but the facts command or parser failed.
		var dialErr *sshConnectError
		if errors.As(probeErr, &dialErr) {
			failed = 0
		}
		for i := failed; i < len(r.Items); i++ {
			r.Items[i].Status, r.Items[i].Value, r.Items[i].Message = "skipped", "", ""
		}
		r.Items[failed].result("fail", trimText(redactSecrets(probeErr.Error()), 2000))
	}
	return r
}

func (r *PreflightReport) platformChecks(f hostFacts) {
	osCheck := r.add("os", strings.TrimSpace(f.OS+" "+f.OSVersion), "")
	deb := f.OS == "ubuntu" || f.OS == "debian"
	rpm := rpmOS[f.OS]
	if !deb && !rpm {
		osCheck.result("fail", fmt.Sprintf("needs Ubuntu, Debian, Rocky Linux, AlmaLinux, CentOS Stream, RHEL, or Oracle Linux, found %s %s", f.OS, f.OSVersion))
	} else if rpm && majorVersion(f.OSVersion) > 0 && majorVersion(f.OSVersion) < 8 {
		osCheck.result("fail", fmt.Sprintf("needs %s 8 or newer, found %s", f.OS, f.OSVersion))
	}
	pkg := r.add("package_manager", f.PkgMgr, "")
	if deb && f.PkgMgr != "" && f.PkgMgr != "apt" {
		pkg.result("fail", "apt-get is missing on this "+f.OS+" host")
	} else if rpm && f.PkgMgr != "" && f.PkgMgr != "dnf" && f.PkgMgr != "yum" {
		pkg.result("fail", "dnf or yum is missing on this "+f.OS+" host")
	}
	root := r.add("privilege", strconv.Itoa(f.UID), "UID 0")
	if f.UID != 0 {
		root.result("fail", "commands do not run as root; use root or a user with sudo")
		if f.UID < 0 {
			root.Value = ""
		}
	}
	arch := r.add("arch", f.Arch, "x86_64 / aarch64")
	if f.Arch != "x86_64" && f.Arch != "aarch64" {
		arch.result("fail", "unsupported architecture "+f.Arch)
	}
	host := r.add("hostname", f.Hostname, "")
	if f.Hostname != "" && len(validation.IsDNS1123Subdomain(strings.ToLower(f.Hostname))) > 0 {
		host.result("fail", "hostname must be a valid Kubernetes node name")
	}
	init := r.add("init_system", f.InitSystem, "systemd")
	if f.InitSystem != "" && f.InitSystem != "systemd" {
		init.result("fail", "containerd and kubelet require systemd as PID 1 for this installer")
	}

	clock := r.add("time_sync", f.TimeSync, "yes")
	if f.TimeSync == "no" {
		clock.result("warn", "the clock is not synchronized by NTP; certificates and etcd need accurate time")
	}
	swap := r.add("swap", f.Swap, "off")
	if f.Swap == "on" {
		swap.result("warn", "swap is on; prepare turns it off and comments it out of /etc/fstab")
	}
	se := r.add("selinux", f.SELinux, "")
	if rpm && f.SELinux == "enforcing" {
		se.result("warn", "SELinux is enforcing; prepare sets it to permissive")
	}

}

func (r *PreflightReport) capacityChecks(f hostFacts, role string) {
	cpu := r.add("cpu", strconv.Itoa(f.CPUs), "")
	if role != "worker" {
		cpu.Expected = "≥ 2 CPU"
		if f.CPUs < 2 {
			cpu.result("warn", "below the control plane minimum of 2 CPU; use it as a worker")
			if role == "control-plane" {
				cpu.result("fail", "a control plane needs at least 2 CPU")
			}
		}
	}
	mem := r.add("memory", fmt.Sprintf("%d MiB", f.MemoryMB), "≥ 1700 MiB")
	if role == "worker" {
		mem.Expected = "≥ 1024 MiB"
		if f.MemoryMB < 1024 {
			mem.result("warn", fmt.Sprintf("only %d MB memory; workloads may not fit", f.MemoryMB))
		}
	} else if f.MemoryMB < 1700 {
		mem.result("warn", "below the control plane minimum of 1700 MB memory; use it as a worker")
		if role == "control-plane" {
			mem.result("fail", "a control plane needs at least 1700 MB memory")
		}
	}
	minMB, recommended, label := diskRequirements(role)
	disk := r.add("disk", fmt.Sprintf("%d MiB", f.DiskVarMB), fmt.Sprintf("≥ %d MiB", minMB))
	switch {
	case f.DiskVarMB < 0:
		disk.Value = ""
		disk.result("unknown", "free space under /var/lib was not checked")
	case f.DiskVarMB < minMB:
		disk.result("fail", fmt.Sprintf("only %d MB free under /var/lib; a %s needs at least %d MB", f.DiskVarMB, label, minMB))
	case f.DiskVarMB < recommended:
		disk.result("warn", fmt.Sprintf("only %d MB free under /var/lib; %d MB or more is recommended for a %s", f.DiskVarMB, recommended, label))
	}
	inodes := r.add("inodes", "", "> 0")
	if f.InodesFree != nil {
		inodes.Value, inodes.Status = strconv.FormatInt(*f.InodesFree, 10), "pass"
		if *f.InodesFree == 0 {
			inodes.result("fail", "no free inodes under /var/lib; free inodes before installation")
		}
	}
}

func (r *PreflightReport) networkChecks(f hostFacts, role string, firstRun bool, spec PlanSpec) {
	for _, setting := range []struct{ key, value string }{{"ipv4_forward", f.IPv4Forward}, {"bridge_filter", f.BridgeFilter}} {
		check := r.add(setting.key, setting.value, "1")
		if setting.value == "0" {
			check.result("warn", "disabled; the preparation step enables this network setting")
		}
	}
	dns := r.add("dns", f.DNSServers, "")
	if f.DNSLoopback != "" {
		if dns.Value == "" {
			dns.Value = f.DNSLoopback
		}
		dns.result("warn", "resolv.conf uses the loopback nameserver "+f.DNSLoopback+"; CoreDNS on this host will detect a forwarding loop and crash, so point it at an upstream DNS server")
	}

	var busy, ports []string
	for _, p := range spec.controlPlanePorts() {
		if role != "worker" || p == 10250 {
			ports = append(ports, strconv.Itoa(p))
		}
	}
	for _, p := range f.PortsBusy {
		if role != "worker" || p == "10250" {
			busy = append(busy, p)
		}
	}
	port := r.add("ports", "free", strings.Join(ports, ", "))
	switch {
	case len(busy) > 0:
		port.Value = strings.Join(busy, ",")
		port.result("warn", "ports already in use: "+port.Value)
		if role != "" && firstRun && !f.KubeConfig {
			port.result("fail", port.Message+"; stop the service holding them or pick another host")
		}
	case f.PortsUnknown:
		port.Value = ""
		port.result("unknown", "ss was unavailable or failed, so busy ports were not checked")
	}
}

func (r *PreflightReport) kubernetesChecks(f hostFacts, role string, firstRun bool, spec PlanSpec) {
	config := r.add("existing_config", "absent", "")
	if f.KubeConfig {
		config.Value = "present"
		config.result("warn", "host already has /etc/kubernetes config")
		if firstRun && role != "" {
			config.result("fail", "host already has /etc/kubernetes config; use a clean node for the initial install")
		}
	} else if !f.ConfigChecked {
		config.Value = ""
		config.Status = "unknown"
	}

	if spec.Offline != nil {
		b := spec.Offline
		check := r.add("offline_bundle", strings.Join([]string{f.OS, f.OSVersion, f.Arch}, " "), strings.Join([]string{b.OS, b.OSVersion, b.Arch}, " "))
		space := r.add("offline_space", fmt.Sprintf("%d MiB", f.DiskVarMB), fmt.Sprintf("%d MiB", (2*b.Size+(1<<20)-1)>>20))
		if f.DiskVarMB < 0 {
			space.result("unknown", "free space unavailable")
		} else if int64(f.DiskVarMB)<<20 < 2*b.Size {
			space.result("fail", "insufficient space to stage and extract the offline bundle")
		}
		if !b.matchesHost(f) {
			check.result("fail", "host does not match offline bundle: expected "+check.Expected)
		}
	} else {
		repo := f.PkgsRepo
		if repo == "" {
			repo = spec.packageMirrorHost()
		}
		source := r.add("repository", f.Pkgs, repo)
		switch f.Pkgs {
		case "ok":
		case "fail":
			source.result("warn", "cannot reach "+repo+"; the install will fail on this host")
			if role != "" {
				source.result("fail", "cannot reach "+repo+"; check DNS, proxy, mirror, or firewall")
			}
		default:
			source.result("unknown", repo+" reachability was not checked")
		}
		version := r.add("package_version", f.PkgsVersion, spec.KubernetesVersion)
		version.issues(evaluateVersionFacts(hostFacts{PkgsRepo: repo, PkgsVersion: f.PkgsVersion}, spec.KubernetesVersion))
		if role == "" && version.Status == "fail" {
			version.Status = "warn"
		}
	}
	group := r.add("cgroup", f.Cgroup, "")
	target := spec.KubernetesVersion
	if role == "" {
		target = ""
	}
	group.issues(evaluateVersionFacts(hostFacts{Cgroup: f.Cgroup}, target))

}

func diskRequirements(role string) (minimum, recommended int, label string) {
	switch role {
	case "control-plane":
		return 10240, 20480, "control plane"
	case "worker":
		return 5120, 10240, "worker"
	default:
		return 5120, 20480, "node"
	}
}
