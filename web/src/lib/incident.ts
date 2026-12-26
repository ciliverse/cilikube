import { validLabel, validResourceName } from './kubeName.ts'
import { minuteInput } from './logHistory.ts'

const owners: Record<string, string> = {
  Pod: 'pods', ReplicaSet: 'replicasets', Deployment: 'deployments', DaemonSet: 'daemonsets',
  StatefulSet: 'statefulsets', Job: 'jobs', CronJob: 'cronjobs', ReplicationController: 'replicationcontrollers',
}

type Owner = { kind: string; name: string; uid: string; controller?: boolean; apiVersion?: string }
export type IncidentResource = { kind: string; name: string; uid: string }
export type IncidentObject = {
  metadata?: { uid?: string; namespace?: string; name?: string; ownerReferences?: Owner[] }
}

const uid = /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/

export function incidentResourcePath(namespace: string, ref: IncidentResource) {
  if (!validLabel(namespace) || !validResourceName(ref.name) || !uid.test(ref.uid) || !Object.hasOwn(owners, ref.kind)) return ''
  return '/' + owners[ref.kind] + '/' + namespace + '/' + ref.name
}

export function incidentAuditLink(clusterId: string, namespace: string, objectUid: string, start: string, end: string) {
  const from = Date.parse(start)
  const until = Date.parse(end)
  if (!clusterId || !validLabel(namespace) || !uid.test(objectUid) ||
    !(from > 0 && until > from && until - from <= 86400_000)) return ''
  // Log queries exclude their upper bound. The audit UI includes the last minute.
  return '/audit?' + new URLSearchParams({
    cluster_id: clusterId, namespace, object_uid: objectUid,
    start: minuteInput(from), end: minuteInput(until - 1),
  })
}

// Follow controller references under the original namespace, cluster and
// account. Each hop uses its own authorized resource GET. Do not retain the
// objects in the query cache or infer a controller from a name prefix.
export async function resolveIncident(namespace: string, pod: string, expected: string,
  read: (resource: string, name: string) => Promise<IncidentObject>) {
  const chain: IncidentResource[] = []
  let next: IncidentResource = { kind: 'Pod', name: pod, uid: expected }
  for (let depth = 0; depth < 3; depth++) {
    if (!incidentResourcePath(namespace, next) || chain.some(x => x.uid === next.uid)) return { chain, state: 'invalid' }
    const { metadata } = await read(owners[next.kind], next.name)
    if (!metadata || metadata.namespace !== namespace || metadata.name !== next.name || metadata.uid !== next.uid) {
      return { chain, state: 'replaced' }
    }
    chain.push(next)
    const controllers = metadata.ownerReferences?.filter(r => r.controller === true) ?? []
    if (!controllers.length) return { chain, state: 'verified' }
    const parent = controllers[0]
    const allowed = next.kind === 'Pod' ? ['ReplicaSet', 'DaemonSet', 'StatefulSet', 'Job', 'ReplicationController']
      : next.kind === 'ReplicaSet' ? ['Deployment'] : next.kind === 'Job' ? ['CronJob'] : []
    const api = ['CronJob', 'Job'].includes(parent.kind) ? 'batch/v1' : parent.kind === 'ReplicationController' ? 'v1' : 'apps/v1'
    if (controllers.length !== 1 || !allowed.includes(parent.kind) || parent.apiVersion !== api) return { chain, state: 'partial' }
    next = { kind: parent.kind, uid: parent.uid, name: parent.name }
  }
  return { chain, state: 'partial' }
}
