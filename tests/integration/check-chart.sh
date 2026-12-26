#!/usr/bin/env bash
set -euo pipefail

chart=deployments/helm/cilikube
prod="$chart/values-prod.yaml"
helm lint "$chart" -f "$prod"
base="$(helm template lab "$chart")"
[[ "$base" == *'type: Recreate'* && "$base" == *'type: sqlite'* && "$base" != *'kind: HorizontalPodAutoscaler'* ]]
ha="$(helm template lab "$chart" -f "$prod")"
for expected in 'high_availability: true' 'sslmode: verify-full' 'sslrootcert: /app/pg-ca/ca.crt' 'key: CILIKUBE_POSTGRES_PASSWORD' 'kind: PodDisruptionBudget' 'type: RollingUpdate' 'maxUnavailable: 0' 'kind: HorizontalPodAutoscaler' 'ReadWriteMany' 'subPath: uploads'; do
  if [[ "$ha" != *"$expected"* ]]; then echo "Missing $expected" >&2; exit 1; fi
done
[[ "$ha" != *'kind: Secret'* && "$ha" != *'REPLACE_WITH_'* && "$ha" != *'type: sqlite'* ]]
backend="$(helm template lab "$chart" -f "$prod" --show-only templates/deployment-backend.yaml)"
[[ "$backend" != *'replicas:'* ]]
rejected() {
  if helm template lab "$chart" "$@" >/dev/null 2>&1; then
    echo "Unexpectedly accepted $*" >&2
    exit 1
  fi
}
rejected --set autoscaling.enabled=true
rejected --set backend.replicas=2
for override in highAvailability=false database.type=sqlite database.host= database.existingSecret= secrets.existingSecret= persistence.enabled=false persistence.accessMode=ReadWriteOnce autoscaling.minReplicas=1 autoscaling.minReplicas=6; do
  rejected -f "$prod" --set "$override"
done

oidc=(--set oidc.enabled=true --set oidc.issuer=https://identity.example.org --set oidc.clientId=console --set oidc.redirectUrl=https://console.example.org/login/oidc/callback)
[[ "$base" != *CILIKUBE_OIDC_* ]]
rejected "${oidc[@]}"
rejected "${oidc[@]}" --set oidc.publicClient=true --set oidc.sessionMinutes=61
rejected "${oidc[@]}" --set oidc.publicClient=true --set oidc.redirectUrl=https://console.example.org
rejected "${oidc[@]}" --set oidc.publicClient=true --set oidc.issuer=http://identity.example.org
private="$(helm template lab "$chart" -f "$prod" "${oidc[@]}" --set oidc.existingSecret=ck-idp)"
[[ "$private" == *"key: CILIKUBE_OIDC_CLIENT_SECRET"* && "$private" == *"key: CILIKUBE_OIDC_REVOKE_TOKEN"* && "$private" == *'name: "ck-idp"'* ]]
public="$(helm template lab "$chart" "${oidc[@]}" --set oidc.publicClient=true)"
[[ "$public" == *"public_client: true"* && "$public" != *CILIKUBE_OIDC_* ]]

# Refuse string booleans and inline client secrets. Non-empty strings such as
# "false" would otherwise enable the Helm template branch.
for value in oidc.enabled=false oidc.publicClient=false oidc.sessionMinutes=15 oidc.clientSecret=inline 'oidc.groupsClaim=bad claim'; do
  rejected --set-string "$value"
done
rejected "${oidc[@]}" --set oidc.publicClient=true --set-string oidc.issuer=https://user@identity.example.org
rejected "${oidc[@]}" --set oidc.publicClient=true --set-string oidc.redirectUrl=https://console.example.org/prefix/login/oidc/callback
rejected "${oidc[@]}" --set oidc.publicClient=true --set-string 'oidc.endpointOrigins[0]=https://identity.example.org/path'
rejected "${oidc[@]}" --set oidc.publicClient=true --set 'oidc.scopes={openid,offline_access}'
rejected "${oidc[@]}" --set oidc.publicClient=true --set 'oidc.scopes={profile,groups}'
rejected "${oidc[@]}" --set oidc.publicClient=true --set 'oidc.scopes={openid,openid}'
rejected -f "$prod" --set-string database.existingSecret=Invalid_Name
rejected -f "$prod" --set-string secrets.existingSecret=not/a/secret
provider="$(helm template lab "$chart" "${oidc[@]}" --set oidc.existingSecret=auth.console --set-string 'oidc.endpointOrigins[0]=https://keys.example.org:8443')"
[[ "$provider" == *'https://keys.example.org:8443'* && "$provider" == *'name: "auth.console"'* ]]

# Keep Velero resources in a namespaced Role. Snapshot creation is independent.
[[ "$base" != *'apiGroups: ["velero.io"]'* && "$ha" != *'apiGroups: ["velero.io"]'* ]]
read_role="$(helm template lab "$chart" -n console --set rbac.readVolumeRecovery=true --set rbac.veleroNamespace=backups --show-only templates/velero-rbac.yaml)"
[[ "$read_role" == *'kind: Role'* && "$read_role" == *'namespace: "backups"'* && "$read_role" == *'namespace: console'* ]]
[[ "$read_role" == *'"datauploads", "datadownloads"'* && "$read_role" != *'"create"'* && "$read_role" != *'ClusterRole'* ]]
manage="$(helm template lab "$chart" --set rbac.manageVolumeRecovery=true --show-only templates/velero-rbac.yaml)"
[[ "$manage" == *'resources: ["backups", "restores"]'* && "$manage" == *'verbs: ["create"]'* && "$manage" != *'"delete"'* ]]
without_rbac="$(helm template lab "$chart" --set rbac.create=false --set rbac.manageVolumeRecovery=true)"
[[ "$without_rbac" != *'apiGroups: ["velero.io"]'* ]]
for value in rbac.readVolumeRecovery=false rbac.manageVolumeRecovery=false rbac.veleroNamespace=Invalid_NS; do
  rejected --set-string "$value"
done
loki=(--set-string loki.sources.demo.url=https://logs.example.org)
mapped="$(helm template lab "$chart" "${loki[@]}" --set-string loki.sources.demo.pod_uid_label=k8s_pod_uid)"
[[ "$mapped" == *'"pod_uid_label":"k8s_pod_uid"'* ]]
rejected "${loki[@]}" --set-string loki.sources.demo.pod_uid_label=invalid-label
rejected "${loki[@]}" --set-string loki.sources.demo.token=inline
