# CiliKube API v1

This directory contains the API definitions and documentation for CiliKube v1.

## API Documentation

- [OpenAPI 3.0 definitions](openapi.yaml) cover the documented operations. Other routes also exist in the server.
- **API Version**: v1
- **Base URL**: `/api/v1`

## API Overview

CiliKube API provides comprehensive Kubernetes multi-cluster management capabilities including:

### Authentication
- User login/logout
- JWT token-based authentication
- User profile management
- Role-based access control
- `/admin/users` filters before pagination. When replacing roles, submit the original `expected_roles` and `expected_updated_at` from the directory. A `409` requires a fresh read. A `503` from a role update indicates a committed account change with a policy synchronization failure. Changed role assignments and account suspension revoke active sessions.

### Cluster Management
- Multi-cluster configuration
- Cluster switching
- Cluster health monitoring

### Kubernetes Resources
- Pod management and monitoring
- Service and Ingress management
- ConfigMap and Secret management
- Deployment, StatefulSet, DaemonSet operations
- Storage management (PV/PVC)
- RBAC management

### Real-time Features
- Pod logs streaming (WebSocket)
- Pod shell access (WebSocket)
- Resource monitoring and metrics

## Resource pages and favorites

Use `view=page` for resource objects and `view=names` for name and namespace pairs. Both take a `limit` from 1 to 500. Use the collection path for a cluster-scoped resource or for all accessible namespaces. Select a namespace explicitly to narrow the query.

```http
GET /api/v1/namespaces/default/pods?clusterId=demo-a&view=page&limit=200&matchUID=uid-a,uid-b&nameContains=checkout&labelSelector=app%3Dweb
GET /api/v1/nodes?clusterId=demo-a&view=names&limit=100
```

The optional `matchUID` filter requires `view=page`. Supply a single comma-separated list of 1–25 distinct UIDs, each matching `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`. Invalid values return HTTP 400. Results must satisfy the user's access grants, namespace, label selector, case-insensitive name substring and UID filter. UID filtering omits `remainingItemCount`. Pod budgets cover only returned objects.

Always set a single explicit `clusterId` for a paged view. The opaque `ck1.` cursor expires after five minutes. Its scope includes the caller, role, grant identities, cluster, resource, namespace, view, limit and filters. The underlying Kubernetes token stays on the server. Requests that lose permission can return 403 before the next page or export, including requests already in flight. A missing read authorization context denies the response.

Each request scans at most ten upstream pages. Continue with the same filters and the URL-encoded `data.metadata.continue` token, even when `data.items` is empty. Stop at an empty token. Restart from page one on HTTP 410. The console stores only UIDs and namespaces per account, cluster and resource type for favorites. It checks each returned identity, discards incomplete scans and never retries without the filter.

## Conditional resource deletion

The resource detail page, quick YAML viewer and Pod workbench use the following dedicated routes. Take the target cluster, scope, name, UID and opaque resource version from the same review. Require new confirmation if any of them changes.

| Method | Path |
| --- | --- |
| DELETE | `/api/v1/namespaces/{namespace}/{resource}/{name}/_if-current` |
| DELETE | `/api/v1/{resource}/{name}/_if-current` |

Send exactly one of each query parameter, `clusterId`, `uid` and `resourceVersion`, URL-encoded. Use a bearer token in the Authorization header. The original DELETE permission and access grants still apply. Cluster-scoped resources require cluster-wide access. Namespace deletion is excluded. The server passes UID and version together in Kubernetes `DeleteOptions.preconditions`. HTTP 200 means the API accepted the deletion. A grace period or finalizers may delay removal.

HTTP 400 rejects missing, ambiguous or malformed inputs. HTTP 403 indicates denied access. A 409 requires a fresh read and review. A 404 can mean the object is gone, the cluster is unavailable or the server lacks this route. If the response is lost, verify the object and audit history before considering another request. Never retry via the legacy name-only DELETE route. Older clients using that route retain their existing behavior.

## AI provider settings

`GET /api/v1/ai/status` reports the effective provider and model. The built-in `mock` provider runs locally. For `openai`, the model defaults to `gpt-6-luna` on startup and when an administrator saves a blank model via `PUT /api/v1/settings/ai`. An omitted field in a partial update retains its value. Switching from the built-in mock default selects the OpenAI default. The settings response includes `default_openai_model` and `api_key_set`. Keep API keys private. The ready flag checks local configuration only.

