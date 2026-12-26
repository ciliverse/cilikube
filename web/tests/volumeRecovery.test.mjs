import assert from 'node:assert/strict'
import { test } from 'node:test'
import { matchesDrill, matchesRecovery, receipt, missingClaims } from '../src/lib/volumeRecovery.ts'

test('only timestamped sample metadata can be submitted, and a changed UID is a gap', () => {
  const seed = { sha256: 'a'.repeat(64), sampleAt: '2026-12-20T02:00:00Z', readWrite: true }
  assert.deepEqual(receipt(JSON.stringify({ ...seed, extra: 'secret' })), seed)
  for (const value of ['', 'null', '{}', JSON.stringify({ ...seed, sha256: 'x'.repeat(64) })]) assert.equal(receipt(value), undefined)
  const point = { volumes: [{ hasData: true, claimUid: '1', identity: 'matched' }, { hasData: false, claimUid: '2', identity: 'matched' }] }
  assert.deepEqual(missingClaims(point, [{ name: 'db', uid: '3' }, { name: 'app', uid: '2' }, { name: 'ok', uid: '1' }]), ['db', 'app'])
})

test('confirm binds the scope, location, source, objective, expiry and destination', () => {
  const data = { canManage: true, namespace: 'app', clusterId: 'a', velero: 'control' }
  const source = { name: 'db', uid: '1', version: '50' }
  const draft = { action: 'restore', location: source, source, target: 'ck-drill-io', rpo: 10, rto: 60 }
  const preview = { dryRun: true, clusterId: 'a', ticket: 'a'.repeat(36), expiresAt: new Date(1000).toISOString(), plan: { ...data, request: draft } }
  assert(matchesRecovery(data, draft, preview, 1))
  assert(!matchesRecovery(data, draft, preview, 1000))
  assert(!matchesRecovery({ ...data, canManage: false }, draft, preview, 1))
  for (const change of [{ target: 'app' }, { rto: 61 }, { location: { ...source, name: 'b' } }, { source: { ...source, uid: '2' } }]) {
    assert(!matchesRecovery(data, { ...draft, ...change }, preview, 1))
  }
})

test('an evidence export is bound to its original drill, scope and verification mode', () => {
  const scope = { clusterId: 'a', namespace: 'payments', velero: 'backups' }
  const run = {
    id: 'restore-1', uid: 'r1', action: 'restore', claim: 'sample', claimUid: 'pvc1', target: 'ck-drill-test',
    targetUid: 'n1', backup: 'snap', backupUid: 'b1', verifiedAt: '2026-12-25T12:10:00Z', simulated: true,
    createdAt: '2026-12-25T12:00:00Z', sampleAt: '2026-12-25T11:00:00Z', state: 'passed',
  }
  const obj = { kind: 'Namespace', name: run.target, uid: 'n1' }
  const record = {
    ...scope, ...run, schema: 'cilikube.volume-drill.v1', name: run.id, mode: 'simulated',
    inventory: [obj], result: { verifiedAt: run.verifiedAt }, unchecked: [],
  }
  assert(matchesDrill(scope, run, record))
  for (const change of [{ clusterId: 'b' }, { uid: 'other' }, { mode: 'reported' }, { result: undefined }, { state: 'failed' },
    { inventory: [{ ...obj, uid: 'n2' }] }, { inventory: [obj, { kind: 'Pod', namespace: 'other' }] }]) {
    assert(!matchesDrill(scope, run, { ...record, ...change }))
  }
})
