import { api, getClusterId } from '@/lib/api'
import { snapshotRequest, validPreview, type ClaimDiagnosis, type SnapshotPreview } from '@/lib/claimDiagnosis'
import { validLabel, validResourceName } from '@/lib/kubeName'

function claimPath(clusterId: string, namespace: string, name: string) {
  if (!clusterId || getClusterId() !== clusterId || !validLabel(namespace) || !validResourceName(name)) throw new Error('Invalid storage target')
  return '/api/v1/storage/claims/' + namespace + '/' + name
}

export async function diagnoseClaim(clusterId: string, ns: string, name: string, uid: string | null, signal: AbortSignal) {
  const res = await api.get(claimPath(clusterId, ns, name), { params: { clusterId, uid }, signal })
  const data: ClaimDiagnosis = res.data?.data
  if (!data || data.clusterId !== clusterId || data.namespace !== ns || data.name !== name || !data.uid ||
    (uid != null && uid !== data.uid) || !Array.isArray(data.classes) || !Array.isArray(data.snapshots)) throw new Error('Unexpected claim')
  return data
}

export async function previewSnapshot(data: ClaimDiagnosis, name: string, className: string) {
  const { clusterId, namespace } = data
  const req = snapshotRequest(data, name, className)
  if (!req) throw new Error('Invalid volume snapshot request')
  const res = await api.post(claimPath(clusterId, namespace, data.name) + '/snapshots/_preview', req, { params: { clusterId } })
  const preview: SnapshotPreview = res.data?.data
  if (!validPreview(data, name, className, preview, Date.now())) throw new Error('Unexpected preview')
  return preview
}

export async function confirmSnapshot(data: ClaimDiagnosis, name: string, className: string, preview: SnapshotPreview) {
  const { clusterId, namespace } = data
  if (!validPreview(data, name, className, preview, Date.now())) throw new Error('Invalid preview')
  const res = await api.post(claimPath(clusterId, namespace, data.name) + '/snapshots', { ticket: preview.ticket }, { params: { clusterId } })
  const result = res.data?.data
  if (result?.submitted !== true || result.name !== name || result.namespace !== namespace || result.clusterId !== clusterId) {
    throw new Error('Check current volume snapshots')
  }
}
