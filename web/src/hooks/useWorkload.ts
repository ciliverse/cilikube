import { useQuery } from '@tanstack/react-query'
import { apiGet } from '@/lib/api'
import { listResourcePage } from '@/api/resources'
import { resourcePath, type History } from '@/api/changes'
import { listEvents } from '@/api/cluster'
import { useCluster } from '@/store/cluster'
import { useAuth } from '@/store/auth'

export function useWorkload(obj: any, resource: string, active: boolean, warnings: boolean) {
  const { clusterId } = useCluster()
  const { user, checkPermission } = useAuth()
  const { uid, name, namespace } = obj?.metadata || {}
  const key = [user?.id ?? user?.username, clusterId, namespace, resource, uid]
  const enabled = Boolean(active && uid && clusterId && checkPermission(resource, 'read'))
  const deployment = resource === 'deployments'
  const history = useQuery({
    queryKey: ['history', ...key],
    enabled: enabled && deployment,
    queryFn: async ({ signal }) => {
      const data = await apiGet<History>(resourcePath(resource, namespace, name) + '/_history', { clusterId }, signal)
      if (data.uid !== uid) throw new Error('Deployment UID changed')
      return data.revisions
    },
    refetchInterval: 15_000,
  })
  const labels = Object.entries(obj?.spec?.selector?.matchLabels || {}).map(([k, v]) => k + '=' + v).join(',')
  const podQuery = useQuery({
    queryKey: ['workload-pods', ...key, labels],
    enabled: enabled && checkPermission('pods', 'read'),
    queryFn: ({ signal }) => listResourcePage({ clusterId, namespace, labels, name: '', limit: 500, resource: 'pods' }, signal),
    refetchInterval: 15_000,
    gcTime: 0,
  })
  const events = useQuery({
    queryKey: ['workload-warning', clusterId, namespace, user?.id ?? user?.username],
    enabled: enabled && warnings && checkPermission('events', 'read'),
    queryFn: ({ signal }) => listEvents({ clusterId, namespace, type: 'Warning', limit: 200 }, signal),
    refetchInterval: 30_000,
  })
  const revisions = history.isSuccess ? history.data : []
  const owners = new Set(deployment ? revisions.map(r => r.uid) : [uid])
  const pods = podQuery.isSuccess ? podQuery.data.items.filter(p =>
    p.metadata?.namespace === namespace && p.metadata?.ownerReferences?.some((r: any) => r.controller && owners.has(r.uid))) : []
  const objects = new Map<string, string>([[obj?.kind + '/' + name, uid]])
  for (const r of revisions) objects.set('ReplicaSet/' + r.name, r.uid)
  for (const p of pods) objects.set('Pod/' + p.metadata.name, p.metadata.uid)
  const alerts = events.isSuccess ? events.data.events.filter(e => {
    const objectUid = objects.get(e.objectKind + '/' + e.object)
    return e.namespace === namespace && objectUid && (!e.objectUid || e.objectUid === objectUid)
  }) : []
  return { history, revisions, podQuery, pods, events, alerts }
}
