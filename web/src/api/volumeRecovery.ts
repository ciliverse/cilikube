import { api, apiGet, getClusterId, type ApiEnvelope } from '@/lib/api'
import { validLabel } from '@/lib/kubeName'
import { matchesDrill, type DrillEvidence, type RecoveryReport, type Run } from '@/lib/volumeRecovery'

function path(id: string, namespace: string) {
  if (!id || getClusterId() !== id || !validLabel(namespace)) throw new Error('Invalid recovery scope')
  return '/api/v1/storage/recovery/' + namespace
}

export async function recoveryReport(clusterId: string, namespace: string, signal: AbortSignal) {
  const result = await apiGet<RecoveryReport>(path(clusterId, namespace), { clusterId }, signal)
  if (result?.clusterId !== clusterId || result.namespace !== namespace || !Array.isArray(result.runs)) throw new Error('Unexpected scope')
  return result
}

export async function postRecovery<T>(data: RecoveryReport, body: unknown, suffix = '') {
  const { clusterId, namespace } = data
  const res = await api.post<ApiEnvelope<T>>(path(clusterId, namespace) + suffix, body, { params: { clusterId }, timeout: 22000 })
  return res.data.data
}

export async function getDrillEvidence(report: RecoveryReport, run: Run, signal: AbortSignal) {
  const { clusterId, namespace } = report
  if (!report.canManage || !validLabel(run.id) || run.action !== 'restore') throw new Error('Invalid drill')
  const record = await apiGet<DrillEvidence>(path(clusterId, namespace) + '/' + run.id + '/evidence', { clusterId }, signal)
  if (!matchesDrill(report, run, record)) throw new Error('Drill changed')
  return record
}
