# Helm Deployment

This directory contains Helm charts for deploying CiliKube in Kubernetes clusters with parameterized configurations.

## Quick Start

Chart 1.8.0 pins both GHCR images to v1.8.0 and supports Linux amd64 and arm64. Review [the ClusterRole](cilikube/templates/rbac.yaml) before granting access. The default installation uses one SQLite replica and a persistent volume. Use the [PostgreSQL profile](#high-availability) before enabling multiple replicas.

For the first installation, create a private values file outside the repository. Keep the file for upgrades. Replacing the encryption key may make existing credentials unreadable.

```bash
umask 077
values="$HOME/.cilikube-values.yaml"
test -e "$values" || cat >"$values" <<EOF
secrets:
  jwtSecret: "$(openssl rand -hex 32)"
  encryptionKey: "$(openssl rand -hex 16)"
EOF

helm repo add ciliverse https://charts.cillian.website
helm repo update ciliverse
helm upgrade --install cilikube ciliverse/cilikube --version 1.8.0 \
  -n cilikube --create-namespace -f "$values" --wait
kubectl -n cilikube port-forward svc/cilikube-frontend 8888:80
```

For a local package, substitute `./deployments/helm/cilikube` or `./cilikube-1.8.0.tgz` for `ciliverse/cilikube --version 1.8.0`. Override both `backend.image.repository` and `frontend.image.repository` for a private registry.

Open `http://127.0.0.1:8888`. The frontend forwards API requests, WebSockets, uploads and authenticated plugin requests. In a second terminal, check that `curl -fsS http://127.0.0.1:8888/api/v1/auth/oauth/providers` returns JSON. A running local Vite server may already use port 8888. Pick another local port in both commands in that case.

For Ingress, add `--set ingress.enabled=true --set-string ingress.host=cilikube.example.com` to the same Helm command. Configure DNS and TLS on the gateway before using the public hostname. The Ingress routes `/api` directly to the backend and `/` to the frontend. The frontend also proxies `/uploads/`. Plugins are delivered under `/api/v1/plugins`. Verify the same JSON endpoint and open the terminal through the chosen hostname.

## Prerequisites

- Kubernetes cluster v1.36.2+ (tested with 1.36.2)
- Helm v3.0+
- kubectl configured to access your cluster

## Chart Structure

```
helm/
└── cilikube/
    ├── Chart.yaml          # Chart metadata
    ├── values.yaml         # Default configuration values
    ├── values-dev.yaml     # Development environment values
    ├── values-prod.yaml    # Production environment values
    └── templates/
        ├── deployment-backend.yaml
        ├── deployment-frontend.yaml
        ├── service-backend.yaml
        ├── service-frontend.yaml
        ├── configmap.yaml
        ├── secret.yaml
        ├── ingress.yaml
        ├── rbac.yaml
        ├── velero-rbac.yaml
        ├── pdb.yaml
        ├── pvc.yaml
        └── hpa.yaml
```

## Configuration

See [values.yaml](cilikube/values.yaml) for supported keys. Review the permissions in [rbac.yaml](cilikube/templates/rbac.yaml) before installation. Keep one backend replica and disable autoscaling when using the default SQLite volume. Ensure the storage class supports writing to the volume as group 1001.

### High availability

[values-prod.yaml](cilikube/values-prod.yaml) is an example for a shared PostgreSQL database, a ReadWriteMany volume and at least two backend replicas. Replace the host, registry, domain and existing Secret references. Confirm your storage class supports the requested access mode and UID/GID 1001. The default SQLite configuration is single-instance and uses Recreate. Changing the database driver does not migrate existing records. Plan and verify that migration separately before switching traffic.

| Setting | Required data |
| --- | --- |
| `highAvailability: true` | Matching configuration and plugin assets on every instance. Use `database.type: postgresql`, PostgreSQL 14+ and a dedicated database. The migration account needs schema and trigger privileges. |
| `database.existingSecret` | The `CILIKUBE_POSTGRES_PASSWORD` key. Set the hostname, user, database and port separately. The TCP connection uses `verify-full`. For private roots, set `database.caSecret` to a Secret with `ca.crt`. |
| `secrets.existingSecret` | Keep a stable `JWT_SECRET` and an exactly 32-byte `ENCRYPTION_KEY`. An unused or missing key can make existing credentials inaccessible. Store the original keys with protected backups. |
| `persistence.enabled: true` | Use `persistence.accessMode: ReadWriteMany` for shared uploads and offline bundles. Do not assume a ReadWriteOnce volume can be converted in place. |
| `autoscaling.enabled: true` | Specify at least two replicas and a maximum at least as large. The HPA owns the replica count. With autoscaling disabled set `backend.replicas` explicitly. |

Render both profiles with `bash tests/integration/check-chart.sh` before deployment. After startup check `/live`, `/ready` and administrator **Settings → Instances and jobs**. Compare heartbeats, revision agreement and active leases across replicas. Confirm actual node distribution, storage access, database failover and capacity separately. A disruption budget only covers voluntary disruptions.

Before an upgrade, pause new changes, check running jobs and capture a database backup plus shared files, configuration and keys. Validate restoration in an isolated environment. The [database rehearsal](../../tests/integration/README.md#platform-database-rehearsal) exercises this on disposable data. A Helm rollback restores release resources. Restoring the database and matching keys requires a separate recovery procedure. Coordinate incompatible schema, key and configuration changes during a maintenance window.

### OpenID Connect

Configure a web client for authorization code flow with S256 PKCE. Use the exact HTTPS console origin and callback path. The following options reference a Secret created outside Helm.

```yaml
oidc:
  enabled: true
  name: Company login
  issuer: https://identity.example.org
  clientId: cilikube
  redirectUrl: https://console.example.org/login/oidc/callback
  existingSecret: cilikube-identity
  groupsClaim: groups
  scopes: [openid, profile, groups]
  sessionMinutes: 15
```

Set `CILIKUBE_OIDC_CLIENT_SECRET` for a confidential client. A public client must declare `publicClient: true`. Use boolean values for switches. The optional `CILIKUBE_OIDC_REVOKE_TOKEN` key enables trusted lifecycle notifications with a separate credential at least 32 bytes long. Restrict the endpoint at the gateway. If provider metadata references other trusted HTTPS origins, add them explicitly to `oidc.endpointOrigins` without paths. Avoid logging callback query strings, tokens or cookies.

Verify an emergency local administrator before enabling sign-in. Check discovery and set exact group names, viewer or editor roles and optional projects in the console. No matching group means no federated access. Review [synchronization and revocation](../../api/v1/README.md#openid-connect) before changing rules. Session lifetime is capped at 60 minutes.

### Existing Prometheus endpoints

The chart mounts its configuration read-only. Add the following section to the private values file and run the same upgrade command after registering clusters. Use the IDs returned by the clusters API. Each endpoint must be restricted upstream to the metrics of the corresponding cluster.

```yaml
prometheus:
  enabled: true
  clusterURLs:
    cluster-id-a: https://prom-a.example.com
    cluster-id-b: https://prom-b.example.com
  timeout: 15s
```

For a single registered cluster with no bindings, `prometheus.url` supplies a default. Unbound clusters in multi-cluster installations show an unconfigured data source. The chart connects to existing monitoring services. Install collectors, Prometheus and dashboards separately if needed.

### Optional diagnostics and cost data

The console can read upgrade risks, service paths, Argo CD application status and resource usage. All four reports require an explicit cluster ID. Configure existing collectors and controllers independently.

```yaml
rbac:
  create: true
  readDiagnostics: true
  readArgoApplications: false

addonRanges:
  "registry.example.org/system/network:v1":
    min: "1.35"
    max: "1.36"

opencost:
  allocationURLs:
    cluster-id-a: https://cost.example.org/allocation/compute
  namespaceProjects:
    cluster-id-a:
      default: Storefront
      shop: Storefront
      payments: Finance
```

- The optional RBAC flags default to false and only affect the service account created by this chart. `readDiagnostics` adds `get` and `list` for PodDisruptionBudget, EndpointSlice and HTTPRoute. `readArgoApplications` adds `list` on Argo CD Applications across namespaces. Review the existing ClusterRole and the sensitivity of Application specs before enabling these grants. Check imported cluster credentials separately.
- Replace the example image and inclusive minor range with values verified by the operator. `addonRanges` matches exact image strings from enabled kube-system Deployments and DaemonSets. A missing rule produces an unknown result.
- Use the same cluster IDs as `prometheus.clusterURLs`. The Prometheus endpoint provides hourly CPU and memory samples, deprecated API metrics and optional Hubble metrics with destination namespace and Pod labels. Each upstream must isolate the target cluster.
- Set each OpenCost URL to a trusted cluster-specific allocation endpoint without credentials, query or fragment. It must accept `window=7d`, `aggregate=namespace`, `accumulate=true`, `includeIdle=true` and `shareIdle=false`. Redirects are disabled. Costs are displayed in USD. An absent source leaves amounts unknown. The namespace mapping groups returned allocations into projects.

The [API reference](../../api/v1/README.md) describes the report scopes and response types.

### Compliance, logs, storage and audit

The following example enables the two optional read grants on the chart's ServiceAccount. It assumes an existing Loki endpoint and a matching registered cluster ID. Review the base ClusterRole and credentials for each imported cluster separately.

```yaml
rbac:
  create: true
  readCompliance: true
  readVolumeSnapshots: true
  createVolumeSnapshots: false

loki:
  sources:
    cluster-id-a:
      url: https://logs.example.org
      tenant: storefront
      cluster_label: cluster
      cluster_value: east
      namespace_label: namespace
      pod_label: pod
      # Optional when ingestion records the Kubernetes Pod UID.
      pod_uid_label: k8s_pod_uid
      container_label: container
      app_label: app
      trace_url: https://traces.example.org/trace/{traceId}
  existingSecret: ""

audit:
  retentionDays: 90
  autoPrune: false
  existingSecret: ""
```

- `readCompliance` adds `list` on Trivy vulnerability and configuration reports, namespaced PolicyReports and Kyverno PolicyExceptions. The console can resolve ReplicaSets to Deployments via the existing apps permissions. Raw objects may contain sensitive data. Review access to the Kubernetes identity even though the console displays summaries.
- `readVolumeSnapshots` adds `list` on VolumeSnapshots and VolumeSnapshotClasses. `createVolumeSnapshots` includes those reads and adds `get` on classes, `create` on VolumeSnapshots and SelfSubjectAccessReviews. All three extension flags default to false. Use YAML booleans. The chart does not install CRDs, operators, the snapshot controller or the CSI driver. Review [the snapshot workflow](../../api/v1/README.md#storage-diagnostics-and-snapshots) before enabling writes.
- `rbac.readVolumeRecovery` grants read access to backup, restore, location, transfer and file backup evidence in `rbac.veleroNamespace`, default `velero`. Create the namespace and install Velero separately. `rbac.manageVolumeRecovery` includes those reads and permits Backup and Restore creation there. Both options default to false. They also enable snapshot discovery. Review the base ClusterRole separately because it already has broad core and networking access. Verify CSI snapshot support, Velero data movement, network policy enforcement and a dedicated sample PVC before [recovery drills](../../api/v1/README.md#volume-recovery-drills).
- Set `loki.sources` by registered ID. Supply the Loki base URL without credentials, query, fragment or `/loki/api/v1/query_range`. Endpoints shared by clusters require distinct enforced tenants or distinct values for the same trusted cluster label. Enforce isolation at ingestion and at the gateway, including aliases of the same backend. Use HTTPS. The optional trace template must include exactly one `{traceId}` outside the host. Never put credentials in either URL.
- For identity-bound searches, have Alertmanager send `pod_uid` and map `pod_uid_label` to a distinct Loki stream label. Verify cardinality costs before changing ingestion. Without the mapping, a UID-pinned request returns `identityUnavailable`.
- For bearer authentication, point `loki.existingSecret` to an existing Secret in the release namespace. Its `CILIKUBE_LOKI_TOKENS` key holds a JSON object mapping cluster IDs to tokens. The console refuses tokens over HTTP. The Loki gateway may log query URLs, including search terms. Review its logging policy.
- Audit maintenance uses database storage. `audit.retentionDays` accepts integers from 1 to 3650. First review the estimate and protected count in **Audit → Retention & delivery** and verify backups. Only `autoPrune: true` starts deletion at startup and hourly, up to 1000 eligible rows per pass. An active policy is managed through deployment configuration.
- For delivery, `audit.existingSecret` must name a Secret containing `CILIKUBE_AUDIT_WEBHOOK_URL` and optionally `CILIKUBE_AUDIT_WEBHOOK_TOKEN`. Use a trusted HTTPS URL without credentials, query or fragment. The sender refuses redirects. The receiver must deduplicate by `Idempotency-Key`. Only new events are queued. Changing the URL pauses old tasks. Unsent records remain protected from pruning.

Existing Secrets are read through environment variables. Restart the backend after rotating them. Keep credentials out of values files, ConfigMaps and command arguments. For standalone YAML, use `loki` directly as the cluster map and set `security.audit.retention_days` and `security.audit.auto_prune` as in [the production example](../../configs/config.prod.example.yaml). Keep the audit logging flags explicit.

## Upgrading

### Standard Upgrade

```bash
# Update repository
helm repo update

# Use the existing private file, including the original keys and overrides.
helm upgrade cilikube ciliverse/cilikube -n cilikube --version 1.8.0 \
  -f "$HOME/.cilikube-values.yaml" --wait
```

### Upgrade with New Values

```bash
# Upgrade with custom values
helm upgrade cilikube ciliverse/cilikube \
  --version 1.8.0 -f "$HOME/.cilikube-values.yaml" -f new-values.yaml \
  -n cilikube --wait
```

### Rollback

```bash
# List releases
helm history cilikube -n cilikube

# Rollback to previous version
helm rollback cilikube 1 -n cilikube
```

## Customization

### Adding Custom Resources

Add a template under `templates/`. This example reads the optional `customConfig` values.

```gotmpl
# templates/custom-configmap.yaml
{{- if (.Values.customConfig | default dict).enabled }}
apiVersion: v1
kind: ConfigMap
metadata:
  name: {{ include "cilikube.fullname" . }}-custom
  labels:
    {{- include "cilikube.labels" . | nindent 4 }}
data:
  custom.conf: |
    {{ .Values.customConfig.content | indent 4 }}
{{- end }}
```

### Custom Hooks

This example adds a Helm hook before installation.

```gotmpl
# templates/pre-install-job.yaml
apiVersion: batch/v1
kind: Job
metadata:
  name: {{ include "cilikube.fullname" . }}-pre-install
  annotations:
    "helm.sh/hook": pre-install
    "helm.sh/hook-weight": "-5"
    "helm.sh/hook-delete-policy": hook-succeeded
spec:
  template:
    spec:
      containers:
      - name: pre-install
        image: busybox
        command: ['sh', '-c', 'echo "Pre-install setup completed"']
      restartPolicy: Never
```

## Troubleshooting

### Check Release Status

```bash
# List releases
helm list -n cilikube

# Get release status
helm status cilikube -n cilikube

# Get release values
helm get values cilikube -n cilikube
```

### Debug Templates

```bash
# Render templates without installing
helm template cilikube ./deployments/helm/cilikube \
  -f values.yaml \
  --debug

# Dry run installation
helm install cilikube ./deployments/helm/cilikube \
  --dry-run --debug
```

### Common Issues

1. **Values not applied**
   ```bash
   # Check current values
   helm get values cilikube -n cilikube
   ```

2. **Template errors**
   ```bash
   # Validate templates
   helm lint ./deployments/helm/cilikube
   ```

3. **Resource conflicts**
   ```bash
   # Check existing resources
   kubectl get all -n cilikube
   ```

## Uninstallation

```bash
# Uninstall release
helm uninstall cilikube -n cilikube

# Delete namespace (optional)
kubectl delete namespace cilikube
```

## Contributing

When modifying the Helm chart:

1. Update `Chart.yaml` version
2. Document changes in `CHANGELOG.md`
3. Test with different value combinations
4. Validate templates with `helm lint`
5. Update documentation
