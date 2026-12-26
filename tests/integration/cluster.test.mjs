import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { readFile } from 'node:fs/promises'
import { test } from 'node:test'
import { chromium } from 'playwright-core'
import { checkAccessibility, checkListThemes } from './accessibility.mjs'
import { roleChangeChecks } from './role-changes.mjs'
import { consoleThemeChecks } from './console-themes.mjs'
import { operationsChecks, operationsSettings, receiverChecks, snapshotControllerChecks } from './operations.mjs'
import { crossClusterChecks } from './scopes.mjs'
import { investigateAlert } from './incident.mjs'
import { drillDialog, volumeChecks } from './recovery.mjs'
import { authenticator, client, createConsolePage, signIn } from './testClient.mjs'
import { rolloutBrowser, rolloutChecks } from './rollouts.mjs'
import { pluginBrowser, pluginChecks } from './plugins.mjs'
import { oidcBrowser, oidcChecks } from './oidc.mjs'
import { projectBrowser, projectChecks } from './projects.mjs'
import { startSandbox } from './envtest.mjs'

const workloads = 'namespaces/default/deployments'
const api = workloads + '/api'
const worker = workloads + '/worker'
const marker = 'private-test-value'
const password = () => 'Test1!' + randomUUID()

function deployment(name, tag) {
  const labels = { app: name }
  return {
    apiVersion: 'apps/v1', kind: 'Deployment', metadata: { name, namespace: 'default', labels },
    spec: {
      replicas: 2, selector: { matchLabels: labels },
      template: { metadata: { labels }, spec: {
        containers: [{ name: 'app', image: 'example.org/test:' + tag, env: [{ name: 'TOKEN', value: marker }] }],
      } },
    },
  }
}

const imageOf = item => item.spec.template.spec.containers[0].image

async function changeInitialPassword(url, changed) {
  const browser = await chromium.launch({ executablePath: process.env.CILIKUBE_TEST_CHROMIUM || undefined })
  try {
    const { page, errors } = await createConsolePage(browser, url)
    const initial = '12345678'
    const calls = []
    page.on('response', response => {
      const path = new URL(response.url()).pathname
      if (path.startsWith('/api/v1/auth/') && response.request().method() === 'POST') calls.push([path, response.status()])
    })
    await page.addInitScript(() => sessionStorage.setItem('cilikube_pending_old_pw', 'old-client-value'))
    await signIn(page, 'admin', initial)
    const current = page.locator('input[autocomplete="current-password"]')
    const next = page.locator('input[autocomplete="new-password"]')
    await next.nth(1).waitFor()
    assert.equal(await current.inputValue(), '')
    assert.equal(await page.evaluate(() => sessionStorage.getItem('cilikube_pending_old_pw')), null)
    await current.fill(initial)
    await next.first().fill(changed)
    await next.nth(1).fill(changed + 'wrong')
    await page.locator('button[type=submit]').click()
    await page.getByText('New passwords do not match', { exact: true }).waitFor()
    assert.equal(calls.length, 1)
    await next.nth(1).fill(changed)
    const relogin = page.waitForResponse(r => new URL(r.url()).pathname === '/api/v1/auth/login')
    await page.locator('button[type=submit]').click()
    await relogin
    assert.deepEqual(calls, [
      ['/api/v1/auth/login', 200], ['/api/v1/auth/change-password', 200], ['/api/v1/auth/login', 200],
    ])
    await page.waitForFunction(() => !JSON.parse(localStorage.getItem('cilikube_user') || '{}').must_change_password &&
      localStorage.getItem('cilikube_token') && !document.querySelector('input[autocomplete="new-password"]'))
    const result = await page.evaluate(value => ({
      saved: JSON.stringify([sessionStorage, localStorage]).includes(value),
      token: localStorage.getItem('cilikube_token'),
    }), changed)
    assert(!result.saved && result.token)
    assert.deepEqual(errors, [])
    return result.token
  } finally {
    await browser.close()
  }
}

async function accountSecurity(url, { admin, login, a }) {
  const username = 'account-check'
  const initial = password()
  const changed = password()
  await admin('admin/users', 'POST', {
    username, email: username + '@example.org', roles: 'viewer', password: initial, confirmPassword: initial,
  })
  const { token, user } = await login(username, initial)
  const other = client(url, token)
  await admin('admin/access-grants', 'POST', { user_id: user.id, cluster_id: a, namespace: 'default' })
  await other('auth/admin/users/' + user.id + '/reset-mfa', 'POST', {}, 403)
  const browser = await chromium.launch({ executablePath: process.env.CILIKUBE_TEST_CHROMIUM || undefined })
  try {
    const { context, page, errors } = await createConsolePage(browser, url)
    const button = name => page.getByRole('button', { name, exact: true })
    const code = page.locator('input[autocomplete="one-time-code"]')
    const current = page.locator('input[autocomplete="current-password"]')
    const next = page.locator('input[autocomplete="new-password"]')
    const response = path => page.waitForResponse(r => new URL(r.url()).pathname === '/api/v1/' + path)
    const checkStorage = async values => {
      assert(await page.evaluate(items => {
        const state = JSON.stringify([localStorage, sessionStorage])
        return items.every(item => !state.includes(item))
      }, values))
    }
    await signIn(page, username, initial)
    await page.goto('/profile')
    await page.getByText('No passkeys yet.', { exact: true }).waitFor()
    await page.setViewportSize({ width: 320, height: 740 })
    await button('Set up authenticator').click()
    await code.waitFor()
    await button('Cancel').click()
    assert.equal(await code.count(), 0)
    const enrollment = response('auth/mfa/setup')
    await button('Set up authenticator').click()
    const setup = await enrollment
    assert.equal(setup.headers()['cache-control'], 'no-store')
    const { secret, url: uri } = (await setup.json()).data
    assert(secret && new URL(uri).searchParams.get('secret') === secret)
    await page.locator('svg').filter({ hasText: 'Scan this QR code' }).waitFor()
    assert(!(await page.locator('body').innerText()).includes(secret))
    await page.locator('summary').filter({ hasText: 'Show the setup key' }).click()
    assert((await page.locator('details code').innerText()) === secret)
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    assert(!(await other('profile')).totp_enabled)
    await other('auth/mfa/enable', 'POST', { code: authenticator(secret) }, 400)
    await code.fill('123')
    assert(await button('Verify and enable').isDisabled())
    const valid = new Set([-2, -1, 0, 1, 2].map(i => authenticator(secret, i)))
    const invalid = ['000000', '000001', '000002', '000003', '000004', '000005'].find(c => !valid.has(c))
    await code.fill(invalid)
    await code.press('Enter')
    await page.getByText(/^Invalid code/).waitFor()
    await code.fill(authenticator(secret))
    await code.press('Enter')
    await button('Turn off two-step verification').waitFor()
    assert.equal(await code.count(), 0)
    assert(!(await page.content()).includes(secret))
    assert((await other('profile')).totp_enabled)
    await other('auth/mfa/setup', 'POST', {}, 400)
    await checkStorage([secret, initial])

    const tab = await context.newPage()
    await tab.goto('/profile')
    await tab.getByRole('button', { name: 'Turn off two-step verification' }).waitFor()
    await current.fill(initial)
    await next.first().fill(changed)
    await next.last().fill(changed)
    await next.last().press('Enter')
    await Promise.all([page.waitForURL('**/login'), tab.waitForURL('**/login')])
    await page.getByText('Password updated. Sign in with your new password.').waitFor()
    assert(await tab.evaluate(() => !localStorage.getItem('cilikube_token') && !localStorage.getItem('cilikube_user')))
    await tab.close()
    await other('profile', 'GET', undefined, 401)
    await client(url)('auth/login', 'POST', { username, password: initial }, 401)
    await checkStorage([secret, initial, changed])

    const challenge = async () => {
      await page.locator('input[autocomplete="username"]').fill(username)
      await current.fill(changed)
      const start = response('auth/login')
      await current.press('Enter')
      const data = (await (await start).json()).data
      assert(data.mfa_required && data.mfa_token && !data.token)
      await code.waitFor()
      assert.equal(await current.count(), 0)
      assert.equal(await page.locator('button[type=submit]').count(), 1)
      assert(await page.evaluate(() => !localStorage.getItem('cilikube_token')))
      await checkStorage([secret, changed, data.mfa_token])
      return data.mfa_token
    }
    await challenge()
    await button('Back to password sign-in').click()
    assert((await current.inputValue()) === '')
    const used = await challenge()
    await code.fill(invalid)
    await code.press('Enter')
    await page.getByText(/^Verification did not finish/).waitFor()
    assert((await current.inputValue()) === '')
    const verify = mfa_token => client(url)('auth/mfa/verify', 'POST', { mfa_token, code: authenticator(secret) }, 401)
    await verify(used)
    const successful = await challenge()
    const finished = response('auth/mfa/verify')
    await code.fill(authenticator(secret))
    await code.press('Enter')
    assert.equal((await finished).status(), 200)
    await page.waitForURL('**/ai')
    await verify(successful)
    await page.goto('/profile')
    await button('Turn off two-step verification').click()
    await code.fill(authenticator(secret))
    await button('Confirm and turn off').click()
    await button('Set up authenticator').waitFor()
    assert((await login(username, changed)).token)
    const logs = await admin('audit/logs?user_id=' + user.id + '&page_size=100')
    for (const value of [initial, changed, secret, used, successful, 'sess_', 'request_body']) {
      assert(!JSON.stringify(logs).includes(value))
    }
    assert.equal(logs.logs.filter(row => row.action === 'login').length, 4)
    assert.deepEqual(errors, [])
  } finally {
    await browser.close()
  }
}

