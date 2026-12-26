import assert from 'node:assert/strict'
import { test } from 'node:test'
import { canAllocate, matchesAllocation, validBudget, defaultBudget } from '../src/lib/projects.ts'

test('project amounts are whole units and every resource stays within budget', () => {
  const used = { cpuMilli: 1000, memoryMi: 1024, storageGi: 10, pods: 2 }
  const p = { budget: defaultBudget, allocated: used }
  assert(canAllocate(p, used))
  assert(canAllocate(p, { cpuMilli: 3000, memoryMi: 7168, storageGi: 40, pods: 38 }))
  assert(validBudget({ ...used, storageGi: 0 }))
  for (const k of Object.keys(used)) {
    for (const value of [-1, 0.5, NaN, Infinity, Number.MAX_SAFE_INTEGER]) {
      assert(!canAllocate(p, { ...used, [k]: value }))
    }
    assert(!canAllocate(p, { ...used, [k]: defaultBudget[k] - used[k] + 1 }))
  }
})

test('a namespace confirmation binds the project, cluster, amount and adoption mode', () => {
  const allocation = { cpuMilli: 1000, memoryMi: 1024, storageGi: 10, pods: 2 }
  const p = { id: 'alpha', budget: defaultBudget, allocated: allocation, revision: 1 }
  const input = { namespace: 'dev', clusterId: 'lab', adopt: false, allocation }
  const preview = { plan: { ...input, revision: 1, projectId: p.id }, ticket: 't', expiresAt: new Date(1000).toISOString() }
  assert(matchesAllocation(p, input, preview, 20))
  assert(!matchesAllocation(p, input, preview, 1000))
  for (const change of [{ revision: 2 }, { id: 'beta' }]) assert(!matchesAllocation({ ...p, ...change }, input, preview, 20))
  for (const change of [{ clusterId: 'prod' }, { namespace: 'prod' }, { adopt: true }, { allocation: { ...allocation, storageGi: 0 } }]) {
    assert(!matchesAllocation(p, { ...input, ...change }, preview, 20))
  }
})
