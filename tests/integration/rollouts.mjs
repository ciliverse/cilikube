import assert from 'node:assert/strict'
import { checkAccessibility } from './accessibility.mjs'
import { randomUUID } from 'node:crypto'
import { setTimeout as delay } from 'node:timers/promises'
import { chromium } from 'playwright-core'
import { client, createConsolePage, signIn } from './testClient.mjs'

const path = 'provision/rollouts'

async function waitState(fetch, id, state) {
  const deadline = Date.now() + 12_000
  let last
  while (Date.now() < deadline) {
    last = await fetch(path + '/' + id)
    if (last.rollout.status === state) return last
    await delay(100)
  }
  throw new Error('Expected ' + state + ', got ' + last?.rollout.status + ' ' + last?.rollout.reason)
}

export async function rolloutChecks({ url, admin, other = admin }) {
  const username = 'rollout-reader'
  const password = 'Test1!' + randomUUID()
  await admin('admin/users', 'POST', { username, roles: 'viewer', email: username + '@example.org', password, confirmPassword: password })
  const account = await client(url)('auth/login', 'POST', { username, password })
  const reader = client(url, account.token)
  await reader(path, 'GET', undefined, 403)
  await admin(path + '/candidates', 'GET', undefined, 400)
  const real = await admin(path + '/candidates?simulation=false')
  assert.equal(real.candidates.length, 0)
  assert(real.excluded > 0)
  const sim = await other(path + '/candidates?simulation=true')
  assert.equal(sim.candidates.length, 4)
  assert(sim.candidates.find(c => c.planId === 'sim-lab').pilot)
  assert(!sim.candidates.find(c => c.planId === 'sim-west').pilot)
  const input = {
    name: 'Test ring', targetVersion: '1.36.1', simulation: true,
    batches: [['sim-lab'], ['sim-east'], ['sim-west']], minScore: 95, minCoverage: 90, stableSeconds: 120,
  }
  for (const bad of [{ minScore: 101 }, { stableSeconds: 29 }, { simulation: undefined }, { batches: [[]] },
    { targetVersion: '1.37.1' }, { scenario: 'wrong' }, { extra: 1 }]) {
    await admin(path, 'POST', { ...input, ...bad }, 400)
  }
  for (const bad of [{ simulation: false }, { batches: [['sim-east'], ['sim-west']] },
    { batches: [['sim-qa'], ['imported']] }, { batches: [['sim-lab'], ['sim-lab']] }]) {
    await admin(path, 'POST', { ...input, ...bad }, 422)
  }
  const action = (fetch, r, operation, status = 200, simulation = true) => fetch(path + '/' + r.id + '/actions', 'POST',
    { simulation, operation, revision: r.revision }, status)
  for (const scenario of ['preflight', 'upgrade', 'health']) {
    const draft = await admin(path, 'POST', { ...input, scenario })
    assert.equal(draft.status, 'draft')
    assert(!('bindings' in draft))
    await action(reader, draft, 'start', 403)
    await action(other, draft, 'advance', 409)
    await action(other, draft, 'start', 422, false)
    await action(other, draft, 'start')
    const paused = await waitState(admin, draft.id, 'paused')
    assert.equal(paused.rollout.reason, scenario)
    assert.equal(paused.rollout.targets[0].upgraded, scenario === 'health')
    assert.equal(paused.rollout.targets[1].attempts, 0)
    await action(admin, draft, 'start', 409)
    await action(admin, paused.rollout, 'advance', 409)
    if (scenario !== 'health') {
      await action(admin, paused.rollout, 'cancel')
      await waitState(other, draft.id, 'cancelled')
      continue
    }
    await action(admin, paused.rollout, 'retry')
    const review = await waitState(other, draft.id, 'review')
    assert.equal(review.events.filter(e => e.kind === 'dispatch').length, 1)
    assert(review.rollout.targets[0].health.samples >= 3)
    assert.equal(review.rollout.targets[1].attempts, 0)
    await action(other, review.rollout, 'advance')
    const running = await waitState(admin, draft.id, 'running')
    await action(admin, running.rollout, 'pause')
    const stopped = await waitState(admin, draft.id, 'paused')
    assert.equal(stopped.rollout.reason, 'requested')
    assert.equal(stopped.rollout.targets[2].attempts, 0)
    await action(admin, stopped.rollout, 'resume')
    const ready = await waitState(other, draft.id, 'review')
    assert.equal(ready.rollout.batch, 2)
    await action(admin, ready.rollout, 'advance')
    const success = await waitState(other, draft.id, 'succeeded')
    assert(success.rollout.targets.every(t => t.status === 'healthy'))
    assert.equal(success.events.filter(e => e.kind === 'dispatch').length, 3)
    assert(success.events.some(e => e.kind === 'recheck' && e.batch === 3 && e.planId === 'sim-lab'))
    const older = await admin(path + '/' + draft.id + '?before=' + success.events[1].id)
    assert.equal(older.events[0].id, success.events[2].id)
    assert(!/runId|bindings|kubeconfig|hostKeyFingerprint|SSH/.test(JSON.stringify(success)))
    await action(admin, success.rollout, 'retry', 409)
    const logs = await admin('audit/logs?object_uid=' + draft.id)
    assert(logs.logs.some(log => log.path.endsWith('/actions')))
  }
}

export async function rolloutBrowser(url, password) {
  const browser = await chromium.launch({ executablePath: process.env.CILIKUBE_TEST_CHROMIUM || undefined })
  try {
    const { page, errors } = await createConsolePage(browser, url)
    await signIn(page, 'admin', password)
    await page.setViewportSize({ width: 320, height: 760 })
    const button = name => page.getByRole('button', { name, exact: true })
    const checkProgress = async count => {
      const bar = page.getByRole('progressbar', { name: 'Rollout progress' })
      assert.equal(await bar.getAttribute('aria-valuemax'), '2')
      assert.equal(await bar.getAttribute('aria-valuenow'), String(count))
      assert.equal(await bar.getAttribute('aria-valuetext'), count + ' of 2 batches healthy')
    }
    const fits = () => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)
    await page.goto('/provision/rollouts')
    await button('New rollout').click()
    await button('Live clusters').click()
    await page.getByText(/No eligible targets/).waitFor()
    assert(await button('Save draft').isDisabled())
    await button('Simulation').click()
    await page.getByLabel('Simulation scenario').selectOption('health')
    await page.getByRole('textbox', { name: 'Rollout name' }).fill('Mobile rehearsal')
    assert(await fits())
    await checkAccessibility(page, 'main')
    await button('Save draft').click()
    await button('Start first batch').click()
    await page.getByText(/Health requirements failed/).waitFor()
    await checkProgress(0)
    await button('Retry batch').click()
    await button('Approve next batch').waitFor()
    await checkProgress(1)
    assert(await fits())
    await page.reload()
    await button('Approve next batch').click()
    await page.getByText('Completed', { exact: true }).filter({ visible: true }).waitFor()
    await checkProgress(2)
    await checkAccessibility(page, 'main')
    await page.getByText('Activity history', { exact: true }).click()
    await page.getByText('View sample', { exact: true }).first().click()
    assert(await fits())
    assert.deepEqual(errors, [])
  } finally {
    await browser.close()
  }
}
