import assert from 'node:assert/strict'
import { chromium } from 'playwright-core'
import { client, createConsolePage, signIn } from './testClient.mjs'

const ns = '/api/v1/namespaces/default/'
const apps = '/apis/apps/v1/namespaces/default/'
const title = 'CheckoutLatencyHigh'
const marker = 'omitted-fixture-secret'
const labels = { app: 'checkout' }
const ref = obj => ({
  apiVersion: obj.apiVersion, kind: obj.kind, controller: true, name: obj.metadata.name, uid: obj.metadata.uid,
})

async function sample(api) {
  await api(ns + 'serviceaccounts', 'POST', { apiVersion: 'v1', kind: 'ServiceAccount', metadata: { name: 'incident' } })
  const spec = {
    serviceAccountName: 'incident', automountServiceAccountToken: false,
    containers: [{ name: 'web', image: 'example.org/sample:1' }],
  }
  const controller = { replicas: 1, selector: { matchLabels: labels }, template: { metadata: { labels }, spec } }
  const deploy = await api(apps + 'deployments', 'POST', {
    apiVersion: 'apps/v1', kind: 'Deployment', metadata: { name: 'checkout', labels }, spec: controller,
  })
  const rs = await api(apps + 'replicasets', 'POST', {
    apiVersion: 'apps/v1', kind: 'ReplicaSet', metadata: { name: 'checkout-rs', labels, ownerReferences: [ref(deploy)] }, spec: controller,
  })
  const pod = () => api(ns + 'pods', 'POST', {
    apiVersion: 'v1', kind: 'Pod', metadata: { name: 'checkout-pod', labels, ownerReferences: [ref(rs)] }, spec,
  })
  const uid = (await pod()).metadata.uid
  return { deploy, uid, replace: async () => {
    await api(ns + 'pods/checkout-pod', 'DELETE', { kind: 'DeleteOptions', apiVersion: 'v1', gracePeriodSeconds: 0, preconditions: { uid } })
    return (await pod()).metadata.uid
  } }
}

export async function investigateAlert({ url, changed, a, api, receiver }) {
  const { deploy, uid, replace } = await sample(api)
  receiver.incident.uid = uid
  const startsAt = new Date(Date.now() - 90_000).toISOString()
  const alert = {
    startsAt, status: 'firing', fingerprint: 'checkout-latency',
    labels: { alertname: title, severity: 'critical', namespace: 'default', pod: 'checkout-pod', pod_uid: uid, container: 'web' },
    annotations: { summary: 'Synthetic checkout latency' },
  }
  const send = at => client(url, receiver.alertToken)('integrations/alertmanager/' + a, 'POST',
    { alerts: [{ ...alert, startsAt: at }] })
  await send(startsAt)
  const browser = await chromium.launch({ executablePath: process.env.CILIKUBE_TEST_CHROMIUM || undefined })
  try {
    const { page, errors } = await createConsolePage(browser, url)
    await signIn(page, 'admin', changed)
    const link = name => page.getByRole('link', { name, exact: true })
    const submit = page.locator('form button[type=submit]')
    const filter = page.locator('form input[type=search]')
    await page.setViewportSize({ width: 320, height: 760 })
    await page.goto('/alerts?source=alertmanager&targetCluster=' + a)
    const card = page.getByRole('article').filter({ hasText: title })
    await card.getByRole('link', { name: 'Log history' }).click()
    await page.getByText(/Current identities match/).waitFor()
    const incident = new URL(page.url())
    assert.equal(incident.searchParams.get('podUid'), uid)
    assert.equal(incident.searchParams.get('at'), startsAt)
    assert.equal(incident.searchParams.get('targetCluster'), a)
    const workload = new URL(await link('checkout').getAttribute('href'), url)
    assert.equal(workload.pathname, '/deployments/default/checkout')
    assert.equal(workload.searchParams.get('evidenceUid'), deploy.metadata.uid)
    assert.equal(workload.searchParams.get('targetCluster'), a)
    const byObject = new URL(await link('Deployment audit').getAttribute('href'), url)
    assert.equal(byObject.searchParams.get('object_uid'), deploy.metadata.uid)
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    await filter.fill(marker)
    const req = page.waitForRequest(r => new URL(r.url()).pathname === '/api/v1/logs/history')
    await submit.click()
    const request = await req
    const body = request.postDataJSON()
    assert.equal(body.podUid, uid)
    assert.equal(body.contains, marker)
    assert.equal(Date.parse(body.start), Math.floor(Date.parse(startsAt) / 60000) * 60000 - 900_000)
    const trace = page.getByRole('link', { name: /Trace 0123456789abcdef/ })
    assert.equal(await trace.getAttribute('href'), 'https://traces.example/trace/0123456789abcdef')
    assert(!page.url().includes(marker) && !request.url().includes(marker))
    assert(receiver.queries.at(-1).includes('k8s_pod_uid="' + uid + '"'))
    const auditURL = new URL(await link('Pod audit').getAttribute('href'), url)
    assert.equal(auditURL.searchParams.get('object_uid'), uid)
    assert.equal(auditURL.searchParams.get('cluster_id'), a)
    assert.equal(auditURL.searchParams.get('namespace'), 'default')
    assert.equal(Date.parse(auditURL.searchParams.get('start')), Date.parse(body.start))
    assert.equal(Date.parse(auditURL.searchParams.get('end')) + 60_000, Date.parse(body.end))
    const auditWindow = page.waitForEvent('popup')
    await link('Pod audit').click()
    const audit = await auditWindow
    await audit.waitForURL(auditURL.href)
    await audit.getByRole('heading', { level: 1 }).waitFor()
    await audit.close()
    const { token } = await client(url)('auth/login', 'POST', { username: 'admin', password: changed })
    const events = await client(url, token)('audit/logs?object_uid=' + uid)
    assert(events.logs.some(l => l.path === '/api/v1/logs/history' && l.details.cluster_id === a))
    assert(!JSON.stringify(events).includes(marker))
    assert(!JSON.stringify(receiver.events).includes(marker))
    assert(!await page.evaluate(() => JSON.stringify([history.state, localStorage, sessionStorage]).includes('omitted-fixture-secret')))
    await filter.fill('missing-log')
    await submit.click()
    await page.getByText(/No matching entries/).waitFor()
    await filter.fill('mislabel')
    await submit.click()
    await page.getByText(/Source or scope not verified/).waitFor()
    assert.equal(await trace.count(), 0)
    const current = await replace()
    assert.notEqual(current, uid)
    await page.getByRole('button', { name: 'Verify identity' }).click()
    await page.getByText(/same-name resource was replaced/).waitFor()
    assert.equal(await link('checkout').count(), 0)
    await filter.fill('')
    await submit.click()
    await trace.waitFor()
    assert.equal(new URL(page.url()).searchParams.get('podUid'), uid)
    await link('Original alert').click()
    await card.waitFor()
    await send(new Date().toISOString())
    await page.reload()
    await page.getByText(/original alert is unavailable/).waitFor()
    assert.equal(await card.count(), 0)
    assert.deepEqual(errors, [])
  } finally {
    await browser.close()
  }
}
