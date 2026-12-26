import assert from 'node:assert/strict'
import { test } from 'node:test'
import { diagnosisLink, snapshotFailure, snapshotRequest, validPreview } from '../src/lib/claimDiagnosis.ts'

const data = {
  clusterId: 'a', namespace: 'shop', name: 'db', uid: 'pvc-1', version: '123',
  volume: { name: 'db-pv', uid: 'v1', version: '55' },
  classes: [{ name: 'fast', uid: 'sc1', version: '22', deletionPolicy: 'Retain' }],
  canCreate: true, driver: 'example.org', snapshotState: 'ready', snapshots: [{ name: 'old' }],
}

test('PVC links and snapshot drafts bind identity, driver, class and version', () => {
  assert.equal(diagnosisLink('a', 'shop', 'db', 'pvc-1'), '/persistentvolumeclaims/shop/db/diagnosis?targetCluster=a&evidenceUid=pvc-1')
  assert.equal(diagnosisLink('a', 'shop', 'db'), '')
  assert.equal(diagnosisLink('a', '../shop', 'db', '1'), '')
  const draft = snapshotRequest(data, 'new', 'fast')
  assert.deepEqual(draft.claim, { name: 'db', uid: 'pvc-1', version: '123' })
  assert.deepEqual(draft.class, { name: 'fast', uid: 'sc1', version: '22' })
  for (const name of ['old', 'new/other', 'test-', 'UP', 'foo..bar', 'a'.repeat(254)]) {
    assert.equal(snapshotRequest(data, name, 'fast'), undefined)
  }
  for (const change of [{ driver: '' }, { canCreate: false }, { volume: undefined }, { classes: [] }, { snapshotState: 'restricted' }]) {
    assert.equal(snapshotRequest({ ...data, ...change }, 'new', 'fast'), undefined)
  }
})

test('cross-target, changed, incomplete and expired volume snapshot previews cannot be confirmed', () => {
  const now = Date.now()
  const plan = { ...snapshotRequest(data, 'new', 'fast'), deletionPolicy: 'Retain', driver: data.driver }
  const preview = { dryRun: true, clusterId: 'a', namespace: 'shop', expiresAt: new Date(now + 2000).toISOString(),
    ticket: '12345678-1234-4321-8123-123456789012', plan }
  const check = (change) => validPreview(data, 'new', 'fast', { ...preview, ...change }, now)
  assert(check({}))
  assert(!check({ ticket: '-'.repeat(36) }))
  for (const change of [{ ticket: '' }, { dryRun: false }, { clusterId: 'b' }, { namespace: 'test' }, { expiresAt: new Date(now).toISOString() },
    { plan: { ...plan, driver: 'other' } }, { plan: { ...plan, deletionPolicy: 'Delete' } }, { plan: { ...plan, name: 'old' } }]) {
    assert(!check(change))
  }
  for (const field of ['claim', 'volume', 'class']) {
    for (const k of ['version', 'uid', 'name']) assert(!check({ plan: { ...plan, [field]: { ...plan[field], [k]: 'other' } } }))
  }
})

test('snapshot confirmation distinguishes denied, rejected, conflicting and indeterminate results', () => {
  assert.equal(snapshotFailure(403), 'denied')
  assert.equal(snapshotFailure(409), 'stalePreview')
  for (const status of [400, 404, 422]) assert.equal(snapshotFailure(status), 'blocked')
  for (const status of [undefined, 408, 500, 502, 504]) assert.equal(snapshotFailure(status), 'unknown')
})
