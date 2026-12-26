import { apiGet, apiPost } from '@/lib/api'
import type { Operation, Rollout, RolloutDetail, RolloutInput, RolloutInventory } from '@/lib/rollouts'

const path = '/api/v1/provision/rollouts'

export const listRollouts = (signal: AbortSignal) => apiGet<Rollout[]>(path, undefined, signal)
export const listCandidates = (simulation: boolean, signal: AbortSignal) =>
  apiGet<RolloutInventory>(path + '/candidates', { simulation }, signal)
export const getRollout = (id: string, before: number, signal: AbortSignal) =>
  apiGet<RolloutDetail>(path + '/' + id, { before }, signal)
export const createRollout = (input: RolloutInput) => apiPost<Rollout>(path, input)
export const actOnRollout = (row: Rollout, operation: Operation, confirmation = '') =>
  apiPost(path + '/' + row.id + '/actions', {
    revision: row.revision, operation, simulation: row.simulation, confirmation, acknowledge: Boolean(confirmation),
  })
