import { clusterDetailResources, scopedDetailResources } from './insights.ts'
import { validUID } from './resourceView.ts'

export type DeleteMetadata = {
  name?: string; namespace?: string; uid?: string; resourceVersion?: string; deletionTimestamp?: string
}

export type DeleteTarget = Readonly<{
  clusterId: string; resource: string; namespace?: string; name: string; uid: string; resourceVersion: string
}>

// Copy primitives only. A refetch or a draft edit must never retarget an open confirmation.
export function reviewedDelete(
  clusterId: string, resource: string, namespace: string | undefined, name: string, meta?: DeleteMetadata,
): DeleteTarget | undefined {
  if (!clusterId || clusterId.trim() !== clusterId || !name || name === '.' || name === '..' || /[/\\%]/.test(name) ||
    meta?.name !== name || meta.deletionTimestamp || (meta.namespace || undefined) !== namespace) return
  if (namespace === undefined) {
    if (!clusterDetailResources.has(resource) || resource === 'namespaces') return
  } else if (!scopedDetailResources.has(resource) || !/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(namespace)) return
  const { uid, resourceVersion } = meta
  if (typeof uid !== 'string' || !validUID.test(uid) || typeof resourceVersion !== 'string' ||
    !/^[!-~]{1,256}$/.test(resourceVersion)) return
  return { clusterId, resource, namespace, name, uid, resourceVersion }
}

export function sameDeleteTarget(a: DeleteTarget, b?: DeleteTarget) {
  return a.clusterId === b?.clusterId && a.resource === b.resource && a.namespace === b.namespace &&
    a.name === b.name && a.uid === b.uid && a.resourceVersion === b.resourceVersion
}

export function deleteRequest(target: DeleteTarget) {
  const { clusterId, namespace, resource, name, uid, resourceVersion } = target
  const scope = namespace ? '/namespaces/' + encodeURIComponent(namespace) : ''
  return {
    path: '/api/v1' + scope + '/' + resource + '/' + encodeURIComponent(name) + '/_if-current',
    params: { clusterId, uid, resourceVersion },
  }
}
