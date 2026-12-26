export type DeliveryFailure = {
  auditId: number; failures: number; issue: string; updatedAt: string; canRetry: boolean
}
export type AuditMaintenance = {
  database: boolean; enabled: boolean; autoPrune: boolean; retentionDays: number; cutoff?: string
  attemptLimit: number; lastPrune?: string; lastPruned: number; pruneError: boolean; queueError: boolean
  eligible: number; protected: number; pending: number; sending: number; retrying: number; sent: number
  failed: number; failures: number; paused: number; recent: DeliveryFailure[]
}

export function canRetryDelivery(data: AuditMaintenance | undefined, id: number) {
  return Number.isSafeInteger(id) && id > 0 && data?.database === true && data.enabled === true &&
    data.recent.some(row => row.auditId === id && row.canRetry === true)
}

export function validAuditRetention(value: number) {
  return Number.isInteger(value) && value >= 1 && value <= 3650
}
