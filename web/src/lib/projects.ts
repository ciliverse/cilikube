export const dimensions = ['cpuMilli', 'memoryMi', 'storageGi', 'pods'] as const
export type Budget = Record<typeof dimensions[number], number>
export const defaultBudget: Budget = { cpuMilli: 4000, memoryMi: 8192, storageGi: 50, pods: 40 }

export interface Member { userId: number; username: string; role: string; source: string }
export interface Team { id: string; name: string; members: Member[] }
export interface Project {
  id: string
  name: string
  teamId: string
  teamName: string
  revision: number
  role: string
  budget: Budget
  allocated: Budget
  namespaceCount: number
  pending: number
}
export interface RequestAllocation { clusterId: string; namespace: string; allocation: Budget; adopt: boolean }
export interface Allocation extends Omit<RequestAllocation, 'adopt'> {
  id: string
  adopted: boolean
  namespaceUid: string
  state: 'active' | 'reserving' | 'review'
  health: 'unknown' | 'ready' | 'pending' | 'missing' | 'replaced' | 'drift'
  used?: Budget
}
export interface ProjectDetail extends Project {
  samples: number
  observed: Budget
  members?: Member[]
  namespaces: Allocation[]
  collectedAt: string
}
export interface AllocationPreview {
  plan: RequestAllocation & {
    projectId: string
    revision: number
    namespaceUid?: string
    quota: { hard: Record<string, string> }
    limitRange: { limits: { default: Record<string, string>; defaultRequest: Record<string, string> }[] }
  }
  ticket: string
  expiresAt: string
}

export function validBudget(b: Budget) {
  return dimensions.every(k => Number.isSafeInteger(b[k]) && b[k] >= (k === 'storageGi' ? 0 : 1)
    && b[k] <= (k === 'pods' ? 1_000_000 : 1_000_000_000))
}

export function canAllocate(p: Pick<Project, 'budget' | 'allocated'>, b: Budget) {
  return validBudget(b) && dimensions.every(k => b[k] + p.allocated[k] <= p.budget[k])
}

export function matchesAllocation(p: Project, input: RequestAllocation, result: AllocationPreview, now: number) {
  const plan = result.plan
  return Boolean(result.ticket) && Date.parse(result.expiresAt) > now && plan?.projectId === p.id &&
    plan.revision === p.revision && plan.namespace === input.namespace && plan.adopt === input.adopt &&
    Boolean(plan.namespaceUid) === input.adopt && plan.clusterId === input.clusterId &&
    canAllocate(p, input.allocation) && dimensions.every(k => input.allocation[k] === plan.allocation[k])
}
