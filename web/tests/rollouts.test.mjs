import assert from 'node:assert/strict'
import { test } from 'node:test'
import { validUpgrade, rolloutActions, validateBatches } from '../src/lib/rollouts.ts'

test('a pilot can only use a declared test target and the picker cannot mix modes', () => {
  const sources = { simulation: true, candidates: [
    { planId: 'pilot', pilot: true, version: '1.34.2' },
    { planId: 'other', pilot: false, version: '1.35.0' },
  ] }
  const input = { simulation: true, targetVersion: 'v1.35.1', batches: [['pilot'], ['other']] }
  assert.equal(validateBatches(input, sources), '')
  assert.equal(validateBatches({ ...input, simulation: false }, sources), 'waiting')
  for (const batches of [[['other'], ['pilot']], [['pilot'], ['pilot']], [['pilot'], []], [['pilot'], ['import']]]) {
    assert(validateBatches({ ...input, batches }, sources))
  }
  for (const version of ['1.36.2', '1.35.0', '1.35', '1.34.2', 'v1.33.1']) {
    assert.equal(validateBatches({ ...input, targetVersion: version }, sources), 'versionHint')
  }
  assert(validUpgrade('1.35.2', '1.35.10'))
})

test('a pause, approval or retry is only available for the current state', () => {
  for (const [status, actions] of [
    ['draft', ['start', 'cancel']], ['review', ['advance', 'cancel']], ['running', ['pause']],
    ['paused', ['retry', 'cancel']], ['cancelled', []], ['succeeded', []], ['unknown', []],
  ]) assert.deepEqual(rolloutActions({ status }), actions)
  assert.deepEqual(rolloutActions({ status: 'paused', reason: 'requested' }), ['resume', 'cancel'])
  assert.deepEqual(rolloutActions({ status: 'running', pauseRequested: true }), [])
})
