import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { listClusters } from '@/api/cluster'
import { apiPost, getClusterId, setClusterId as persistClusterId } from '@/lib/api'
import { useAuth } from './auth'
import { clusterDetailResources, scopedDetailResources } from '@/lib/insights'
import { useLocation, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ClusterContext } from './cluster'

export function ClusterProvider({ children }: { children: ReactNode }) {
  const { isAuthenticated, user } = useAuth()
  const { t } = useTranslation()
  const [params, setParams] = useSearchParams()
  const { pathname, key: locationKey } = useLocation()
  const [replacedLink, setReplacedLink] = useState<string>()
  // Resolve shared search links before mounting any cluster-scoped query.
  const named = /^\/([^/]+)\/[^/]+\/[^/]+\/?$/.exec(pathname)
  const global = /^\/([^/]+)\/[^/]+\/?$/.exec(pathname)
  const detail = /^\/persistentvolumeclaims\/[^/]+\/[^/]+\/diagnosis\/?$/.test(pathname) ||
    (named && scopedDetailResources.has(named[1])) ||
    (global && clusterDetailResources.has(global[1])) ||
    /^\/topology\/service\/[^/]+\/[^/]+\/?$/.test(pathname) ||
    /^\/(?:ai|gitops|compliance|log-history|alerts|volume-recovery|efficiency|inspection)\/?$/.test(pathname)
  // Router replacements can commit after the context update. Do not reapply
  // the old link while a user-selected cluster replaces this history entry.
  const fleetTarget = pathname === '/ai' && params.get('inspect') === '1' ? params.get('cluster') : null
  const target = detail && replacedLink !== locationKey ? params.get('targetCluster') ?? fleetTarget : null
  const queryClient = useQueryClient()
  const [clusterId, setClusterIdState] = useState(() => getClusterId())
  const [switching, setSwitching] = useState(false)

  const { data = [], isLoading, isSuccess, error: clusterError } = useQuery({
    queryKey: ['clusters', user?.id ?? user?.username],
    queryFn: listClusters,
    enabled: isAuthenticated,
    staleTime: 30_000,
  })

  useEffect(() => {
    if (!isSuccess) return
    if (target !== null) {
      if (target && data.some(c => (c.id || c.name) === target) && target !== clusterId) {
        persistClusterId(target, false)
        setClusterIdState(target)
      }
      return
    }
    if (!data.length) {
      if (clusterId) {
        setClusterIdState('')
        persistClusterId('')
      }
      return
    }
    if (!clusterId || !data.some((c) => c.id === clusterId || c.name === clusterId)) {
      const next = data.find((c) => c.is_active)?.id || data[0].id || data[0].name
      setClusterIdState(next)
      persistClusterId(next)
    }
  }, [data, clusterId, isSuccess, target])

  const switchCluster = useCallback(
    async (id: string) => {
      if (!id || id === getClusterId()) return
      if (target !== null) {
        setReplacedLink(locationKey)
        const next = new URLSearchParams(params)
        next.set('targetCluster', id)
        next.delete('resourceUid')
        if (next.has('evidenceUid')) {
          for (const key of ['evidenceUid', 'logContainer', 'previous', 'console']) next.delete(key)
        }
        if (pathname === '/ai') {
          for (const key of ['investigate', 'inspect', 'tour', 'auto', 'cluster', 'namespace', 'uid', 'name', 'kind', 'resource']) next.delete(key)
        }
        if (/^\/(?:log-history|alerts)\/?$/.test(pathname)) {
          for (const key of ['namespace', 'pod', 'podUid', 'container', 'at', 'incident']) next.delete(key)
        }
        setParams(next, { replace: true })
      }
      setClusterIdState(id)
      persistClusterId(id)
      setSwitching(true)
      try {
        await apiPost('/api/v1/clusters/active', { id })
      } catch {
        /* still switch client-side; resource APIs carry ?clusterId= */
      } finally {
        await queryClient.invalidateQueries({
          predicate: (q) => {
            const key = q.queryKey[0]
            return key !== 'clusters' && key !== 'settings-system' && key !== 'settings-oauth'
          },
        })
        void queryClient.invalidateQueries({ queryKey: ['clusters'] })
        setSwitching(false)
      }
    },
    [queryClient, target, params, setParams, locationKey, pathname],
  )

  const setClusterId = useCallback(
    (id: string) => {
      void switchCluster(id)
    },
    [switchCluster],
  )

  const activeCluster = data.find((c) => c.id === clusterId || c.name === clusterId)

  const value = useMemo(
    () => ({
      clusters: data,
      clusterId,
      setClusterId,
      switchCluster,
      loading: isLoading,
      clusterError,
      switching,
      activeCluster,
    }),
    [data, clusterId, setClusterId, switchCluster, isLoading, switching, activeCluster, clusterError],
  )

  if (target !== null) {
    if (isLoading) return <p className="p-6">{t('common.loading')}</p>
    if (!isSuccess || !target || !data.some(c => (c.id || c.name) === target)) {
      return <div className="p-6"><p role="alert">{t('searchPage.missing')}</p>
        <a className="text-cyan" href="/search">{t('searchPage.title')}</a></div>
    }
    if (clusterId !== target) return <p className="p-6">{t('common.loading')}</p>
  }
  return <ClusterContext.Provider value={value}>{children}</ClusterContext.Provider>
}
