import assert from 'node:assert/strict'
import { checkAccessibility } from './accessibility.mjs'
import { randomUUID } from 'node:crypto'
import { chromium } from 'playwright-core'
import { client, createConsolePage, signIn } from './testClient.mjs'

export async function projectChecks({ url, peer = url, admin, other = admin, token, clusterId, api }) {
  const teams = 'admin/teams'
  const projects = 'admin/projects'
  const own = 'me/projects'
  const team = await admin(teams, 'POST', { name: 'Platform' })
  const username = 'project-reader'
  const password = 'Safe1!' + randomUUID()
  await admin('admin/users', 'POST', { username, roles: 'editor', email: username + '@example.org', password, confirmPassword: password })
  const session = await client(peer)('auth/login', 'POST', { username, password })
  const member = client(peer, session.token, clusterId)
  const members = teams + '/' + team.id + '/members'
  await member(teams, 'GET', undefined, 403)
  await member(projects, 'POST', {}, 403)
  await admin(members, 'PUT', { username, role: 'admin' }, 400)
  await admin(members, 'PUT', { username, role: 'viewer' })
  assert.equal((await other(teams)).find(t => t.id === team.id).members[0].username, username)
  assert.deepEqual(await member('clusters'), [])
  assert.deepEqual(await member(own), [])
  const budget = { cpuMilli: 2000, memoryMi: 2048, storageGi: 10, pods: 10 }
  const allocation = { ...budget, cpuMilli: 1500, memoryMi: 1024, storageGi: 5, pods: 4 }
  const input = { name: 'Tenant A', teamId: team.id, budget }
  const p = await admin(projects, 'POST', input)
  const path = projects + '/' + p.id
  const details = own + '/' + p.id
  assert.equal((await member(details)).role, 'viewer')
  await member(own + '/' + randomUUID(), 'GET', undefined, 404)
  await admin(teams + '/' + team.id, 'DELETE', undefined, 409)
  const provision = path + '/namespaces'
  const preview = provision + '/_preview'
  const draft = { clusterId, allocation, adopt: false }
  await admin(preview, 'POST', { ...draft, namespace: 'default', adopt: true }, 400)
  await member(preview, 'POST', { ...draft, namespace: 'tenant-a' }, 403)
  const left = await admin(preview, 'POST', { ...draft, namespace: 'tenant-a' })
  const right = await other(preview, 'POST', { ...draft, namespace: 'tenant-b' })
  await api('/api/v1/namespaces/tenant-a', 'GET', undefined, 404)
  assert.equal(left.plan.quota.hard['requests.cpu'], '1500m')
  assert.equal(left.plan.limitRange.limits[0].defaultRequest.memory, '128Mi')
  const confirm = async (host, ticket) => {
    const res = await fetch(host + '/api/v1/' + provision, {
      method: 'POST', headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'application/json' },
      body: JSON.stringify({ clusterId, ticket }),
    })
    const result = await res.json()
    return { status: res.status, message: result.message, row: result.data }
  }
  const race = await Promise.all([confirm(peer, left.ticket), confirm(url, right.ticket)])
  assert.deepEqual(race.map(x => x.status).sort(), [200, 422], JSON.stringify(race.map(x => x.message)))
  const row = race.find(x => x.status === 200).row
  await admin(provision, 'POST', { clusterId, ticket: left.ticket }, 409)
  assert.equal(row.state, 'active')
  await other('clusters/' + clusterId, 'DELETE', undefined, 409)
  const ns = row.namespace
  const relative = 'namespaces/' + ns
  const base = '/api/v1/' + relative
  const quotaPath = base + '/resourcequotas/cilikube-project'
  const quota = await api(quotaPath)
  assert.equal(quota.metadata.uid, row.quotaUid)
  assert.equal((await api(base + '/limitranges/cilikube-project')).metadata.uid, row.limitUid)
  const report = await member(details)
  assert.equal(report.members, undefined)
  assert.equal(report.namespaceCount, 1)
  assert.deepEqual(report.allocated, allocation)
  assert.equal(report.namespaces[0].health, 'pending')
  assert.equal(report.samples, 0)
  const used = { 'requests.cpu': '310m', 'requests.memory': '128Mi', 'requests.storage': '1Gi', pods: '2' }
  quota.status = { hard: quota.spec.hard, used }
  await api(quotaPath + '/status', 'PUT', quota)
  assert.deepEqual((await other(details)).observed, { cpuMilli: 310, memoryMi: 128, storageGi: 1, pods: 2 })
  await admin(preview, 'POST', { ...draft, namespace: 'extra' }, 422)
  await admin(path, 'PUT', { ...input, revision: p.revision, budget: { ...budget, cpuMilli: 1000 } }, 422)
  await admin(path, 'DELETE', undefined, 400)
  await admin(path + '?revision=' + p.revision, 'DELETE', undefined, 409)
  const updated = await other(path, 'PUT', { ...input, revision: p.revision, budget: { ...budget, cpuMilli: 4000 } })
  assert.equal(updated.revision, p.revision + 1)
  assert.equal(updated.budget.cpuMilli, 4000)
  await admin(path, 'PUT', { ...input, revision: p.revision }, 409)
  const access = await member('me/access')
  assert.equal(access.grants[0].project_id, p.id)
  assert.equal(access.grants[0].source, 'team')
  assert.equal(access.grants[0].namespace, ns)
  assert.deepEqual((await member('namespaces')).items.map(n => n.metadata.name), [ns])
  await member('namespaces/default/configmaps', 'GET', undefined, 403)
  await member('nodes?namespace=' + ns, 'GET', undefined, 403)
  const config = { apiVersion: 'v1', kind: 'ConfigMap', metadata: { namespace: ns, name: 'project-test' } }
  await member(relative + '/configmaps', 'POST', config, 403)
  await admin(members, 'PUT', { username, role: 'editor' })
  await member(relative + '/configmaps', 'POST', config)
  await member(relative + '/resourcequotas/cilikube-project', 'DELETE', undefined, 403)
  await member(relative, 'DELETE', undefined, 403)
  await member('namespaces?namespace=' + ns, 'POST', {}, 403)
  await member('storageclasses?namespace=' + ns, 'POST', {}, 403)

  // A user can retain a direct grant after team revocation. Removing that
  // grant as well must not grant back the pre-scope unrestricted default.
  const direct = await admin('admin/access-grants', 'POST', { user_id: session.user.id, cluster_id: clusterId, namespace: 'default' })
  await admin(members + '/' + session.user.id, 'DELETE')
  await member(relative + '/configmaps', 'GET', undefined, 403)
  await member('namespaces/default/configmaps')
  assert.deepEqual(await member(own), [])
  await member(details, 'GET', undefined, 404)
  await admin('admin/access-grants/' + direct.id, 'DELETE')
  assert.deepEqual(await member('me/access'), { unrestricted: false, grants: [] })
  assert.deepEqual(await member('clusters'), [])
  await member('namespaces/default/configmaps', 'GET', undefined, 403)
  const changed = await api(quotaPath)
  changed.spec.hard['requests.cpu'] = '1'
  await api(quotaPath, 'PUT', changed)
  assert.equal((await admin(details)).namespaces[0].health, 'drift')
  await admin(provision + '/' + row.id + '/reconcile', 'POST', { namespace: ns, release: true }, 409)
  const adopted = 'tenant-existing'
  const existing = await api('/api/v1/namespaces', 'POST', { apiVersion: 'v1', kind: 'Namespace', metadata: { name: adopted } })
  await admin(preview, 'POST', { ...draft, namespace: adopted }, 409)
  const adopt = await admin(preview, 'POST', { ...draft, namespace: adopted, adopt: true })
  assert.equal(adopt.plan.namespaceUid, existing.metadata.uid)
  const enrolled = await other(provision, 'POST', { clusterId, ticket: adopt.ticket })
  assert(enrolled.adopted && enrolled.namespaceUid === existing.metadata.uid)
  assert.equal((await admin(details)).namespaceCount, 2)
  return { team, project: p }
}

