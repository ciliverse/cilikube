import { apiGet } from '@/lib/api'
import type { ComplianceReport } from '@/lib/compliance'

export type ResourceAmount = { cpuMilli: number; memoryBytes: number }
export type Check = {
  key: string
  state: 'pass' | 'warn' | 'blocked' | 'unknown'
  reason?: string
  total: number
  affected: number
  weight: number
  evidence: { kind: string; namespace?: string; name: string; value?: string }[]
}
type Snapshot = { clusterId: string; collectedAt: string; namespace?: string; name?: string; target?: string }
export type Inspection = Snapshot & {
  current: string; target: string; score: number | null; coverage: number; blockers: number
  checks: Check[]
  allocatable: ResourceAmount
  requested: ResourceAmount
}
export type Trend = { p95: number | null; samples: number; advice: string }
export type Usage = {
  namespace: string; project: string; pods: number; requested: ResourceAmount
  unsetCPU: number; unsetMemory: number; cpu: Trend; memory: Trend
  cost: { total: number; shared: number | null } | null
}
export type Efficiency = Snapshot & {
  namespace: string; end: string; hours: number; sources: Record<string, string>
  idle: number | null; sharedPool: number | null; unallocated: number | null; rows: Usage[]
}
export type GitApp = {
  name: string; namespace: string; destination: string; project: string; local: boolean
  health: string; sync: string; reconciledAt?: string; truncated?: boolean
  sources: { repository?: string; path?: string; target?: string; revision?: string; deployed?: string }[]
  resources: { group?: string; kind: string; name: string; namespace: string; sync: string; health: string; prune: boolean }[]
}
export type GitInventory = Snapshot & { namespace: string; state: string; applications: GitApp[]; truncated: boolean }
export type NetworkReport = Snapshot & {
  namespace: string; name: string; uid: string; serviceType: string; clusterIP: string; selector: string
  publishNotReady: boolean; sources: Record<string, string>
  routes: { kind: string; name: string; host: string; path: string; port: string; state: string }[]
  ports: { name: string; protocol: string; port: number; target: string; ready: number; waiting: number; mismatch: number; unverified: number
    examples?: { slice: string; pod?: string; expected: number; actual: number }[]
  }[]
  slices: number
  endpoints: { slice: string; pod?: string; address: string; state: string }[]
  selectedPods: number; readyPods: number; unmatched: string[]; policies: string[]
  flows: { source: string; destination: string; verdict: string; reason?: string; rate: number }[]
}

async function report<T extends Snapshot>(path: string, params: Record<string, string>, signal: AbortSignal) {
  const result = await apiGet<T>('/api/v1/' + path, params, signal)
  if (!params.clusterId || result.clusterId !== params.clusterId ||
    ('namespace' in params && result.namespace !== params.namespace) ||
    (params.target && result.target !== params.target) ||
    (params.service && result.name !== params.service)) throw new Error('Report scope changed')
  return result
}
export const inspectCluster = (clusterId: string, target: string, signal: AbortSignal) =>
  report<Inspection>('monitoring/inspection', { clusterId, target }, signal)
export const usageReport = (clusterId: string, namespace: string, signal: AbortSignal) =>
  report<Efficiency>('monitoring/efficiency', { clusterId, namespace }, signal)
export const gitApps = (clusterId: string, namespace: string, signal: AbortSignal) =>
  report<GitInventory>('gitops/applications', { clusterId, namespace }, signal)
export const complianceReport = (clusterId: string, namespace: string, signal: AbortSignal) =>
  report<ComplianceReport>('compliance/reports', { clusterId, namespace }, signal)
export const networkReport = (clusterId: string, namespace: string, service: string, signal: AbortSignal) =>
  report<NetworkReport>('topology/service', { clusterId, namespace, service }, signal)
