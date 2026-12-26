import { Link, useLocation } from 'react-router-dom'
import { metaName, metaNamespace } from '@/api/resources'
import { argoOwner } from '@/lib/insights'
import { useCluster } from '@/store/cluster'

export function ResourceName({ resource, item, namespaced = true }: { resource: string; item: any; namespaced?: boolean }) {
  const location = useLocation()
  const { clusterId } = useCluster()
  const owner = argoOwner(item)
  const name: string = metaName(item)
  // Keep the generated Pod / ReplicaSet suffix visible in a narrow pinned cell.
  const tail = name.length > 18 ? name.match(/-[a-z0-9]{4,6}$/)?.[0] : undefined
  const path = namespaced ? [resource, metaNamespace(item), name] : [resource, name]
  const params = new URLSearchParams({ targetCluster: clusterId })
  if (item?.metadata?.uid) params.set('resourceUid', item.metadata.uid)
  return (
    <>
      <Link data-resource-link className="flex min-w-0 items-center font-semibold text-cyan hover:underline"
        to={'/' + path.map(encodeURIComponent).join('/') + '?' + params}
        title={name} aria-label={name} state={{ from: location.pathname, fromList: true }}>
        <span className="truncate">{tail ? name.slice(0, -tail.length) : name}</span>
        {tail && <span className="shrink-0">{tail}</span>}
      </Link>
      {owner && <Link to={'/gitops?app=' + encodeURIComponent(owner) + '&targetCluster=' + encodeURIComponent(clusterId)}
        className="ml-2 shrink-0 rounded border border-cyan/25 bg-cyan-faint px-1.5 py-0.5 text-[11px] text-cyan hover:underline"
        title={owner}>Argo CD</Link>}
    </>
  )
}
