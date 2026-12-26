import { apiGet, apiPut } from '@/lib/api'

export type ClusterItem = {
  id: string
  name: string
  status?: string
  version?: string
  is_active?: boolean
  description?: string
  [key: string]: unknown
}

export type UpdateClusterPayload = {
  name?: string
  description?: string
  provider?: string
  environment?: string
  region?: string
  status?: string
  kubeconfigData?: string
}

export async function listClusters() {
  const data = await apiGet<ClusterItem[] | { items: ClusterItem[]; clusters?: ClusterItem[] }>(
    '/api/v1/clusters',
  )
  if (Array.isArray(data)) return data
  return data.items || data.clusters || []
}

export async function updateCluster(id: string, body: UpdateClusterPayload) {
  return apiPut<null>(`/api/v1/clusters/${encodeURIComponent(id)}`, body)
}

export async function listNamespaces() {
  const data = await apiGet<{ items: Array<{ metadata: { name: string } }> }>(
    '/api/v1/namespaces',
  )
  return (data.items || []).map((item) => item.metadata.name)
}

export async function listNodes() {
  const data = await apiGet<{ items: any[] }>('/api/v1/nodes')
  return data.items || []
}

export async function listPods(namespace: string) {
  const data = await apiGet<{ items: any[] }>(`/api/v1/namespaces/${namespace}/pods`)
  return data.items || []
}

export async function listEvents(params?: { namespace?: string; limit?: number; type?: string; clusterId?: string }, signal?: AbortSignal) {
  return apiGet<{ events: any[]; total: number }>('/api/v1/events', params, signal)
}

export async function getNodeMetrics(clusterId?: string, signal?: AbortSignal) {
  return apiGet<{ nodes: any[]; total: number }>('/api/v1/nodes/metrics', { clusterId }, signal)
}

export type PodMetricsItem = {
  namespace: string
  name: string
  cpu: string
  memory: string
  cpuMilli?: number
  memoryBytes?: number
  cpuRequest?: string
  cpuLimit?: string
  memoryRequest?: string
  memoryLimit?: string
  cpuRequestPercent?: string
  cpuLimitPercent?: string
  memoryRequestPercent?: string
  memoryLimitPercent?: string
  cpuRequestRatio?: number
  cpuLimitRatio?: number
  memoryRequestRatio?: number
  memoryLimitRatio?: number
  timestamp?: string
}

export async function getPodMetrics(namespace?: string, keys?: string[], clusterId?: string, signal?: AbortSignal) {
  // Kubernetes names can be hundreds of bytes. Keep each request below
  // common proxy request-line limits, including URL encoding and cluster ID.
  const chunks: string[][] = [[]]
  let bytes = 0
  for (const key of keys || []) {
    const length = encodeURIComponent(key).length + 3
    if (bytes + length > 5600) {
      chunks.push([])
      bytes = 0
    }
    chunks[chunks.length - 1].push(key)
    bytes += length
  }
  const read = (selection?: string[]) => apiGet<{
    pods: PodMetricsItem[]
    total: number
    available: boolean
    message?: string
  }>('/api/v1/pods/metrics', { namespace, clusterId, keys: selection?.join(',') }, signal)
  if (chunks.length === 1) return read(keys)
  const combined = await read(chunks[0])
  for (const chunk of chunks.slice(1)) {
    if (!combined.available) return combined
    const result = await read(chunk)
    if (!result.available) return result
    combined.pods.push(...result.pods)
  }
  combined.total = combined.pods.length
  return combined
}

export async function getMonitoringDashboard() {
  return apiGet<any>('/api/v1/monitoring/dashboard')
}

export async function getPrometheusStatus(clusterId: string) {
  return apiGet<{
    enabled: boolean
    url: string
    healthy: boolean
    mode?: string
    error?: string
  }>('/api/v1/prometheus/status', { clusterId })
}

export function getSummary(clusterId: string, signal: AbortSignal) {
  return apiGet<Record<string, number | null>>('/api/v1/summary/resources', { clusterId }, signal)
}

export type ClusterCapabilities = {
  clusterId: string
  collectedAt: string
  checks: Array<{ key: string; state: 'ready' | 'unavailable' | 'unconfigured' | 'noData' | 'missing' | 'forbidden' | 'demo' }>
}

export function getCapabilities(clusterId: string, signal: AbortSignal) {
  return apiGet<ClusterCapabilities>('/api/v1/monitoring/capabilities', { clusterId }, signal)
}

export type FleetClusterCard = {
  collected_at?: string
  pods_truncated?: boolean
  events_truncated?: boolean
  partial?: boolean
  forbidden?: boolean
  id: string
  name: string
  server?: string
  version?: string
  status?: string
  source?: string
  environment?: string
  reachable: boolean
  nodes?: number
  not_ready_nodes?: number
  namespaces?: number
  pods?: number
  unhealthy_pods?: number
  warning_events?: number
  error?: string
}

export type FleetSummary = {
  active_cluster_id: string
  clusters: FleetClusterCard[]
}

export async function getFleetCard(clusterId: string, signal: AbortSignal) {
  const result = await apiGet<FleetSummary>('/api/v1/clusters/fleet-summary', { clusterId }, signal)
  const card = result.clusters.find(item => item.id === clusterId)
  if (!card) throw new Error('Cluster unavailable')
  return card
}

export async function getFleetSummary(signal?: AbortSignal) {
  return apiGet<FleetSummary>('/api/v1/clusters/fleet-summary', undefined, signal)
}

export async function getObjectEvents(kind: string, name: string, namespace?: string) {
  return apiGet<{ events: any[]; total: number }>(`/api/v1/events/object/${kind}/${name}`, {
    namespace,
  })
}

export async function prometheusQuery(query: string) {
  return apiGet<any>('/api/v1/prometheus/query', { query })
}

export async function prometheusQueryRange(params: {
  clusterId: string
  query: string
  start: string | Date
  end: string | Date
  step?: string
}) {
  const start = typeof params.start === 'string' ? params.start : params.start.toISOString()
  const end = typeof params.end === 'string' ? params.end : params.end.toISOString()
  return apiGet<any>('/api/v1/prometheus/query_range', {
    clusterId: params.clusterId,
    query: params.query,
    start,
    end,
    step: params.step || '60s',
  })
}
