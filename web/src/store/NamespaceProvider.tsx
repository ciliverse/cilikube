import {
  useCallback,
  useEffect,
  useMemo,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { listNamespaces } from '@/api/cluster'
import { clearResourceVisits } from '@/lib/resourceView'
import { getMyAccess, type AccessSnapshot } from '@/api/environment'
import { useCluster } from './cluster'
import { scopedDetailResources } from '@/lib/insights'
import { useLocation, useMatch, useSearchParams } from 'react-router-dom'
import { NamespaceContext, ALL_NAMESPACES } from './namespace'

const STORAGE_KEY = 'cilikube_namespace'

// Ignore ordering differences between replicas. A membership or scope change
// must retire component-local log results, cached reports and saved cursors.
function accessKey(snapshot: AccessSnapshot) {
  if (snapshot.unrestricted) return '*'
  return JSON.stringify(snapshot.grants.map(g =>
    JSON.stringify([g.id, g.cluster_id, g.namespace, g.source, g.project_id, g.scope_role]),
  ).sort())
}

export function NamespaceProvider({ children }: { children: ReactNode }) {
  const { clusterId } = useCluster()
  const [params] = useSearchParams()
  const match = useMatch('/:resource/:namespace/:name')
  const claim = useMatch('/persistentvolumeclaims/:namespace/:name/diagnosis')
  // In-tab links retain the list scope, including "All namespaces".
  // A copied link or a new tab starts in the actual object's namespace.
  const { state } = useLocation()
  const linkedNamespace = params.has('targetCluster') && !state?.fromList
    ? claim?.params.namespace ?? (match && scopedDetailResources.has(match.params.resource || '') ? match.params.namespace : undefined)
    : undefined
  const [namespace, setNamespaceState] = useState(() => {
    if (linkedNamespace) return linkedNamespace
    const saved = localStorage.getItem(STORAGE_KEY)
    if (saved === null) return 'default'
    // Stored empty string means All namespaces
    return saved
  })

  const { data: raw = [], isLoading } = useQuery({
    queryKey: ['namespaces', clusterId],
    queryFn: listNamespaces,
    enabled: Boolean(clusterId),
  })
  const accessQ = useQuery({
    queryKey: ['me-access'],
    queryFn: getMyAccess,
    refetchInterval: 30_000,
    refetchOnWindowFocus: 'always',
    retry: false,
  })
  const queryClient = useQueryClient()
  const previous = useRef<string | undefined>(undefined)
  const [revision, setRevision] = useState(0)
  useLayoutEffect(() => {
    if (!accessQ.isSuccess) return
    const next = accessKey(accessQ.data)
    const changed = previous.current !== undefined && previous.current !== next
    previous.current = next
    if (!changed) return
    clearResourceVisits()
    queryClient.removeQueries({ predicate: q => !['me-access', 'clusters', 'namespaces'].includes(String(q.queryKey[0])) })
    for (const key of ['clusters', 'namespaces']) void queryClient.resetQueries({ queryKey: [key] })
    setRevision(v => v + 1)
  }, [accessQ.isSuccess, accessQ.data, queryClient])
  const data = (() => {
    const snap = accessQ.data
    if (!snap || snap.unrestricted || !clusterId) return raw
    const allowed = new Set(
      snap.grants.filter((g) => g.cluster_id === clusterId).map((g) => g.namespace),
    )
    if (snap.grants.some((g) => g.cluster_id === clusterId && !g.namespace)) return raw
    return raw.filter((ns) => allowed.has(ns))
  })()

  // A same-cluster evidence link can change the namespace without remounting.
  useEffect(() => {
    if (linkedNamespace) setNamespaceState(linkedNamespace)
  }, [linkedNamespace])

  useEffect(() => {
    if (!data.length) return
    // Keep All namespaces selection
    if (namespace === ALL_NAMESPACES) return
    if (!data.includes(namespace)) {
      const next = data.includes('default') ? 'default' : data[0]
      setNamespaceState(next)
      localStorage.setItem(STORAGE_KEY, next)
    }
  }, [data, namespace])

  const setNamespace = useCallback((ns: string) => {
    setNamespaceState(ns)
    localStorage.setItem(STORAGE_KEY, ns)
  }, [])

  const value = useMemo(
    () => ({
      namespaces: data,
      namespace,
      setNamespace,
      loading: isLoading,
      isAllNamespaces: namespace === ALL_NAMESPACES,
    }),
    [data, namespace, setNamespace, isLoading],
  )

  return <NamespaceContext.Provider key={revision} value={value}>{children}</NamespaceContext.Provider>
}