[OpenAI retires GPT-4o mini on January 14, 2027](https://developers.openai.com/api/docs/deprecations). Existing explicit model IDs are preserved. Clear a pinned model to opt into the new default, or choose an ID available at your compatible gateway. The client uses `/chat/completions`. For [GPT-6 Luna](https://developers.openai.com/api/docs/models/gpt-6-luna), it omits `temperature` in both chat and investigations and sends `reasoning_effort: "none"` when using tools. Other model IDs keep their previous sampling settings.

## Workload investigations

Send `POST /api/v1/ai/chat?clusterId=<id>` with a bearer token and a JSON request. This endpoint requires cluster-wide read access. The AI provider must be enabled. The built-in `mock` provider gathers live evidence without a model API key.

```json
{
  "messages": [{ "role": "user", "content": "Check this rollout" }],
  "namespace": "default",
  "language": "en",
  "investigate": { "kind": "Deployment", "namespace": "default", "name": "orders", "uid": "sample-uid" }
}
```

Replace the sample UID with the observed Kubernetes UID. A mismatched UID stops collection. Omitting it resolves the current object by name. Only `Deployment` and `Pod` targets are supported. The two namespaces must match. The console pins both the cluster and UID when it starts an investigation automatically.

Parse `text/event-stream` and decode each `data` field as JSON. A successful investigation emits `investigation` with an `InvestigationReport`, `message` with local evidence references such as `[E1]`, and `done`. Handle a possible `error` event and check individual source states even on HTTP 200. An empty sample, a partial result or a missing source cannot confirm health. The [OpenAPI document](openapi.yaml) defines field types and enums.

Check `incomplete` independently of `state`. When a sample already contains a warning, the finding keeps `state: warning` even when pagination, unusable timestamps or a log limit sets `incomplete: true`. A partial sample without an observed warning has `state: partial`. Treat counts as sample counts in both cases.

Events cover a 30-minute window within the first 200 records per object. For a Deployment the first 200 matching ReplicaSets and Pods are checked by controller UID. At most one container is sampled for up to 80 lines or 16 KiB over 30 minutes. Log evidence contains counts only. The configured OpenAI-compatible provider can suggest one check from a constrained set of summaries. It cannot choose targets, tools or revisions. `reviewHistory` enables a comparison in the console. Preview, confirmation and any required approval are separate operations.

Omitting `investigate` starts ordinary chat. It may send history and tool output, including logs, events and workload YAML, to the configured provider. Chat and MCP share seven read-only tools. For Secrets and ConfigMaps, `get_resource` returns only kind, namespace, name and entry count.

## Audit history

When API request auditing is enabled, POST requests to `/ai/chat` and `/ai/mcp` are recorded as reads. A verified workload investigation records the cluster, namespace, object name and UID. Unverified UIDs, prompts, answers and log samples are omitted. A successful HTTP response can contain incomplete findings. Historical audit rows retain their original classification.

Administrators can combine `cluster_id`, `namespace`, `object_uid`, `batch_id`, `approval_id`, `action` and `user_id` on `GET /api/v1/audit/logs` and `GET /api/v1/audit/report`. The first three filters use the target fields recorded on the event. They will exclude older events that lack those fields. A batch ID is a correlation key only. Use `denials_only=true` to match dedicated `permission_denied` events and API requests that returned HTTP 403. The original action names are preserved.

The log list returns up to 100 entries per page. Use inclusive RFC3339 `start_time` and `end_time` for both endpoints. These bounds are required for the report. Use `summary_only=true` to skip event payloads. Compare `matched_events` and `total_events` or check `truncated` before interpreting a breakdown of the latest 10,000 events.

A field change marked `preview` or `submitted` describes a proposed operation. Check the corresponding write result, approval status and live Kubernetes state separately. The console provides a reduced JSON export of the displayed page. API responses can contain operator identifiers and IPs and must be protected.

## Read-only reports

These endpoints use the authenticated `/api/v1` base URL and require an explicit `clusterId`. See [the OpenAPI definitions](openapi.yaml) for field types and response states.

| GET path | Scope | Result |
| --- | --- | --- |
| `/monitoring/inspection` | Cluster-wide access, optional `target=v1.36` | Weighted checks, coverage, blockers and evidence |
| `/monitoring/efficiency` | Optional `namespace` | Current Pod requests, hourly P95, coverage and optional OpenCost allocation |
| `/gitops/applications` | Optional Application `namespace` | Argo CD comparison and deployment revisions, health and drift |
| `/topology/service` | Required `namespace` and `service` | Routes, ports, endpoints, policies and optional Hubble samples |
| `/compliance/reports` | Optional `namespace`, `read:compliance` | Trivy image and configuration summaries, Kyverno results, owners and referenced exceptions |

All-namespace reads and Hubble samples require cluster-wide access. Check availability and truncation before interpreting empty collections. These requests do not change workloads.

Compliance reads at most 300 reports per source. Inspect `sources` and each row's `incomplete` flag. The console compares a report's UID, resource version, owner and container across reads. A missing report or a different UID cannot establish remediation. Relative Kyverno cleanup TTLs have no inferred expiry. The API returns selected identifiers and counts. It does not trigger a scan or expose report messages.

## Historical logs

`POST /api/v1/logs/history?clusterId=cluster-id-a&namespace=shop` requires `read:loghistory`. The search is audited as a read. Keep search text in the body and out of URLs. Both timestamps are required. Start is inclusive, end exclusive, and each request spans up to 24 hours.

```json
{
  "start": "2026-12-25T10:15:00Z",
  "end": "2026-12-25T10:46:00Z",
  "pod": "orders-0",
  "container": "api",
  "app": "orders",
  "contains": "timeout",
  "limit": 200
}
```

Pod, container and app filters are exact label matches. `contains` is case-sensitive literal text of at most 256 UTF-8 bytes. A request is limited to 4096 bytes. The default is 200 lines, the maximum 500. Inspect `state` on HTTP 200, including `unconfigured`, `forbidden`, `throttled`, `invalid` and `tooLarge`. A Loki response over 4 MiB is rejected. A line over 8192 bytes is shortened and flagged. Log text can be sensitive. Reused Pod names may match multiple instances. Trace links use only a configured HTTPS template and a valid trace ID.

When an alert has `pod_uid`, send `podUid` with `pod` to pin the original instance. The Loki source requires an explicit `pod_uid_label` mapping. A missing mapping returns `identityUnavailable`. A reused name never silently widens an identity-bound search. Follow controller references only while their UIDs match. Recheck session and scope when resuming a search or exporting a live report.

## Volume recovery drills

Use `GET /storage/recovery/{namespace}?clusterId=...` with `read:volumerecovery`. A partial grant returns local claims and snapshots only. A backup name or Completed status alone does not prove volume coverage. Check the source states, claim UID and per-volume evidence. Only managed, unexpired, completed CSI uploads with verified identity are eligible for isolated restore.

For an administrator using database storage, submit the source and storage-location references to `POST /storage/recovery/{namespace}/_preview`. Use a dedicated sample PVC labelled `cilikube.io/recovery-sample=true` and the receipt from `cmd/volume-check -seed`. To restore, use the managed backup as the source, a new `ck-drill-` namespace and RPO/RTO in seconds. Supply the same explicit cluster ID on every request. After inspection, send just the ticket to the base POST within five minutes. A timeout, pending record or unknown outcome requires inspection of the named resources before another preview.

After Restore and DataDownload complete, run the probe on the recovered volume, then post its receipt, Pod name and simulation flag once to `/{id}/verify` under the same base route. Evidence combines operator-reported checks with independently observed cluster state. The service never executes commands on a Pod or automatically deletes a namespace.

Administrators can use `GET /storage/recovery/{namespace}/{id}/evidence?clusterId=...` to export one `cilikube.volume-drill.v1` record. Its verification result is fixed. Each request refreshes the ownership and identity of the recorded Namespace, NetworkPolicy, Pod, PVC and PV. Check `mode`, `unchecked` and each inventory state before cleanup. The report omits file contents, digests and storage credentials. It cannot prove physical reclamation or consistency of other volumes.

## Storage diagnostics and snapshots

Use `/api/v1/storage/claims/{namespace}/{name}` as the base. Include an explicit `clusterId` on all three requests.

1. `GET` the base with `uid` to pin a PVC. The response requires `read:claimdiagnosis`. Namespace-only access omits the PV, nodes, attachments and cluster-scoped classes. A read may succeed with unavailable optional sources.
2. Only when `canCreate` is true, `POST` to `/snapshots/_preview` with a new snapshot `name` plus `claim`, `volume` and `class` objects. Copy only `name`, `uid` and `version` from the claim, its bound volume and one returned class. Check the server dry run, CSI driver and deletion policy. Both writes require cluster-wide scope, `read:claimdiagnosis`, `write:volumesnapshots` and Kubernetes create access.
3. After user confirmation, `POST` only `{"ticket":"<ticket from preview>"}` to `/snapshots`. The ticket expires in five minutes and is bound to one user, resource, cluster connection and plan. In single-instance mode the ticket lives in the process. High-availability replicas share single-use confirmations in PostgreSQL. The server rechecks object versions and access before creating a fixed `snapshot.storage.k8s.io/v1` object.

`submitted` means the API accepted the object. Refresh the diagnosis to check readiness. On conflict or an indeterminate outcome, inspect existing snapshots before a new preview. Never retry a create automatically. Kubernetes references the source PVC by name, so validation and creation across resources cannot be atomic. Follow the application's consistency and backup procedures. No snapshot deletion or restoration endpoint is included.

## Audit retention and delivery

Administrators can use `GET /api/v1/audit/maintenance` to inspect the UTC cutoff, eligible rows, protected rows, queue statistics and the most recent 20 failures, with retryable rows first. `POST /api/v1/audit/deliveries/{id}/retry` accepts `{"confirm":true}` for a failed record's `auditId`. HTTP 409 means it cannot be requeued. A successful response confirms queueing only.

Automatic pruning and HTTPS delivery are independent opt-ins for database storage. The retention setting alone produces an estimate. Unfinished deliveries protect their audit records. Delivery includes a limited summary of new events and a stable `Idempotency-Key` equal to `eventId`. Receivers must deduplicate. Changing the destination pauses its previous queue. See [deployment settings](../../deployments/helm/README.md#compliance-logs-storage-and-audit).

## Authentication

Use the session token in the Authorization header for protected endpoints.

```
Authorization: Bearer <jwt_token>
```

### Password and authenticator sign-in

`POST /api/v1/auth/login` accepts `username` and `password`. A 200 response can represent either stage. A completed sign-in has `data.token`, `data.user` and `data.expires_at`. If `data.mfa_required` is true, keep `data.mfa_token` in memory and send it with a six-digit `code` to `POST /api/v1/auth/mfa/verify`. After a failed verification start again with the password. A challenge alone grants no session.

Use `GET /api/v1/profile` to read `totp_enabled` and `account_read_only`. The legacy `/auth/profile` returns only username and roles. To add an authenticator, call `POST /auth/mfa/setup` and render the returned `otpauth` URI locally. Keep the key private. Complete `POST /auth/mfa/enable` in the same session with an authenticator code. An active authenticator cannot be replaced this way. `POST /auth/mfa/disable` requires a current code. Administrator reset revokes existing sessions.

Changing a password via `POST /auth/change-password` or `PUT /profile/password` revokes all sessions in the same storage operation. Sign in with the new password. `POST /auth/logout` also revokes all sessions for that account. If it returns 503, clear local credentials and check server-side revocation separately.

### Passkeys

Start registration at `POST /auth/passkey/register/begin` or sign-in at `POST /auth/passkey/login/begin`. Use the returned `options.publicKey` with the WebAuthn browser APIs. Send the resulting JSON credential to the matching `finish` path with the single-use `session_id` query parameter. Keep this request ID out of proxy access logs. Registration requires the original authenticated session. The browser origin must match throughout each request pair. For a public deployment set `webauthn.rp_id` and `webauthn.origins` explicitly.

Pending authenticator setup, second-factor verification and passkey requests are bounded and expire within five minutes. They live in memory on a single instance. In high-availability mode they are encrypted and shared across replicas. Protect database backups as they may contain enrolled authenticator secrets. Authentication, profile and audit responses use `Cache-Control: no-store`.

### OpenID Connect

Check `GET /auth/oidc/info`, then use `POST /auth/oidc/start` to begin a browser-bound login. Keep the HttpOnly cookie and return the code and state through `POST /auth/oidc/callback`. The console callback is `/login/oidc/callback`. Never log authorization codes, cookies or tokens. Administrators use `GET /admin/oidc`, `POST /admin/oidc/discover` and `PUT /admin/oidc` to check the configured issuer and replace versioned group rules. Replacement revokes existing federated sessions and synchronized grants. Upstream membership changes take effect on the next sign-in. For immediate revocation, restrict `POST /auth/oidc/revoke` to the lifecycle service and authenticate with the separate `CILIKUBE_OIDC_REVOKE_TOKEN`.

## Projects and operations

All paths in this section are relative to `/api/v1`. See [OpenAPI](openapi.yaml) for request fields and [the isolated tests](../../tests/integration/README.md) for executable scenarios.

| Capability | Entry points | Behavior |
| --- | --- | --- |
| Teams and projects | `GET /me/projects` and `GET /me/projects/{id}`, administration under `/admin/teams` and `/admin/projects` | Only active allocations with matching namespace UIDs grant scope. Membership and direct grants are independent. Review `samples` alongside `observed`. Missing samples do not prove zero usage. |
| Namespace allocation | `POST /admin/projects/{id}/namespaces/_preview` followed by `POST /admin/projects/{id}/namespaces` | Confirm the preview ticket once. Concurrent assignments reserve budget. Resolve uncertain writes with `POST /admin/projects/{id}/namespaces/{allocation}/reconcile` after checking object identities. |
| Replicas | `GET /admin/availability` | Verify live heartbeats, configuration agreement, revision convergence and active leases. The report excludes lease tokens. A live process may have an unready database. Use `/live` and `/ready` at the server root. |
| Plugins | `GET /plugins` and `GET /plugins/{id}/entry?digest=...`, `GET /admin/plugins` and `PUT /admin/plugins/{id}` | User catalog and entry checks enforce role, compatibility and activation. Verify the manifest and content digest before enabling a changed entry. Serve only through the authenticated API and sandboxed viewer. |
| Rollouts | `GET /provision/rollouts/candidates?simulation=true`, `GET` or `POST /provision/rollouts`, `GET /provision/rollouts/{id}` and `POST /provision/rollouts/{id}/actions` | Begin with simulated batches. Specify the mode explicitly. Use the latest revision for each action. Inspect previous attempts before retrying a paused rollout. Each subsequent batch needs approval. |

## API Endpoints Structure

```
/api/v1/
├── auth/                 # Authentication endpoints
├── clusters/             # Cluster management
├── proxy/               # Kubernetes API proxy
├── summary/             # Dashboard and summary data
└── installer/           # Installation utilities
```

## Usage Examples

### Login
```bash
curl -X POST http://localhost:8080/api/v1/auth/login \
  -H "Content-Type: application/json" \
  -d '{"username": "admin", "password": "password"}'
```

### List Clusters
```bash
curl -X GET http://localhost:8080/api/v1/clusters \
  -H "Authorization: Bearer <token>"
```

### Proxy to Kubernetes API
```bash
curl -X GET "http://localhost:8080/api/v1/proxy/api/v1/pods?clusterId=<cluster-id>" \
  -H "Authorization: Bearer <token>"
```

## WebSocket Endpoints

### Pod Logs
```
ws://localhost:8080/api/v1/proxy/api/v1/namespaces/{namespace}/pods/{name}/logs/ws?clusterId=<cluster-id>&container=<container>
```

### Pod Shell
```
ws://localhost:8080/api/v1/proxy/api/v1/namespaces/{namespace}/pods/{name}/exec/ws?clusterId=<cluster-id>&container=<container>
```

## Response Format

Most JSON endpoints use a response envelope. Streaming endpoints have separate formats.

### Success Response
```json
{
  "code": 200,
  "message": "success",
  "data": {}
}
```

### Error Response
```json
{
  "code": 400,
  "message": "error description"
}
```

## Development

To add an API endpoint, follow these steps.

1. Update the OpenAPI specification in `openapi.yaml`
2. Implement handlers in `internal/handlers/`
3. Add routes in `internal/routes/`
4. Update this documentation

## Tools

- **Swagger UI**: Use tools like Swagger Editor to view and test the API
- **Postman**: Import the OpenAPI spec for API testing
- **curl**: Command-line testing examples provided above
