package service

import (
	"encoding/base64"
	"fmt"
	"net"
	"regexp"
	"strings"
)

const (
	backupDir  = "/var/lib/cilikube/backups"
	backupKeep = 10
	etcdTLS    = "ETCD_TLS=(--cacert /etc/kubernetes/pki/etcd/ca.crt --cert /etc/kubernetes/pki/etcd/server.crt " +
		"--key /etc/kubernetes/pki/etcd/server.key --endpoints https://127.0.0.1:2379)\n"
)

// pkgDetect sets PKG to apt, dnf, or yum, or exits on an unsupported OS.
const pkgDetect = `. /etc/os-release
case "${ID:-}" in
  ubuntu|debian) PKG=apt ;;
  rocky|almalinux|centos|rhel|ol)
    if command -v dnf >/dev/null 2>&1; then PKG=dnf; else PKG=yum; fi
    ;;
  *)
    echo "cilikube: unsupported OS ${ID:-unknown}" >&2
    exit 1
    ;;
esac
`

// k8sPackagesScript points the package manager at the repository for spec's minor version and
// installs pkgs pinned to spec's version. It runs in a subshell so the proxy only applies to the
// package downloads and not to later kubeadm or kubectl calls.
func k8sPackagesScript(spec PlanSpec, pkgs ...string) string {
	v := spec.bareVersion()
	names := strings.Join(pkgs, " ")
	aptArgs := make([]string, len(pkgs))
	rpmArgs := make([]string, len(pkgs))
	for i, p := range pkgs {
		aptArgs[i] = "'" + p + "=" + v + "-*'"
		rpmArgs[i] = p + "-" + v
	}
	var b strings.Builder
	b.WriteString("(\n")
	b.WriteString(spec.proxyExports())
	b.WriteString(pkgDetect)
	b.WriteString("if [ \"$PKG\" = apt ]; then\n")
	b.WriteString(aptK8sRepo(spec))
	fmt.Fprintf(&b, `  apt-get update -q
  apt-mark unhold %[1]s >/dev/null 2>&1 || true
  apt-get install -y -q %[2]s
  apt-mark hold %[1]s
else
`, names, strings.Join(aptArgs, " "))
	b.WriteString(rpmK8sRepo(spec))
	fmt.Fprintf(&b, "  $PKG install -y -q --disableexcludes=kubernetes %s\nfi\n)\n", strings.Join(rpmArgs, " "))
	return b.String()
}

// UpgradePlanScript installs the target kubeadm on the first control plane and runs
// kubeadm upgrade plan for the target version. spec.KubernetesVersion is the target.
func UpgradePlanScript(spec PlanSpec) string {
	var b strings.Builder
	b.WriteString(scriptHeader)
	b.WriteString("export KUBECONFIG=/etc/kubernetes/admin.conf\n")
	fmt.Fprintf(&b, "echo \"==> install kubeadm %s\"\n", spec.versionTag())
	b.WriteString(k8sPackagesScript(spec, "kubeadm"))
	fmt.Fprintf(&b, `echo "kubeadm $(kubeadm version -o short)"
echo "==> kubeadm upgrade plan %[1]s"
kubeadm upgrade plan %[1]s
echo "cilikube: upgrade plan checked"
`, spec.versionTag())
	return b.String()
}

// UpgradeKubeadmScript installs the target kubeadm and upgrades the node's control plane
// components or kubelet config. apply is true only on the first control plane.
func UpgradeKubeadmScript(spec PlanSpec, apply bool) string {
	var b strings.Builder
	b.WriteString(scriptHeader)
	fmt.Fprintf(&b, "echo \"==> install kubeadm %s\"\n", spec.versionTag())
	b.WriteString(k8sPackagesScript(spec, "kubeadm"))
	if apply {
		fmt.Fprintf(&b, `export KUBECONFIG=/etc/kubernetes/admin.conf
echo "==> kubeadm upgrade apply %[1]s"
kubeadm upgrade apply -y %[1]s
`, spec.versionTag())
	} else {
		b.WriteString("echo \"==> kubeadm upgrade node\"\nkubeadm upgrade node\n")
	}
	b.WriteString("echo \"cilikube: kubeadm upgrade finished\"\n")
	return b.String()
}