async function passkeySignIn(url, { admin, login, a }) {
  const username = 'passkey-check'
  const initial = password()
  await admin('admin/users', 'POST', {
    username, email: username + '@example.org', roles: 'editor', password: initial, confirmPassword: initial,
  })
  const { user, token } = await login(username, initial)
  await admin('admin/access-grants', 'POST', { user_id: user.id, cluster_id: a, namespace: 'default' })
  const browser = await chromium.launch({ executablePath: process.env.CILIKUBE_TEST_CHROMIUM || undefined })
  try {
    // WebAuthn relying-party IDs are domain names. Use the same private
    // loopback server under localhost for this test only.
    const { page, context, errors } = await createConsolePage(browser, url.replace('127.0.0.1', 'localhost'))
    const cdp = await context.newCDPSession(page)
    await cdp.send('WebAuthn.enable')
    await cdp.send('WebAuthn.addVirtualAuthenticator', { options: {
      protocol: 'ctap2', transport: 'internal', hasResidentKey: true,
      hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true,
    } })
    const button = name => page.getByRole('button', { name, exact: true })
    const submit = async (name, path) => {
      const [result] = await Promise.all([
        page.waitForResponse(r => new URL(r.url()).pathname === '/api/v1/auth/passkey/' + path),
        button(name).click(),
      ])
      assert.equal(result.status(), 200, path)
      assert.equal(result.headers()['cache-control'], 'no-store')
    }
    await signIn(page, username, initial)
    await page.goto('/profile')
    await page.getByText('No passkeys yet.', { exact: true }).waitFor()
    await submit('Register a passkey', 'register/finish')
    await button('Remove').waitFor()
    const registered = await client(url, token)('auth/passkeys')
    assert.equal(registered.length, 1)
    assert.deepEqual(Object.keys(registered[0]).sort(), ['created_at', 'id'])
    await admin('auth/passkeys/' + registered[0].id, 'DELETE', undefined, 404)
    await button(username).click()
    await page.getByRole('menuitem', { name: 'Sign out', exact: true }).click()
    await page.waitForURL('**/login')
    await client(url, token)('profile', 'GET', undefined, 401)
    await submit('Sign in with a passkey', 'login/finish')
    await page.waitForURL('**/ai')
    await page.goto('/profile')
    await button(username).waitFor()
    await button('Remove').click()
    await button('Cancel').click()
    assert.equal(await button('Confirm removal').count(), 0)
    await button('Remove').click()
    await button('Confirm removal').click()
    await page.getByText('No passkeys yet.', { exact: true }).waitFor()
    const logs = await admin('audit/logs?user_id=' + user.id + '&page_size=100')
    assert(logs.logs.some(row => row.action === 'login' && row.details.method === 'passkey'))
    assert(logs.logs.every(row => !('query' in row.details) && !('request_body' in row.details)))
    // A temporary API failure still clears local state and warns the operator.
    await page.route('**/auth/logout', route => route.fulfill({ status: 503, json: { code: 503 } }))
    await button(username).click()
    await page.getByRole('menuitem', { name: 'Sign out', exact: true }).click()
    await page.waitForURL('**/login')
    await page.getByText(/^Signed out of this browser/).waitFor()
    assert(await page.evaluate(() => !localStorage.getItem('cilikube_token') && !localStorage.getItem('cilikube_user')))
    assert.deepEqual(errors, [])
  } finally {
    await browser.close()
  }
}

async function provision(url, clusters) {
  const auth = client(url)
  const login = (username, value) => auth('auth/login', 'POST', { username, password: value })
  // This is a new SQLite database in a private temporary directory.
  const changed = password()
  const token = await changeInitialPassword(url, changed)
  const admin = client(url, token)
  assert.equal((await admin('clusters')).length, 0)
  const events = await admin('audit/logs?page_size=100')
  assert(events.logs.some(row => row.path === '/api/v1/auth/change-password'))
  assert(events.logs.every(row => !('request_body' in row.details) && !('query' in row.details)))
  assert(!JSON.stringify(events).includes(changed))
  assert(!JSON.stringify(events).includes('"session_id"'))
  assert(!JSON.stringify(events).includes('sess_'))
  assert.equal(events.logs.filter(row => row.action === 'login').length, 2)
  assert(events.logs.some(row => row.action === 'session_created' && !row.resource_id))
  const times = new URLSearchParams({
    start_time: new Date(Date.now() - 60_000).toISOString(), end_time: new Date(Date.now() + 1000).toISOString(),
  })
  const report = await admin('audit/report?' + times)
  assert(report.events.length > 0)
  assert.equal(report.login_attempts, 2)
  assert(!JSON.stringify(report).includes('sess_'))
  assert(!JSON.stringify(report).includes(changed))
  assert(!JSON.stringify(report).includes('request_body'))
  assert(!JSON.stringify(await admin('profile/activity')).includes(changed))
  const a = (await admin('clusters', 'POST', clusters[0])).id
  const b = (await admin('clusters', 'POST', clusters[1])).id
  assert(a && b && a !== b)
  const primary = client(url, token, a)
  const secondary = client(url, token, b)
  const spec = deployment('api', 'v2')
  const preview = await primary(workloads + '/_preview', 'POST', spec)
  assert(preview.dryRun && preview.changes.some(c => c.field.endsWith('imagePullPolicy')))
  assert(!JSON.stringify(preview).includes(marker))
  await primary(api, 'GET', undefined, 404)
  const live = await primary(workloads, 'POST', spec)
  await primary(workloads, 'POST', deployment('worker', 'v2'))
  await secondary(workloads, 'POST', deployment('api', 'other'))
  await primary('namespaces/default/services', 'POST', {
    apiVersion: 'v1', kind: 'Service', metadata: { name: 'api', namespace: 'default' },
    spec: { selector: { app: 'api' }, ports: [{ port: 80, targetPort: 8080 }] },
  })
  // envtest has no deployment controller. Supply a retained revision owned by the live UID.
  await primary('namespaces/default/replicasets', 'POST', {
    apiVersion: 'apps/v1', kind: 'ReplicaSet',
    metadata: {
      namespace: 'default', name: 'api-old', labels: spec.metadata.labels,
      annotations: { 'deployment.kubernetes.io/revision': '1' },
      ownerReferences: [{ kind: 'Deployment', apiVersion: 'apps/v1', name: 'api', uid: live.metadata.uid, controller: true }],
    },
    spec: { replicas: 0, selector: spec.spec.selector, template: deployment('api', 'v1').spec.template },
  })
  await admin('clusters/active', 'POST', { id: b })
  assert.equal(await admin('clusters/active'), b)
  assert.equal(imageOf(await primary(api)), 'example.org/test:v2')
  assert.equal(imageOf(await secondary(api)), 'example.org/test:other')
  return { login, admin, primary, secondary, a, b, changed }
}

async function grant(url, session, username, role, namespace) {
  const { admin, login, a, b } = session
  const value = password()
  await admin('admin/users', 'POST', {
    username, email: username + '@example.org', roles: role, password: value, confirmPassword: value,
  })
  const { user, token } = await login(username, value)
  await admin('admin/access-grants', 'POST', { user_id: user.id, cluster_id: a, namespace })
  return { user, allowed: client(url, token, a), other: client(url, token, b) }
}

