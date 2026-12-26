# Deploying CiliKube 1.8.0

Start with the [release downloads](https://github.com/ciliverse/cilikube/releases/tag/v1.8.0). Verify `SHA256SUMS` before extracting a bundle or importing images. The [public demo](https://cilikube.cillian.website) uses simulated data and separate public accounts.

| Environment | Start here | Storage and networking |
| --- | --- | --- |
| Linux amd64 or arm64 | [Portable server](linux/README.md) | Local SQLite, console and API on `127.0.0.1:8080` |
| Docker Compose | [Online or offline](docker/README.md) | Named data and upload volumes. The frontend on `127.0.0.1:8088` proxies API and WebSockets |
| Kubernetes, one instance | [Raw manifests](kubernetes/README.md) or [Helm](helm/README.md) | A writable persistent volume for SQLite. Review the service account permissions |
| Kubernetes, multiple instances | [PostgreSQL and Helm](helm/README.md#high-availability) | Shared PostgreSQL, ReadWriteMany storage and consistent configuration on every replica |
| Workstation | [Desktop](../desktop/README.md) | Local per-user database and a loopback API |

## First install

Release mode requires a strong `JWT_SECRET` and exactly 32 bytes for `ENCRYPTION_KEY`. Generate new values only for an empty installation. Keep them private and back them up. Sign in to a new installation using `admin` / `12345678`, change the password immediately and restrict network access before connecting a cluster.

Use a dedicated least-privilege identity when registering a cluster. For a reverse proxy, terminate TLS, proxy WebSockets and disable buffering for streaming responses. Keep `/metrics` private. Configure external monitoring, identity, log and backup services separately. Check readiness at `/ready` on the backend and compare `/api/v1/system/version` with **About CiliKube** in the browser.

## Refreshing 1.8.0

The [AI fix for #152](https://github.com/ciliverse/cilikube/issues/152) replaces the original 1.8.0 builds from commit `72f456eee4` under the same tags. Use the current [server release](https://github.com/ciliverse/cilikube/releases/tag/v1.8.0) or [desktop release](https://github.com/ciliverse/cilikube/releases/tag/v1.8.0-desktop.1). Back up data and keys first. Keep the original configuration and verify the new `git_commit` at `/api/v1/system/version` against the release notes.

- **Portable and desktop** — Download the replacement package and its current `SHA256SUMS`, verify it, stop the old process and replace the program files.
- **Compose** — Run `docker compose -f compose.yaml pull` followed by `docker compose -f compose.yaml up -d --force-recreate --wait` from the original directory. Offline, load the new archive and use `--pull never` instead of pulling. Retain the project name, volumes and keys.
- **Kubernetes** — Refresh the backend and frontend together. A cached `v1.8.0` with `IfNotPresent` can reuse the old build. Use the new digests in `images.json` or set `backend.image.pullPolicy` and `frontend.image.pullPolicy` to `Always` for the rollout, keeping your existing Helm values and secrets. An offline cluster needs the new images in its local registry or on each node.

Check [AI settings](../api/v1/README.md#ai-provider-settings) after upgrading. A model explicitly pinned in an older configuration stays pinned.

## Upgrade and rollback

1. Review release notes, the [configuration example](../configs/config.prod.example.yaml) and [API changes](../api/v1/README.md). Pause changes and check for active jobs.
2. Back up the database, upload directory, configuration, approved plugins and keys. Test recovery on a private copy. A SQLite file copy while the database is being written can miss committed data. Stop the instance or use the SQLite backup API.
3. Upgrade the API and web console to the same version. Check readiness, the reported Git revision, authentication, cluster scope and audit history. Update any `CILIKUBE_VERSION` override.
4. If recovery is necessary after a schema change, stop the new process. Restore the previous binaries, matching data, configuration and keys before restarting. A Helm rollback alone does not reverse a database migration.

See the [isolated integration and database rehearsals](../tests/integration/README.md).