// waitAPIFunc defines wait_api N: it returns once the API server answers /readyz and admin may
// list pods N checks in a row (2s apart), and fails after 5 minutes. Right after an API server
// restart, requests are served before RBAC has synced and come back forbidden.
const waitAPIFunc = `wait_api() {
  local ok=0
  for _ in $(seq 1 150); do
    if kubectl get --raw=/readyz >/dev/null 2>&1 && [ "$(kubectl auth can-i list pods --all-namespaces 2>/dev/null)" = yes ]; then
      ok=$((ok + 1))
      if [ "$ok" -ge "$1" ]; then
        return 0
      fi
    else
      ok=0
    fi
    sleep 2
  done
  echo "cilikube: the API server is not ready" >&2
  return 1
}
`

// UpgradeKubeletScript installs the target kubelet and kubectl and restarts kubelet. On a
// control plane the new kubelet recreates every static pod, so it waits until the local API
// server has been ready for about 20 seconds before the next node is touched.
func UpgradeKubeletScript(spec PlanSpec, controlPlane bool) string {
	var b strings.Builder
	b.WriteString(scriptHeader)
	fmt.Fprintf(&b, "echo \"==> install kubelet kubectl %s\"\n", spec.versionTag())
	b.WriteString(k8sPackagesScript(spec, "kubelet", "kubectl"))
	fmt.Fprintf(&b, `echo "==> restart kubelet"
systemctl daemon-reload
systemctl restart kubelet
for i in $(seq 1 30); do
  if systemctl is-active --quiet kubelet; then break; fi
  sleep 2
done
if ! systemctl is-active --quiet kubelet; then
  journalctl -u kubelet -n 30 --no-pager || true
  echo "cilikube: kubelet is not running after the upgrade" >&2
  exit 1
fi
`)
	if controlPlane {
		b.WriteString("export KUBECONFIG=/etc/kubernetes/admin.conf\n" + waitAPIFunc + `echo "==> waiting for the control plane to settle"
wait_api 10
`)
	}
	fmt.Fprintf(&b, "echo \"cilikube: kubelet upgraded to %s\"\n", spec.versionTag())
	return b.String()
}

// CordonDrainScript cordons and drains one node from the first control plane. Unlike the scale
// drain it does not force-delete bare pods and keeps the Node object.
func CordonDrainScript(nodeName string) string {
	return scriptHeader + "export KUBECONFIG=/etc/kubernetes/admin.conf\n" + waitAPIFunc + fmt.Sprintf(`NODE=%s
wait_api 3
echo "==> cordon $NODE"
kubectl cordon "$NODE"
echo "==> drain $NODE"
kubectl drain "$NODE" --ignore-daemonsets --delete-emptydir-data --timeout=10m
echo "cilikube: node drained"
`, shellQuote(nodeName))
}

// UncordonScript lets pods schedule on the node again.
func UncordonScript(nodeName string) string {
	return scriptHeader + "export KUBECONFIG=/etc/kubernetes/admin.conf\n" + waitAPIFunc + fmt.Sprintf(`NODE=%s
wait_api 3
echo "==> uncordon $NODE"
kubectl uncordon "$NODE"
echo "cilikube: node uncordoned"
`, shellQuote(nodeName))
}

