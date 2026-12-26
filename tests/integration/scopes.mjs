import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { readFile } from 'node:fs/promises'
import { chromium } from 'playwright-core'
import { client, createConsolePage, signIn } from './testClient.mjs'

const label = 'scope-check'
const pagePath = 'configmaps?view=page&limit=1&labelSelector=check%3D' + label
const resume = (path, token) => path + '&continue=' + encodeURIComponent(token)
const history = 'logs/history?namespace='
const getHistory = () => ({
  start: new Date(Date.now() - 600_000).toISOString(), end: new Date().toISOString(),
  pod: 'deleted-api', container: 'web', limit: 10,
})

async function seed(api, namespace, name) {
  const obj = await api('/api/v1/namespaces/' + namespace + '/configmaps', 'POST', {
    apiVersion: 'v1', kind: 'ConfigMap', metadata: { name, labels: { check: label } },
  })
  return obj.metadata.uid
}

export async function pageAcrossReplicas(a, b, token, id, api) {
  const first = await seed(api, 'default', 'scope-a')
  const second = await seed(api, 'default', 'scope-b')
  const page = await client(a, token, id)(pagePath)
  assert.equal(page.items[0].metadata.uid, first)
  assert.match(page.metadata.continue, /^ck1\./)
  const next = await client(b, token, id)(resume(pagePath, page.metadata.continue))
  assert.equal(next.items[0].metadata.uid, second)
}

async function watchScope(url, token, cluster, api) {
  const prefix = '/api/v1/namespaces/default/configmaps/'
  const target = new URL(prefix + 'scope-a/watch', url)
  target.searchParams.set('clusterId', cluster)
  const initial = await api(prefix + 'scope-a')
  target.searchParams.set('resourceVersion', initial.metadata.resourceVersion)
  const response = await fetch(target, {
    signal: AbortSignal.timeout(15_000), headers: { Authorization: 'Bearer ' + token },
  })
  assert.equal(response.status, 200)
  assert.match(response.headers.get('content-type'), /text\/event-stream/)
  const reader = response.body.pipeThrough(new TextDecoderStream()).getReader()
  const mark = async name => {
    const obj = await api(prefix + name)
    obj.metadata.annotations = { test: randomUUID() }
    await api(prefix + name, 'PUT', obj)
    return obj.metadata.annotations.test
  }
  await mark('scope-b')
  const stamp = await mark('scope-a')
  let event = ''
  while (!event.includes(stamp) || !event.endsWith('\n\n')) {
    const part = await reader.read()
    assert(!part.done, 'watch closed before the expected event')
    event += part.value
  }
  assert.match(event, /"name":"scope-a"/)
  assert(!event.includes('scope-b'))
  return async () => {
    const revokedStamp = await mark('scope-a')
    let late = ''
    for (;;) {
      const part = await reader.read()
      if (part.done) break
      late += part.value
      assert(!late.includes(revokedStamp), 'subscription published the update made after revocation')
    }
    assert.equal(late, '')
  }
}

async function exportChecks({ url, a, username, password, revoke }) {
  const browser = await chromium.launch({ executablePath: process.env.CILIKUBE_TEST_CHROMIUM || undefined })
  try {
    const { page, errors } = await createConsolePage(browser, url)
    await signIn(page, username, password)
    await page.evaluate(() => localStorage.setItem('cilikube_namespace', 'default'))
    const report = r => {
      const target = new URL(r.url())
      return target.pathname === '/api/v1/compliance/reports' && target.searchParams.get('clusterId') === a &&
        target.searchParams.get('namespace') === 'default'
    }
    const ready = page.waitForResponse(report)
    await page.goto('/compliance?targetCluster=' + a)
    assert.equal((await ready).status(), 200)
    const button = page.getByRole('button', { name: 'Export JSON', exact: true })
    const [response, download] = await Promise.all([page.waitForResponse(report), page.waitForEvent('download'), button.click()])
    const data = JSON.parse(await readFile(await download.path(), 'utf8'))
    assert.deepEqual(data, (await response.json()).data)
    assert.equal(data.clusterId, a)
    assert.equal(data.namespace, 'default')
    // Keep a separate tab with component-local results. When it returns to
    // the foreground, it must clear those results without another log query.
    const logs = await page.context().newPage()
    const access = r => new URL(r.url()).pathname === '/api/v1/me/access'
    const opened = logs.waitForResponse(access)
    await logs.goto('/log-history?targetCluster=' + a + '&namespace=default&pod=deleted-api&container=web')
    assert.equal((await opened).status(), 200)
    await logs.locator('form button[type=submit]').click()
    const trace = logs.getByRole('link', { name: /Trace 0123456789abcdef/ })
    await trace.waitFor()
    let searches = 0
    logs.on('request', request => { if (new URL(request.url()).pathname === '/api/v1/logs/history') searches++ })
    let downloaded = false
    page.on('download', () => { downloaded = true })
    await revoke()
    const [denied] = await Promise.all([page.waitForResponse(report), button.click()])
    assert.equal(denied.status(), 403)
    await page.getByText(/Access denied\. Check your cluster/).waitFor()
    assert(await button.isDisabled())
    assert(!downloaded)
    await logs.bringToFront()
    const [refreshed] = await Promise.all([
      logs.waitForResponse(access),
      logs.evaluate(() => document.dispatchEvent(new Event('visibilitychange', { bubbles: true }))),
    ])
    assert.equal(refreshed.status(), 200)
    await trace.waitFor({ state: 'detached' })
    assert.equal(await logs.locator('article pre').count(), 0)
    assert.equal(searches, 0)
    assert.deepEqual(errors, [])
  } finally {
    await browser.close()
  }
}

