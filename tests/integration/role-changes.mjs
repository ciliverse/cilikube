import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { chromium } from 'playwright-core'
import { checkAccessibility } from './accessibility.mjs'
import { client, createConsolePage, signIn } from './testClient.mjs'

export async function roleChangeChecks({ url, peer = url, admin, other = admin, changed }) {
  const username = 'role-review'
  const password = 'Roles1!' + randomUUID()
  const email = username + '@example.org'
  const user = { username, email, password, confirmPassword: password }
  const users = 'admin/users'
  const login = () => client(peer)('auth/login', 'POST', { username, password })
  // A rejected creation must not reserve the username or make an account.
  for (const roles of ['viewer,absent', 'editor,admin', 'viewer,viewer']) {
    await admin(users, 'POST', { ...user, roles }, 400)
  }
  await other(users, 'POST', { ...user, roles: 'viewer' })
  const first = await login()
  const userID = first.user.id
  const path = users + '/' + userID
  const profile = token => client(url, token)('profile')
  const revoked = async token => {
    for (const replica of new Set([url, peer])) {
      await client(replica, token)('profile', 'GET', undefined, 401)
    }
  }
  const initial = { email, display_name: 'Reviewed', roles: ['viewer'], expected_roles: ['viewer'] }
  const avatar = '/avatar.svg'
  const directory = await admin(users + '?search=ROLE-REVIEW&status=active&page_size=1')
  assert.equal(directory.pagination.total, 1)
  const entry = directory.data[0]
  assert.equal(entry.id, userID)
  assert.deepEqual(entry.roles, ['viewer'])
  assert(entry.updated_at)
  assert(!Object.keys(entry).some(key => /password|secret|totp|ldap/.test(key)))
  assert.equal((await other(users + '?search=role-review&status=inactive')).pagination.total, 0)
  const empty = await other(users + '?page=2&page_size=1&search=role-review')
  assert.equal(empty.pagination.total, 1)
  assert.deepEqual(empty.data, [])
  await admin(users + '?status=invalid', 'GET', undefined, 400)
  await other(path + '/status', 'PUT', {}, 400)
  await other(path + '/status', 'PUT', { is_active: null }, 400)
  await admin(path, 'PUT', { ...initial, avatar_url: avatar, expected_updated_at: entry.updated_at })
  await other(path, 'PUT', { ...initial, display_name: 'Stale', expected_updated_at: entry.updated_at }, 409)
  for (const roles of [['editor', 'absent'], ['editor', 'admin'], ['editor', 'editor']]) {
    await other(path, 'PUT', { ...initial, roles, display_name: 'Rejected' }, 400)
  }
  const before = await profile(first.token)
  assert.equal(before.display_name, initial.display_name)
  assert.deepEqual(before.roles, ['viewer'])
  const second = await login()
  await other(path, 'PUT', { ...initial, roles: ['editor'] })
  await revoked(first.token)
  await revoked(second.token)
  const editor = await login()
  assert.equal(editor.user.role, 'editor')
  await admin(path, 'PUT', { ...initial, display_name: 'Stale' }, 409)
  const after = await profile(editor.token)
  assert.equal(after.display_name, initial.display_name)
  assert.equal(after.avatar_url, avatar)
  assert.deepEqual(after.roles, ['editor'])

  const membership = { user_id: userID, role_id: (await admin('admin/roles')).roles.find(r => r.name === 'viewer').id }
  await admin('admin/roles/assign', 'POST', membership)
  await revoked(editor.token)
  const combined = await login()
  await other(path, 'PUT', { ...initial, roles: ['editor', 'viewer'], expected_roles: ['viewer', 'editor'] })
  assert.deepEqual((await profile(combined.token)).roles.sort(), ['editor', 'viewer'])
  await other('admin/roles/remove', 'POST', membership)
  await revoked(combined.token)
  const latest = await login()
  await other(path + '/status', 'PUT', { is_active: false })
  await revoked(latest.token)
  assert.equal((await admin(users + '?search=role-review&status=inactive')).pagination.total, 1)
  await admin(path + '/status', 'PUT', { is_active: true })
  await revoked(latest.token)

  // The disposable configuration permits three sessions. Both replicas
  // must agree on the same survivors after simultaneous sign-ins.
  const devices = await Promise.all(Array.from({ length: 6 }, (_, i) =>
    client(i % 2 ? peer : url)('auth/login', 'POST', { username, password })))
  const access = async origin => Promise.all(devices.map(async device => {
    const res = await fetch(new URL('/api/v1/profile', origin), {
      headers: { Authorization: 'Bearer ' + device.token }, redirect: 'error', signal: AbortSignal.timeout(10_000),
    })
    await res.body?.cancel()
    return res.status
  }))
  const statuses = await access(url)
  if (url !== peer) assert.deepEqual(await access(peer), statuses)
  assert.deepEqual(statuses.toSorted(), [200, 200, 200, 401, 401, 401])
  if (changed) await roleConflictBrowser(url, changed, admin, path, initial, username)
}

async function roleConflictBrowser(url, changed, admin, path, initial, username) {
  const browser = await chromium.launch({ executablePath: process.env.CILIKUBE_TEST_CHROMIUM || undefined })
  try {
    const { page, errors } = await createConsolePage(browser, url)
    await signIn(page, 'admin', changed)
    await page.setViewportSize({ width: 320, height: 760 })
    await page.goto('/admin/users')
    const search = page.getByRole('searchbox', { name: /Search username/ })
    await search.fill('no-such-user-in-test')
    await search.press('Enter')
    await page.getByText('No users found.').waitFor()
    await search.fill(username)
    await search.press('Enter')
    await page.getByText('Page 1 · Total 1').waitFor()
    await checkAccessibility(page, 'form[role="search"]')
    await checkAccessibility(page, 'nav[aria-label="User pages"]')
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    const row = page.getByRole('row').filter({ has: page.getByText(username, { exact: true }) })
    const edit = row.getByRole('button', { name: 'Edit', exact: true })
    await edit.click()
    const dialog = page.getByRole('dialog')
    const viewer = dialog.getByRole('button', { name: 'viewer', exact: true })
    const save = dialog.getByRole('button', { name: 'Save', exact: true })
    await viewer.click()
    await dialog.getByText(/signs this user out/).waitFor()
    await checkAccessibility(page, '[role="dialog"]')
    await admin(path, 'PUT', { ...initial, expected_roles: ['editor'] })
    await save.click()
    await dialog.getByText(/This account has changed/).waitFor()
    assert(await save.isDisabled())
    await checkAccessibility(page, '[role="dialog"]')
    await dialog.getByRole('button', { name: 'Cancel', exact: true }).click()
    await row.getByText('viewer', { exact: true }).waitFor()
    await edit.click()
    assert.equal(await viewer.getAttribute('aria-pressed'), 'true')
    assert.equal(await dialog.getByRole('button', { name: 'editor', exact: true }).getAttribute('aria-pressed'), 'false')
    assert(await save.isEnabled())
    assert.deepEqual(errors, [])
  } finally {
    await browser.close()
  }
}
