#!/usr/bin/env bash
# Run once per native Linux architecture. No registry credentials are needed.
set -euo pipefail
cd "$(dirname "$0")/.."
node scripts/version.mjs
version="$(cat VERSION)"
revision="${REVISION:-$(git rev-parse HEAD)}"
registry="${REGISTRY:-ghcr.io/ciliverse}"
out="${OUT_DIR:-output/release}"
case "$(uname -sm)" in
  'Linux x86_64') arch=amd64 ;;
  'Linux aarch64') arch=arm64 ;;
  *) echo 'Use a native Linux amd64 or arm64 runner.' >&2; exit 1 ;;
esac
backend="$registry/cilikube:v$version"
frontend="$registry/cilikube-web:v$version"
probe="$registry/cilikube:volume-check-v$version"
built="$(date -u +%FT%TZ)"
labels=(
  --label "org.opencontainers.image.source=https://github.com/${GITHUB_REPOSITORY:-ciliverse/cilikube}"
  --label "org.opencontainers.image.version=$version"
  --label "org.opencontainers.image.revision=$revision"
  --label "org.opencontainers.image.created=$built"
  --label "org.opencontainers.image.licenses=AGPL-3.0-only"
)
build=(docker buildx build --load --provenance=false --platform "linux/$arch" "${labels[@]}")
"${build[@]}" -t "$backend" --build-arg "VERSION=$version" --build-arg "GIT_COMMIT=$revision" \
  --build-arg "BUILD_TIME=$built" --build-arg "GOPROXY=${GOPROXY:-https://proxy.golang.org,direct}" .
"${build[@]}" -t "$frontend" web
"${build[@]}" -t "$probe" -f deployments/docker/volume-check.Dockerfile .
for image in "$backend" "$frontend" "$probe"; do
  test "$(docker image inspect --format '{{.Os}}/{{.Architecture}}' "$image")" = "linux/$arch"
done

work="$(mktemp -d)"
api_container=''
web_container=''
cleanup() {
  if [[ -n "$api_container" ]]; then docker container rm "$api_container" >/dev/null; fi
  if [[ -n "$web_container" ]]; then docker container rm "$web_container" >/dev/null; fi
  python3 -c 'import shutil, sys; shutil.rmtree(sys.argv[1])' "$work"
}
trap cleanup EXIT
name="CiliKube-$version-linux-$arch"
bundle="$work/$name"
mkdir -p "$out" "$bundle"/{bin,configs,data,pkg/auth,web}
api_container="$(docker create --network none "$backend")"
web_container="$(docker create --network none "$frontend")"
docker cp "$api_container:/app/cilikube" "$bundle/bin/"
docker cp "$api_container:/app/pkg/auth/model.conf" "$bundle/pkg/auth/"
# The image keeps plugin directories read-only. Create the destination
# directories ourselves so extraction works for unprivileged build users.
for id in hello runbook; do
  mkdir -p "$bundle/plugins/$id"
  for file in plugin.json index.html; do
    docker cp "$api_container:/app/plugins/$id/$file" "$bundle/plugins/$id/"
  done
done
docker cp "$web_container:/usr/share/nginx/html/." "$bundle/web/"
cp VERSION LICENSE "$bundle/"
cp deployments/linux/README.md "$bundle/"
cp deployments/linux/config.yaml "$bundle/configs/"
test -x "$bundle/bin/cilikube"
# A dynamic musl executable would not run on a typical glibc host.
if readelf -l "$bundle/bin/cilikube" | grep 'INTERP'; then echo 'Expected static executable' >&2; exit 1; fi
tar -C "$work" --owner=0 --group=0 -czf "$work/$name.tar.gz" "$name"
python3 tests/integration/check-release.py "$bundle" "$revision" "$arch"
python3 tests/integration/check-plugin-packages.py "$bundle" "$backend" --web-image "$frontend"
docker run --pull never --rm --network none --tmpfs /data:mode=1777 "$probe" -seed >/dev/null
mv "$work/$name.tar.gz" "$out/"
docker image save "$backend" "$frontend" "$probe" | gzip -1 > "$out/CiliKube-$version-images-linux-$arch.tar.gz"
