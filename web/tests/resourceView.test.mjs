import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import {
  clearResourceVisits, collectFavorites, columnLocked, favoriteLimit, favoriteOf, FavoritePageError,
  parseFavorites, parseHiddenColumns, readResourceVisit, saveResourceVisit,
} from '../src/lib/resourceView.ts'
import { scopedDetailResources, clusterDetailResources } from '../src/lib/insights.ts'
import { formatAbsoluteTime, formatAge, formatCreatedAt } from '../src/lib/time.ts'

const first = { uid: 'first', namespace: 'dev' }
const second = { uid: 'second', namespace: 'prod' }

test('preferences accept bounded identities only and never copy resource payloads', () => {
  const meta = { ...first, name: 'api', labels: { private: 'value' }, annotations: { confidential: 'private' } }
  assert.deepEqual(favoriteOf(meta), first)
  assert.deepEqual(favoriteOf({ uid: 'cluster-id' }), { uid: 'cluster-id', namespace: '' })
  for (const raw of [null, '{', '[]', 'null', '1', '{"uid":"other"}', ' '.repeat(9000) + '[1]']) {
    assert.deepEqual(parseFavorites(raw), [])
    assert.deepEqual(parseHiddenColumns(raw), [])
  }
  const invalid = [null, { uid: '../' }, { uid: 'foo', namespace: 'bad.ns' }, { uid: 'uid', namespace: 1 }, { uid: 'a'.repeat(65) }]
  assert.deepEqual(parseFavorites(JSON.stringify([meta, ...invalid, second, first])), [first, second])
  const many = Array.from({ length: 80 }, (_, i) => ({ uid: String(i), namespace: 'dev' }))
  assert.deepEqual(parseFavorites(JSON.stringify(many)), many.slice(0, favoriteLimit))
  assert.deepEqual(parseHiddenColumns(JSON.stringify(['age', null, {}, '_actions', 'name', 'age', 'ns', 'cpuL'])), ['age', 'ns', 'cpuL'])
  for (const all of [true, false]) {
    assert(columnLocked('name', all))
    assert(columnLocked('_actions', all))
    assert.equal(columnLocked('ns', all), all)
    assert(!columnLocked('age', all))
  }
})

test('favorites span upstream pages, skip gaps and keep matching Pod budgets only', async () => {
  const calls = []
  const row = { metadata: { ...first, name: 'api' } }
  const other = { metadata: { ...second, name: 'api' } }
  const pages = {
    '': { items: [], metadata: { continue: 'next' } },
    next: { items: [row], metadata: { continue: 'more' }, budgets: { 'dev/api': { cpuLimit: 100 }, 'other/pay': {} } },
    more: { items: [other], metadata: { continue: 'unused' } },
  }
  const result = await collectFavorites([first, second], async token => {
    calls.push(token)
    return pages[token]
  })
  assert.deepEqual(calls, ['', 'next', 'more'])
  assert.deepEqual(result, { items: [row, other], budgets: { 'dev/api': { cpuLimit: 100 } } })
  assert.deepEqual(await collectFavorites([], () => assert.fail()), { items: [], budgets: {} })
})

test('favorites discard partial data on access changes, unexpected objects and cursor loops', async () => {
  const page = { items: [{ metadata: first }], metadata: { continue: 'next' } }
  for (const invalid of [first, { ...second, namespace: 'dev' }, { ...second, uid: 'replaced' }, null]) {
    await assert.rejects(collectFavorites([first, second], async token =>
      token ? { items: [{ metadata: invalid }] } : page), FavoritePageError)
  }
  await assert.rejects(collectFavorites([first, second], async token => {
    if (token) throw new Error('403')
    return page
  }), /403/)
  await assert.rejects(collectFavorites([first], async () => ({ items: [], metadata: { continue: 'loop' } })), FavoritePageError)
  let pages = 0
  await assert.rejects(collectFavorites([first], async () => ({
    items: [], metadata: { continue: String(++pages) },
  })), FavoritePageError)
  assert.equal(pages, 100)
})

test('visits expire, evict the oldest entry and are cleared on sign-out', () => {
  const visit = { filter: { name: 'api', labels: 'app=api' }, history: ['cursor'], limit: 25,
    live: false, favoritesOnly: false, uid: 'one', top: 73, left: 12 }
  clearResourceVisits()
  saveResourceVisit('account:dev', visit, 1000)
  assert.equal(readResourceVisit('account:prod', 1100), undefined)
  assert.deepEqual(readResourceVisit('account:dev', 1100), visit)
  assert.equal(readResourceVisit('account:dev', 301000), undefined)
  for (let i = 0; i <= 20; i++) saveResourceVisit(String(i), visit)
  assert.equal(readResourceVisit('0'), undefined)
  assert.deepEqual(readResourceVisit('20'), visit)
  saveResourceVisit('20', { ...visit, history: ['z'.repeat(200000)] })
  assert.equal(readResourceVisit('20'), undefined)
  clearResourceVisits()
  assert.equal(readResourceVisit('10'), undefined)
})

test('all resource detail routes resolve an explicit cluster with the right namespace scope', () => {
  const app = readFileSync(new URL('../src/App.tsx', import.meta.url), 'utf8')
  const detail = [...app.matchAll(/<Detail resource="(\w+)"([^>]*)\/>/g)]
  const inScope = (namespaced) => detail.filter(m => !m[2].includes('namespaced={false}') === namespaced).map(m => m[1])
  assert.deepEqual(new Set(inScope(true)), scopedDetailResources)
  assert.deepEqual(new Set(inScope(false)), clusterDetailResources)
})

test('resource times use one local format with a precise offset on hover', () => {
  const epoch = Date.parse('2026-01-01T00:00:00Z')
  assert.equal(formatAge(epoch, epoch + 90_000), '1m')
  assert.equal(formatCreatedAt(1e30), '-')
  assert.equal(formatAbsoluteTime('bad'), '')
  assert.match(formatAbsoluteTime(epoch), /^\d{4}-\d{2}-\d{2} \d\d:\d\d:00 UTC[+-]\d\d:\d\d$/)
  assert.equal(formatAbsoluteTime(epoch).slice(0, 16), formatCreatedAt({ seconds: epoch / 1000 }))
})