async function restricted(url, session) {
  const { a, b, primary } = session
  // Use a real object with the same name outside the allowed namespace.
  const hidden = deployment('api', 'off-limits')
  hidden.metadata.namespace = 'kube-system'
  const hiddenObject = await primary('namespaces/kube-system/deployments', 'POST', hidden)
  const backup = await primary('backups', 'POST', { namespace: 'kube-system' })
  const request = await primary('backups/' + backup.id + '/restore', 'POST', {})
  for (const role of ['viewer', 'editor']) {
    const { user, allowed, other } = await grant(url, session, role, role, 'default')
    assert.deepEqual((await allowed('clusters')).map(c => c.id), [a])
    await allowed('clusters/active', 'GET', undefined, 404)
    await allowed('clusters/active', 'POST', { id: b }, 403)
    assert.deepEqual((await allowed('clusters/fleet-summary')).clusters.map(c => c.id), [a])
    assert.deepEqual((await allowed('namespaces')).items.map(ns => ns.metadata.name), ['default'])
    for (const endpoint of ['deployments', 'deployments?view=page&limit=20', 'deployments?view=names&limit=20&nameContains=api']) {
      const list = await allowed(endpoint)
      assert.equal(list.metadata.remainingItemCount, undefined)
      assert.equal(list.items.length, endpoint.includes('nameContains') ? 1 : 2)
      assert(list.items.every(row => row.metadata.namespace === 'default'))
      if (endpoint.includes('view=names')) assert.deepEqual(list.items, [{ metadata: { name: 'api', namespace: 'default' } }])
    }
    for (const endpoint of ['clusters/fleet-summary', 'helm/releases?namespace=default', 'deployments?view=names&limit=10']) {
      await other(endpoint, 'GET', undefined, 403)
    }
    for (const endpoint of ['audit/logs', 'audit/report', 'audit/metrics', 'audit/geo',
      'helm/releases?namespace=kube-system', 'helm/releases/kube-system/example',
      'prometheus/query?query=up', 'summary/resources', 'topology', 'timeline', 'ai/mcp']) {
      await allowed(endpoint, 'GET', undefined, 403)
    }
    for (const endpoint of ['ai/chat', 'ai/mcp']) await allowed(endpoint, 'POST', {}, 403)
    assert(!(await allowed('backups')).some(row => row.id === backup.id))
    assert.deepEqual(await allowed('approvals?id=' + request.id), [])
    await allowed('backups/' + backup.id, 'GET', undefined, 404)
    if (role === 'editor') {
      await allowed('backups/' + backup.id + '/restore', 'POST', {}, 404)
      await allowed('backups', 'POST', { namespace: 'kube-system' }, 403)
    }
    const live = await allowed(api)
    const match = 'deployments?view=page&limit=20&matchUID='
    const favorites = await allowed(match + [hiddenObject.metadata.uid, live.metadata.uid].join(','))
    assert.deepEqual(favorites.items.map(item => item.metadata.uid), [live.metadata.uid])
    assert.equal(favorites.metadata.remainingItemCount, undefined)
    assert.deepEqual((await allowed(match + hiddenObject.metadata.uid)).items, [])
    await other(match + live.metadata.uid, 'GET', undefined, 403)
    await allowed(match + 'invalid/uid', 'GET', undefined, 400)
    await allowed(api + '/_preview', 'PUT', live, role === 'viewer' ? 403 : 200)
    await other(api, 'GET', undefined, 403)
    await other(api + '/_preview', 'PUT', live, 403)
    await allowed('namespaces/kube-system/deployments/api', 'GET', undefined, 403)
    await allowed('monitoring/inspection?namespace=default', 'GET', undefined, 403)
    for (const path of ['monitoring/efficiency', 'gitops/applications']) {
      await allowed(path, 'GET', undefined, 403)
      await other(path + '?namespace=default', 'GET', undefined, 403)
      assert.equal((await allowed(path + '?namespace=default')).namespace, 'default')
    }
    const network = await allowed('topology/service?namespace=default&service=api')
    assert.equal(network.sources.hubble, 'forbidden')
    assert.equal(network.flows.length, 0)

    const window = new URLSearchParams({
      start_time: new Date(Date.now() - 60_000).toISOString(), end_time: new Date(Date.now() + 1000).toISOString(),
      user_id: user.id, action: 'api_request',
    })
    const attempts = await session.admin('audit/logs?page_size=100&' + window)
    const denied = attempts.logs.filter(row => row.status_code === 403).length
    assert(denied >= 4 && attempts.total === attempts.logs.length)
    const report = await session.admin('audit/report?summary_only=true&' + window)
    assert.equal(report.permission_denials, denied)
    const refused = await session.admin('audit/logs?page_size=100&denials_only=true&' + window)
    assert.equal(refused.total, denied)
    assert(refused.logs.every(row => row.status_code === 403))
    assert.equal(report.action_summary.api_request, attempts.total)
    assert.deepEqual(report.events, [])
  }
}

async function restore(url, session) {
  const { primary, secondary, admin, a } = session
  const namespace = 'recovery'
  const maps = 'namespaces/' + namespace + '/configmaps'
  const secrets = 'namespaces/' + namespace + '/secrets'
  const encoded = Buffer.from(marker).toString('base64')
  for (const cluster of [primary, secondary]) {
    await cluster('namespaces', 'POST', { apiVersion: 'v1', kind: 'Namespace', metadata: { name: namespace } })
    for (const name of ['first', 'second']) {
      await cluster(maps, 'POST', {
        apiVersion: 'v1', kind: 'ConfigMap', metadata: { name, namespace },
        data: { setting: cluster === primary ? marker : 'other' },
      })
    }
  }
  await primary(secrets, 'POST', {
    apiVersion: 'v1', kind: 'Secret', metadata: { namespace, name: 'example' }, data: { key: encoded },
  })
  await primary(secrets, 'POST', {
    apiVersion: 'v1', kind: 'Secret', type: 'kubernetes.io/service-account-token',
    metadata: { namespace, name: 'automatic', annotations: { 'kubernetes.io/service-account.name': 'default' } },
  })
  const { allowed } = await grant(url, session, 'recovery-user', 'editor', namespace)
  const plain = await allowed('backups', 'POST', { namespace })
  assert.equal(plain.include_secrets, false)
  assert.equal(plain.resource_count, 2)
  assert(!(await allowed('backups/' + plain.id)).manifest.includes('kind: Secret'))
  const options = { namespace, include_secrets: true }
  await allowed('backups', 'POST', options, 403)
  const sensitive = await primary('backups', 'POST', options)
  const path = 'backups/' + sensitive.id
  assert.equal(sensitive.manifest, undefined)
  assert.equal(sensitive.resource_count, 3)
  await allowed(path, 'GET', undefined, 403)
  await allowed(path + '?preview=true', 'GET', undefined, 403)
  await allowed(path + '/restore', 'POST', {}, 403)
  await secondary(path + '/restore', 'POST', {}, 409)
  const preview = await primary(path + '?preview=true')
  const checkRedacted = data => {
    assert(!JSON.stringify(data).includes(marker))
    assert(!JSON.stringify(data).includes(encoded))
  }
  checkRedacted(preview)
  assert.deepEqual(preview.map(row => row.kind), ['ConfigMap', 'ConfigMap', 'Secret'])
  assert.equal(preview[2].name, 'example')
  const first = maps + '/' + preview[0].name
  const second = maps + '/' + preview[1].name
  const secret = secrets + '/example'
  const approval = await primary(path + '/restore', 'POST', {})
  const decision = 'approvals/' + approval.id + '/decision'
  const progress = async () => (await admin('approvals?id=' + approval.id))[0]
  assert.equal(approval.cluster_id, a)
  assert.deepEqual(approval.results, preview)
  await allowed(decision, 'POST', { status: 'approved' }, 403)
  await secondary(decision, 'POST', { status: 'approved' }, 409)
  assert.equal((await progress()).status, 'pending')

  // Recreate the first object. A field owned by another manager on the
  // second must stop the non-forced Apply before the Secret is restored.
  await primary(first, 'DELETE')
  await primary(secret, 'DELETE')
  const update = async (resource, value) => {
    const live = await primary(resource)
    live.data.setting = value
    await primary(resource, 'PUT', live)
  }
  await update(second, 'edited')
  await admin(decision, 'POST', { status: 'approved' }, 409)
  const failed = await progress()
  checkRedacted(failed)
  assert.equal(failed.status, 'failed')
  assert.deepEqual(failed.results.map(row => row.status), ['succeeded', 'failed', 'pending'])
  assert.equal(failed.results[1].reason, 'Conflict')
  assert.equal((await primary(first)).data.setting, marker)
  assert.equal((await primary(second)).data.setting, 'edited')
  await primary(secret, 'GET', undefined, 404)
  await admin(decision, 'POST', { status: 'approved' }, 409)

  // Change the already successful object, resolve the conflict on the
  // disposable second object and explicitly resume the failed approval.
  await update(first, 'keep-me')
  await primary(second, 'DELETE')
  await admin(decision, 'POST', { status: 'retry' })
  await admin(decision, 'POST', { status: 'retry' }, 409)
  const finished = await progress()
  checkRedacted(finished)
  assert.equal(finished.status, 'approved')
  assert.deepEqual(finished.results.map(row => row.status), ['succeeded', 'succeeded', 'succeeded'])
  assert.equal((await primary(first)).data.setting, 'keep-me')
  assert.equal((await primary(second)).data.setting, marker)
  assert.equal((await primary(secret)).data.key, encoded)
  for (const resource of [first, second]) assert.equal((await secondary(resource)).data.setting, 'other')
  await secondary(secret, 'GET', undefined, 404)
  const audit = await admin('audit/logs?approval_id=' + approval.id + '&cluster_id=' + a + '&namespace=' + namespace)
  checkRedacted(audit)
  assert.equal(audit.total, 5)
  assert.deepEqual(audit.logs.map(row => [row.details.decision, row.status_code]), [
    ['retry', 409], ['retry', 200], ['approved', 409], ['approved', 409], [undefined, 200],
  ])
}