// EtcdBackupScript saves an etcd snapshot through the etcd static pod. The snapshot is written to
// the hostPath-mounted /var/lib/etcd inside the pod, then moved to backupDir on the host. The
// newest backupKeep snapshots are kept. Lines starting with "cilikube-backup:" are parsed by Go.
func EtcdBackupScript(etcdPod, name string) string {
	return scriptHeader + "export KUBECONFIG=/etc/kubernetes/admin.conf\n" + etcdTLS + fmt.Sprintf(`POD=%s
NAME=%s
DIR=%s
KEEP=%d
IN_POD=/var/lib/etcd/cilikube-snapshot.db
mkdir -p "$DIR"
chmod 700 "$DIR"
if [ -e "$DIR/$NAME.db" ]; then echo "snapshot already exists" >&2; exit 1; fi
rm -f "$IN_POD"
echo "==> etcd snapshot save in $POD"
kubectl -n kube-system exec "$POD" -- etcdctl "${ETCD_TLS[@]}" snapshot save "$IN_POD"
echo "==> snapshot status"
kubectl -n kube-system exec "$POD" -- etcdutl snapshot status "$IN_POD" -w table 2>/dev/null ||
  kubectl -n kube-system exec "$POD" -- etcdctl snapshot status "$IN_POD" -w table || true
mv -f "$IN_POD" "$DIR/$NAME.db"
chmod 600 "$DIR/$NAME.db"
SHA=$(sha256sum "$DIR/$NAME.db" | awk '{print $1}')
SIZE=$(stat -c %%s "$DIR/$NAME.db")
echo "cilikube-backup: path=$DIR/$NAME.db"
echo "cilikube-backup: sha256=$SHA"
echo "cilikube-backup: size=$SIZE"
echo "==> keep the newest $KEEP snapshots"
for old in $(ls -1 "$DIR" | grep -E '^etcd-[0-9]{8}-[0-9]{6}\.db$' | sort -r | tail -n +$((KEEP + 1)) || true); do
  rm -f "$DIR/$old"
  echo "cilikube-backup: pruned=$DIR/$old"
done
echo "cilikube: etcd snapshot saved"
`, shellQuote(etcdPod), shellQuote(name), backupDir, backupKeep)
}

// BackupFileScript prints one snapshot file to stdout for a download.
func BackupFileScript(path string) string {
	return fmt.Sprintf(`#!/bin/bash
set -euo pipefail
F=%s
if [ ! -f "$F" ]; then
  echo "cilikube: $F is missing on this host" >&2
  exit 1
fi
cat -- "$F"
`, shellQuote(path))
}

// BackupDeleteScript removes one snapshot file.
func BackupDeleteScript(path string) string {
	return scriptHeader + fmt.Sprintf(`F=%s
rm -f -- "$F"
echo "cilikube: removed $F"
`, shellQuote(path))
}

