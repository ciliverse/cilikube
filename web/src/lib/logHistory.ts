import { validLabel, validResourceName } from './kubeName.ts'

export const validPodUID = (value: string) => /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/.test(value)
export const validIncidentID = (id: string) => validPodUID(id) || /^am_[a-f0-9]{64}$/.test(id)
export type HistoryScope = { namespace: string; pod?: string; container?: string; podUid?: string }
export type HistoryFilters = HistoryScope & {
  start: string; end: string; app: string; contains: string; limit: number
}

export function historyLink(clusterId: string, scope: HistoryScope, at?: string, incident?: string) {
  if (!clusterId || !validLabel(scope.namespace) || (scope.pod && !validResourceName(scope.pod)) ||
    (scope.container && !validLabel(scope.container))) return ''
  const query = new URLSearchParams({ targetCluster: clusterId, namespace: scope.namespace })
  if (scope.pod) query.set('pod', scope.pod)
  if (scope.container) query.set('container', scope.container)
  if (scope.podUid) {
    if (!scope.pod || !validPodUID(scope.podUid)) return ''
    query.set('podUid', scope.podUid)
  }
  if (incident) {
    if (!at || !validIncidentID(incident)) return ''
    query.set('incident', incident)
  }
  if (at) {
    const time = Date.parse(at)
    if (!Number.isFinite(time) || time <= 0) return ''
    query.set('at', new Date(time).toISOString())
  }
  return '/log-history?' + query
}

export function minuteInput(ms: number) {
  const date = new Date(ms)
  return new Date(ms - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}

// The upper bound is exclusive. Include the current partial minute and
// never silently move a historical alert to today's time window.
export function historyWindow(minutes: number, now: number, at?: string | null) {
  const until = (Math.floor(now / 60_000) + 1) * 60_000
  if (at != null) {
    const time = Date.parse(at)
    if (!Number.isFinite(time) || time <= 0 || time >= until) return { start: '', end: '' }
    return { start: minuteInput(time - 15 * 60_000), end: minuteInput(Math.min(time + 16 * 60_000, until)) }
  }
  return { start: minuteInput(until - minutes * 60_000), end: minuteInput(until) }
}

export function validFilters(q: HistoryFilters, now: number) {
  const start = Date.parse(q.start)
  const end = Date.parse(q.end)
  return validLabel(q.namespace) && (!q.pod || validResourceName(q.pod)) && (!q.container || validLabel(q.container)) &&
    (!q.podUid || (q.pod && validPodUID(q.podUid))) &&
    (!q.app || (q.app.length <= 63 && /^[a-zA-Z0-9](?:[a-zA-Z0-9_.-]*[a-zA-Z0-9])?$/.test(q.app))) &&
    start > 0 && end > start && end <= now + 60_000 && end - start <= 86400_000 &&
    new TextEncoder().encode(q.contains).length <= 256 && !/[\r\n]/.test(q.contains) && !q.contains.includes('\0') &&
    Number.isInteger(q.limit) && q.limit > 0 && q.limit <= 500
}

export function trustedTrace(link?: string, traceId?: string) {
  if (!link || !traceId || !/^(?:[a-f0-9]{16}|[a-f0-9]{32})$/.test(traceId) ||
    /^0+$/.test(traceId) || !link.includes(traceId)) return ''
  try {
    const url = new URL(link)
    if (url.protocol === 'https:' && !url.username && !url.password &&
      (url.pathname.includes(traceId) || url.search.includes(traceId))) return url.href
  } catch {
    return ''
  }
  return ''
}
