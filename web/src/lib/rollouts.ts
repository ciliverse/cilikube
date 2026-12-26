export type RolloutCandidate = {
  planId: string
  clusterId: string
  name: string
  version: string
  environment: string
  pilot: boolean
}

export type RolloutInventory = {
  simulation: boolean
  candidates: RolloutCandidate[]
  excluded: number
}

export type RolloutInput = {
  name: string
  targetVersion: string
  simulation: boolean
  scenario: string
  batches: string[][]
  minScore: number
  minCoverage: number
  stableSeconds: number
}

export type RolloutGate = {
  phase: string
  at: string
  version: string
  score: number
  coverage: number
  samples: number
  nodes: number
  backupAt?: string
  blocked: string[] | null
  unknown: string[] | null
  warnings: string[] | null
}

type RolloutTarget = Omit<RolloutCandidate, 'pilot'> & {
  batch: number
  status: string
  attempts: number
  upgraded: boolean
  dispatched: boolean
  preflight?: RolloutGate
  health?: RolloutGate
}

export type Rollout = Omit<RolloutInput, 'batches'> & {
  id: string
  batch: number
  batches: number
  status: string
  reason: string
  targets: RolloutTarget[]
  revision: number
  pauseRequested: boolean
  updatedAt: string
}

export type RolloutDetail = {
  rollout: Rollout
  more: boolean
  events: { id: number; actor: number; kind: string; batch: number; planId?: string; at: string; gate?: RolloutGate }[]
}

export type Operation = 'start' | 'resume' | 'retry' | 'advance' | 'pause' | 'cancel'

export function rolloutActions(row: Rollout): Operation[] {
  switch (row.status) {
    case 'draft': return ['start', 'cancel']
    case 'running': return row.pauseRequested ? [] : ['pause']
    case 'review': return ['advance', 'cancel']
    case 'paused': return [row.reason === 'requested' ? 'resume' : 'retry', 'cancel']
    default: return []
  }
}

export function validUpgrade(from: string, to: string) {
  const pattern = /^v?1\.(2[4-9]|[3-9][0-9])\.(0|[1-9]\d{0,8})$/
  const a = from.match(pattern)
  const b = to.trim().match(pattern)
  if (!a || !b) return false
  return +b[1] === +a[1] + 1 || (a[1] === b[1] && +b[2] > +a[2])
}

export function validateBatches(input: RolloutInput, inventory?: RolloutInventory) {
  const { batches, targetVersion } = input
  if (!inventory || input.simulation !== inventory.simulation) return 'waiting'
  const selected = batches.flat()
  if (batches.length < 2 || batches.length > 12 || batches.some(b => !b.length) ||
    selected.length > 24 || new Set(selected).size !== selected.length) return 'groupHint'
  const lookup = new Map(inventory.candidates.map(c => [c.planId, c]))
  if (batches[0].some(id => !lookup.get(id)?.pilot) || selected.some(id => !lookup.has(id))) return 'scope'
  if (selected.some(id => !validUpgrade(lookup.get(id)?.version ?? '', targetVersion))) return 'versionHint'
  return ''
}
