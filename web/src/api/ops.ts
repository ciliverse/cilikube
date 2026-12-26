import { apiGet, apiPost } from '@/lib/api'

export type ResourceBackup = {
  id: string
  cluster_id: string
  namespace: string
  name: string
  created_by: string
  resource_count: number
  include_secrets: boolean
  manifest?: string
  created_at: string
}

export type RestoreItem = {
  api_version: string
  kind: string
  name: string
  status: string
  reason?: string
}

export type ApprovalRequest = {
  id: string
  kind: string
  status: string
  title: string
  backup_id: string
  cluster_id: string
  namespace: string
  requested_by: string
  decided_by: string
  reason: string
  created_at: string
  decided_at?: string
  results?: RestoreItem[]
  expires_at?: string
  generation?: number
  verification?: string
  change?: {
    name: string; uid: string; version: string; revision?: number; replicaSet?: string
    diff?: { field: string; values: string[] }[]
    images?: { container: string; init?: boolean; from: string; to: string }[]
  }
  lease_until?: string
}

export function listBackups(clusterId: string) {
  return apiGet<ResourceBackup[]>('/api/v1/backups', clusterId ? { clusterId } : undefined)
}

export function createBackup(namespace: string, includeSecrets = false) {
  return apiPost<ResourceBackup>('/api/v1/backups', { namespace, include_secrets: includeSecrets })
}

export function getBackup(id: string) {
  return apiGet<ResourceBackup>(`/api/v1/backups/${id}`)
}

export function previewRestore(id: string, clusterId: string) {
  return apiGet<RestoreItem[]>(`/api/v1/backups/${id}`, { preview: true, clusterId })
}

export function requestRestore(id: string) {
  return apiPost<ApprovalRequest>(`/api/v1/backups/${id}/restore`, {})
}

export function listApprovals(id?: string) {
  return apiGet<ApprovalRequest[]>('/api/v1/approvals', { id: id || undefined })
}

export function decideApproval(id: string, clusterId: string, status: 'approved' | 'rejected' | 'retry', reason: string) {
  if (!clusterId) throw new Error('Missing target cluster')
  return apiPost<{ id: string; status: string }>(
    `/api/v1/approvals/${id}/decision?clusterId=${encodeURIComponent(clusterId)}`,
    { status, reason },
  )
}
