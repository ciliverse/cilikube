import { AxiosError } from 'axios'
import { collectFavorites, type Favorite } from '@/lib/resourceView'
import { deleteRequest, type DeleteTarget } from '@/lib/resourceDelete'
import { apiDelete, apiGet, apiPost, apiPut, getClusterId, getToken } from '@/lib/api'

export async function listNamespacedResource(namespace: string, resource: string) {
  // Empty namespace → cluster-wide list (GET /api/v1/<resource>)
  const path = namespace
    ? `/api/v1/namespaces/${encodeURIComponent(namespace)}/${resource}`
    : `/api/v1/${resource}`
  const data = await apiGet<{ items: any[] }>(path)
  return data.items || []
}

export async function listClusterResource(resource: string) {
  const data = await apiGet<{ items: any[] }>(`/api/v1/${resource}`)
  return data.items || []
}

export async function getNamespacedResource(namespace: string, resource: string, name: string) {
  return apiGet<any>(`/api/v1/namespaces/${namespace}/${resource}/${name}`)
}

export async function getClusterScopedResource(resource: string, name: string) {
  return apiGet<any>(`/api/v1/${resource}/${name}`)
}

export async function deleteIfCurrent(target: DeleteTarget) {
  const { path, params } = deleteRequest(target)
  return apiDelete<null>(path, params)
}

export async function updateNamespacedResource(
  namespace: string,
  resource: string,
  name: string,
  body: unknown,
  clusterId?: string,
) {
  return apiPut<any>(`/api/v1/namespaces/${namespace}/${resource}/${name}`, body, { clusterId })
}

export async function updateClusterScopedResource(resource: string, name: string, body: unknown, clusterId?: string) {
  return apiPut<any>(`/api/v1/${resource}/${name}`, body, { clusterId })
}

export async function createNamespacedResource(
  namespace: string,
  resource: string,
  body: unknown,
) {
  return apiPost<any>(`/api/v1/namespaces/${namespace}/${resource}`, body)
}

export async function createClusterScopedResource(resource: string, body: unknown) {
  return apiPost<any>(`/api/v1/${resource}`, body)
}

export function metaName(item: any) {
  return item?.metadata?.name || '-'
}

export function metaNamespace(item: any) {
  return item?.metadata?.namespace || '-'
}

export function metaCreated(item: any) {
  const m = item?.metadata || {}
  return (
    m.creationTimestamp ||
    m.creation_timestamp ||
    m.CreationTimestamp ||
    item?.creationTimestamp ||
    ''
  )
}

export function podContainers(pod: any): Array<{ name: string; image: string }> {
  const specs = [
    ...(pod?.spec?.initContainers || []),
    ...(pod?.spec?.containers || []),
  ]
  return specs.map((c: any) => ({ name: c.name, image: c.image || '' }))
}

/** Build authenticated WebSocket URL for pod logs / exec / attach / portforward. */
export function buildPodWsUrl(
  kind: 'logs' | 'exec' | 'attach' | 'portforward',
  namespace: string,
  podName: string,
  params: Record<string, string | number | boolean | undefined> = {},
) {
  const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  const qs = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === '') continue
    // Backend accepts ports as local:remote (repeatable query).
    if (key === 'ports') {
      String(value)
        .split(',')
        .map((p) => p.trim())
        .filter(Boolean)
        .forEach((p) => qs.append('ports', p))
      continue
    }
    qs.set(key, String(value))
  }
  const token = getToken()
  const clusterId = getClusterId()
  if (token) qs.set('token', token)
  if (clusterId) qs.set('clusterId', clusterId)
  return `${protocol}//${window.location.host}/api/v1/namespaces/${encodeURIComponent(namespace)}/pods/${encodeURIComponent(podName)}/${kind}?${qs.toString()}`
}

export type PodBudget = Record<'cpuRequest' | 'cpuLimit' | 'memoryRequest' | 'memoryLimit', number>
export type ResourcePage = {
  items: any[]
  metadata?: { continue?: string; remainingItemCount?: number; resourceVersion?: string }
  budgets?: Record<string, PodBudget>
}

export type PageRequest = {
  clusterId: string
  namespace: string
  resource: string
  name: string
  labels: string
  limit: number
  cursor?: string
  namesOnly?: boolean
  favorites?: Favorite[]
}

export async function listResourcePage(request: PageRequest, signal: AbortSignal): Promise<ResourcePage> {
  const { clusterId, resource, namespace, name, labels, limit, namesOnly, favorites } = request
  const scope = namespace ? '/namespaces/' + encodeURIComponent(namespace) : ''
  const seen = new Set<string>()
  const deadline = Date.now() + 30_000
  const path = `/api/v1${scope}/${resource}`
  const filters = { clusterId, labelSelector: labels || undefined, nameContains: name || undefined }
  const checkDeadline = () => {
    signal.throwIfAborted()
    if (Date.now() >= deadline) throw new AxiosError('Resource search timed out', 'ETIMEDOUT')
  }
  if (favorites) {
    const matchUID = favorites.map(item => item.uid).join(',')
    return collectFavorites(favorites, cursor => {
      checkDeadline()
      return apiGet<ResourcePage>(path, {
        ...filters, limit: 200, view: 'page', matchUID, continue: cursor || undefined,
      }, signal)
    })
  }
  let cursor = request.cursor || ''
  // Restricted grants and name matching can leave entire upstream pages empty.
  // Only the server may advance the Kubernetes continuation token.
  while (!seen.has(cursor)) {
    checkDeadline()
    seen.add(cursor)
    const page = await apiGet<ResourcePage>(path, {
      ...filters, limit, view: namesOnly ? 'names' : 'page', continue: cursor || undefined,
    }, signal)
    const next = page.metadata?.continue
    if (next && seen.has(next)) break
    if (page.items?.length || !next) return { ...page, items: page.items || [] }
    cursor = next
  }
  throw new Error('Kubernetes returned a repeated pagination token')
}