// The Pod and investigation are real. Only the log socket needs a fixture
// because envtest has no worker or kubelet.
// Retain only these options, never the authenticated WebSocket URL.
async function checkInvestigationLogs(page, clusterId, pod) {
  const { name, uid } = pod.metadata
  const path = '/namespaces/default/pods/' + name
  await page.goto('/pods/default/' + name + '?targetCluster=' + clusterId)
  await page.getByRole('link', { name: 'Investigate with AI', exact: true }).click()
  const report = page.getByRole('region', { name: 'Investigation evidence' })
  await report.getByText('Container logs', { exact: true }).waitFor()
  assert.equal(await report.getByRole('listitem').count(), 3)
  assert.equal(await report.getByRole('link', { name: /rollback/i }).count(), 0)
  assert(!(await report.innerText()).includes(marker))
  const streams = []
  await page.routeWebSocket('**/api/v1' + path + '/logs?*', socket => {
    const params = new URL(socket.url()).searchParams
    const fields = ['clusterId', 'uid', 'container', 'previous', 'follow', 'tailLines', 'sinceSeconds']
    streams.push(Object.fromEntries(fields.map(key => [key, params.get(key)])))
    socket.send('fixture sample ' + (params.get('sinceSeconds') || 'all'))
    socket.close({ code: 1000 })
  })
  await page.setViewportSize({ width: 320, height: 844 })
  const params = new URLSearchParams({ targetCluster: clusterId, evidenceUid: uid, console: 'logs', logContainer: 'worker', previous: '1' })
  await page.goto('/pods/default/' + name + '?' + params)
  const dialog = page.getByRole('dialog')
  await dialog.getByText(/fixture sample 1800/).waitFor()
  const time = dialog.getByLabel('All times')
  assert.equal(await time.inputValue(), '1800')
  assert.deepEqual(streams.at(-1), {
    clusterId, uid, container: 'worker', previous: 'true', follow: 'false', tailLines: '80', sinceSeconds: '1800',
  })
  for (const seconds of [300, 900, 1800, 3600, 21600, 86400, 0]) {
    await time.selectOption(String(seconds))
    await dialog.getByText(new RegExp('fixture sample ' + (seconds || 'all') + '$')).waitFor()
    assert.equal(streams.at(-1).sinceSeconds, seconds ? String(seconds) : null)
  }
  assert(await dialog.getByRole('button').evaluateAll(buttons => buttons.every(button => {
    const rect = button.getBoundingClientRect()
    return rect.left >= 0 && rect.right <= window.innerWidth
  })))
  const count = streams.length
  for (const container of ['missing', '']) {
    params.set('logContainer', container)
    await page.goto('/pods/default/' + name + '?' + params)
    await dialog.getByRole('alert').filter({ hasText: 'sampled container is unavailable' }).waitFor()
    assert.equal(streams.length, count)
  }
}

async function investigateWorkload(url, session) {
  const { a, b, primary, secondary, admin, changed } = session
  const before = await primary(api)
  const target = { kind: 'Deployment', namespace: 'default', name: 'api', uid: before.metadata.uid }
  const request = { messages: [{ role: 'user', content: 'Inspect this workload' }], namespace: 'default', investigate: target }
  await admin('ai/chat', 'POST', request, 400)
  await primary('ai/chat', 'POST', { ...request, namespace: 'kube-system' }, 400)
  await primary('namespaces/default/serviceaccounts', 'POST', {
    apiVersion: 'v1', kind: 'ServiceAccount', metadata: { name: 'log-test', namespace: 'default' },
  })
  const pod = await primary('namespaces/default/pods', 'POST', {
    apiVersion: 'v1', kind: 'Pod', metadata: { name: 'api-sample', namespace: 'default' },
    spec: {
      serviceAccountName: 'log-test', automountServiceAccountToken: false,
      containers: [
        { name: 'app', image: 'example.org/sample:1', env: [{ name: 'TOKEN', value: marker }] },
        { name: 'worker', image: 'example.org/sample:2' },
      ],
    },
  })
  const browser = await chromium.launch({ executablePath: process.env.CILIKUBE_TEST_CHROMIUM || undefined })
  try {
    const { page, errors } = await createConsolePage(browser, url)
    await page.addInitScript(origin => {
      if (location.origin === origin) localStorage.setItem('cilikube_ai_sessions_v1', JSON.stringify([
        { id: 'legacy', title: 'unowned-history', messages: [{ role: 'user', content: 'unowned-history' }] },
      ]))
    }, url)
    await signIn(page, 'admin', changed)
    const calls = []
    const mutations = []
    page.on('request', req => {
      const path = new URL(req.url())
      if (path.pathname === '/api/v1/ai/chat') {
        calls.push({ clusterId: path.searchParams.get('clusterId'), body: req.postDataJSON() })
      } else if (path.pathname.startsWith('/api/v1/') && !['GET', 'HEAD'].includes(req.method())) {
        mutations.push(path.pathname)
      }
    })
    await page.goto('/deployments/default/api?targetCluster=' + a)
    const inspect = page.getByRole('link', { name: 'Investigate with AI', exact: true })
    const href = new URL(await inspect.getAttribute('href'), url)
    assert.equal(href.searchParams.get('targetCluster'), a)
    assert.equal(href.searchParams.get('uid'), target.uid)
    await inspect.click()
    const evidence = page.getByRole('region', { name: 'Investigation evidence' })
    await evidence.waitFor()
    assert.equal(calls.length, 1)
    assert.equal(calls[0].clusterId, a)
    assert.deepEqual(calls[0].body.investigate, target)
    assert.equal(calls[0].body.messages.length, 1)
    assert.equal(await evidence.getByRole('listitem').count(), 3)
    assert.match(await evidence.innerText(), /controller has not observed/i)
    const cite = page.getByRole('button', { name: /Go to evidence E1/ })
    await cite.press('Enter')
    assert(await evidence.getByRole('listitem').first().evaluate(row => row === document.activeElement))
    await evidence.locator('summary').click()
    const audit = new URL(await evidence.getByRole('link', { name: 'Related audit logs' }).getAttribute('href'), url)
    assert.equal(audit.pathname, '/audit')
    assert.deepEqual(Object.fromEntries(audit.searchParams), { cluster_id: a, namespace: 'default', object_uid: target.uid })
    assert(!(await page.locator('body').innerText()).includes('unowned-history'))
    const events = new URL(await evidence.getByRole('link', { name: /Open Warning events/ }).getAttribute('href'), url)
    assert.equal(events.searchParams.get('targetCluster'), a)
    assert.equal(events.searchParams.get('evidenceUid'), target.uid)
    assert.equal(events.searchParams.get('tab'), 'events')
    assert(!await page.evaluate(value => JSON.stringify(localStorage).includes(value), marker))
    const review = evidence.getByRole('link', { name: 'Review revisions for rollback' })
    await review.click()
    const heading = page.getByRole('heading', { name: 'Rollback draft from AI investigation' })
    await heading.waitFor()
    const choose = page.getByLabel('Select a retained revision')
    await choose.selectOption({ index: 1 })
    const preview = page.getByRole('button', { name: 'Preview rollback to #1' })
    await preview.waitFor()
    assert.deepEqual(mutations, [])
    await preview.click()
    const dialog = page.getByRole('dialog')
    await dialog.getByRole('button', { name: 'Confirm rollback' }).waitFor()
    assert(!(await dialog.innerText()).includes(marker))
    await dialog.getByRole('button', { name: 'Cancel', exact: true }).click()
    assert.deepEqual(mutations, ['/api/v1/' + api + '/_rollback/_preview'])
    assert.equal((await primary(api)).metadata.resourceVersion, before.metadata.resourceVersion)
    assert.equal(imageOf(await secondary(api)), 'example.org/test:other')

    // The same chat is hidden on another cluster. A stale version or a
    // recreated name must not restore a usable draft.
    await page.goto('/ai?targetCluster=' + b)
    await page.getByRole('heading', { name: 'What would you like to investigate?' }).waitFor()
    assert.equal(await evidence.count(), 0)
    const newer = structuredClone(before)
    newer.metadata.labels.rechecked = 'yes'
    await primary(api, 'PUT', newer)
    await page.goto('/ai?targetCluster=' + a)
    await review.click()
    await page.getByText(/The object or version has changed/).waitFor()
    assert.equal(await choose.count(), 0)
    assert.equal(await preview.count(), 0)
    events.searchParams.set('evidenceUid', 'old-uid')
    await page.goto(events.href)
    await page.getByRole('alert').filter({ hasText: 'UID differs' }).waitFor()
    href.searchParams.set('uid', 'old-uid')
    await page.goto(href.href)
    await evidence.getByText('Identity unverified').waitFor()
    assert.equal(await review.count(), 0)
    assert.equal(await evidence.locator('a[href^="/audit"]').count(), 0)
    const legacy = new URL(href)
    legacy.searchParams.delete('uid')
    await page.goto(legacy.href)
    await page.getByText(/Ordinary chat draft/).waitFor()
    assert.equal(calls.length, 2)
    href.searchParams.set('targetCluster', 'not-a-granted-cluster')
    await page.goto(href.href)
    await page.getByRole('alert').waitFor()
    assert.equal(calls.length, 2)

    // Each tour request gets exactly one question. It does not change the
    // user's tab target or post active-cluster changes.
    await page.goto('/ai?tour=1&auto=1&targetCluster=' + a)
    await page.getByText(/Fleet sample summary/).waitFor()
    assert.deepEqual(calls.slice(2).map(call => call.clusterId).sort(), [a, b].sort())
    assert(calls.slice(2).every(call => call.body.messages.length === 1))
    assert.equal(await page.evaluate(() => sessionStorage.getItem('cilikube_cluster')), a)
    await checkInvestigationLogs(page, a, pod)
    assert.deepEqual(calls.at(-1).body.investigate, { kind: 'Pod', namespace: 'default', name: 'api-sample', uid: pod.metadata.uid })
    assert(!await page.evaluate(value => JSON.stringify(localStorage).includes(value), marker))
    const explicit = new URL(href)
    explicit.searchParams.set('uid', target.uid)
    explicit.searchParams.set('targetCluster', a)
    explicit.searchParams.set('auto', '0')
    const sent = calls.length
    await page.goto(explicit.href)
    await page.getByText(/Cluster and UID pinned/).waitFor()
    assert.equal(calls.length, sent)
    const composer = page.locator('textarea.ai-ops-input')
    const draft = await composer.inputValue()
    await composer.fill(draft + '?')
    await page.getByText(/Ordinary chat draft/).waitFor()
    await composer.fill(draft)
    await composer.press('Enter')
    await evidence.waitFor()
    assert.equal(calls.length, sent + 1)
    assert.deepEqual(calls.at(-1).body.investigate, target)
    assert.deepEqual(mutations, ['/api/v1/' + api + '/_rollback/_preview'])
    const auditByObject = async uid => {
      const query = new URLSearchParams({ cluster_id: a, namespace: 'default', object_uid: uid, page_size: 100 })
      const data = await admin('audit/logs?' + query)
      return data.logs.filter(row => row.path === '/api/v1/ai/chat')
    }
    for (const [uid, count] of [[target.uid, 2], [pod.metadata.uid, 1], ['old-uid', 0]]) {
      const rows = await auditByObject(uid)
      assert.equal(rows.length, count)
      for (const row of rows) {
        assert.equal(row.method, 'POST')
        assert.equal(row.resource_id, 'read')
        assert.equal(row.details.object_uid, uid)
        const logged = JSON.stringify(row)
        for (const secret of [marker, draft, 'request_body', 'findings', 'messages', 'controller has not observed']) {
          assert(!logged.includes(secret))
        }
      }
    }
    assert.deepEqual(errors, [])
  } finally {
    await browser.close()
  }
}