// EtcdRestoreScript restores a single control plane's etcd from a snapshot on the same host.
// It checks the checksum, stops the static pods by moving their manifests aside, moves the etcd
// data dir to /var/lib/etcd.before-restore-<ts>, runs etcdutl snapshot restore from the etcd image
// with ctr, then puts the manifests back and waits for the API server. A failure before the
// restored data is in place rolls back automatically; a later failure prints rollback commands.
func EtcdRestoreScript(snapshot, sha string, apiPort int, ts string) string {
	return fmt.Sprintf(`#!/bin/bash
set -euo pipefail
SNAP=%s
WANT_SHA=%s
TS=%s
API_PORT=%d
MAN=/etc/kubernetes/manifests
STOPPED=/etc/kubernetes/manifests.cilikube-stopped
DATA=/var/lib/etcd
BEFORE="/var/lib/etcd.before-restore-$TS"
STAGE=check
`, shellQuote(snapshot), shellQuote(sha), shellQuote(ts), apiPort) + `
restart_manifests() {
  if [ -d "$STOPPED" ]; then
    mkdir -p "$MAN"
    mv "$STOPPED"/*.yaml "$MAN"/ 2>/dev/null
    rmdir "$STOPPED" 2>/dev/null
  fi
}
rollback_help() {
  echo "cilikube: to roll back by hand on this host:" >&2
  echo "  1. if $STOPPED exists: mv $STOPPED/*.yaml $MAN/ && rmdir $STOPPED" >&2
  echo "  2. if $BEFORE exists: mkdir -p $STOPPED && mv $MAN/*.yaml $STOPPED/ (stops the pods), then rm -rf $DATA && mv $BEFORE $DATA, then move the manifests back as in step 1" >&2
  echo "  3. watch etcd and kube-apiserver come back with: crictl ps" >&2
}
on_exit() {
  rc=$?
  trap - EXIT
  if [ "$rc" -eq 0 ]; then
    return 0
  fi
  set +e
  case "$STAGE" in
    stopping)
      echo "cilikube: restore failed before etcd data changed; starting the control plane again" >&2
      restart_manifests
      ;;
    restoring)
      echo "cilikube: restore failed; putting the previous etcd data back" >&2
      if [ -d "$BEFORE" ]; then
        rm -rf "$DATA"
        mv "$BEFORE" "$DATA"
      fi
      restart_manifests
      ;;
    starting)
      echo "cilikube: the restored control plane did not come up; previous data is in $BEFORE" >&2
      ;;
  esac
  if [ "$STAGE" != check ]; then
    rollback_help
  fi
  exit "$rc"
}
trap on_exit EXIT
trap 'exit 130' HUP INT TERM

echo "==> verify snapshot $SNAP"
if [ ! -f "$SNAP" ]; then
  echo "cilikube: snapshot $SNAP is missing on this host" >&2
  exit 1
fi
GOT_SHA=$(sha256sum "$SNAP" | awk '{print $1}')
if [ "$GOT_SHA" != "$WANT_SHA" ]; then
  echo "cilikube: checksum mismatch: expected $WANT_SHA, got $GOT_SHA" >&2
  exit 1
fi
if [ -e "$STOPPED" ]; then
  echo "cilikube: $STOPPED is left from an earlier restore; move its manifests back to $MAN or remove it, then retry" >&2
  exit 1
fi
if [ ! -f "$MAN/etcd.yaml" ]; then
  echo "cilikube: $MAN/etcd.yaml not found; this host does not run a stacked etcd" >&2
  exit 1
fi
flag() { sed -n "s/^[[:space:]]*- --$1=//p" "$MAN/etcd.yaml" | head -n1 | tr -d "\"'"; }
ETCD_NAME=$(flag name)
INITIAL_CLUSTER=$(flag initial-cluster)
PEER_URLS=$(flag initial-advertise-peer-urls)
DATA_DIR=$(flag data-dir)
IMAGE=$(sed -n 's/^[[:space:]]*image:[[:space:]]*//p' "$MAN/etcd.yaml" | head -n1 | tr -d "\"'")
for v in ETCD_NAME INITIAL_CLUSTER PEER_URLS IMAGE; do
  if [ -z "${!v}" ]; then
    echo "cilikube: could not read $v from $MAN/etcd.yaml" >&2
    exit 1
  fi
done
if [ "$DATA_DIR" != "$DATA" ]; then
  echo "cilikube: etcd data dir is $DATA_DIR; only $DATA is supported" >&2
  exit 1
fi
echo "etcd member $ETCD_NAME, image $IMAGE"
echo "initial cluster $INITIAL_CLUSTER, peer $PEER_URLS"
for tool in ctr crictl; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "cilikube: $tool is required for the restore" >&2
    exit 1
  fi
done
if ! ctr -n k8s.io images ls -q | grep -qxF "$IMAGE"; then
  echo "==> pull $IMAGE"
  crictl pull "$IMAGE"
fi

echo "==> stop the control plane static pods"
mkdir -p "$STOPPED"
STAGE=stopping
mv "$MAN"/*.yaml "$STOPPED"/
for i in $(seq 1 60); do
  if [ -z "$(crictl ps -q --name '^etcd$')" ] && [ -z "$(crictl ps -q --name '^kube-apiserver$')" ]; then
    break
  fi
  if [ "$i" -eq 60 ]; then
    echo "cilikube: etcd or kube-apiserver is still running after 120s" >&2
    exit 1
  fi
  sleep 2
done
echo "etcd and kube-apiserver stopped"
echo "==> move $DATA to $BEFORE"
mv "$DATA" "$BEFORE"
STAGE=restoring
echo "==> snapshot restore into $DATA"
RESTORE_ARGS=(snapshot restore "$SNAP" --data-dir "$DATA" --name "$ETCD_NAME" --initial-cluster "$INITIAL_CLUSTER" --initial-advertise-peer-urls "$PEER_URLS")
MOUNT="type=bind,src=/var/lib,dst=/var/lib,options=rbind:rw"
if ! ctr -n k8s.io run --rm --mount "$MOUNT" "$IMAGE" "cilikube-etcd-restore-$TS" etcdutl "${RESTORE_ARGS[@]}"; then
  echo "etcdutl failed or is missing in the image; trying etcdctl"
  rm -rf "$DATA"
  ctr -n k8s.io run --rm --env ETCDCTL_API=3 --mount "$MOUNT" "$IMAGE" "cilikube-etcd-restore2-$TS" etcdctl "${RESTORE_ARGS[@]}"
fi
if [ ! -d "$DATA/member" ]; then
  echo "cilikube: the restore did not create $DATA/member" >&2
  exit 1
fi
STAGE=starting
echo "==> start the control plane"
mv "$STOPPED"/*.yaml "$MAN"/
rmdir "$STOPPED"
echo "==> waiting for the API server"
for i in $(seq 1 60); do
  if curl -ksf -m 5 "https://127.0.0.1:$API_PORT/readyz" >/dev/null 2>&1; then
    echo "cilikube: API server ready"
    break
  fi
  if [ "$i" -eq 60 ]; then
    echo "cilikube: the API server is not ready 5 minutes after the restore" >&2
    exit 1
  fi
  sleep 5
done
STAGE=done
echo "cilikube: previous etcd data kept at $BEFORE; remove it once the cluster looks right"
echo "cilikube: etcd restored from $SNAP"
`
}