export async function projectBrowser(url, changed, clusterId) {
  const browser = await chromium.launch({ executablePath: process.env.CILIKUBE_TEST_CHROMIUM || undefined })
  try {
    const { page, errors } = await createConsolePage(browser, url)
    await signIn(page, 'admin', changed)
    await page.goto('/projects')
    const button = name => page.getByRole('button', { name, exact: true })
    const dialog = page.getByRole('dialog')
    await page.getByText('Configuration drift', { exact: true }).waitFor()
    await page.getByText(/^0 of 2 namespaces reporting/).waitFor()
    await checkAccessibility(page, 'main')
    await button('Manage teams').click()
    await dialog.getByLabel('Team name').fill('Application team')
    await button('Create team').click()
    await dialog.getByRole('option', { name: 'Application team' }).waitFor({ state: 'attached' })
    await page.keyboard.press('Escape')
    await button('New project').click()
    await dialog.getByLabel('Project name').fill('Browser project')
    await dialog.locator('select').selectOption({ label: 'Application team' })
    await dialog.getByLabel('CPU (m)').fill('1250')
    await button('Save').click()
    await page.getByText('Browser project · Application team', { exact: true }).waitFor({ state: 'attached' })
    await page.getByText('No namespaces allocated', { exact: true }).waitFor()
    await page.setViewportSize({ width: 320, height: 740 })
    await button('Allocate namespace').click()
    await dialog.locator('select').selectOption(clusterId)
    await dialog.getByLabel('Namespace name').fill('browser-project')
    await dialog.getByLabel('CPU (m)').fill('1300')
    await dialog.getByText('Allocation exceeds the available budget.').waitFor()
    assert(await button('Preview allocation').isDisabled())
    await dialog.getByLabel('CPU (m)').fill('750')
    await button('Preview allocation').click()
    await dialog.getByText('requests.cpu').waitFor()
    assert(await button('Confirm allocation').isDisabled())
    await checkAccessibility(page, '[role="dialog"]')
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    await dialog.getByRole('checkbox').check()
    await button('Confirm allocation').click()
    await dialog.waitFor({ state: 'hidden' })
    await page.getByText('browser-project', { exact: true }).waitFor()
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    assert.deepEqual(errors, [])
  } finally {
    await browser.close()
  }
}
