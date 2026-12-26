import type { AiResourceRef } from '@/api/ai'

export type InvestigationTarget = {
  kind: 'Pod' | 'Deployment'
  name: string
  namespace: string
  uid?: string
}

export type Finding = {
  id: string
  source: 'status' | 'pods' | 'events' | 'logs'
  state: 'ok' | 'warning' | 'empty' | 'unavailable' | 'changed' | 'partial'
  incomplete?: boolean
  target: InvestigationTarget
  from?: string
  at: string
  summary: string
  container?: string
  previous?: boolean
}

export type Investigation = {
  clusterId: string
  target: InvestigationTarget
  version?: string
  findings: Finding[]
  reviewHistory?: boolean
  gitOps?: string
}

const label = /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/
const name = (v: string) => typeof v === 'string' && v.length <= 253 && v.split('.').every(part => label.test(part))
const validLabel = (v: string) => typeof v === 'string' && v.length <= 63 && label.test(v)
const identity = (v?: string) => typeof v === 'string' && /^[a-zA-Z0-9._-]{1,128}$/.test(v)
const when = (v: string) => typeof v === 'string' && Number.isFinite(Date.parse(v))

export function validTarget(t: InvestigationTarget) {
  return t && (t.kind === 'Pod' || t.kind === 'Deployment') && validLabel(t.namespace) && name(t.name) &&
    (t.uid === undefined || identity(t.uid))
}

export function validInvestigation(report: Investigation, clusterId: string, expected?: InvestigationTarget): boolean {
  if (!report || !clusterId || report.clusterId !== clusterId || !validTarget(report.target)) return false
  const t = report.target
  if (expected && (expected.name !== t.name || expected.namespace !== t.namespace ||
    t.kind !== expected.kind || (expected.uid && t.uid !== expected.uid))) return false
  if (report.version !== undefined && (!identity(report.version) || !identity(t.uid))) return false
  if (report.gitOps !== undefined && (t.kind !== 'Deployment' || (report.gitOps !== '*' && !name(report.gitOps)))) return false
  if (report.reviewHistory !== undefined && typeof report.reviewHistory !== 'boolean') return false
  if (report.reviewHistory && (!report.version || report.gitOps || t.kind !== 'Deployment')) return false
  const logOptions = (f: Finding) => {
    if (f.source !== 'logs') return f.container === undefined && f.previous === undefined
    if (f.target.kind !== 'Pod' || (f.previous !== undefined && typeof f.previous !== 'boolean')) return false
    if (f.container === undefined) return !f.previous && ['changed', 'unavailable'].includes(f.state)
    return validLabel(f.container)
  }
  return Array.isArray(report.findings) && report.findings.length > 0 && report.findings.length <= 6 &&
    report.findings.every((f, i) => f && f.id === 'E' + (i + 1) && validTarget(f.target) &&
      f.target.namespace === t.namespace &&
      ((f.target.kind === t.kind && f.target.name === t.name && f.target.uid === t.uid) ||
        (i > 0 && t.kind === 'Deployment' && f.target.kind === 'Pod' && identity(f.target.uid))) &&
      ['status', 'pods', 'events', 'logs'].includes(f.source) &&
      (i !== 0 || f.source === 'status') && (f.source !== 'pods' || f.target.kind === 'Deployment') &&
      ['ok', 'warning', 'empty', 'unavailable', 'changed', 'partial'].includes(f.state) &&
      (f.incomplete === undefined || f.incomplete === false ||
        (f.incomplete === true && f.source !== 'status' && (f.state === 'warning' || f.state === 'partial'))) &&
      typeof f.summary === 'string' && f.summary.length <= 1500 && when(f.at) && logOptions(f) &&
      (f.source === 'events' || f.source === 'logs'
        ? f.from !== undefined && when(f.from) && Date.parse(f.at) - Date.parse(f.from) === 30 * 60_000
        : f.from === undefined))
}

// Construct console routes from a narrow list of resource coordinates, never
// from provider text, a stored href or a URL returned by a tool.
export function resourceEvidenceLink(r: AiResourceRef, clusterId: string): string {
  if (!clusterId || !r || !name(r.name)) return ''
  const params = new URLSearchParams({ targetCluster: clusterId })
  if (r.console) {
    if (r.kind !== 'pods' || r.console !== 'logs') return ''
    params.set('console', 'logs')
  }
  if (r.kind === 'nodes' || r.kind === 'namespaces') return '/' + r.kind + '/' + r.name + '?' + params
  if (!['pods', 'deployments', 'services', 'configmaps', 'secrets'].includes(r.kind) || !validLabel(r.namespace || '')) return ''
  return '/' + r.kind + '/' + r.namespace + '/' + r.name + '?' + params
}

export function findingLink(f: Finding, clusterId: string, history = false): string {
  if (!clusterId || !validTarget(f.target)) return ''
  const { kind, namespace, name, uid } = f.target
  const params = new URLSearchParams({ targetCluster: clusterId })
  if (uid) params.set('evidenceUid', uid)
  if (history && kind === 'Deployment') params.set('tab', 'history')
  else if (f.source === 'events') params.set('tab', 'events')
  else if (f.source === 'pods') params.set('tab', 'related')
  else if (f.source === 'logs' && kind === 'Pod' && uid && f.state !== 'changed' && f.state !== 'unavailable') {
    if (!f.container || !validLabel(f.container)) return ''
    params.set('console', 'logs')
    params.set('logContainer', f.container)
    if (f.previous === true) params.set('previous', '1')
  }
  return '/' + (kind === 'Deployment' ? 'deployments' : 'pods') + '/' + namespace + '/' + name + '?' + params
}

export type ReviewBaseline = {
  clusterId: string
  namespace: string
  name: string
  uid: string
  version: string
  at: string
}

export function reviewBaseline(report: Investigation): ReviewBaseline | undefined {
  if (!validInvestigation(report, report.clusterId) || report.target.kind !== 'Deployment' ||
    !report.target.uid || !report.version || report.reviewHistory !== true || report.gitOps ||
    report.findings[0].source !== 'status' || !['warning', 'partial'].includes(report.findings[0].state)) return
  const { namespace, name, uid } = report.target
  return { clusterId: report.clusterId, namespace, name, uid, version: report.version, at: report.findings[0].at }
}

export function matchesReview(b: ReviewBaseline, clusterId: string, meta: {
  namespace: string; name: string; uid: string; resourceVersion: string
}) {
  return !!clusterId && b?.clusterId === clusterId && when(b.at) && b.namespace === meta.namespace &&
    b.name === meta.name && identity(b.uid) && b.uid === meta.uid &&
    identity(b.version) && b.version === meta.resourceVersion
}
