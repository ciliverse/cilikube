import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  findingLink, matchesReview, resourceEvidenceLink, reviewBaseline, validInvestigation,
} from '../src/lib/aiEvidence.ts'
import { aiSessionStore } from '../src/lib/aiSessions.ts'
import { listCustomSkills, upsertCustomSkill } from '../src/lib/aiSkills.ts'

const target = { kind: 'Deployment', name: 'api', namespace: 'pay', uid: 'd-live' }
const at = '2026-12-25T12:00:00Z'
const first = { id: 'E1', state: 'warning', target, at, source: 'status', summary: 'Ready 0/1' }
const report = { clusterId: 'a', target, version: '18', findings: [first], reviewHistory: true }

test('investigation replies bind cluster, target, evidence IDs and observation windows', () => {
  assert(validInvestigation(report, 'a', target))
  assert(!validInvestigation(report, 'b', target))
  for (const modified of [{ name: 'other' }, { namespace: 'other' }, { uid: 'old' }, { kind: 'Pod' }]) {
    assert(!validInvestigation(report, 'a', { ...target, ...modified }))
  }
  for (const invalid of [{ id: 'E7' }, { at: 'invalid' }, { from: '2026-12-26T12:00:00Z' },
    { target: { ...target, namespace: 'other' } }, { target: { ...target, name: '../edit' } },
    { source: 'exec' }, { state: 'not-a-state' }, { incomplete: true }]) {
    assert(!validInvestigation({ ...report, findings: [{ ...first, ...invalid }] }, 'a'))
  }
})

test('sampled log links require a Pod, an exact window and a valid container', () => {
  const log = {
    ...first, id: 'E2', source: 'logs', target: { ...target, uid: 'p-live', kind: 'Pod' },
    from: '2026-12-25T11:30:00Z', container: 'worker', previous: true,
  }
  const sampled = change => ({ ...report, findings: [first, { ...log, ...change }] })
  assert(validInvestigation(sampled({}), 'a'))
  assert(validInvestigation(sampled({ incomplete: true }), 'a'))
  assert(validInvestigation(sampled({ state: 'partial', incomplete: true }), 'a'))
  assert(validInvestigation(sampled({ state: 'changed', container: undefined, previous: undefined }), 'a'))
  for (const invalid of [{ target }, { container: undefined }, { container: '../wrong' }, { previous: 'false' },
    { from: undefined }, { from: '2026-12-25T11:59:30Z' }, { source: 'events' },
    { incomplete: 'false' }, { incomplete: true, state: 'ok' }]) {
    assert(!validInvestigation(sampled(invalid), 'a'))
  }
  assert.equal(findingLink({ ...log, container: undefined }, 'a'), '')
  assert(!validInvestigation({ ...report, gitOps: 'untrusted/owner' }, 'a'))
  assert(!validInvestigation({ ...report, reviewHistory: 'true' }, 'a'))
})

test('links are generated from local coordinates and never open a terminal or a provider href', () => {
  const log = {
    ...first, target: { ...target, uid: 'p-live', kind: 'Pod' },
    source: 'logs', container: 'worker', previous: true,
  }
  const href = new URL(findingLink(log, 'a&other'), 'https://local.example')
  assert.equal(href.pathname, '/pods/pay/api')
  assert.deepEqual(Object.fromEntries(href.searchParams), {
    targetCluster: 'a&other', evidenceUid: 'p-live', console: 'logs', logContainer: 'worker', previous: '1',
  })
  const input = { kind: 'pods', name: 'api', namespace: 'pay', href: '//external.example' }
  assert.equal(resourceEvidenceLink(input, 'a'), '/pods/pay/api?targetCluster=a')
  for (const change of [{ kind: 'proxy' }, { console: 'exec' }, { console: 'attach' }, { name: '%2f' }, { namespace: 'a/b' }]) {
    assert.equal(resourceEvidenceLink({ ...input, ...change }, 'a'), '')
  }
  assert.equal(resourceEvidenceLink(input, ''), '')
})

test('a review draft is tied to the original version and excludes GitOps or unverified objects', () => {
  const baseline = reviewBaseline(report)
  const meta = { ...target, resourceVersion: report.version }
  assert(matchesReview(baseline, 'a', meta))
  assert(!matchesReview(baseline, 'b', meta))
  for (const change of [{ namespace: 'other' }, { uid: 'new' }, { name: 'other' }, { resourceVersion: '19' }]) {
    assert(!matchesReview(baseline, 'a', { ...meta, ...change }))
  }
  for (const change of [{ version: '' }, { reviewHistory: false }, { gitOps: 'managed' },
    { findings: [{ ...first, state: 'changed' }] }, { findings: [{ ...first, state: 'ok' }] }]) {
    assert.equal(reviewBaseline({ ...report, ...change }), undefined)
  }
})

test('local chat history and saved prompts are scoped without assigning browser-wide records to a new owner', t => {
  const data = new Map([['cilikube_ai_sessions_v1', JSON.stringify([{ id: 'legacy' }])]])
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: key => data.get(key) ?? null, setItem: (key, value) => data.set(key, value), removeItem: key => data.delete(key),
  } })
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, 'localStorage', previous)
    else delete globalThis.localStorage
  })
  const one = aiSessionStore('admin', 'a', ['a', 'b'])
  const two = aiSessionStore('viewer', 'a')
  const other = aiSessionStore('admin', 'b')
  assert.deepEqual(one.listAiSessions(), [])
  const session = one.createAiSession()
  one.saveAiSession({ ...session, messages: [{ role: 'user', content: 'private', clusterId: 'a' }] })
  assert.equal(one.getAiSession(session.id).title, 'private')
  assert.equal(other.getAiSession(session.id), undefined)
  assert.equal(two.getAiSession(session.id), undefined)
  const tour = one.createAiSession()
  one.saveAiSession({ ...tour, messages: [{ role: 'assistant', content: 'other cluster', clusterId: 'b' }] })
  const limited = aiSessionStore('admin', 'a')
  assert.equal(limited.getAiSession(tour.id), undefined)
  limited.clearAiSessions()
  assert.equal(one.getAiSession(tour.id).messages.length, 1)
  assert(data.has('cilikube_ai_sessions_v1'))
  upsertCustomSkill('admin', { label: 'Check', prompt: 'Read pods' }, 'en')
  assert.equal(listCustomSkills('admin').length, 1)
  assert.equal(listCustomSkills('viewer').length, 0)
})
