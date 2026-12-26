# Runs on a matching reference node. Only the finished tar is written to stdout.
exec 7>&1 1>&2
umask 077
progress() { printf 'CILIKUBE_PROGRESS\t%s\t%s\t%s\t%s\n' "$1" "${2:-0}" "${3:-0}" "${4:-}" >&2; }
for tool in python3 crictl ctr tar sha256sum; do command -v "$tool" >/dev/null || { echo "reference node needs $tool"; exit 1; }; done
work=$(mktemp -d /var/tmp/cilikube-build.XXXXXXXX)
# Package managers and ctr do not report a reliable total size. Report the bytes
# visible in their staging files while the foreground command keeps its own exit status.
watch_pid=''
stop_watch() {
  if [ -n "$watch_pid" ]; then kill "$watch_pid" 2>/dev/null || true; wait "$watch_pid" 2>/dev/null || true; watch_pid=''; fi
}
# A short export can stop the watcher between fork and exec, while the
# child still has the parent's EXIT trap. Only the builder owns the stage.
work_owner=$BASHPID
trap 'if [[ $BASHPID == "$work_owner" ]]; then stop_watch; rm -rf -- "$work"; fi' EXIT
watch_bytes() {
  python3 - "$1" "$$" 7>&- <<'MONITOR' &
import os, sys, time
stage, parent = sys.argv[1], int(sys.argv[2])
previous = 0
while os.getppid() == parent:
    paths = ["images.tar"]
    if stage == "packages":
        paths = [os.path.join(base, name) for base, _, names in os.walk("packages") for name in names]
    size = 0
    for path in paths:
        try:
            size += os.path.getsize(path)
        except FileNotFoundError:
            pass
    if size != previous:
        print(f"CILIKUBE_PROGRESS\t{stage}\t{size}\t0\t", file=sys.stderr, flush=True)
        previous = size
    time.sleep(1)
MONITOR
  watch_pid=$!
}
cd "$work"
. /etc/os-release
arch=$(uname -m)
case "$arch" in x86_64) platform=linux/amd64;; aarch64) platform=linux/arm64;; *) echo "unsupported architecture: $arch"; exit 1;; esac
command -v kubeadm >/dev/null || { echo "kubeadm missing on $ID $VERSION_ID: plan requires v$CILIKUBE_K8S_VERSION"; exit 1; }
installed=$(kubeadm version -o short) || { echo "cannot read kubeadm version on $ID $VERSION_ID (plan requires v$CILIKUBE_K8S_VERSION)"; exit 1; }
if [ "$installed" != "v$CILIKUBE_K8S_VERSION" ]; then
  echo "kubeadm version mismatch on $ID $VERSION_ID: plan requires v$CILIKUBE_K8S_VERSION, reference node has $installed"; exit 1
fi
progress packages
mkdir packages
watch_bytes packages
case "$ID" in
 ubuntu|debian)
  mkdir -p lists/partial packages/partial
  opts=(-o "Dir::State::lists=$work/lists" -o Acquire::Retries=2 -o Acquire::http::Timeout=30 -o Acquire::https::Timeout=30)
  apt-get "${opts[@]}" -q update
  pinned=()
  for pkg in kubeadm kubelet kubectl; do
    ver=$(dpkg-query -W -f='${Version}' "$pkg")
    case "$ver" in "$CILIKUBE_K8S_VERSION"-*) pinned+=("$pkg=$ver");; *) echo "$pkg $ver differs from $CILIKUBE_K8S_VERSION"; exit 1;; esac
  done
  runtime=containerd
  if dpkg-query -W -f='${Status}' containerd.io 2>/dev/null | grep -q 'install ok installed'; then runtime=containerd.io; fi
  for pkg in "$runtime" cri-tools; do
    ver=$(dpkg-query -W -f='${Version}' "$pkg")
    pinned+=("$pkg=$ver")
  done
  touch empty-status
  apt-get "${opts[@]}" -o "Dir::State::status=$work/empty-status" -o "Dir::Cache::archives=$work/packages" \
    -y --download-only --no-install-recommends install "${pinned[@]}" conntrack socat iproute2 iptables ethtool kmod curl
  ;;
 rocky|almalinux|centos|rhel|ol)
  command -v dnf >/dev/null && dnf download --help >/dev/null || { echo "reference node needs dnf and the download plugin"; exit 1; }
  runtime=containerd
  if rpm -q containerd.io >/dev/null 2>&1; then runtime=containerd.io; fi
  dnf --disableexcludes=all download --resolve --alldeps --arch="$arch,noarch" --downloaddir="$work/packages" \
    "kubeadm-$CILIKUBE_K8S_VERSION" "kubelet-$CILIKUBE_K8S_VERSION" "kubectl-$CILIKUBE_K8S_VERSION" "$(rpm -q "$runtime")" "$(rpm -q cri-tools)" conntrack-tools socat iproute iptables ethtool kmod curl
  ;;
 *) echo "unsupported reference OS: $ID"; exit 1;;
