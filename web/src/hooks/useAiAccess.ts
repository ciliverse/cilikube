import { useQuery } from '@tanstack/react-query'
import { getMyAccess } from '@/api/environment'
import { useCluster } from '@/store/cluster'

/** Chat and MCP can read outside the namespace selected in the composer. */
export function useAiAccess(active = true) {
  const { clusters, clusterId, activeCluster, loading, clusterError } = useCluster()
  const access = useQuery({
    queryKey: ['me-access'], queryFn: getMyAccess, retry: false,
    refetchOnWindowFocus: active, refetchInterval: active ? 60_000 : false,
  })
  const allowed = clusters.map(c => c.id || c.name).filter(id => access.isSuccess &&
    (access.data?.unrestricted || access.data?.grants?.some(g => g.cluster_id === id && !g.namespace)))
  return {
    access, allowed, pending: access.isPending || loading,
    authorized: !clusterError && !!activeCluster && allowed.includes(clusterId),
  }
}