async function browserChecks(url, session) {
  const { changed, a, b, primary, secondary, admin } = session
  const browser = await chromium.launch({ executablePath: process.env.CILIKUBE_TEST_CHROMIUM || undefined })
  try {
    const { context, page, errors } = await createConsolePage(browser, url)
    const button = (name, root = page) => root.getByRole('button', { name, exact: true })
    await signIn(page, 'admin', changed)

    await page.goto('/deployments/default/api?targetCluster=' + a)
    await button('Rollout history').waitFor()
    const second = await context.newPage()
    await second.goto('/deployments/default/api?tab=history&targetCluster=' + b)
    await button('Rollout history', second).waitFor()
    for (const n of [1, 2]) {
      const target = n === 1 ? a : b
      await button('Cluster', second).click()
      const response = second.waitForResponse(r => new URL(r.url()).pathname.endsWith('/clusters/active') && r.request().method() === 'POST')
      const detail = second.waitForResponse(r => {
        const endpoint = new URL(r.url())
        return endpoint.pathname === '/api/v1/' + api && endpoint.searchParams.get('clusterId') === target
      })
      await second.getByRole('option', { name: 'cluster-' + n, exact: true }).click()
      assert.equal((await response).status(), 200)
      await second.waitForURL(link => link.searchParams.get('targetCluster') === target && link.searchParams.get('tab') === 'history')
      await second.locator('.is-cluster button[title="cluster-' + n + '"]').waitFor()
      assert.equal(await second.evaluate(() => sessionStorage.getItem('cilikube_cluster')), target)
      assert.equal(await admin('clusters/active'), target)
      assert.equal(imageOf((await (await detail).json()).data), 'example.org/test:' + (n === 1 ? 'v2' : 'other'))
    }
    assert.equal(await page.evaluate(() => sessionStorage.getItem('cilikube_cluster')), a)
    assert.equal(await second.evaluate(() => sessionStorage.getItem('cilikube_cluster')), b)
    const unexpected = []
    second.on('request', r => {
      if (new URL(r.url()).pathname === '/api/v1/' + api) unexpected.push(r.method())
    })
    await second.goto('/deployments/default/api?targetCluster=unknown')
    await second.getByRole('alert').waitFor()
    assert.deepEqual(unexpected, [])
    await second.close()

    await page.goto('/deployments')
    for (const name of ['api', 'worker']) {
      await page.getByRole('checkbox', { name: 'Select default / ' + name, exact: true }).check()
    }
    await button('Batch actions · 2 / 20').click()
    const modal = page.getByRole('dialog')
    await button('Set replicas', modal).click()
    await modal.getByRole('textbox').fill('4')
    await button('Preview changes', modal).click()
    const submit = button('Apply batch', modal)
    await submit.waitFor()
    assert(await submit.isDisabled())
    const batch = new URL(await modal.locator('a[href^="/audit?batch_id="]').getAttribute('href'), url).searchParams.get('batch_id')
    assert(batch)
    const live = await primary(api)
    assert.equal(live.spec.replicas, 2)
    assert.equal((await primary(worker)).spec.replicas, 2)
    live.spec.replicas = 6
    await primary(api, 'PUT', live)
    await modal.getByRole('checkbox').check()
    await submit.click()
    await modal.getByText(/Verified writes 1 \/ 2/).waitFor()
    const download = page.waitForEvent('download')
    await button('Export JSON', modal).click()
    const report = JSON.parse(await readFile(await (await download).path(), 'utf8'))
    assert.equal(report.batchId, batch)
    assert.deepEqual(report.rows.map(row => [row.name, row.state]), [['api', 'stale'], ['worker', 'success']])
    assert(!JSON.stringify(report).includes(marker))
    const records = await admin('audit/logs?batch_id=' + batch)
    assert.equal(records.total, 4)
    assert(records.logs.every(row => row.details.cluster_id === a && row.details.namespace === 'default'))
    assert(records.logs.every(row => !('request_body' in row.details) && !('query' in row.details)))
    assert(!JSON.stringify(records).includes(marker))
    const byUID = 'audit/logs?batch_id=' + batch + '&object_uid=' + live.metadata.uid
    const trace = await admin(byUID + '&cluster_id=' + a)
    assert.equal(trace.total, 2)
    assert.equal((await admin(byUID + '&cluster_id=' + b)).total, 0)
    assert.equal(trace.logs[0].status_code, 409)
    assert.equal(trace.logs[1].details.change_stage, 'preview')
    assert.deepEqual(trace.logs[1].details.changes, [{ field: 'spec.replicas', values: ['2', '4', '4'] }])
    assert.equal((await primary(api)).spec.replicas, 6)
    assert.equal((await primary(worker)).spec.replicas, 4)

    await page.goto('/deployments/default/api?tab=history')
    await button('Preview rollback').click()
    await button('Confirm rollback', modal).waitFor()
    assert(!(await modal.innerText()).includes(marker))
    assert.equal(imageOf(await primary(api)), 'example.org/test:v2')
    // The overview can already say "Waiting for readiness" before rollback.
    // Wait for the mutating request and the status inside the history panel.
    const [rollback] = await Promise.all([
      page.waitForResponse(r => new URL(r.url()).pathname.endsWith('/_rollback') && r.request().method() === 'PUT'),
      button('Confirm rollback', modal).click(),
    ])
    assert.equal(rollback.status(), 200)
    assert.equal(new URL(rollback.url()).searchParams.get('clusterId'), a)
    await modal.waitFor({ state: 'hidden' })
    await page.getByRole('status').filter({ hasText: 'Waiting for readiness' }).waitFor()
    const after = await primary(api)
    assert.equal(imageOf(after), 'example.org/test:v1')
    assert.equal(after.spec.replicas, 6)
    assert.equal(imageOf(await secondary(api)), 'example.org/test:other')
    assert.equal((await secondary(api)).spec.replicas, 2)

    // The resource link is bound to its UID, independently of the active
    // server default. A saved batch must select just these four audit events.
    await page.getByRole('link', { name: 'Related audit logs', exact: true }).first().click()
    await page.waitForURL(link => link.pathname === '/audit' && link.searchParams.get('cluster_id') === a &&
      link.searchParams.get('object_uid') === live.metadata.uid)
    await page.getByRole('button', { name: /Written/ }).first().waitFor()
    await page.goto('/audit')
    await button('Statistics').click()
    await page.getByRole('button', { name: /View permission denials/ }).click()
    await page.waitForURL(link => link.searchParams.get('denials_only') === 'true')
    assert(await page.getByRole('checkbox', { name: 'Permission denials only' }).isChecked())
    await page.getByRole('main').locator('li > button[aria-expanded]').first().waitFor()
    assert((await page.getByRole('main').locator('li > button[aria-expanded]').allTextContents())
      .every(text => text.includes('403')))
    await page.goto('/audit?batch_id=' + batch)
    const rows = page.locator('main li > button[aria-expanded]')
    await rows.nth(3).waitFor()
    assert.equal(await rows.count(), 4)
    const previewRow = rows.filter({ hasText: 'Preview' }).first()
    await previewRow.focus()
    await page.keyboard.press('Enter')
    await page.getByText('spec.replicas', { exact: true }).waitFor()
    const summary = page.waitForResponse(r => new URL(r.url()).pathname === '/api/v1/audit/report')
    await button('Statistics').click()
    const totals = (await (await summary).json()).data
    assert.equal(totals.matched_events, 4)
    assert.deepEqual(totals.events, [])
    const exported = page.waitForEvent('download')
    await button('Export redacted page').click()
    const audit = JSON.parse(await readFile(await (await exported).path(), 'utf8'))
    assert.equal(audit.rows.length, 4)
    assert(audit.rows.every(row => row.batchId === batch && row.clusterId === a))
    for (const hidden of [marker, '127.0.0.1', 'admin', 'user_agent', 'request_body', 'Mozilla']) {
      assert(!JSON.stringify(audit).includes(hidden))
    }
    await page.locator('input[name=object_uid]').fill(live.metadata.uid)
    assert(await button('Export redacted page').isDisabled())
    const filtered = page.waitForResponse(r => {
      const target = new URL(r.url())
      return target.pathname === '/api/v1/audit/logs' && target.searchParams.get('object_uid') === live.metadata.uid &&
        target.searchParams.get('batch_id') === batch
    })
    await button('Search logs').click()
    await page.waitForURL(link => link.searchParams.get('object_uid') === live.metadata.uid &&
      link.searchParams.get('batch_id') === batch)
    assert.equal((await (await filtered).json()).data.total, 2)
    await page.getByText('Page 1 / 1 · 2 total', { exact: true }).waitFor()
    assert.equal(await rows.count(), 2)

    await page.setViewportSize({ width: 390, height: 844 })
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    await page.getByRole('button', { name: /^Filters/ }).click()
    await page.locator('input[name=batch_id]').fill('invalid')
    assert(await button('Search logs').isDisabled())
    assert(await button('Export redacted page').isDisabled())
    for (const [route, heading] of [
      ['/inspection', 'Upgrade checks'], ['/gitops', 'GitOps apps'], ['/efficiency', 'Usage & costs'],
      ['/topology/service/default/api', 'Service diagnostics'],
    ]) {
      await page.goto(route)
      await page.getByRole('heading', { name: heading, exact: true }).waitFor()
      const download = page.waitForEvent('download')
      await button('Export JSON').click()
      const data = JSON.parse(await readFile(await (await download).path(), 'utf8'))
      assert.equal(data.clusterId, a)
      if (route === '/inspection') {
        assert.equal(data.checks.length, 10)
        await page.locator('form input[aria-invalid]').fill('v1.36.1')
        assert(await button('Export JSON').isDisabled())
      } else if (route === '/gitops') assert.equal(data.state, 'missing')
      else if (route === '/efficiency') assert.equal(data.sources.opencost, 'unconfigured')
      else assert.equal(data.name, 'api')
    }
    assert.deepEqual(errors, [])
  } finally {
    await browser.close()
  }
}

