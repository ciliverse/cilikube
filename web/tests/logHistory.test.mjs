import assert from 'node:assert/strict'
import { test } from 'node:test'
import { historyLink, historyWindow, trustedTrace, validFilters } from '../src/lib/logHistory.ts'

const at = '2026-12-20T10:00:14Z'
const now = Date.parse('2026-12-25T13:44:20Z')
test('history links pin a specific cluster, namespace and incident without passing free-form content', () => {
  const link = historyLink('a&b', { namespace: 'shop', pod: 'old.3', container: 'api', contains: 'private' }, at)
  const url = new URL(link, 'https://console.example')
  assert.equal(url.pathname, '/log-history')
  assert.deepEqual(Object.fromEntries(url.searchParams), {
    targetCluster: 'a&b', namespace: 'shop', pod: 'old.3', container: 'api', at: new Date(at).toISOString(),
  })
  assert.equal(historyLink('a', { namespace: 'other/ns' }, at), '')
  assert.equal(historyLink('a', { namespace: 'shop', pod: '../../b' }, at), '')
  assert.equal(historyLink('a', { namespace: 'shop' }, 'bad'), '')
  const times = historyWindow(60, now, at)
  assert.equal(new Date(times.start).toISOString(), '2026-12-20T09:45:00.000Z')
  assert.equal(new Date(times.end).toISOString(), '2026-12-20T10:16:00.000Z')
  assert.equal(historyWindow(60, now, 'invalid').start, '')
})

test('history search limits local time, namespaces and UTF-8 bytes', () => {
  const query = { ...historyWindow(1440, now), namespace: 'shop', limit: 500, app: 'api-v1', contains: '中'.repeat(85) }
  assert(validFilters(query, now))
  for (const change of [{ namespace: '' }, { app: 'bad=label' }, { end: query.start }, { contains: '中'.repeat(86) },
    { contains: '\0' }, { limit: 501 }, { container: 'a.b' }, { pod: 'a..b' }, { start: 'invalid' }]) {
    assert(!validFilters({ ...query, ...change }, now))
  }
})

test('trace links reject non-HTTPS destinations, invalid identifiers and user info', () => {
  const id = '0123456789abcdef'
  const link = 'https://trace.example/trace/' + id
  assert.equal(trustedTrace(link, id), link)
  for (const bad of ['javascript:' + id, 'http://trace.example/' + id, 'https://a@b/' + id, 'https://trace.example/other']) {
    assert.equal(trustedTrace(bad, id), '')
  }
  assert.equal(trustedTrace(link, 'short'), '')
})
