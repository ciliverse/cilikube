import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  acceptedPreview, batchLimit, draftWorkload, expectedField, matchesOperation,
  runBatch, targetOf, validLabel,
} from '../src/lib/workloadBatch.ts'
import { argoOwner, insightLink } from '../src/lib/insights.ts'

const target = { name: 'api', uid: 'pod-uid', resourceVersion: '10', namespace: 'shop' }
const live = {
  apiVersion: 'apps/v1', kind: 'Deployment',
  metadata: { ...target, managedFields: [{}], labels: { old: 'keep' } },
  spec: { replicas: 2, template: { metadata: { labels: { old: 'keep' } }, spec: { containers: [{ image: 'api:v1' }] } } },
}
const label = { type: 'label', key: 'example.org/team', value: 'blue' }
const scale = { type: 'scale', replicas: 0 }
const restart = { type: 'restart', at: '2026-12-25T00:00:00Z' }

test('batch operations only modify their target field and preserve identity', () => {
  const initial = structuredClone(live)
  assert.deepEqual(targetOf(live), target)
  for (const action of [label, scale, restart]) {
    const { state, draft } = draftWorkload('deployments', target, live, action)
    assert.equal(state, 'draft')
    assert.deepEqual(targetOf(draft), target)
    assert.equal(draft.metadata.managedFields, undefined)
    assert.equal(draft.metadata.labels.old, 'keep')
    assert.deepEqual(draft.spec.template.metadata.labels, { old: 'keep' })
    assert.deepEqual(draft.spec.template.spec, initial.spec.template.spec)
    assert(matchesOperation(draft, action))
    assert.equal(draftWorkload('deployments', target, draft, action).state, 'unchanged')
    assert.deepEqual(live, initial)
  }
})

test('reject stale, recreated, terminating and wrong-kind objects', () => {
  for (const field of ['uid', 'resourceVersion', 'namespace', 'name', 'deletionTimestamp']) {
    const changed = { ...live, metadata: { ...live.metadata, [field]: 'changed' } }
    assert.equal(draftWorkload('deployments', target, changed, restart).state, 'stale')
  }
  assert.equal(draftWorkload('daemonsets', target, live, label).state, 'stale')
  const ds = { ...live, kind: 'DaemonSet', spec: { ...live.spec, updateStrategy: { type: 'OnDelete' } } }
  assert.equal(draftWorkload('daemonsets', target, ds, scale).state, 'invalid')
  assert.equal(draftWorkload('daemonsets', target, ds, restart).state, 'manual')
  for (const replicas of [1.5, -1, 2 ** 31, NaN]) {
    assert.equal(draftWorkload('deployments', target, live, { ...scale, replicas }).state, 'invalid')
  }
})

test('validate labels and avoid inferring Argo ownership from Helm labels', () => {
  assert(validLabel('x.example.com/team', ''))
  assert(validLabel('Team_Name', 'release-v2'))
  for (const key of ['', 'prefix/', '/a', 'Bad.Prefix/k', 'foo/bar/baz', '-X', 'X'.repeat(64), 'argocd.argoproj.io/instance']) {
    assert(!validLabel(key, 'blue'), key)
  }
  assert(!validLabel('name', 'x y'))
  assert.equal(argoOwner({ metadata: { labels: { 'app.kubernetes.io/instance': 'chart' } } }), '')
  assert.equal(argoOwner({ metadata: { annotations: { 'argocd.argoproj.io/tracking-id': 'shop:apps/Deployment:shop/api' } } }), 'shop')
  assert.equal(insightLink('Deployment', 'shop', 'api'), '/deployments/shop/api')
  assert.equal(insightLink('Deployment', '../other', 'api'), '')
  assert.equal(insightLink('Unknown', 'shop', 'api'), '')
})

test('allow only a complete one-field preview and server-managed DaemonSet generation', () => {
  const edit = { field: expectedField(restart), values: ['—', '••• 2', '••• 2'] }
  const generation = { field: 'metadata.annotations.deprecated.daemonset.template.generation', values: ['1','1','3'] }
  const preview = { dryRun: true, truncated: false, changes: [edit] }
  assert(acceptedPreview(preview, restart, 'deployments'))
  assert(acceptedPreview({ ...preview, changes: [generation, edit] }, restart, 'daemonsets'))
  for (const change of [
    { approvalRequired: true }, { truncated: true }, { dryRun: false }, { changes: [] },
    { changes: [edit, generation] }, { changes: [{ ...edit, values: ['1','2','3'] }] },
  ]) assert(!acceptedPreview({ ...preview, ...change }, restart, 'deployments'))
  assert(!acceptedPreview({ ...preview, changes: [edit, { ...generation, values: ['1','2','2'] }] }, restart, 'daemonsets'))
})

test('cancel queued items without aborting in-flight requests or exceeding concurrency', async () => {
  let active = true
  const started = [], skipped = [], finished = []
  const queue = Array.from({ length: batchLimit }, (_,i) => i)
  const job = runBatch(queue, () => active, async i => {
    started.push(i)
    await Promise.resolve()
    finished.push(i)
  }, i => skipped.push(i))
  active = false
  await job
  assert.deepEqual(started, [0,1,2])
  assert.deepEqual(finished, started)
  assert.deepEqual(skipped, queue.slice(3))
  await assert.rejects(runBatch([...queue, 21], () => true, () => {}, () => {}), RangeError)
})