async function conditionalDeletes(url, session) {
  const { a, b } = session
  const { token } = await session.login('admin', session.changed)
  const admin = client(url, token)
  const primary = client(url, token, a)
  const secondary = client(url, token, b)
  const scoped = { ...session, admin }
  const viewer = await grant(url, scoped, 'delete-viewer', 'viewer', 'default')
  const editor = await grant(url, scoped, 'delete-editor', 'editor', 'default')
  const path = 'namespaces/default/configmaps'
  const name = 'review-delete'
  const member = path + '/' + name
  const fixture = { apiVersion: 'v1', kind: 'ConfigMap', metadata: { namespace: 'default', name }, data: { note: marker } }
  const first = await primary(path, 'POST', fixture)
  const other = await secondary(path, 'POST', fixture)
  const conditional = (base, { uid, resourceVersion }) => base + '/_if-current?' + new URLSearchParams({ uid, resourceVersion })
  const original = conditional(member, first.metadata)
  await client(url, undefined, a)(original, 'DELETE', undefined, 401)
  await admin(original, 'DELETE', undefined, 400)
  await primary(member + '/_if-current?uid=' + first.metadata.uid, 'DELETE', undefined, 400)
  await primary(original + '&resourceVersion=next', 'DELETE', undefined, 400)
  await viewer.allowed(original, 'DELETE', undefined, 403)
  await editor.other(conditional(member, other.metadata), 'DELETE', undefined, 403)
  await editor.allowed(original.replace('/default/', '/kube-system/'), 'DELETE', undefined, 403)
  assert.equal((await primary(member)).metadata.uid, first.metadata.uid)

  const storage = await primary('storageclasses', 'POST', {
    apiVersion: 'storage.k8s.io/v1', kind: 'StorageClass', metadata: { name }, provisioner: 'fixture.example/noop',
  })
  const classPath = 'storageclasses/' + name
  await editor.allowed(conditional(classPath, storage.metadata), 'DELETE', undefined, 403)
  await primary(conditional(classPath, { ...storage.metadata, uid: randomUUID() }), 'DELETE', undefined, 409)
  assert.equal((await primary(classPath)).metadata.uid, storage.metadata.uid)
  await primary(conditional(classPath, storage.metadata), 'DELETE')
  await primary(classPath, 'GET', undefined, 404)

  const browser = await chromium.launch({ executablePath: process.env.CILIKUBE_TEST_CHROMIUM || undefined })
  try {
    const { page, errors } = await createConsolePage(browser, url)
    await signIn(page, 'admin', session.changed)
    const visit = uid => page.goto('/configmaps/default/' + name + '?' + new URLSearchParams({ targetCluster: a, resourceUid: uid }))
    const button = (text, root = page) => root.getByRole('button', { name: text, exact: true })
    const dialog = page.getByRole('dialog', { name: 'Delete resource', exact: true })
    const confirm = button('Delete permanently', dialog)
    const typed = dialog.getByRole('textbox')
    const requests = []
    page.on('request', request => {
      if (request.method() === 'DELETE') requests.push(new URL(request.url()))
    })
    async function review(meta) {
      await button('Delete').click()
      await dialog.waitFor()
      const text = await dialog.innerText()
      for (const value of [meta.uid, meta.resourceVersion, a, 'default/' + name]) assert(text.includes(value))
      assert(!text.includes(marker))
      await typed.fill('wrong')
      assert(await confirm.isDisabled())
      await typed.fill(name)
      assert(await confirm.isEnabled())
    }
    async function submit(meta, expected) {
      const before = requests.length
      const response = page.waitForResponse(r => r.request().method() === 'DELETE')
      await confirm.click()
      assert.equal((await response).status(), expected)
      await dialog.waitFor({ state: 'detached' })
      assert.equal(requests.length, before + 1)
      assert.equal(requests.at(-1).pathname, '/api/v1/' + member + '/_if-current')
      assert.deepEqual(Object.fromEntries(requests.at(-1).searchParams), {
        uid: meta.uid, resourceVersion: meta.resourceVersion, clusterId: a,
      })
    }
    await visit(first.metadata.uid)
    await review(first.metadata)
    await page.keyboard.press('Escape')
    await dialog.waitFor({ state: 'detached' })
    assert.equal(requests.length, 0)
    assert(await button('Delete').evaluate(el => el === document.activeElement))
    await review(first.metadata)
    const modified = await primary(member, 'PUT', { ...first, data: { note: 'updated' } })
    await submit(first.metadata, 409)
    await page.getByRole('alert').filter({ hasText: 'object or target changed' }).waitFor()
    assert.equal((await primary(member)).data.note, 'updated')

    await visit(modified.metadata.uid)
    await review(modified.metadata)
    await editor.allowed(conditional(member, modified.metadata), 'DELETE')
    const replaced = await primary(path, 'POST', fixture)
    assert.notEqual(replaced.metadata.uid, modified.metadata.uid)
    await submit(modified.metadata, 409)
    await page.getByRole('alert').filter({ hasText: 'UID changed' }).waitFor()
    assert.equal((await primary(member)).metadata.uid, replaced.metadata.uid)
    assert.equal(await button('Delete').count(), 0)

    // Simulate an older console server. Never fall back to the unconditional route.
    await visit(replaced.metadata.uid)
    const guarded = '**/' + member + '/_if-current?*'
    await page.route(guarded, route => route.fulfill({ status: 404, body: 'not found' }))
    await review(replaced.metadata)
    await submit(replaced.metadata, 404)
    await page.getByRole('alert').filter({ hasText: 'conditional deletion is unavailable' }).waitFor()
    await page.unroute(guarded)
    assert.equal((await primary(member)).metadata.uid, replaced.metadata.uid)

    await page.route(guarded, route => route.abort('connectionreset'))
    await review(replaced.metadata)
    await confirm.click()
    await dialog.waitFor({ state: 'detached' })
    await page.getByRole('alert').filter({ hasText: 'Deletion could not be confirmed' }).waitFor()
    await page.unroute(guarded)
    assert.equal(requests.length, 4)
    assert.equal((await primary(member)).metadata.uid, replaced.metadata.uid)

    await review(replaced.metadata)
    // Resize the open dialog, as on orientation changes or split-screen.
    await page.setViewportSize({ width: 320, height: 568 })
    assert(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth && el.getBoundingClientRect().right <= innerWidth))
    await checkAccessibility(page, 'dialog[open]')
    await submit(replaced.metadata, 200)
    await page.waitForURL(link => link.pathname === '/configmaps')
    await primary(member, 'GET', undefined, 404)
    await primary(conditional(member, replaced.metadata), 'DELETE', undefined, 404)
    assert.equal((await secondary(member)).metadata.uid, other.metadata.uid)
    assert.equal(requests.length, 5)
    const audit = await admin('audit/logs?' + new URLSearchParams({ cluster_id: a, namespace: 'default', object_uid: first.metadata.uid }))
    const rows = audit.logs.filter(row => row.method === 'DELETE' && row.path === '/api/v1/' + member + '/_if-current')
    assert.equal(rows.filter(row => row.status_code === 409).length, 2)
    assert.equal(rows.filter(row => row.status_code === 200).length, 1)
    assert(!JSON.stringify(rows).includes(marker))
    assert.deepEqual(errors, [])
  } finally {
    await browser.close()
  }
}

