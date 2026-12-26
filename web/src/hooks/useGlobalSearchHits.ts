import { useEffect, useState } from 'react'
import { useQueries } from '@tanstack/react-query'
import { kinds, searchHits, searchPage } from '@/lib/globalSearch'
import { useAuth } from '@/store/auth'
import { useCluster } from '@/store/cluster'
import { useNamespace } from '@/store/namespace'

export function useGlobalSearchHits(query: string, enabled = true) {
  const { clusterId } = useCluster()
  const { namespace } = useNamespace()
  const { user, checkPermission } = useAuth()
  const [settled, setSettled] = useState('')
  const name = enabled ? query.trim().toLowerCase() : ''
  useEffect(() => {
    const timer = window.setTimeout(() => setSettled(name), 260)
    return () => window.clearTimeout(timer)
  }, [name])
  const ready = clusterId && name && settled === name
  const allowed = ready ? kinds.filter(kind => checkPermission(kind, 'read')) : []
  const results = useQueries({
    queries: allowed.map(resource => {
      const request = { clusterId, namespace: resource === 'nodes' ? '' : namespace, resource, name, labels: '', limit: 100 }
      return {
        queryKey: ['quick-search', user?.id ?? user?.username, request],
        queryFn: async ({ signal }: { signal: AbortSignal }) => {
          const page = await searchPage(request, signal)
          return searchHits(resource, page.items, name)
        },
        staleTime: 15_000, gcTime: 30_000, retry: false,
      }
    }),
  })
  return {
    hits: results.flatMap(r => r.isError ? [] : r.data || []).slice(0, 100),
    loading: Boolean(clusterId && name && !ready) || results.some(r => r.isLoading),
    partial: results.some(r => r.isError),
    namespace,
  }
}
