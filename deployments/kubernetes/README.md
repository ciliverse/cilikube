# Kubernetes Deployment

This directory contains Kubernetes manifests for deploying CiliKube in a Kubernetes cluster.

## Quick Start

Use a private copy of these manifests. The backend and frontend use the same v1.8.0 release from GHCR. When mirroring them, update both image references. Set both values in `secret.yaml` to unique secrets and review the cluster permissions in `rbac.yaml`. Keep the same encryption key on upgrades.

Run these commands from the prepared manifest directory. Apply `ingress.yaml` separately when an Ingress controller is available.

```bash
kubectl apply -f namespace.yaml
kubectl apply -f secret.yaml -f configmap.yaml -f pvc.yaml -f rbac.yaml
kubectl apply -f service-backend.yaml -f service-frontend.yaml
kubectl apply -f deployment-backend.yaml -f deployment-frontend.yaml
kubectl -n cilikube rollout status deployment/cilikube-backend
kubectl -n cilikube rollout status deployment/cilikube-frontend
kubectl -n cilikube port-forward svc/cilikube-frontend 8888:80
```

Open `http://127.0.0.1:8888` and check `curl -fsS http://127.0.0.1:8888/api/v1/auth/oauth/providers` in a second terminal. The response should be JSON. Use another local port if Vite is already using 8888. The frontend proxies the API, WebSockets, plugin assets and uploads to `cilikube-backend:8080`.

For Ingress, configure the hostname, ingress class, TLS and DNS, then run `kubectl apply -f ingress.yaml`. Check the same API path and open a terminal through the hostname. The supplied Nginx Ingress limits request bodies to 50 MiB. Adjust the limit when uploading larger offline bundles.

## Installation requirements

Use a cluster with an available storage class, a compatible kubectl and a dedicated namespace. The supplied manifests use the stable networking and apps APIs. The console integration tests use Kubernetes 1.36.2.

The backend uses SQLite with a 5 GiB ReadWriteOnce claim mounted at `/app/data`. Keep one backend and use the Recreate strategy during upgrades. To scale the API, first migrate to shared PostgreSQL and use the [Helm high availability profile](../helm/README.md#high-availability). Avoid enabling an HPA on these manifests.

## Manifests

| File | Description |
|------|-------------|
| `namespace.yaml` | Namespace for CiliKube resources |
| `configmap.yaml` | Configuration files |
| `secret.yaml` | Sensitive configuration data |
| `deployment-backend.yaml` | Backend application deployment |
| `deployment-frontend.yaml` | Frontend application deployment |
| `service-backend.yaml` | Backend service |
| `service-frontend.yaml` | Frontend service |
| `ingress.yaml` | Ingress for external access |
| `pvc.yaml` | Persistent volume claims |
| `rbac.yaml` | RBAC permissions |

## Configuration

### Secrets and ConfigMap

The `cilikube-secrets` Secret supplies `JWT_SECRET` and `ENCRYPTION_KEY`. Use `openssl rand -hex 32` and `openssl rand -hex 16` respectively for new installations. Keep generated values outside version control. The backend needs write access to its data volume as group 1001.

The `cilikube-config` ConfigMap is mounted read-only. Set `prometheus.enabled` and `prometheus.cluster_urls` in its embedded config, using the registered cluster IDs as keys and independent Prometheus base URLs as values. Restart the backend after applying ConfigMap changes.

The Kubernetes service account in [rbac.yaml](rbac.yaml) has broad permissions, including access to Secrets and role bindings. Review and reduce the permissions for your deployment. Imported clusters use their own credentials. For existing installations, keep the original keys and back up the data before applying any upgrade.

The SQLite claim does not persist files outside `/app/data`. Provide separate storage for user uploads if they must survive Pod replacement. Configure a reverse proxy or Ingress for TLS and WebSocket traffic. Keep the metrics endpoint private.

## Troubleshooting

```bash
kubectl -n cilikube get pods,svc,pvc
kubectl -n cilikube describe deployment cilikube-backend
kubectl -n cilikube logs deployment/cilikube-backend --tail=100
kubectl -n cilikube get events --sort-by=.metadata.creationTimestamp
```

Check Secret values, storage permissions and probe responses if the backend never becomes ready. A failing frontend typically indicates a mismatched image, a missing Service or an incorrect upstream. Verify the reported version at `/api/v1/system/version`.

## Uninstall

Back up the database, keys and uploads first. In the private manifest directory, remove only the components you installed. Keep the Secret, PVC and namespace until you have verified the backup and retention requirements.

```bash
kubectl delete -f deployment-frontend.yaml -f deployment-backend.yaml
kubectl delete -f service-frontend.yaml -f service-backend.yaml
```

Remove any dedicated Ingress, service account, ClusterRole and ClusterRoleBinding when they are no longer used. Check for shared bindings before deleting cluster-scoped resources.