async function resourceViews(url, session) {
  const { token } = await session.login('admin', session.changed)
  const primary = client(url, token, session.a)
  const path = 'namespaces/default/configmaps'
  const config = name => ({
    apiVersion: 'v1', kind: 'ConfigMap',
    metadata: { name, namespace: 'default', labels: { suite: 'list-views' } },
    data: { private: marker },
  })
  const saved = []
  for (let i = 0; i < 30; i++) {
    saved.push((await primary(path, 'POST', config('list-case-' + String(i).padStart(2, '0')))).metadata)
  }
  await client(url, token, session.b)(path, 'POST', config(saved[0].name))
  const favoriteQuery = path + '?view=page&limit=5&labelSelector=suite%3Dlist-views&matchUID='
  const result = await primary(favoriteQuery + saved[26].uid)
  assert.deepEqual(result.items.map(obj => obj.metadata.uid), [saved[26].uid])
  assert.equal(result.metadata.remainingItemCount, undefined)
  assert.deepEqual((await primary(favoriteQuery + saved[26].uid + '&nameContains=absent')).items, [])
  assert.deepEqual((await client(url, token, session.b)(favoriteQuery + saved[0].uid)).items, [])

  const browser = await chromium.launch({ executablePath: process.env.CILIKUBE_TEST_CHROMIUM || undefined })
  try {
    const { context, page, errors } = await createConsolePage(browser, url)
    await signIn(page, 'admin', session.changed)
    await page.evaluate(id => {
      sessionStorage.setItem('cilikube_cluster', id)
      localStorage.setItem('cilikube_namespace', 'default')
    }, session.a)
    const button = (name, root = page) => root.getByRole('button', { name, exact: true })
    const input = page.getByRole('searchbox', { name: 'Filter by name' })
    const labels = page.getByLabel('Labels, e.g. app=web', { exact: true })
    const names = page.locator('[data-resource-link]')
    const link = name => page.getByRole('link', { name, exact: true })
    const star = name => button('Add default/' + name + ' to favorites')
    const column = page.getByRole('columnheader', { name: 'Data keys' })
    const focused = locator => locator.evaluate(el => el === document.activeElement)
    await page.goto('/configmaps')
    await column.waitFor()
    await checkAccessibility(page, '.resource-list')
    await button('Columns').click()
    const dialog = page.getByRole('dialog', { name: 'Columns' })
    await checkAccessibility(page, 'dialog[open]')
    assert(await dialog.getByRole('checkbox', { name: 'Name', exact: true }).isDisabled())
    await dialog.getByRole('checkbox', { name: 'Data keys' }).uncheck()
    await page.keyboard.press('Escape')
    await dialog.waitFor({ state: 'detached' })
    assert(await focused(button('Columns')))
    assert(await column.isVisible())
    await button('Columns').click()
    await dialog.getByRole('checkbox', { name: 'Data keys' }).uncheck()
    await button('Apply', dialog).click()
    await page.reload()
    await link(saved[0].name).waitFor()
    assert.equal(await column.count(), 0)
    await button('Page size').click()
    await page.getByRole('option', { name: '25 / page', exact: true }).click()
    await page.keyboard.press('Alt+Slash')
    assert(await focused(input))
    await input.fill('list-case')
    await labels.fill('suite=list-views')
    await labels.press('Enter')
    await page.getByText('Page 1 · 25 on this page', { exact: true }).waitFor()
    await star(saved[0].name).click()
    await page.keyboard.press('Alt+Slash')
    await page.keyboard.press('ArrowDown')
    assert(await focused(link(saved[0].name)))
    await page.keyboard.press('End')
    assert(await focused(link(saved[24].name)))
    const scroll = () => page.locator('main .hud-table-scroll').first().evaluate(el => el.scrollTop)
    const top = await scroll()
    assert(top > 0)
    await page.keyboard.press('Enter')
    await button('Back').waitFor()
    assert.equal(new URL(page.url()).searchParams.get('resourceUid'), saved[24].uid)
    assert(await focused(button('Back')))
    await page.keyboard.press('Escape')
    await link(saved[24].name).waitFor()
    assert(await focused(link(saved[24].name)))
    assert(Math.abs((await scroll()) - top) <= 3)
    await button('Next page').click()
    await star(saved[26].name).click()
    await link(saved[26].name).click()
    await button('Events').click()
    await page.goBack()
    await page.getByText('Page 2 · 5 on this page', { exact: true }).waitFor()
    assert.equal(await labels.inputValue(), 'suite=list-views')
    assert.equal(await input.inputValue(), 'list-case')
    assert(await focused(link(saved[26].name)))
    assert(!page.url().includes('continue'))
    await button('Favorites').click()
    await page.getByText('2 saved locally · 2 matching', { exact: true }).waitFor()
    assert.deepEqual(await names.allTextContents(), [saved[0].name, saved[26].name])
    const prefs = await page.evaluate(() =>
      Object.entries(localStorage).filter(([key]) => key.startsWith('cilikube_favorites:')).map(([, value]) => JSON.parse(value)))
    assert.deepEqual(prefs, [[saved[0], saved[26]].map(({ namespace, uid }) => ({ namespace, uid }))])
    const persisted = await page.evaluate(() => JSON.stringify([localStorage, sessionStorage, history.state]))
    for (const secret of [marker, 'suite=list-views', 'list-case-26', 'continue']) assert(!persisted.includes(secret))
    const original = new URL(await link(saved[26].name).getAttribute('href'), url)
    const other = await context.newPage()
    original.searchParams.set('resourceUid', saved[0].uid)
    await other.goto(original.href)
    await other.getByRole('alert').filter({ hasText: 'UID changed' }).waitFor()
    assert.equal(await button('Delete', other).count(), 0)
    await other.close()
    await button('Clear favorites in this scope').click()
    await button('Cancel', page.getByRole('dialog')).click()
    assert.equal(await names.count(), 2)
    await button('All').click()
    await page.getByText('Page 2 · 5 on this page', { exact: true }).waitFor()
    await page.goto('/deployments')
    const pick = page.getByRole('checkbox', { name: 'Select default / api', exact: true })
    await pick.check()
    await link('api').click()
    await button('Back').click()
    await pick.waitFor()
    assert(!await pick.isChecked())
    await page.goto('/configmaps')
    await button('Remove default/' + saved[0].name + ' from favorites').waitFor()
    const create = page.getByRole('dialog')
    const editor = create.getByRole('textbox', { name: 'YAML' })
    // The initial frame must have the correct template and respond to Escape.
    // Reopening must never expose a previous editor's draft.
    for (let i = 0; i < 3; i++) {
      await button('Create YAML').click()
      await editor.waitFor()
      assert.match(await editor.inputValue(), /kind: ConfigMap[\s\S]*namespace: default/)
      assert(await create.evaluate(panel => panel.contains(document.activeElement)))
      await page.keyboard.press('Escape')
      await create.waitFor({ state: 'detached' })
      assert(await focused(button('Create YAML')))
    }
    await button('Create YAML').click()
    await editor.fill('unsaved draft')
    await editor.press('Escape')
    assert.equal(await editor.inputValue(), 'unsaved draft')
    await button('Cancel', create).click()
    await button('Create YAML').click()
    assert(!(await editor.inputValue()).includes('unsaved draft'))
    await page.keyboard.press('Escape')
    await create.waitFor({ state: 'detached' })
    const yaml = button('YAML', page.getByRole('row').filter({ hasText: saved[0].name }))
    await yaml.click()
    const remove = button('Delete', create)
    await remove.click()
    const review = page.getByRole('dialog', { name: 'Delete resource', exact: true })
    await review.waitFor()
    assert((await review.innerText()).includes(saved[0].uid))
    await page.keyboard.press('Escape')
    await review.waitFor({ state: 'detached' })
    assert(await focused(remove))
    await button('Edit', create).click()
    assert(await remove.isDisabled())
    await editor.fill((await editor.inputValue()) + '\n# local draft')
    await editor.press('Escape')
    assert((await editor.inputValue()).endsWith('local draft'))
    await button('Cancel edit', create).click()
    await page.keyboard.press('Escape')
    await create.waitFor({ state: 'detached' })
    assert(await focused(yaml))

    // Simulate a concurrent replacement and a later permission loss. Neither
    // response may fall back to the object previously seen in the table.
    const exact = new RegExp('/api/v1/' + path + '/' + saved[0].name + '(?:[?].*)?$')
    const recreated = { ...config(saved[0].name), metadata: { ...saved[0], uid: randomUUID() } }
    await page.route(exact, route => route.fulfill({ json: { code: 200, data: recreated } }))
    await yaml.click()
    await create.getByRole('alert').filter({ hasText: 'UID changed' }).waitFor()
    assert(!(await create.innerText()).includes(marker))
    assert.equal(await button('Delete', create).count(), 0)
    await page.keyboard.press('Escape')
    await page.unroute(exact)
    await page.route(exact, route => route.fulfill({ status: 403, json: { code: 403, message: 'denied' } }))
    await yaml.click()
    await create.getByRole('alert').filter({ hasText: 'Access denied' }).waitFor()
    assert.equal(await button('Edit', create).count(), 0)
    assert(!(await create.innerText()).includes(marker))
    await page.keyboard.press('Escape')
    await page.unroute(exact)
    await button('Cluster').click()
    await page.getByRole('option', { name: 'cluster-2', exact: true }).click()
    await star(saved[0].name).waitFor()
    await button('Favorites').click()
    await page.getByText(/No favorites in this scope/).waitFor()
    await page.setViewportSize({ width: 320, height: 568 })
    await button('Columns').click()
    await button('Reset defaults', dialog).click()
    await button('Apply', dialog).click()
    await column.waitFor()
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    await button('All').click()
    await star(saved[0].name).waitFor()
    await checkListThemes(page)
    assert.deepEqual(errors, [])
  } finally {
    await browser.close()
  }
}