esac
stop_watch
progress images
kubeadm config images list --kubernetes-version "v$CILIKUBE_K8S_VERSION" --image-repository "$REPO" > refs
printf '%s\n' "${EXTRA_IMAGES[@]}" >> refs
sed -i '/^$/d' refs
sort -u -o refs refs
image_total=$(wc -l < refs)
declare -a names=()
image_bytes=0
# ctr checks the native platform on this reference host. An unpacked CRI
# snapshot can still run after some of the compressed blobs have disappeared.
image_content_state() {
  local name=$1 table
  # Some ctr releases also report an unpack/snapshotter error. The content
  # column is independent, and is available even for an incomplete image.
  table=$(ctr -n k8s.io images check "name==\"$name\"") || [ -n "$table" ] || return 1
  awk -v ref="$name" '$1 == ref {print $3, $4; found=1} END {exit !found}' <<< "$table"
}
ensure_image_content() {
  local name=$1 ref=$2 completed=$3 total=$4 state target status repository pinned after
  local -a fetch_flags=(--platform "$platform")
  state=$(image_content_state "$name") || { echo "cannot find $name in containerd namespace k8s.io"; return 1; }
  read -r target status <<< "$state"
  if [[ ! "$target" =~ ^sha256:[a-f0-9]{64}$ || ( "$name" == *@* && "${name##*@}" != "$target" ) ]]; then
    echo "unexpected containerd target for $name: $target"; return 1
  fi
  case "$status" in
    complete) return 0;;
    incomplete|unavailable|error) ;;
    *) echo "unexpected containerd content status for $name: $status"; return 1;;
  esac

  progress repair "$completed" "$total" "$ref"
  repository=${name%@*}
  if [[ "${repository##*/}" == *:* ]]; then repository=${repository%:*}; fi
  pinned="$repository@$target"
  if [[ "$(ctr content fetch --help)" == *--skip-metadata* ]]; then fetch_flags+=(--skip-metadata); fi
  if [ -d /etc/containerd/certs.d ]; then fetch_flags+=(--hosts-dir /etc/containerd/certs.d); fi
  # Fetch without unpacking or changing the running workload's tag. CRI may
  # have additional registry credentials or mirrors configured on this host.
  if ! timeout 300 ctr -n k8s.io content fetch "${fetch_flags[@]}" "$pinned" >/dev/null; then
    timeout 300 crictl pull "$pinned" >/dev/null || {
      echo "could not fetch missing $platform content for $ref ($pinned); check access to the image repository from this host"; return 1
    }
  fi
  after=$(image_content_state "$name") || { echo "cannot recheck $name after fetching $pinned"; return 1; }
  if [ "$after" != "$target complete" ]; then
    echo "$platform content for $ref did not verify after fetching $pinned (containerd: $after)"; return 1
  fi
}
while read -r ref; do
  [ -n "$ref" ] || continue
  progress images "${#names[@]}" "$image_total" "$ref"
  if ! crictl inspecti "$ref" >/dev/null 2>&1; then timeout 300 crictl pull "$ref"; fi
  size=$(crictl inspecti "$ref" | python3 -c 'import json,sys; print(int(json.load(sys.stdin)["status"]["size"]))')
  image_bytes=$(( image_bytes + size ))
  name="$ref"
  if [[ "$ref" = *@* ]]; then
    tagged=${ref%@*}
    if [[ "${tagged##*/}" = *:* ]]; then tagged=${tagged%:*}; fi
    name="$tagged@${ref#*@}"
  fi
  ensure_image_content "$name" "$ref" "${#names[@]}" "$image_total"
  names+=("$name")
  progress images "${#names[@]}" "$image_total" "$ref"
done < refs
progress export
free=$(df -PB1 "$work" | awk 'NR == 2 {print $4}')
if (( free < image_bytes )); then echo "image export needs $image_bytes bytes; $free available in $work"; exit 1; fi
local_flags=()
if [[ "$(ctr images export --help)" = *--local* ]]; then local_flags+=(--local); fi
watch_bytes export
ctr -n k8s.io images export "${local_flags[@]}" --platform "$platform" images.tar "${names[@]}"
stop_watch
progress checksum
printf '%s\n' "$BUNDLE_CACHE" > cached-digests
export BUNDLE_SPEC ID VERSION_ID arch
