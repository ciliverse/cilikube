# Run the console against two disposable Kubernetes API servers

From the repository root, use Node.js 24, pnpm 10.33.0, Go as specified in [go.mod](../../go.mod), a C compiler for SQLite, Make, Bash and an OpenSSL CLI supporting `req -addext`. No running CiliKube, kubeconfig, test database or cluster is required.

```bash
pnpm --dir web install --frozen-lockfile
pnpm --dir tests/integration install --frozen-lockfile
pnpm --dir tests/integration exec playwright-core install --only-shell chromium
make test-integration
```

For Linux hosts without Chromium's system libraries, use `install --with-deps --only-shell chromium` in the third command. Installing system packages may require administrator privileges. An existing compatible browser can be selected with `CILIKUBE_TEST_CHROMIUM=/absolute/path/to/chromium` in place of the browser installation.

## Kubernetes binaries

On Linux x86_64, [run.sh](run.sh) uses `curl`, `sha512sum` and `tar` to fetch and verify the [controller-tools envtest v1.36.2 archive](https://github.com/kubernetes-sigs/controller-tools/releases/tag/envtest-v1.36.2) on each run. The temporary download is removed on exit. A digest mismatch stops the run before extraction.

On other platforms, for repeated runs, or to avoid the download, point `KUBEBUILDER_ASSETS` at the directory containing executable `etcd` and `kube-apiserver` binaries for your platform. For an offline run, also prepare the Go modules, JS packages and browser in advance.

```bash
KUBEBUILDER_ASSETS=/absolute/path/to/controller-tools/envtest make test-integration
```

## What the test does

[envtest.mjs](envtest.mjs) builds the Go server and production web bundle in a temporary directory. It starts etcd, two API servers with separate storage prefixes, and CiliKube on dynamically selected loopback ports. The services use a private home directory, generated credentials and fresh SQLite storage. The test registers only these two clusters. Chromium routes are restricted to the test console origin and, only for the sign-in redirect, the temporary HTTPS identity fixture. Test teardown stops the services and removes the temporary directory on success or assertion failure.

[cluster.test.mjs](cluster.test.mjs) checks the following flows.

- Change the initial administrator password in Chromium. Check mismatched confirmation, automatic sign-in, one audit record per successful login, and the absence of passwords and session IDs in audit responses.
- Register a discoverable passkey with Chromium's virtual authenticator, sign out, sign back in and remove it as an editor. Check ownership, cancellation and the local warning on a simulated logout failure. This case uses `localhost` on the same temporary loopback port.
- Set up an authenticator as a viewer at 320 pixels. Check cancellation, wrong codes, session binding, password rotation, both tabs signing out, single-use challenges, keyboard submission and disabling the factor. Credentials exist only in the disposable test environment.
- Limit viewers and editors to one namespace of one cluster. Check same-named resources, lists, search, Fleet, backups, approvals, Helm, AI, MCP, PromQL, reports, audit access and server-side dry runs. Compare HTTP 403 events against the matching summary.
- Back up ConfigMaps and a synthetic Secret. Check exclusion by default, service-account token exclusion even with opt-in, redacted preview, cross-cluster rejection and a real Server-Side Apply conflict. Verify the first success, failed object and pending object, then explicitly retry and confirm the first object remains unchanged. Duplicate decisions must fail.
- Investigate a Pod and a Deployment using the built-in provider. Follow a citation by keyboard and compare a retained revision. Cancel the rollback preview and re-read the objects. Check stale UIDs and versions, unowned history, draft handling and separate Fleet requests without changing the active cluster. Verify the audit link and read classification for each verified target and the absence of prompts and findings in audit results.
- Use a simulated log socket on a 320-pixel viewport to check the sampled container, previous instance, UID, tail length, all seven time options and missing-container handling. No kubelet or external AI provider is needed.
- Open same-named Deployments in separate tabs, switch a tab with an explicit `targetCluster` link, preserve the history tab and reject unknown targets before fetching details.
- Page through 30 synthetic ConfigMaps with the keyboard. Check column preferences, cross-page favorites, namespace and cluster grants, return focus and scroll position, storage contents, replacement UIDs and a simulated loss of detail access.
- Run [axe-core checks](accessibility.mjs) on the desktop ConfigMap list, the column dialog and the phone-sized delete dialog. At 320 pixels, use the account menu to cycle through every built-in theme and check the populated list for accessibility violations and horizontal page overflow. The script is loaded from the integration dependencies, with no external browser requests. These component checks cover automated WCAG A and AA rules through 2.2. Screen reader and device validation remain separate.
- Confirm [conditional deletion](../../api/v1/README.md#conditional-resource-deletion) on disposable ConfigMaps and a synthetic StorageClass. Verify denial for viewers, out-of-scope editors and missing preconditions. Edit or replace an object during confirmation, check both 409 responses and re-read both clusters. Simulate a missing route and a dropped connection. Check that the browser sends no fallback or automatic retry, accepts a fresh confirmation at 320 pixels and records the reviewed UID in the audit trail.
- Preview a batch, introduce a concurrent update, preserve the conflicting object, and check the successful write. Roll back a Deployment template and read both clusters again to verify the image, replicas and target.
- Follow the object UID into the audit page, open denial details, filter by batch, expand a row by keyboard and verify the redacted current-page download. Editing a filter must block export until the search completes.
- Export the four reports at a mobile viewport and check missing sources and outdated inspection results.
- Test [account edits and session revocation](role-changes.mjs) with disposable users. Search by status, reject stale editor snapshots, keep sessions on no-op changes, revoke them on membership changes or suspension, and verify the three-session limit with six concurrent sign-ins. Repeat across two processes on PostgreSQL and confirm both agree on which sessions remain valid.
- Verify the operations permission catalog, invalid updates, removal of all grants, partial security edits and the deployment-only retention switch.
- Use [local fixtures](operations.mjs) for Trivy and Kyverno reports, a CSI-backed PVC, its PV, Pod, node attachment and snapshot APIs. Verify restricted views, mismatched UIDs, server dry runs, single-use confirmation, version conflicts and persisted snapshot metadata.
- Submit a sample Velero backup and isolated restore to the [test CRDs](recovery.mjs). Run the real `volume-check` tool on temporary files, check a second cluster cannot consume the preview, reject partial backups and reused targets, and validate the admitted network policy and persisted receipt. The data mover, binder and Pod status are simulated.
- Restart CiliKube with the same private database and temporary loopback HTTPS receivers for Loki and audit delivery. Confirm target isolation, no historical backfill, redacted events and stable event IDs. The test generates a temporary TLS certificate and never needs a remote receiver.
- Use Chromium to check dialog keyboard navigation and cancellation, snapshot confirmation, compliance review, a trace link, clearing stale search results and audit maintenance.

- Exercise [project allocation](projects.mjs) with concurrent reservations, quota drift, adoption, membership changes and independently granted access. Status samples are synthetic. Fake-client Go tests cover partial writes and compensation.
- Use [simulated upgrade batches](rollouts.mjs) to test pilot selection, preflight refusal, health failures, pause and resume, approval boundaries, persisted progress, revision conflicts and audit history. The fixture never runs kubeadm on external machines.
- Follow [an alert](incident.mjs) through a Pod replacement to the original log window, workload, trace link and scoped audit trail. [Two-cluster tests](scopes.mjs) exercise protected cursors, filtered favorites and revocation during log retrieval, event delivery and export. A background tab must discard revoked log results on return.

The virtual authenticator does not verify physical devices, biometric prompts, external identity providers or multi-replica routing. The environment has no worker nodes, scheduler or Deployment controller. The test creates a retained ReplicaSet for rollout history. It verifies persisted API objects and the waiting state, without exercising pod readiness, external admission policies or integrations such as Argo CD and OpenCost.

The default suite installs permissive test CRDs in the disposable API server. It has no Trivy scanner, Kyverno reconciler, CSI snapshot controller or volume data. It checks the API contract and pending state. The local Loki receiver implements a limited query response. The [quality workflow](../../.github/workflows/quality.yml) includes this target for pull requests and manual runs.

## Optional console theme checks

Run `CILIKUBE_TEST_THEMES=1 make test-integration` for [the full theme pass](console-themes.mjs). It uses the account menu to select each built-in theme. It checks projects, rollout progress, the rollout form, plugin administration, recovery, the evidence dialog and settings at 1440 and 320 CSS pixels in Chinese and English. With 11 built-in themes this covers 308 rendered views. The checks use axe-core and document width. Keyboard, assistive technology and device testing are still needed.

## Optional local Loki test

Supply a trusted local Loki executable compatible with the v13 TSDB schema. The test has been exercised with Loki 3.7.11. It starts its own loopback-only instance with reporting disabled, writes synthetic data in separate tenants and removes its private working directory. It checks exact matches, escaped literals, time boundaries, trace metadata, empty results and line limits.

```bash
CILIKUBE_TEST_LOKI=/absolute/path/to/loki go test -tags=integration -run '^TestLocalLoki$' -count=1 ./internal/service
```

This test skips when the environment variable is absent. It accepts a binary path only.

## Optional upstream snapshot controllers

On Linux, build [external-snapshotter](https://github.com/kubernetes-csi/external-snapshotter) v8.7.1, the v8.7.0 client CRDs and the local [CSI fixture](csi/driver.go). The [build script](csi/build.sh) verifies both module digests, uses a temporary copy of the upstream module and leaves the application dependencies unchanged. The first build requires Go module downloads and additional disk space.

```bash
(
  set -eu
  scratch=$(mktemp -d)
  trap 'rm -rf -- "$scratch"' EXIT
  bash tests/integration/csi/build.sh "$scratch/tools"
  CILIKUBE_TEST_CSI_DIR="$scratch/tools" make test-integration
)
```

The extra subtest uses the second disposable API server. It installs the three volume snapshot and three group snapshot CRDs expected by these controllers. Only the single-volume path is tested. The controller and sidecar use a generated kubeconfig and a private Unix socket. The simulated driver accepts one synthetic volume handle, reports a 10 GiB snapshot and stores no data. The checks cover a dry run leaving zero objects, explicit confirmation, binding a content object, `readyToUse` and matching the source UID on refresh. These checks do not establish storage durability, application consistency or recovery.

## Two replicas on PostgreSQL

Use the same prerequisites as the cluster suite. Preload the official `postgres:16-alpine` Docker image and run `make test-ha`. With KUBEBUILDER_ASSETS set, `bash tests/integration/postgres.sh` runs only the HA checks. The test creates an isolated container with no network, a tmpfs database and a Unix socket in a private directory. It never accepts a database URL. Both servers and their two API servers run on loopback. The test stops connections **only on this disposable database**, verifies both instances reject stale reads, and restores a dump into a separate database in the same container. The test runner removes the container on exit. No production cluster credentials, endpoints or tokens are needed.

Run `bash tests/integration/check-chart.sh` to verify both Helm deployment modes, Secret references, probes and rejected combinations before installation.

## Platform database rehearsal

`make test-db-recovery` runs the PostgreSQL suite independently, including [the restore exercise](recovery-db.mjs). The suite seeds project scopes, audit rows, simulated rollouts and an unused confirmation. It uses `pg_dump` and a single-transaction restore into a newly created database inside its private container. Only the disposable target has sessions, challenges, tickets and ownership records cleared. Pending deliveries are held for inspection. Two cold starts must reject stale sessions and confirmations, preserve the tested authorization and audit state, and leave the source intact.

The two elapsed times in the output cover backup start to restore start, then restore start to verified access. They include fixture setup or validation work. They do not estimate production RPO or RTO. Shared files, real business volumes and etcd each need their own exercise.

## Federated identity and plugin isolation

The temporary issuer in `oidc.mjs` uses an ephemeral CA certificate and signing key, authorization code flow, S256 verification, discovery and JWKS. The tests check invalid tokens, role and project changes, browser binding, late callbacks, logout, revocation, and local emergency access. The browser trusts only the fixture's test certificate for this redirect. The server processes do not use an external identity service.

The plugin fixtures copy only `hello` and `runbook`. A missing entry, incompatible version, role restriction and runtime exception are simulated under the private test root. The tests verify the persistent switch across a restart, access control on the entry endpoint and isolation from the rest of a resource detail page.

To compare a local Linux desktop package and backend image, use `python3 tests/integration/check-plugin-packages.py desktop/release/linux-unpacked/resources <local-image-tag>`. The script starts the packaged sidecar with an isolated database on loopback and the image with `--network none --pull=never`. It signs in, checks all built-in manifests and HTML digests against the checkout, then stops both processes. Add `--web-image <local-web-image-tag>` to repeat sign-in, catalog and entry checks through Nginx, load the SPA on four deep links and fetch its JavaScript. Both containers share an isolated loopback interface without published ports.