async function operationsBrowser(url, session, uid, receiver) {
  assert(uid, 'missing PVC seed from the storage check')
  const browser = await chromium.launch({ executablePath: process.env.CILIKUBE_TEST_CHROMIUM || undefined })
  try {
    const { page, errors } = await createConsolePage(browser, url)
    const click = name => page.getByRole('button', { name, exact: true }).click()
    await signIn(page, 'admin', session.changed)
    const target = '?targetCluster=' + session.a
    await page.goto('/persistentvolumeclaims/default/db/diagnosis' + target + '&evidenceUid=' + uid)
    await page.getByRole('link', { name: 'test-db-0' }).waitFor()
    await page.getByPlaceholder('db-before-upgrade').fill('browser-check')
    await click('Server dry run')
    const dialog = page.getByRole('dialog', { name: 'Confirm volume snapshot' })
    await dialog.waitFor()
    assert(await dialog.getByRole('button', { name: 'Create snapshot' }).isDisabled())
    for (const key of ['Tab', 'Tab', 'Shift+Tab', 'Shift+Tab', 'Shift+Tab']) {
      await page.keyboard.press(key)
      assert(await dialog.evaluate(node => node.contains(document.activeElement)))
    }
    await page.keyboard.press('Escape')
    await dialog.waitFor({ state: 'detached' })
    assert(await page.getByRole('button', { name: 'Server dry run' }).evaluate(node => node === document.activeElement))
    await click('Server dry run')
    await dialog.getByRole('checkbox').check()
    await click('Create snapshot')
    await page.getByText('browser-check', { exact: true }).waitFor()
    await page.goto('/volume-recovery' + target)
    await page.getByText('Checks and targets met', { exact: true }).waitFor()
    await page.setViewportSize({ width: 320, height: 680 })
    await drillDialog(page)
    await click('Isolated restore')
    await page.getByRole('dialog').getByRole('textbox').fill('ck-drill-browser')
    await click('Server dry run')
    await page.getByRole('dialog', { name: 'Review drill' }).waitFor()
    assert(await page.getByRole('button', { name: 'Confirm submission' }).isDisabled())
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    await page.keyboard.press('Escape')
    await page.setViewportSize({ width: 1280, height: 800 })
    await page.goto('/compliance' + target)
    await page.getByText('Expired', { exact: true }).first().waitFor()
    await click('Pin for review check-policy')
    await page.getByRole('heading', { name: /Report review/ }).waitFor()
    await click('Collect again')
    await page.goto('/log-history' + target + '&namespace=default&pod=deleted-api&container=web')
    await page.locator('form input[type=search]').waitFor()
    const count = receiver.queries.length
    await page.locator('form button[type=submit]').click()
    const trace = page.getByRole('link', { name: /Trace 0123456789abcdef/ })
    assert.equal(await trace.getAttribute('href'), 'https://traces.example/trace/0123456789abcdef')
    assert.equal(receiver.queries.length, count + 1)
    await page.locator('form input[type=search]').fill('new filter')
    assert.equal(await trace.count(), 0)
    assert(!await page.evaluate(() => JSON.stringify([localStorage, sessionStorage]).includes('omitted-fixture-secret')))
    await page.goto('/audit')
    await page.getByRole('link', { name: 'Retention & delivery' }).click()
    await page.getByText('HTTPS delivery', { exact: true }).waitFor()
    await page.getByText('Estimate only', { exact: true }).waitFor()
    assert.deepEqual(errors, [])
  } finally {
    await browser.close()
  }
}

test('two disposable API servers and the production console', async t => {
  const { identity, url, clusters, fixtures, restartWithReceivers, startControllers } = await startSandbox(t)
  await client(url)('monitoring/inspection', 'GET', undefined, 401)
  const session = await provision(url, clusters)
  await t.test('editor registers, signs in with and removes a discoverable passkey', () => passkeySignIn(url, session))
  await t.test('viewer enrollment, password change, cross-tab sign-out and two-step login', () => accountSecurity(url, session))
  await t.test('viewer and editor grants isolate namespace, cluster, reports and preview', () => restricted(url, session))
  await t.test('snapshot policy, Apply conflict, recovery and replay protection', () => restore(url, session))
  await t.test('read-only investigation, rollback draft, stale identity and fleet isolation', () => investigateWorkload(url, session))
  await t.test('login, independent tabs, batch conflict, audit, rollback and mobile exports', () => browserChecks(url, session))
  await t.test('resource columns, scoped favorites, keyboard navigation and cursor return', () => resourceViews(url, session))
  await t.test('conditional deletes pin UID and version across edits and replacements', () => conditionalDeletes(url, session))
  await t.test('Account edits preserve roles on failure and warn a second administrator about stale roles', async () => {
    const { token } = await session.login('admin', session.changed)
    await roleChangeChecks({ url, admin: client(url, token), changed: session.changed })
  })
  // Browser flows exercise the concurrent session cap. Use an independent
  // login for the API checks instead of depending on the first token's age.
  const opsToken = (await session.login('admin', session.changed)).token
  const operations = {
    ...session, admin: client(url, opsToken), primary: client(url, opsToken, session.a),
    secondary: client(url, opsToken, session.b),
  }
  let uid
  await t.test('operation permissions and partial security settings preserve existing choices', () => operationsSettings(operations))
  await t.test('compliance reports, storage binding, dry run, confirmation and scope', async () => {
    uid = await operationsChecks(url, operations, fixtures[0], grant)
  })
  await t.test('Velero data movement, isolated restore and real sample checks against simulated storage', () => volumeChecks(operations, fixtures[0]))
  let tenant
  await t.test('Project budgets, namespace admission, adoption, drift and scope revocation', async () => {
    tenant = await projectChecks({ url, admin: operations.admin, token: opsToken, clusterId: session.a, api: fixtures[0] })
  })
  await t.test('OIDC discovery, signed claims, fresh permissions, logout and emergency access', () =>
    oidcChecks({ url, admin: operations.admin, identity, projectId: tenant.project.id, clusterId: session.a, changed: session.changed }))
  await t.test('Administrator creates a team and allocates a namespace at 320px', () =>
    projectBrowser(url, session.changed, session.a))
  await t.test('Plugin compatibility, role filtering and admin switches', () => pluginChecks({ url, admin: operations.admin }))
  await t.test('Upgrade batches, explicit targets, interruption, pause and retry', () => rolloutChecks({ url, admin: operations.admin }))
  const receiver = await restartWithReceivers(session.a)
  await t.test('Loki isolation and redacted audit delivery across restart', () => receiverChecks(operations, receiver))
  await t.test('console review, snapshot confirmation, historical logs and audit status', () =>
    operationsBrowser(url, session, uid, receiver))
  await t.test('OIDC browser redirect, managed profile and live rule replacement at 320px', () =>
    oidcBrowser(url, identity, session.changed))
  await t.test('Disabled plugin survives restart and one failed frame does not break a detail view', () =>
    pluginBrowser(url, session.changed, session.a))
  await t.test('Simulated group approval and health retry at 320px', () => rolloutBrowser(url, session.changed))
  await t.test('One incoming alert retains UID, log window, Trace and audit scope through recreation', () =>
    investigateAlert({ url, changed: session.changed, a: session.a, api: fixtures[0], receiver }))
  await t.test('Two clusters isolate favorites, continuation, logs in flight and fresh report exports', () =>
    crossClusterChecks({ url, changed: session.changed, a: session.a, b: session.b, fixtures, receiver }))
  if (process.env.CILIKUBE_TEST_THEMES === '1') {
    await t.test('Console themes on desktop and mobile in both languages', () =>
      consoleThemeChecks(url, session.changed, session.a))
  }
  if (process.env.CILIKUBE_TEST_CSI_DIR) {
    await t.test('upstream snapshot controllers and a simulated CSI driver reach readyToUse', async () => {
      // Earlier browser sign-ins can retire the original administrator session.
      const { token } = await session.login('admin', session.changed)
      await snapshotControllerChecks(client(url, token, session.b), fixtures[1], startControllers)
    })
  }
})
