import assert from 'node:assert/strict'
import { test } from 'node:test'
import { historyLink, trustedTrace, validFilters, historyWindow } from '../src/lib/logHistory.ts'
import { incidentAuditLink, resolveIncident } from '../src/lib/incident.ts'
import { auditWindow } from '../src/lib/audit.ts'

test('incident links retain only verified coordinates and match the audit window', () => {
  const at = '2026-12-26T06:01:33Z'
  const now = Date.parse('2026-12-26T07:00:00Z')
  const time = historyWindow(60, now, at)
  const scope = { namespace: 'store', pod: 'web', podUid: 'pod-22', contains: 'private text', text: 'private line' }
  const incident = 'am_' + 'b'.repeat(64)
  const url = new URL(historyLink('west', scope, at, incident), 'https://console.example')
  assert(!url.href.includes('private'))
  assert.equal(url.searchParams.get('incident'), incident)
  assert.equal(url.searchParams.get('podUid'), 'pod-22')
  assert.equal(historyLink('west', { ...scope, pod: '' }, at, incident), '')
  assert.equal(historyLink('west', scope, at, 'bad input'), '')
  assert(!validFilters({ ...time, ...scope, podUid: 'bad/uid', limit: 20 }, now))
  const audit = new URL(incidentAuditLink('west', 'store', 'pod-22', time.start, time.end), url)
  assert.equal(audit.searchParams.get('object_uid'), scope.podUid)
  const search = auditWindow({ hours: 0, start: audit.searchParams.get('start'), end: audit.searchParams.get('end') })
  assert.equal(Date.parse(search.start_time), Date.parse(time.start))
  assert.equal(Date.parse(search.end_time) + 1, Date.parse(time.end))
  assert.equal(trustedTrace('https://0123456789abcdef.example.org/', '0123456789abcdef'), '')
})

test('owner lookup stops at a replaced or unsupported controller without retaining object bodies', async () => {
  const ref = { kind: 'ReplicaSet', uid: 'rs', name: 'rs', controller: true, apiVersion: 'apps/v1' }
  const call = async (rsUID, parent) => {
    const paths = []
    const result = await resolveIncident('shop', 'web', 'pod', async (resource, name) => {
      paths.push(resource)
      return { data: 'private', metadata: {
        namespace: 'shop', name, uid: resource === 'pods' ? 'pod' : rsUID, ownerReferences: resource === 'pods' ? [parent] : [],
      } }
    })
    assert(!JSON.stringify(result).includes('private'))
    return [result.state, paths, result.chain.map(item => item.uid)]
  }
  assert.deepEqual(await call('rs', ref), ['verified', ['pods', 'replicasets'], ['pod', 'rs']])
  assert.deepEqual(await call('new', ref), ['replaced', ['pods', 'replicasets'], ['pod']])
  for (const parent of [{ ...ref, kind: 'Secret' }, { ...ref, apiVersion: 'example.org/v1' }]) {
    assert.deepEqual(await call('rs', parent), ['partial', ['pods'], ['pod']])
  }
})
