import assert from 'node:assert/strict'
import { checkAccessibility } from './accessibility.mjs'
import { randomUUID } from 'node:crypto'
import { copyFileSync, mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { chromium } from 'playwright-core'
import { client, createConsolePage, signIn } from './testClient.mjs'

export function installPlugins(root, dir) {
  for (const id of ['hello', 'runbook']) {
    const out = join(dir, 'plugins', id)
    mkdirSync(out, { recursive: true })
    for (const name of ['index.html', 'plugin.json']) copyFileSync(join(root, 'plugins', id, name), join(out, name))
  }
  const fixture = (id, change, content) => {
    const out = join(dir, 'plugins', id)
    mkdirSync(out)
    const spec = {
      id, name: id, version: '1.0.0', minVersion: '1.8.0', maxVersionExclusive: '2.0.0', entry: 'card.html',
      resources: ['deployments'], permissions: ['script:inline'], ...change,
    }
    writeFileSync(join(out, 'plugin.json'), JSON.stringify(spec))
    if (content) writeFileSync(join(out, 'card.html'), content)
  }
  fixture('missing', {})
  fixture('future', { minVersion: '1.9.0' }, 'Future release')
  fixture('failing', { title: 'Broken example' }, '<script>throw new Error("simulated plugin error")</script>')
  fixture('restricted', { minRole: 'admin', resources: [], permissions: [] }, '<p>Internal documentation</p>')
}

export async function pluginChecks({ url, admin, other = admin }) {
  const path = 'admin/plugins'
  const username = 'plugin-reader'
  const password = 'Safe1!' + randomUUID()
  await admin('admin/users', 'POST', { username, roles: 'viewer', email: username + '@example.org', password, confirmPassword: password })
  const account = await client(url)('auth/login', 'POST', { username, password })
  const reader = client(url, account.token)
  const lookup = (catalog, id) => catalog.items.find(p => p.id === id)
  const original = await admin(path)
  const hello = lookup(original, 'hello')
  assert(original.persistent && hello.active && hello.permissions.includes('context:resource'))
  assert.equal(lookup(original, 'future').problem, 'incompatible')
  assert.equal(lookup(original, 'missing').problem, 'entry_unavailable')
  assert.deepEqual((await reader('plugins')).map(p => p.id), ['failing', 'hello', 'runbook'])
  await reader(path, 'GET', undefined, 403)
  const entry = p => 'plugins/' + p.id + '/entry?digest=' + p.digest
  const input = { revision: 0, digest: hello.digest, enabled: false }
  await client(url)(entry(hello), 'GET', undefined, 401)
  await reader(entry(lookup(original, 'restricted')), 'GET', undefined, 404)
  await reader(path + '/hello', 'PUT', input, 403)
  assert((await reader(entry(hello))).html.includes('window.cilikube'))
  assert((await other(entry(lookup(original, 'restricted')))).html.includes('Internal documentation'))
  assert.equal((await fetch(url + '/plugin-assets/hello/index.html')).status, 404)
  await admin(path + '/hello', 'PUT', { ...input, digest: 'stale' }, 409)
  await admin(path + '/future', 'PUT', { ...input, enabled: true }, 400)
  const saved = await other(path + '/hello', 'PUT', input)
  assert.equal(saved.revision, 1)
  assert(!saved.active)
  await admin(path + '/hello', 'PUT', input, 409)
  assert(!(await reader('plugins')).some(p => p.id === hello.id))
  await admin(entry(hello), 'GET', undefined, 404)
  const events = await admin('audit/logs?object_uid=' + hello.digest)
  assert(events.logs.some(event => event.path === '/api/v1/admin/plugins/hello'))
}

export async function pluginBrowser(url, password, clusterId) {
  const browser = await chromium.launch({ executablePath: process.env.CILIKUBE_TEST_CHROMIUM || undefined })
  try {
    const { page, errors } = await createConsolePage(browser, url)
    await signIn(page, 'admin', password)
    await page.setViewportSize({ width: 320, height: 760 })
    const button = name => page.getByRole('button', { name, exact: true })
    await page.goto('/plugins/hello')
    await page.getByText(/This plugin is disabled/).waitFor()
    assert.equal(await page.locator('iframe').count(), 0)
    await page.goto('/admin/plugins')
    await page.getByText(/outside the supported range/).waitFor()
    await page.getByText(/The entry is missing/).waitFor()
    await checkAccessibility(page, 'main')
    const search = page.getByRole('textbox', { name: 'Search plugins or resources' })
    await search.fill('hello')
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    await button('Enable plugin').click()
    const dialog = page.getByRole('dialog')
    await dialog.getByText(/Verify the entry/).waitFor()
    await checkAccessibility(page, '[role="dialog"]')
    await dialog.getByRole('button').last().click()
    await page.getByText('Plugin setting saved.').waitFor()
    await page.getByRole('link', { name: 'Open', exact: true }).click()
    await page.frameLocator('iframe').getByText('Context available to this plugin').waitFor()
    assert.equal(await page.locator('iframe').getAttribute('sandbox'), 'allow-scripts')
    await page.goto('/deployments/default/api?targetCluster=' + clusterId)
    await button('Broken example').click()
    await page.getByRole('alert').filter({ hasText: 'This plugin failed to load' }).waitFor()
    await button('Operator runbook').click()
    const runbook = page.frameLocator('iframe')
    await runbook.getByText('Before making changes').waitFor()
    await runbook.getByText(clusterId + ' · default · deployments · api', { exact: true }).waitFor()
    const box = runbook.getByRole('checkbox').first()
    await box.check()
    assert(await box.isChecked())
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    await button('Operator runbook').click()
    assert.equal(await page.locator('iframe').count(), 0)
    await button('YAML').click()
    assert.deepEqual(errors, [])
  } finally {
    await browser.close()
  }
}
