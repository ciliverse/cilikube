import { createContext, useContext } from 'react'
import type { ClusterItem } from '@/api/cluster'

type ClusterContextValue = {
  clusters: ClusterItem[]
  clusterId: string
  setClusterId: (id: string) => void
  /** Switch active cluster and resolve after server sync + cache invalidation. */
  switchCluster: (id: string) => Promise<void>
  loading: boolean
  clusterError: Error | null
  switching: boolean
  activeCluster?: ClusterItem
}

export const ClusterContext = createContext<ClusterContextValue | null>(null)

export function useCluster() {
  const ctx = useContext(ClusterContext)
  if (!ctx) throw new Error('useCluster must be used within ClusterProvider')
  return ctx
}
