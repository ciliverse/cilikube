import { api, type ApiEnvelope } from '@/lib/api'
import type { HistoryFilters } from '@/lib/logHistory'

export type HistoryLine = {
  at: string; pod?: string; container?: string; app?: string; text: string
  shortened?: boolean; traceId?: string; traceLink?: string
}
export type LogHistory = {
  clusterId: string; namespace: string; podUid?: string; start: string; end: string; collectedAt: string
  state: string; limited: boolean; lines: HistoryLine[]
}

export async function queryHistory(clusterId: string, values: HistoryFilters, signal: AbortSignal) {
  const { namespace, start, end, ...options } = values
  if (!clusterId || !namespace) throw new Error('Invalid scope')
  const body = { ...options, start: new Date(start).toISOString(), end: new Date(end).toISOString() }
  const res = await api.post<ApiEnvelope<LogHistory>>('/api/v1/logs/history', body, {
    params: { clusterId, namespace }, signal,
  })
  const data = res.data.data
  if (data?.clusterId !== clusterId || data.namespace !== namespace || data.podUid !== values.podUid ||
      Date.parse(data.start) !== Date.parse(start) || Date.parse(data.end) !== Date.parse(end) ||
      !Array.isArray(data.lines) || data.lines.length > options.limit ||
      data.lines.some(line => (options.pod && line.pod !== options.pod) || (options.container && line.container !== options.container) ||
        (options.app && line.app !== options.app) || !(Date.parse(line.at) >= Date.parse(start) && Date.parse(line.at) < Date.parse(end)))) throw new Error('Unexpected log scope')
  return data
}
