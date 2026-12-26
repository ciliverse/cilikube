# CiliKube release images

The [release Compose file](compose.yaml) starts the frontend and API on Linux amd64 or arm64. It uses SQLite and named volumes. It does not mount the host's home directory or kubeconfig.

| Purpose | Image |
| --- | --- |
| API, CLI tools and bundled plugins | `ghcr.io/ciliverse/cilikube:v1.8.0` |
| Nginx and the React console | `ghcr.io/ciliverse/cilikube-web:v1.8.0` |
| Isolated sample volume verification | `ghcr.io/ciliverse/cilikube:volume-check-v1.8.0` |

## Online installation

Download `compose.yaml` from the [server release](https://github.com/ciliverse/cilikube/releases/tag/v1.8.0) to a new directory. Run these commands there. If you have an existing installation, reuse the original keys and Compose project name.

```bash
umask 077
if [ ! -e .env ]; then
  printf 'JWT_SECRET=%s\nENCRYPTION_KEY=%s\n' "$(openssl rand -hex 32)" "$(openssl rand -hex 16)" > .env
fi
docker compose -f compose.yaml pull
docker compose -f compose.yaml up -d --wait
curl -fsS http://127.0.0.1:8088/api/v1/system/version
```

Open <http://127.0.0.1:8088>. Set `CILIKUBE_HTTP_PORT` in `.env` to change the host port. Change the initial `admin` password (`12345678`) before granting access. Add a TLS reverse proxy for remote users.

## Offline installation

Copy `SHA256SUMS`, `compose.yaml` and the image archive for your architecture from the same release. On Linux x86_64, use the following commands. On Linux aarch64, replace `amd64` with `arm64`.

```bash
archive=CiliKube-1.8.0-images-linux-amd64.tar.gz
for file in "$archive" compose.yaml; do
  awk -v name="$file" '$2 == name' SHA256SUMS | sha256sum --check - || exit 1
done
docker load -i "$archive"
```

Keep the same `.env` setup as above. Skip the pull command and start with `docker compose -f compose.yaml up -d --pull never --wait`. The archive contains all three images. Only the API and console run in Compose. For a [recovery drill](../../api/v1/README.md#volume-recovery-drills), pin the probe by digest and use a dedicated sample volume.

## Building from source

The root [development Compose file](../../docker-compose.yaml) mounts local configuration. The [production example](../../docker-compose.prod.yaml) uses a private configuration and a dedicated kubeconfig. For portable release files on a native Linux host, run `REGISTRY=local/preview bash scripts/build-release.sh` from a clean checkout. This uses Docker Buildx, Python 3, Node.js, GNU tar and readelf. The script tests temporary instances and writes to `output/release/`. It does not push images.
