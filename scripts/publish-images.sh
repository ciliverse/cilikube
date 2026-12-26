#!/usr/bin/env bash
# Only version tags publish. Keep the optional volume probe separate from latest.
set -euo pipefail
cd "$(dirname "$0")/.."
tag="v$(cat VERSION)"
[[ "$tag" == "$GITHUB_REF_NAME" && "$GITHUB_REF_TYPE" == tag && "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
registries=("$REGISTRY")
if [[ -n "${DOCKERHUB_USERNAME:-}" ]]; then registries+=("docker.io/$DOCKERHUB_USERNAME"); fi
for suffix in "cilikube:$tag" "cilikube-web:$tag" "cilikube:volume-check-$tag"; do
  for registry in "${registries[@]}"; do
    image="$registry/$suffix"
    case "$1" in
      amd64|arm64)
        test "$(docker image inspect --format '{{.Architecture}}' "$REGISTRY/$suffix")" = "$1"
        docker image tag "$REGISTRY/$suffix" "$image-$1"
        docker image push "$image-$1"
        ;;
      manifest)
        docker buildx imagetools create -t "$image" "$image-amd64" "$image-arm64"
        docker buildx imagetools inspect --raw "$image" | python3 -c '
import json,sys
manifests=json.load(sys.stdin)["manifests"]
assert sorted((m["platform"]["os"],m["platform"]["architecture"]) for m in manifests)==[("linux","amd64"),("linux","arm64")]'
        docker buildx imagetools inspect "$image"
        ;;
      latest)
        if [[ "$suffix" != *:volume-check-* ]]; then
          docker buildx imagetools create -t "${image%:*}:latest" "$image"
        fi
        ;;
      *) exit 2 ;;
    esac
  done
done
