import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { test } from 'node:test'
import { setTimeout as delay } from 'node:timers/promises'
import { roleChangeChecks } from './role-changes.mjs'
import { restoreDatabase } from './recovery-db.mjs'
import { pageAcrossReplicas } from './scopes.mjs'
import { rolloutChecks } from './rollouts.mjs'
import { pluginChecks } from './plugins.mjs'
import { oidcChecks } from './oidc.mjs'
import { projectChecks } from './projects.mjs'
import { startSandbox } from './envtest.mjs'
import { draft, register, seedStorage } from './operations.mjs'
import { chromium } from 'playwright-core'
import { client, authenticator, createConsolePage, signIn } from './testClient.mjs'

test('Two replicas share policies, sessions, jobs, cluster contexts and confirmations', { timeout: 300_000 }, async t => {
  const { identity, pg, pair: [a, b], startReplica, fixtures, clusters, events } = await startSandbox(t, { replicas: true })
  const login = (r, username, password) => client(r.url)('auth/login', 'POST', { username, password })
  const initial = '12345678'
  const changed = 'Safe1!' + randomUUID()
  const first = await login(a, 'admin', initial)
  await client(b.url, first.token)('auth/change-password', 'POST', { old_password: initial, new_password: changed })
  const { token } = await login(b, 'admin', changed)
  const admin = client(a.url, token)
  const other = client(b.url, token)
  const report = 'admin/availability'
  const replicas = await admin(report)
  assert(replicas.enabled && replicas.consistent && replicas.replicas.length === 2)
  assert.notEqual((await other(report)).instance, replicas.instance)
  assert(!/configTag|config_tag|secret|token/i.test(JSON.stringify(replicas)))
  await client(b.url)('settings/security', 'PUT', {}, 401)
  await other('settings/security', 'PUT', {}, 409)
  const id = (await admin('clusters', 'POST', clusters[0])).id
  const second = (await other('clusters', 'POST', clusters[1])).id
  await admin('clusters/active', 'POST', { id: second })
  assert.equal(await other('clusters/active'), second)
  await other('clusters/' + id, 'PUT', { name: 'west' })
  assert((await admin('clusters')).some(c => c.id === id && c.name === 'west'))
  await admin('clusters/active', 'POST', { id })
  await other('clusters/' + second, 'DELETE')
  assert.deepEqual((await admin('clusters')).map(c => c.id), [id])

  await t.test('Role replacement and individual edits revoke sessions on both replicas', () =>
    roleChangeChecks({ url: a.url, peer: b.url, admin, other }))

  await t.test('Scoped resource pages continue on a different replica', () =>
    pageAcrossReplicas(a.url, b.url, token, id, fixtures[0]))

  let tenant
  await t.test('Project reservations and revocation work across replicas', async () => {
    tenant = await projectChecks({ url: a.url, peer: b.url, admin, other, token, clusterId: id, api: fixtures[0] })
  })

  await t.test('OIDC start, code exchange, group changes and deprovisioning across replicas', () =>
    oidcChecks({ url: a.url, peer: b.url, admin, other, identity, projectId: tenant.project.id, clusterId: id, changed }))

  await t.test('Plugin disabling and entry checks are shared across replicas', () => pluginChecks({ url: a.url, admin, other }))

  await t.test('Rollout workers hand off approval and honor remote pauses', () => rolloutChecks({ url: a.url, admin, other }))

  await t.test('Policy and MFA changes propagate without sticky sessions', async () => {
    const username = 'ha-reader'
    const role = { name: 'storage-observer', display_name: 'Read claims' }
    const custom = await admin('admin/roles', 'POST', role)
    const permissions = 'admin/roles/' + custom.id + '/permissions'
    const password = 'Read1!' + randomUUID()
    await admin('admin/users', 'POST', {
      username, roles: role.name, email: username + '@example.org', password, confirmPassword: password,
    })
    const user = await login(b, username, password)
    const local = client(a.url, user.token, id)
    const remote = client(b.url, user.token, id)
    await local(report, 'GET', undefined, 403)
    await remote('settings/security', 'PUT', {}, 403)
    await admin('admin/access-grants', 'POST', { user_id: user.user.id, cluster_id: id, namespace: 'default' })
    const api = fixtures[0]
    const group = 'snapshot.storage.k8s.io'
    await register(api, group, 'v1', 'VolumeSnapshot', 'volumesnapshots')
    await register(api, group, 'v1', 'VolumeSnapshotClass', 'volumesnapshotclasses', 'Cluster')
    await seedStorage(api)
    const path = 'storage/claims/default/db'
    await remote(path, 'GET', undefined, 403)
    await admin(permissions, 'PUT', { permissions: ['read:claimdiagnosis'] })
    assert.equal((await remote(path)).name, 'db')
    await other(permissions, 'PUT', { permissions: [] })
    await local(path, 'GET', undefined, 403)
    const { secret } = await local('auth/mfa/setup', 'POST', {})
    await remote('auth/mfa/enable', 'POST', { code: authenticator(secret) })
    assert((await local('profile')).totp_enabled)
    const { mfa_token } = await login(a, username, password)
    assert(mfa_token)
    const verify = { mfa_token, code: authenticator(secret) }
    const session = await client(b.url)('auth/mfa/verify', 'POST', verify)
    await client(a.url)('auth/mfa/verify', 'POST', verify, 401)
    await client(a.url, session.token)('auth/logout', 'POST', {})
    await client(b.url, session.token)('profile', 'GET', undefined, 401)
  })

  await t.test('A single confirmation can be used on either replica exactly once', async () => {
    const path = 'storage/claims/default/db'
    const local = client(a.url, token, id)
    const remote = client(b.url, token, id)
    const submit = path + '/snapshots'
    const { ticket } = await local(submit + '/_preview', 'POST', draft(await local(path), 'replicated'))
    assert((await remote(submit, 'POST', { ticket })).submitted)
    await local(submit, 'POST', { ticket }, 409)
    const next = await remote(submit + '/_preview', 'POST', draft(await remote(path), 'race'))
    const statuses = await Promise.all([a, b].map(async r => {
      const res = await fetch(r.url + '/api/v1/' + submit + '?clusterId=' + id, {
        method: 'POST', headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + token },
        body: JSON.stringify({ ticket: next.ticket }),
      })
      await res.body?.cancel()
      return res.status
    }))
    assert.deepEqual(statuses.sort(), [200, 409])
    assert.equal((await fixtures[0]('/apis/snapshot.storage.k8s.io/v1/namespaces/default/volumesnapshots')).items.length, 2)
  })
  await t.test('Configuration drift fails startup and audit delivery is deduplicated', async () => {
    await startReplica({ drift: true })
    assert.equal((await other(report)).replicas.length, 2)
    for (let i = 0; i < 100 && !events.some(e => e.event.resource === 'storage'); i++) await delay(100)
    assert(events.some(e => e.event.resource === 'storage'))
    assert(events.every(e => e.matchesKey))
    assert.equal(new Set(events.map(e => e.event.eventId)).size, events.length)
  })

  await t.test('Narrow-screen administration shows live replicas and prevents local writes', async () => {
    const browser = await chromium.launch({ executablePath: process.env.CILIKUBE_TEST_CHROMIUM || undefined })
    try {
      const { errors, page } = await createConsolePage(browser, a.url)
      await signIn(page, 'admin', changed)
      await page.setViewportSize({ width: 320, height: 760 })
      await page.goto('/admin/settings')
      await page.getByText('2 replicas seen in the last 25 seconds').waitFor()
      await page.getByText('Configuration matches').waitFor()
      await page.getByText('Current instance').waitFor()
      await page.getByText(/Active leases and schedule windows/).click()
      for (const name of ['Save AI', 'Save Prometheus', 'Save OAuth', 'Save security', 'Save preferences']) {
        assert(await page.getByRole('button', { name, exact: true }).isDisabled())
      }
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
      assert.deepEqual(errors, [])
    } finally {
      await browser.close()
    }
  })
  await t.test('Both replicas fail closed during database loss and recover', async () => {
    const control = sql => pg('psql', '-X', '-v', 'ON_ERROR_STOP=1', '-d', 'template1', '-c', sql)
    const probe = async (r, path, expected) => {
      const res = await fetch(r.url + path, { signal: AbortSignal.timeout(10_000) })
      await res.body?.cancel()
      assert.equal(res.status, expected)
    }
    try {
      control('ALTER DATABASE postgres WITH ALLOW_CONNECTIONS false')
      control("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname='postgres'")
      await Promise.all([a, b].map(async r => {
        await probe(r, '/ready', 503)
        await probe(r, '/live', 200)
        await client(r.url, token)('clusters', 'GET', undefined, 503)
      }))
    } finally {
      control('ALTER DATABASE postgres WITH ALLOW_CONNECTIONS true')
    }
    for (let i = 0; i < 60; i++) {
      try {
        await Promise.all([a, b].map(r => probe(r, '/ready', 200)))
        break
      } catch {
        await delay(200)
      }
    }
    assert.equal(await admin('clusters/active'), id)
    assert.equal(await other('clusters/active'), id)
  })
  await t.test('A surviving process and a replacement can use existing data', async () => {
    await a.crash()
    assert.equal(await other('clusters/active'), id)
    const c = await startReplica()
    assert.equal(await client(c.url, token)('clusters/active'), id)
    await c.stop()
  })
  await t.test('Restore the platform database, revoke stale access and verify two cold starts', async () => {
    await restoreDatabase({ pg, startReplica, source: b, token, changed, clusterId: id, projectId: tenant.project.id, api: fixtures[0] })
  })
})
