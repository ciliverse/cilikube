import assert from 'node:assert/strict'
import { test } from 'node:test'
import { deadline, matchReport, reviewReport } from '../src/lib/compliance.ts'

const collectedAt = '2026-12-25T12:00:00Z'
const ref = { name: 'temporary', expiresAt: '2026-12-26T12:00:00Z' }
const row = {
  source: 'kyverno', namespace: 'default', uid: 'report-1', version: '4', name: 'worker',
  failed: 1, warnings: 0, errors: 0, skipped: 1, severity: { high: 1 }, exceptions: [ref],
  owner: { kind: 'ReplicaSet', name: 'api-old', uid: 'rs-a' },
  workload: { kind: 'Deployment', name: 'orders', uid: 'd-a' },
}
test('exception dates use the collection instant and distinguish an unknown deadline', () => {
  assert.equal(deadline(ref, collectedAt), 'soon')
  assert.equal(deadline({ expiresAt: collectedAt }, collectedAt), 'expired')
  assert.equal(deadline({ expiresAt: '2027-01-01T12:00:00Z' }, collectedAt), 'soon')
  assert.equal(deadline({ expiresAt: '2027-01-01T12:00:01Z' }, collectedAt), 'later')
  assert.equal(deadline({}, collectedAt), 'unknown')
  const filters = { source: 'kyverno', severity: 'high', expiry: 'soon', search: 'Orders', onlyOpen: true }
  assert(matchReport(row, filters, collectedAt))
  assert(!matchReport(row, { ...filters, severity: 'critical' }, collectedAt))
  assert(!matchReport({ ...row, exceptions: [] }, filters, collectedAt))
  assert(!matchReport({ ...row, failed: 0 }, filters, collectedAt))
})

test('rechecking a report requires matching source, namespace, report and workload identity', () => {
  const check = change => reviewReport(row, { rows: [{ ...row, ...change }], collectedAt }).status
  assert.equal(check({}), 'unchanged')
  assert.equal(check({ version: '5' }), 'updated')
  assert.equal(check({ namespace: 'other' }), 'missing')
  assert.equal(check({ source: 'trivyConfig' }), 'missing')
  assert.equal(check({ uid: 'new' }), 'replaced')
  assert.equal(check({ owner: { ...row.owner, uid: 'new' } }), 'replaced')
  assert.equal(check({ workload: { ...row.workload, uid: 'new' } }), 'replaced')
  assert.equal(check({ incomplete: true }), 'incomplete')
})
