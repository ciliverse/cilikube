import type { FieldChange } from '@/api/changes'

export type AuditEvent = {
  id: number
  created_at: string
  action: string
  resource: string
  resource_id?: string
  user_id?: number
  username?: string
  ip_address?: string
  region?: string
  region_kind?: string
  country?: string
  province?: string
  city?: string
  isp?: string
  user_agent?: string
  result?: string
  method?: string
  path?: string
  status_code?: number
  duration_ms?: number
  details?: {
    cluster_id?: string
    namespace?: string
    object_uid?: string
    object_name?: string
    approval_id?: string
    batch_id?: string
    verification?: string
    decision?: string
    change_stage?: 'preview' | 'submitted' | 'applied'
    changes?: FieldChange[]
    changes_limited?: boolean
  }
}

export type AuditList = { logs: AuditEvent[]; total: number; page: number; page_size: number }
export type AuditReport = {
  total_events: number
  matched_events?: number
  truncated?: boolean
  login_attempts: number
  failed_logins: number
  permission_denials: number
  action_summary: Record<string, number>
}

export const auditFields = ['cluster_id', 'namespace', 'object_uid', 'approval_id', 'batch_id', 'action', 'user_id', 'denials_only'] as const
export type AuditFilters = Record<typeof auditFields[number], string>

export function readAuditFilters(search: URLSearchParams): AuditFilters {
  const filters = Object.fromEntries(auditFields.map(k => [k, search.get(k)?.trim() || ''])) as AuditFilters
  if (filters.denials_only === 'false') filters.denials_only = ''
  return filters
}

export function auditParams(filters: AuditFilters) {
  return Object.fromEntries(auditFields.filter(key => filters[key].trim()).map(key => [key, filters[key].trim()]))
}

const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
export function validAuditFilters(filters: AuditFilters) {
  return [filters.batch_id, filters.approval_id].every(id => !id || uuid.test(id.trim())) &&
    (!filters.user_id || (/^\d+$/.test(filters.user_id.trim()) && Number(filters.user_id) <= 4294967295)) &&
    (!filters.denials_only || filters.denials_only === 'true') &&
    auditFields.every(key => filters[key].length <= 253 && !['\r', '\n', '\0'].some(control => filters[key].includes(control)))
}

export function localMinute(date: Date) {
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60_000)
  return local.toISOString().slice(0, 16)
}

export type AuditRange = { hours: number; start: string; end: string }
export function auditWindow(range: AuditRange, now = Date.now()) {
  if (range.hours > 0) {
    return { start_time: new Date(now - range.hours * 3600_000).toISOString(), end_time: new Date(now).toISOString() }
  }
  const start = new Date(range.start)
  const end = new Date(range.end)
  end.setSeconds(59, 999)
  if (!Number.isFinite(start.getTime()) || !Number.isFinite(end.getTime()) || end < start) return
  return { start_time: start.toISOString(), end_time: end.toISOString() }
}

// Build the download from an allowlist. Never spread a raw event, its details,
// user identifiers, IP address, request URL, resource name or image values.
export function auditDownload(list: AuditList, interval: NonNullable<ReturnType<typeof auditWindow>>) {
  return {
    scope: 'page',
    page: list.page, pageSize: list.page_size, total: list.total, ...interval,
    rows: list.logs.map(row => {
      const d = row.details
      return {
        id: row.id, at: row.created_at, action: row.action, method: row.method,
        result: row.result, status: row.status_code, durationMs: row.duration_ms,
        clusterId: d?.cluster_id, namespace: d?.namespace, objectUid: d?.object_uid,
        approvalId: d?.approval_id, batchId: d?.batch_id, verification: d?.verification,
        decision: d?.decision, stage: d?.change_stage, limited: d?.changes_limited,
        // Export only typed scalar changes. Full images stay in the console.
        changes: d?.changes?.filter(c => ['spec.replicas', 'spec.suspend', 'spec.minReadySeconds'].includes(c.field))
          .map(c => ({ field: c.field, values: c.values.map(v => /^(?:[0-9]{1,10}|true|false|—)$/.test(v) ? v : '•••') })),
      }
    }),
  }
}
