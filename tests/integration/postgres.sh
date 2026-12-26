#!/usr/bin/env bash
# Two CiliKube processes use an ephemeral, socket-only PostgreSQL. No host
# database, published port, user kubeconfig or production credentials.
set -euo pipefail
base="$(mktemp -d)"
socket="$base/pg"
mkdir "$socket"
chmod 0777 "$socket"  # parent is mode 0700
container=""
cleanup() {
  if [[ -n "$container" ]]; then docker stop -t 3 "$container" >/dev/null || true; fi
  rm -rf -- "$base"
}
trap cleanup EXIT
container="$(docker run --pull=never --network none --rm --detach \
  --mount "type=bind,source=$socket,target=/var/run/postgresql" \
  --tmpfs /var/lib/postgresql/data -e POSTGRES_HOST_AUTH_METHOD=trust \
  postgres:16-alpine -c listen_addresses='')"
for _ in {1..100}; do
  if docker exec "$container" sh -c 'test "$(cat /proc/1/comm)" = postgres && pg_isready -U postgres' > /dev/null 2>&1; then break; fi
  sleep 0.3
done
docker exec "$container" pg_isready -U postgres >/dev/null
export CILIKUBE_TEST_PG_SOCKET="$socket"
export CILIKUBE_TEST_PG_CONTAINER="$container"
go test -count=1 -run 'TestPostgres' ./internal/store ./internal/service
node --test tests/integration/ha.test.mjs
