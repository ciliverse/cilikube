export type ReportOwner = { kind: string; name: string; uid?: string }
export type ExceptionDate = { name: string; state: string; expiresAt?: string }
export const severities = ['critical', 'high', 'medium', 'low', 'unknown'] as const
export type ComplianceRow = {
  source: 'trivyImages' | 'trivyConfig' | 'kyverno'
  name: string; namespace: string; uid: string; version: string
  createdAt?: string; reportedAt?: string
  owner: ReportOwner; workload?: ReportOwner; container?: string
  severity: Partial<Record<typeof severities[number], number>>
  failed: number; warnings: number; passed: number; errors: number; skipped: number
  policies?: string[]; exceptions?: ExceptionDate[]; incomplete?: boolean
}
export type ComplianceReport = {
  clusterId: string; namespace: string; collectedAt: string; sources: Record<string, string>; rows: ComplianceRow[]
}

export const openChecks = (row: ComplianceRow) => row.failed + row.warnings + row.errors

export function deadline(ref: ExceptionDate, at: string) {
  const remaining = Date.parse(ref.expiresAt || '') - Date.parse(at)
  if (!Number.isFinite(remaining)) return 'unknown'
  return remaining <= 0 ? 'expired' : remaining <= 7 * 86400_000 ? 'soon' : 'later'
}

export function reviewReport(previous: ComplianceRow, snapshot: ComplianceReport) {
  const row = snapshot.rows.find(r => r.namespace === previous.namespace && r.name === previous.name && r.source === previous.source)
  if (!row) return { status: 'missing' as const }
  const same = (a?: ReportOwner, b?: ReportOwner) =>
    a?.kind === b?.kind && a?.name === b?.name && a?.uid === b?.uid
  if (!previous.uid || row.uid !== previous.uid || !same(row.owner, previous.owner) ||
    !same(row.workload, previous.workload) || row.container !== previous.container) return { status: 'replaced' as const }
  if (row.incomplete || previous.incomplete || !previous.owner.uid || !row.version) return { status: 'incomplete' as const }
  if (row.version === previous.version) return { status: 'unchanged' as const, row }
  return { status: 'updated' as const, row }
}

export type ComplianceFilters = {
  search: string; source: string; severity: string; expiry: string; onlyOpen: boolean
}

export function matchReport(row: ComplianceRow, filters: ComplianceFilters, at: string) {
  if (filters.source && row.source !== filters.source) return false
  if (filters.onlyOpen && !openChecks(row)) return false
  if (filters.severity && !severities.some(s => s === filters.severity && (row.severity[s] ?? 0) > 0)) return false
  if (filters.expiry && !row.exceptions?.some(e => filters.expiry === 'any' || deadline(e, at) === filters.expiry)) return false
  if (!filters.search.trim()) return true
  return [row.namespace, row.owner.kind, row.owner.name, row.workload?.name, row.container, row.name,
    ...(row.policies || []), ...(row.exceptions || []).map(e => e.name)]
    .join(' ').toLowerCase().includes(filters.search.trim().toLowerCase())
}
