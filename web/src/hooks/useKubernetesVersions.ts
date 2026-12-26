import { useRef } from 'react'
import { useQuery } from '@tanstack/react-query'
import { provisionApi, type VersionsQuery } from '@/api/provision'

/** Kubernetes releases in the selected repository. A manual refresh also skips the server cache. */
export function useKubernetesVersions(query: VersionsQuery, enabled: boolean) {
  const forceNextFetch = useRef(false)
  const q = useQuery({
    queryKey: ['provision-versions', query.mirror || '', query.proxy || '', query.no_proxy || '', query.plan_id || '', !!query.form_source],
    queryFn: () => {
      const refresh = forceNextFetch.current
      forceNextFetch.current = false
      return provisionApi.versions({ ...query, refresh })
    },
    enabled,
    staleTime: 5 * 60_000,
    retry: false,
  })
  const refresh = () => {
    if (q.isFetching) return
    forceNextFetch.current = true
    return q.refetch()
  }
  return {
    data: q.data,
    error: q.error instanceof Error ? q.error.message : '',
    loading: q.isFetching,
    refresh,
  }
}

export type KubernetesVersionsState = ReturnType<typeof useKubernetesVersions>
