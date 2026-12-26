#!/usr/bin/env bash
set -euo pipefail

# The runner always starts its own API servers. An existing envtest directory
# can supply the binaries offline, never a kubeconfig or an API endpoint.
if [[ -n "${KUBEBUILDER_ASSETS:-}" ]]; then
  KUBEBUILDER_ASSETS="$(cd "$KUBEBUILDER_ASSETS" && pwd)"
  export KUBEBUILDER_ASSETS
else
  if [[ "$(uname -sm)" != "Linux x86_64" ]]; then
    echo 'Set KUBEBUILDER_ASSETS to envtest binaries for this platform.' >&2
    exit 1
  fi
  assets="$(mktemp -d)"
  trap 'rm -rf -- "$assets"' EXIT
  version=1.36.2
  hash=ea743186c8a799f5cf8faf16969f86189d003cb7d130e0ac4b58789f1e5748dcf30ebe91c837a10d5ac415383da3e10b9e64d65785c938c23e739781cfb76f08
  curl --proto '=https' --location --fail --show-error --silent --retry 3 --max-time 180 \
    "https://github.com/kubernetes-sigs/controller-tools/releases/download/envtest-v$version/envtest-v$version-linux-amd64.tar.gz" \
    -o "$assets/envtest.tar.gz"
  printf '%s  %s\n' "$hash" "$assets/envtest.tar.gz" | sha512sum --check --status
  tar -xzf "$assets/envtest.tar.gz" -C "$assets" --no-same-owner
  export KUBEBUILDER_ASSETS="$assets/controller-tools/envtest"
fi

if [[ "${1:-}" == --db-recovery ]]; then
  bash tests/integration/postgres.sh
  exit 0
fi
pnpm --dir tests/integration test
if [[ "${CILIKUBE_TEST_HA:-0}" == 1 ]]; then
  bash tests/integration/postgres.sh
fi
