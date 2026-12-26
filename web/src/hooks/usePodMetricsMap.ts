import { useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'
import { getPodMetrics, type PodMetricsItem } from '@/api/cluster'
import type { PodBudget } from '@/api/resources'
import { useCluster } from '@/store/cluster'
import { useAuth } from '@/store/auth'

export function podMetricsKey(namespace: string, name: string) {
  return `${namespace}/${name}`
}

function withBudget(usage: PodMetricsItem, budget: PodBudget) {
  const result = { ...usage }
  for (const key of ['cpuRequest', 'cpuLimit', 'memoryRequest', 'memoryLimit'] as const) {
    const cpu = key.startsWith('cpu')
    const value = cpu ? usage.cpuMilli : usage.memoryBytes
    if (!budget[key] || value == null) continue
    const ratio = value / budget[key]
    result[key] = cpu ? budget[key] + 'm' : +(budget[key] / 1048576).toFixed(2) + 'Mi'
    result[`${key}Ratio`] = ratio
    result[`${key}Percent`] = Math.round(100 * ratio) + '%'
  }
  return result
}

/** Page budgets are calculated by the API from the Pod specs already on screen. */
export function usePodMetricsMap(namespace: string, enabled: boolean, budgets?: Record<string, PodBudget>) {
  const { clusterId } = useCluster()
  const { user } = useAuth()
  const keys = budgets && Object.keys(budgets)
  const q = useQuery({
    queryKey: ['pod-metrics', clusterId, namespace, user?.id ?? user?.username, keys],
    queryFn: ({ signal }) => getPodMetrics(namespace || undefined, keys, clusterId, signal),
    enabled: enabled && Boolean(clusterId) && (!keys || keys.length > 0),
    refetchInterval: 15_000,
    staleTime: 10_000,
    gcTime: 15_000,
  })
  const map = useMemo(() => {
    const m = new Map<string, PodMetricsItem>()
    if (!q.isError) for (const p of q.data?.pods || []) {
      const key = podMetricsKey(p.namespace, p.name)
      const budget = budgets?.[key]
      m.set(key, budget ? withBudget(p, budget) : p)
    }
    return m
  }, [q.data, q.isError, budgets])
  return {
    map,
    available: !q.isError && Boolean(q.data?.available),
    message: q.data?.message || '',
    isLoading: q.isLoading,
  }
}