// LocalAPIProbeScript prints api=ready when the host's own API server answers.
func LocalAPIProbeScript(apiPort int) string {
	return fmt.Sprintf(`#!/bin/bash
if curl -ksf -m 5 https://127.0.0.1:%d/readyz >/dev/null 2>&1; then echo "api=ready"; else echo "api=down"; fi
`, apiPort)
}

// EtcdMemberCleanupScript runs on the first control plane. It removes etcd members whose peer URL
// uses peerIP and deletes the Node nodeName, so a control plane join that stopped halfway can be
// reset and joined again. The caller only runs it when that host's API server is not ready.
func EtcdMemberCleanupScript(etcdPod, peerIP, nodeName string) string {
	needle := "//" + net.JoinHostPort(peerIP, "")
	return scriptHeader + "export KUBECONFIG=/etc/kubernetes/admin.conf\n" + etcdTLS + fmt.Sprintf(`POD=%s
NEEDLE=%s
NODE=%s
echo "==> etcd members (from $POD)"
LIST=$(kubectl -n kube-system exec "$POD" -- etcdctl "${ETCD_TLS[@]}" member list -w simple)
echo "$LIST"
STALE=$(echo "$LIST" | awk -F', *' -v n="$NEEDLE" 'index($4, n) > 0 {print $1}')
if [ -z "$STALE" ]; then
  echo "no etcd member uses ${NEEDLE#//}"
fi
for id in $STALE; do
  echo "==> remove stale etcd member $id"
  kubectl -n kube-system exec "$POD" -- etcdctl "${ETCD_TLS[@]}" member remove "$id"
done
if [ -n "$NODE" ]; then
  echo "==> delete node $NODE if it exists"
  kubectl delete node "$NODE" --ignore-not-found
fi
echo "cilikube: stale member cleanup finished"
`, shellQuote(etcdPod), shellQuote(needle), shellQuote(nodeName))
}

// Add-ons that can be installed after kubeadm; the order is the install order.
var supportedAddons = []string{"metrics-server", "local-path", "ingress-nginx"}

type addonTarget struct {
	namespace, deployment string
}

var addonRollouts = map[string]addonTarget{
	"metrics-server": {"kube-system", "metrics-server"},
	"local-path":     {"local-path-storage", "local-path-provisioner"},
	"ingress-nginx":  {"ingress-nginx", "ingress-nginx-controller"},
}

// addonImageMirrors maps registry.k8s.io images to their names in a mirror such as
// registry.aliyuncs.com/google_containers.
var addonImageMirrors = []struct{ from, to string }{
	{"registry.k8s.io/metrics-server/metrics-server", "metrics-server"},
	{"registry.k8s.io/ingress-nginx/controller", "nginx-ingress-controller"},
	{"registry.k8s.io/ingress-nginx/kube-webhook-certgen", "kube-webhook-certgen"},
}

var (
	imageLineRE        = regexp.MustCompile(`(?m)^([ \t]*(?:-[ \t]+)?image:[ \t]*)(\S+)[ \t]*$`)
	metricResolutionRE = regexp.MustCompile(`(?m)^([ \t]*)- --metric-resolution=15s[ \t]*$`)
)

