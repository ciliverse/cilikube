import assert from 'node:assert/strict'
import { createHmac } from 'node:crypto'

export function client(url, token, clusterId) {
  return async (path, method = 'GET', body, status = 200) => {
    const target = new URL('/api/v1/' + path, url)
    if (clusterId) target.searchParams.set('clusterId', clusterId)
    const response = await fetch(target, {
      method, ...(body === undefined ? {} : { body: JSON.stringify(body) }),
      redirect: 'error', signal: AbortSignal.timeout(20_000),
      headers: { 'Content-Type': 'application/json', ...(token && { Authorization: 'Bearer ' + token }) },
    })
    assert.equal(response.status, status, `${method} ${target.pathname} returned ${response.status}, expected ${status}`)
    return (await response.json()).data
  }
}

// Generate a code for the temporary account created by this test. Keep the
// enrollment key, codes and passwords out of assertion messages and traces.
export function authenticator(secret, shift = 0) {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'
  const bits = [...secret].map(c => alphabet.indexOf(c).toString(2).padStart(5, '0')).join('')
  const key = Buffer.from(bits.match(/.{8}/g).map(part => Number.parseInt(part, 2)))
  const counter = Buffer.alloc(8)
  counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30_000) + shift))
  const digest = createHmac('sha1', key).update(counter).digest()
  return String((digest.readUInt32BE(digest.at(-1) & 15) & 0x7fffffff) % 1_000_000).padStart(6, '0')
}

export async function createConsolePage(browser, url, language = 'en') {
  const context = await browser.newContext({ baseURL: url, locale: language === 'zh' ? 'zh-CN' : 'en-US' })
  context.setDefaultTimeout(15_000)
  await context.route('**/*', route => new URL(route.request().url()).origin === url ? route.continue() : route.abort())
  await context.addInitScript(([origin, lang]) => {
    if (location.origin === origin) localStorage.setItem('cilikube_lang', lang)
  }, [url, language])
  const errors = []
  context.on('page', p => p.on('pageerror', error => errors.push(error.message)))
  return { context, errors, page: await context.newPage() }
}

export async function signIn(page, username, value) {
  await page.goto('/login')
  await page.locator('input[autocomplete="username"]').fill(username)
  await page.locator('input[autocomplete="current-password"]').fill(value)
  await page.locator('button[type=submit]').click()
  await page.waitForURL('**/ai')
}
