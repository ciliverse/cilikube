import assert from 'node:assert/strict'
import { test } from 'node:test'
import { deleteRequest, reviewedDelete, sameDeleteTarget } from '../src/lib/resourceDelete.ts'
import { clusterDetailResources, scopedDetailResources } from '../src/lib/insights.ts'

const meta = { name: 'api', namespace: 'default', uid: 'first', resourceVersion: '0001+v=' }

test('conditional deletion freezes identity and versions and uses only dedicated paths', () => {
  const initial = { ...meta }
  const target = reviewedDelete('east', 'configmaps', 'default', 'api', initial)
  initial.resourceVersion = '100'
  assert(sameDeleteTarget(target, { ...target }))
  assert(!sameDeleteTarget(target, undefined))
  for (const change of [{ clusterId: 'west' }, { resource: 'services' }, { name: 'web' }, { namespace: 'dev' },
    { uid: 'other' }, { resourceVersion: '100' }]) assert(!sameDeleteTarget(target, { ...target, ...change }))
  assert.deepEqual(deleteRequest(target), {
    path: '/api/v1/namespaces/default/configmaps/api/_if-current',
    params: { clusterId: 'east', uid: 'first', resourceVersion: '0001+v=' },
  })
  for (const kind of scopedDetailResources) {
    const reviewed = reviewedDelete('east', kind, 'default', 'api', meta)
    assert.equal(deleteRequest(reviewed).path, '/api/v1/namespaces/default/' + kind + '/api/_if-current')
  }
  for (const kind of clusterDetailResources) {
    const reviewed = reviewedDelete('east', kind, undefined, 'team:read', { ...meta, namespace: undefined, name: 'team:read' })
    if (kind === 'namespaces') assert.equal(reviewed, undefined)
    else assert.equal(deleteRequest(reviewed).path, '/api/v1/' + kind + '/team%3Aread/_if-current')
  }
})

test('missing, malformed, terminating and out-of-scope targets cannot be confirmed', () => {
  for (const change of [{ uid: '' }, { uid: 'x,y' }, { uid: 0 }, { resourceVersion: ' ' }, { resourceVersion: 4 },
    { resourceVersion: 'a'.repeat(257) }, { name: 'other' }, { namespace: 'prod' }, { deletionTimestamp: 'now' }]) {
    assert.equal(reviewedDelete('east', 'configmaps', 'default', 'api', { ...meta, ...change }), undefined)
  }
  for (const name of ['', '.', '..', 'a/b', 'a%2Fb', 'a\\b']) {
    assert.equal(reviewedDelete('east', 'configmaps', 'default', name, { ...meta, name }), undefined)
  }
  assert.equal(reviewedDelete('east', 'pods', 'default', 'api'), undefined)
  assert.equal(reviewedDelete('', 'pods', 'default', 'api', meta), undefined)
  assert.equal(reviewedDelete('east', 'nodes', 'default', 'api', meta), undefined)
  assert.equal(reviewedDelete('east', 'custom', 'default', 'api', meta), undefined)
  assert.equal(reviewedDelete('east', 'pods', undefined, 'api', { ...meta, namespace: undefined }), undefined)
})
