#!/usr/bin/env bash
# Build only in a new private directory. Never modify CiliKube's Go module.
set -euo pipefail
umask 077
here="$(cd "$(dirname "$0")" && pwd)"
root="$(mktemp -d)"
trap 'rm -rf -- "$root"' EXIT
mkdir -m 700 -- "$1"
out="$(cd "$1" && pwd)"
cd "$root"
export GOWORK=off

# The upstream archive uses a local ./client replacement. Obtain the two
# separately published modules and verify both pinned Go module digests.
module_dir() {
  go mod download -json "$1" | node -e '
    const m = JSON.parse(require("node:fs").readFileSync(0, "utf8"))
    if (m.Error || !m.Dir || m.Sum !== process.argv[1]) throw Error("Unexpected snapshotter module: " + m.Path)
    console.log(m.Dir)
  ' "$2"
}
source_dir="$(module_dir github.com/kubernetes-csi/external-snapshotter/v8@v8.7.1 'h1:aNY/MTjHKDuxpdDyIYlu+9wF/9s84dl59Ry5nlj8NIE=')"
client_dir="$(module_dir github.com/kubernetes-csi/external-snapshotter/client/v8@v8.7.0 'h1:HVaSUeRRHPu49aSiL8eXOjS9Re9G6pM0NzdTGI7mM14=')"
cp -R "$source_dir" controller
chmod -R u+w controller
cd controller
ln -s "$client_dir" client
go build -mod=mod -o "$out/" ./cmd/snapshot-controller ./cmd/csi-snapshotter
go build -mod=mod -o "$out/fixture-csi" "$here/driver.go"
"$out/fixture-csi" --crds > "$out/crds.jsonl"