// rewriteAddonImages points registry.k8s.io add-on images at repo when repo is a mirror.
// Digests are dropped because a mirror's digest differs from upstream. Other images are untouched.
func rewriteAddonImages(manifest, repo string) string {
	repo = strings.TrimRight(strings.TrimSpace(repo), "/")
	if repo == "" || repo == "registry.k8s.io" {
		return manifest
	}
	return imageLineRE.ReplaceAllStringFunc(manifest, func(line string) string {
		m := imageLineRE.FindStringSubmatch(line)
		prefix, ref := m[1], m[2]
		for _, mirror := range addonImageMirrors {
			rest, ok := strings.CutPrefix(ref, mirror.from)
			if !ok || rest == "" || (rest[0] != ':' && rest[0] != '@') {
				continue
			}
			if i := strings.IndexByte(rest, '@'); i >= 0 {
				rest = rest[:i]
			}
			if rest == "" {
				return line
			}
			return prefix + repo + "/" + mirror.to + rest
		}
		return line
	})
}

// withKubeletInsecureTLS lets metrics-server scrape kubelets whose serving certificates are
// self-signed, which is the kubeadm default.
func withKubeletInsecureTLS(manifest string) string {
	if strings.Contains(manifest, "--kubelet-insecure-tls") {
		return manifest
	}
	return metricResolutionRE.ReplaceAllString(manifest, "$0\n${1}- --kubelet-insecure-tls")
}

func addonManifest(name, repo string) string {
	switch name {
	case "metrics-server":
		return withKubeletInsecureTLS(rewriteAddonImages(metricsServerManifest, repo))
	case "local-path":
		return rewriteAddonImages(localPathManifest, repo)
	case "ingress-nginx":
		return rewriteAddonImages(ingressNginxManifest, repo)
	}
	return ""
}

// AddonsScript applies the embedded add-on manifests from the first control plane, waits for
// each Deployment to roll out, and marks local-path the default StorageClass when none is set.
func AddonsScript(spec PlanSpec, addons []string) string {
	var b strings.Builder
	b.WriteString(scriptHeader)
	b.WriteString(`export KUBECONFIG=/etc/kubernetes/admin.conf
FAILED=""
# Polls instead of "rollout status --timeout": that gives up at once on a deployment that
# passed its progress deadline (a slow image pull before a resume), even if it recovers.
wait_rollout() {
  echo "==> waiting for $3"
  for _ in $(seq 1 60); do
    OUT=$(kubectl -n "$1" rollout status "deployment/$2" --watch=false 2>/dev/null || true)
    case "$OUT" in
      *"successfully rolled out"*)
        echo "$3 is ready"
        return 0
        ;;
    esac
    sleep 5
  done
  kubectl -n "$1" rollout status "deployment/$2" --watch=false || true
  kubectl -n "$1" get pods -o wide || true
  FAILED="${FAILED:+$FAILED, }$3"
}
`)
	for _, name := range addons {
		payload := base64.StdEncoding.EncodeToString([]byte(addonManifest(name, spec.ImageRepository)))
		fmt.Fprintf(&b, `echo "==> apply %[1]s"
tmp=$(mktemp)
base64 -d >"$tmp" <<'CILIKUBE_MANIFEST'
%[2]s
CILIKUBE_MANIFEST
kubectl apply -f "$tmp"
rm -f "$tmp"
`, name, payload)
	}
	for _, name := range addons {
		t := addonRollouts[name]
		fmt.Fprintf(&b, "wait_rollout %s %s %s\n", t.namespace, t.deployment, name)
		if name == "local-path" {
			b.WriteString(`OTHER_DEFAULT=$(kubectl get storageclass --no-headers 2>/dev/null | awk '$1 != "local-path" && $2 == "(default)" {print $1}')
if [ -z "$OTHER_DEFAULT" ]; then
  kubectl patch storageclass local-path -p '{"metadata":{"annotations":{"storageclass.kubernetes.io/is-default-class":"true"}}}'
  echo "local-path is the default StorageClass"
else
  echo "keeping the existing default StorageClass $OTHER_DEFAULT"
fi
`)
		}
	}
	b.WriteString(`if [ -n "$FAILED" ]; then
  echo "cilikube: add-ons did not roll out: $FAILED" >&2
  exit 1
fi
echo "cilikube: add-ons ready"
`)
	return b.String()
}