export async function crossClusterChecks({ url, a, b, fixtures, receiver, changed }) {
  const login = (username, password) => client(url)('auth/login', 'POST', { username, password })
  const adminToken = (await login('admin', changed)).token
  const admin = client(url, adminToken)
  const username = 'two-scopes'
  const password = 'Scope1!' + randomUUID()
  await admin('admin/users', 'POST', {
    username, email: username + '@example.org', password, confirmPassword: password, roles: 'viewer',
  })
  const { token, user } = await login(username, password)
  const grant = (id, ns) => admin('admin/access-grants', 'POST', { user_id: user.id, cluster_id: id, namespace: ns })
  const revoke = g => admin('admin/access-grants/' + g.id, 'DELETE')
  let home = await grant(a, 'default')
  const away = await grant(b, 'kube-system')
  const east = client(url, token, a)
  const west = client(url, token, b)
  const [one, two, hidden, same, excluded] = await Promise.all([
    seed(fixtures[0], 'default', 'scope-a'), seed(fixtures[0], 'default', 'scope-b'),
    seed(fixtures[0], 'kube-system', 'scope-a'), seed(fixtures[1], 'kube-system', 'scope-a'),
    seed(fixtures[1], 'default', 'scope-a'),
  ])
  const page = await east(pagePath)
  assert.equal(page.items[0].metadata.uid, one)
  assert.equal(page.metadata.remainingItemCount, undefined)
  const cursor = page.metadata.continue
  assert.match(cursor, /^ck1\./)
  const next = resume(pagePath, cursor)
  assert.equal((await east(next)).items[0].metadata.uid, two)
  await west(next, 'GET', undefined, 410)
  await client(url, adminToken, a)(next, 'GET', undefined, 410)
  for (const altered of [next.replace('limit=1', 'limit=2'), next + '&nameContains=scope', next + '&matchUID=' + one,
    next.replace('page', 'names'), 'namespaces/default/' + next, resume(pagePath, 'unsealed')]) {
    await east(altered, 'GET', undefined, 410)
  }
  await east(next + '&continue=more', 'GET', undefined, 400)
  await client(url, token)(pagePath, 'GET', undefined, 400)
  const favorites = 'configmaps?view=page&limit=50&matchUID=' + [one, hidden, same, excluded].join(',')
  for (const [read, uid, ns, forbidden, id] of [[east, one, 'default', 'kube-system', a], [west, same, 'kube-system', 'default', b]]) {
    const list = await read(favorites)
    assert.deepEqual(list.items.map(item => item.metadata.uid), [uid])
    assert.equal(list.metadata.remainingItemCount, undefined)
    assert.equal((await read('namespaces/' + ns + '/configmaps/scope-a')).metadata.uid, uid)
    await read('namespaces/' + forbidden + '/configmaps/scope-a', 'GET', undefined, 403)
    for (const path of ['compliance/reports', 'monitoring/efficiency', 'gitops/applications']) {
      const report = await read(path + '?namespace=' + ns)
      assert.equal(report.clusterId, id)
      assert.equal(report.namespace, ns)
      await read(path + '?namespace=' + forbidden, 'GET', undefined, 403)
      await read(path, 'GET', undefined, 403)
    }
    await read(history + forbidden, 'POST', getHistory(), 403)
  }
  assert.equal((await east(history + 'default', 'POST', getHistory())).state, 'ready')
  assert.equal((await west(history + 'kube-system', 'POST', getHistory())).state, 'unconfigured')

  // Keep access to the cluster while the original namespace is revoked.
  const retained = await grant(a, 'kube-system')
  const grantPage = await east(pagePath)
  const closed = await watchScope(url, token, a, fixtures[0])
  const wait = Promise.withResolvers()
  const release = Promise.withResolvers()
  receiver.incident.hold = () => { wait.resolve(); return release.promise }
  const response = east(history + 'default', 'POST', { ...getHistory(), contains: 'inflight-check' }, 403)
  // Never leave a deferred test request blocked after a fixture failure.
  try {
    await Promise.race([wait.promise, response.then(() => { throw new Error('History returned before the upstream check') })])
    await revoke(home)
  } finally {
    release.resolve()
    delete receiver.incident.hold
  }
  assert.equal(await response, null)
  await closed()
  await east(resume(pagePath, grantPage.metadata.continue), 'GET', undefined, 410)
  assert.deepEqual((await east(favorites)).items.map(item => item.metadata.uid), [hidden])
  await east(history + 'default', 'POST', getHistory(), 403)
  home = await grant(a, 'default')
  await east(next, 'GET', undefined, 410)
  await exportChecks({ url, a, username, password, revoke: () => revoke(home) })
  await revoke(retained)
  await east(favorites, 'GET', undefined, 403)
  assert.equal((await west(favorites)).items[0].metadata.uid, same)
  await revoke(away)
  assert.deepEqual(await east('me/access'), { unrestricted: false, grants: [] })
  await west(favorites, 'GET', undefined, 403)
}
