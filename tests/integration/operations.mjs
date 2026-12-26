import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { once } from 'node:events'
import { readFileSync } from 'node:fs'
import { createServer, request } from 'node:https'
import { join } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'

// Only used with the credential and self-signed CA generated in envtest.mjs.
export function fixtureClient(server, ca, token) {
  assert.match(server, /^https:\/\/127\.0\.0\.1:\d+$/)
  return (path, method = 'GET', body, expected = method === 'POST' ? 201 : 200) => new Promise((resolve, reject) => {
    assert(/^\/apis?\//.test(path))
    const payload = body && JSON.stringify(body)
    const req = request(server + path, {
      method, ca, signal: AbortSignal.timeout(10_000),
      headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'application/json',
        ...(payload && { 'Content-Length': Buffer.byteLength(payload) }) },
    }, res => {
      const chunks = []
      res.on('data', chunk => chunks.push(chunk))
      res.on('error', reject)
      res.on('end', () => {
        let data
        try { data = JSON.parse(Buffer.concat(chunks)) } catch {
          return reject(new Error(`fixture ${method} ${path} returned non-JSON status ${res.statusCode}`))
        }
        if (res.statusCode !== expected) {
          const causes = data?.details?.causes
          const fields = Array.isArray(causes) ? causes.map(c => c?.field) : []
          return reject(new Error(`fixture ${method} ${path} returned ${res.statusCode} ${fields.join(', ')}`))
        }
        resolve(data)
      })
    })
    req.on('error', reject)
    req.end(payload)
  })
}

async function installCRD(api, crd) {
  const path = '/apis/apiextensions.k8s.io/v1/customresourcedefinitions'
  const { name } = crd.metadata
  await api(path, 'POST', crd)
  for (let i = 0; i < 100; i++) {
    const obj = await api(path + '/' + name)
    if (obj.status.conditions?.some(c => c.type === 'Established' && c.status === 'True')) return
    await delay(100)
  }
  throw new Error('CRD not established: ' + name)
}

export async function register(api, group, version, kind, plural, scope = 'Namespaced') {
  await installCRD(api, {
    apiVersion: 'apiextensions.k8s.io/v1', kind: 'CustomResourceDefinition',
    metadata: { name: plural + '.' + group, annotations: { 'api-approved.kubernetes.io': 'unapproved, local integration fixture' } },
    spec: { group, scope, names: { kind, plural }, versions: [{
      name: version, served: true, storage: true, schema: { openAPIV3Schema: { type: 'object', 'x-kubernetes-preserve-unknown-fields': true } },
    }] },
  })
}

const snapshots = 'snapshot.storage.k8s.io'
const marker = 'omitted-fixture-secret'

async function seedOperations(api) {
  await Promise.all([
    register(api, snapshots, 'v1', 'VolumeSnapshot', 'volumesnapshots'),
    register(api, snapshots, 'v1', 'VolumeSnapshotClass', 'volumesnapshotclasses', 'Cluster'),
    register(api, 'aquasecurity.github.io', 'v1alpha1', 'VulnerabilityReport', 'vulnerabilityreports'),
    register(api, 'aquasecurity.github.io', 'v1alpha1', 'ConfigAuditReport', 'configauditreports'),
    register(api, 'wgpolicyk8s.io', 'v1alpha2', 'PolicyReport', 'policyreports'),
    register(api, 'policies.kyverno.io', 'v1', 'PolicyException', 'policyexceptions'),
  ])
  const deployment = await api('/apis/apps/v1/namespaces/default/deployments/api')
  const scope = { kind: 'Deployment', name: 'api', uid: deployment.metadata.uid, apiVersion: 'apps/v1' }
  const ownerReferences = [{ ...scope, controller: true }]
  const namespace = 'default'
  for (const kind of ['VulnerabilityReport', 'ConfigAuditReport']) {
    const apiVersion = 'aquasecurity.github.io/v1alpha1'
    await api('/apis/' + apiVersion + '/namespaces/default/' + kind.toLowerCase() + 's', 'POST', {
      apiVersion, kind, metadata: { namespace, name: 'check-' + kind.toLowerCase(), ownerReferences },
      report: { summary: { criticalCount: 1, highCount: 2, mediumCount: 0, lowCount: 0, unknownCount: 0 }, artifact: { repository: marker } },
    })
  }
  await api('/apis/wgpolicyk8s.io/v1alpha2/namespaces/default/policyreports', 'POST', {
    apiVersion: 'wgpolicyk8s.io/v1alpha2', kind: 'PolicyReport', metadata: { name: 'check-policy', namespace },
    scope: { ...scope, namespace }, results: [{ source: 'Kyverno', result: 'skip', properties: { exceptions: 'maintenance' }, message: marker }],
  })
  await api('/apis/policies.kyverno.io/v1/namespaces/default/policyexceptions', 'POST', {
    apiVersion: 'policies.kyverno.io/v1', kind: 'PolicyException',
    metadata: { name: 'maintenance', namespace, annotations: { 'cilikube.io/exception-expires-at': '2024-04-01T00:00:00Z' } },
  })
  await seedStorage(api)
}

export async function seedStorage(api) {
  const namespace = 'default'
  const driver = 'test.csi.example.org'
  const apiVersion = 'storage.k8s.io/v1'
  await api('/apis/storage.k8s.io/v1/csidrivers', 'POST', { apiVersion, kind: 'CSIDriver', metadata: { name: driver }, spec: {} })
  await api('/apis/storage.k8s.io/v1/storageclasses', 'POST', {
    apiVersion, kind: 'StorageClass', metadata: { name: 'test-csi' }, provisioner: driver, allowVolumeExpansion: true,
  })
  await api('/apis/snapshot.storage.k8s.io/v1/volumesnapshotclasses', 'POST', {
    apiVersion: snapshots + '/v1', kind: 'VolumeSnapshotClass', metadata: { name: 'daily' },
    driver, deletionPolicy: 'Retain', parameters: { token: marker },
  })
  const claims = '/api/v1/namespaces/default/persistentvolumeclaims'
  const refs = { accessModes: ['ReadWriteOnce'], storageClassName: 'test-csi' }
  const capacity = { storage: '10Gi' }
  const claim = await api(claims, 'POST', {
    apiVersion: 'v1', kind: 'PersistentVolumeClaim', metadata: { name: 'db', namespace },
    spec: { ...refs, resources: { requests: capacity }, volumeName: 'test-pv' },
  })
  const pv = await api('/api/v1/persistentvolumes', 'POST', {
    apiVersion: 'v1', kind: 'PersistentVolume', metadata: { name: 'test-pv' },
    spec: { ...refs, capacity, csi: { driver, volumeHandle: marker }, claimRef: { namespace, name: 'db', uid: claim.metadata.uid } },
  })
  // No PV binder or storage backend runs in this sandbox.
  await api('/api/v1/persistentvolumes/test-pv/status', 'PUT', { ...pv, status: { phase: 'Bound' } })
  await api(claims + '/db/status', 'PUT', { ...claim, status: { phase: 'Bound', capacity, accessModes: refs.accessModes } })
  await api('/api/v1/namespaces/default/serviceaccounts', 'POST', { apiVersion: 'v1', kind: 'ServiceAccount', metadata: { name: 'db-reader' } })
  await api('/api/v1/namespaces/default/pods', 'POST', {
    apiVersion: 'v1', kind: 'Pod', metadata: { name: 'test-db-0', namespace },
    spec: { serviceAccountName: 'db-reader', automountServiceAccountToken: false, nodeName: 'fixture-node',
      volumes: [{ name: 'data', persistentVolumeClaim: { claimName: 'db' } }],
      containers: [{ name: 'db', image: 'example.org/test:latest', volumeMounts: [{ name: 'data', mountPath: '/data' }] }] },
  })
  await api('/apis/storage.k8s.io/v1/volumeattachments', 'POST', {
    apiVersion, kind: 'VolumeAttachment', metadata: { name: 'test-attachment' },
    spec: { attacher: driver, nodeName: 'fixture-node', source: { persistentVolumeName: 'test-pv' } },
  })
}

// Short-lived TLS receiver for both contracts. Never read a user certificate,
// URL or token. The browser context itself can access only the sandbox console.
export async function localReceivers(t, dir) {
  const key = join(dir, 'receiver.key')
  const cert = join(dir, 'receiver.crt')
  execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '1', '-keyout', key, '-out', cert,
    '-subj', '/CN=integration', '-addext', 'subjectAltName=IP:127.0.0.1'], { stdio: 'ignore', cwd: dir })
  const token = randomBytes(16).toString('hex')
  const events = []
  const queries = []
  const incident = {}
  const server = createServer({ key: readFileSync(key), cert: readFileSync(cert) }, async (req, res) => {
    if (req.headers.authorization !== 'Bearer ' + token) return res.writeHead(401).end()
    const target = new URL(req.url, 'https://127.0.0.1')
    if (target.pathname === '/audit' && req.method === 'POST') {
      const chunks = []
      for await (const part of req) chunks.push(part)
      const event = JSON.parse(Buffer.concat(chunks))
      events.push({ event, matchesKey: req.headers['idempotency-key'] === event.eventId })
      return res.writeHead(202).end()
    }
    if (target.pathname !== '/loki/api/v1/query_range' || req.headers['x-scope-orgid'] !== 'test-tenant') return res.writeHead(403).end()
    const query = target.searchParams.get('query')
    queries.push(query)
    if (incident.hold && query.includes('inflight-check')) await incident.hold()
    const time = (BigInt(target.searchParams.get('end')) - 1n).toString()
    const stream = { namespace: query.includes('mismatch') ? 'other' : 'default', cluster: 'one', pod: 'deleted-api', container: 'web' }
    if (query.includes('pod="checkout-pod"')) {
      stream.pod = 'checkout-pod'
      if (!query.includes('mislabel')) stream.k8s_pod_uid = incident.uid
    }
    const values = [[time, 'omitted-fixture-secret timeout trace_id=0123456789abcdef']]
    res.writeHead(200, { 'Content-Type': 'application/json' })
    res.end(JSON.stringify({ status: 'success', data: { resultType: 'streams', result: query.includes('missing-log') ? [] : [{ stream, values }] } }))
  })
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  t.after(() => {
    server.closeAllConnections()
    server.close()
  })
  return { base: 'https://127.0.0.1:' + server.address().port, token, cert, events, queries, incident }
}

const claimPath = 'storage/claims/default/db'
const createPath = claimPath + '/snapshots'
const history = 'logs/history?namespace=default'
const reports = 'compliance/reports?namespace=default'
const query = () => ({
  start: new Date(Date.now() - 600_000).toISOString(), end: new Date().toISOString(),
  pod: 'deleted-api', container: 'web', contains: marker, limit: 10,
})

export function draft(claim, name) {
  const version = ({ name, uid, version }) => ({ name, uid, version })
  return { name, claim: version(claim), volume: version(claim.volume), class: version(claim.classes[0]) }
}

export async function snapshotControllerChecks(secondary, fixture, startControllers) {
  const defs = readFileSync(join(process.env.CILIKUBE_TEST_CSI_DIR, 'crds.jsonl'), 'utf8').trim().split('\n')
  assert.equal(defs.length, 6)
  for (const line of defs) await installCRD(fixture, JSON.parse(line))
  await seedStorage(fixture)
  const children = startControllers()
  const path = '/apis/snapshot.storage.k8s.io/v1/namespaces/default/volumesnapshots'
  const source = await secondary(claimPath)
  assert(source.canCreate)
  const preview = await secondary(createPath + '/_preview', 'POST', draft(source, 'controller-check'))
  assert(preview.dryRun && preview.ticket && preview.plan.driver === 'test.csi.example.org')
  assert.equal((await fixture(path)).items.length, 0)
  const submitted = await secondary(createPath, 'POST', { ticket: preview.ticket })
  assert(submitted.submitted)
  for (let i = 0; i < 120; i++) {
    assert(children.every(c => c.exitCode == null && c.signalCode == null), 'snapshot fixture exited early')
    const latest = await fixture(path + '/controller-check')
    if (latest.status?.readyToUse) {
      assert.equal(latest.status.restoreSize, '10Gi')
      assert(latest.status.boundVolumeSnapshotContentName)
      const read = await secondary(claimPath + '?uid=' + source.uid)
      assert(read.snapshots[0].uidMatched && read.snapshots[0].state === 'ready')
      assert(!JSON.stringify(read).includes(marker))
      return
    }
    await delay(300)
  }
  assert.fail('timeout waiting for the simulated CSI snapshot')
}

export async function operationsSettings({ admin }) {
  const names = ['read:compliance', 'read:loghistory', 'read:volumerecovery', 'read:claimdiagnosis', 'write:volumesnapshots']
  const { categories } = await admin('admin/permissions')
  assert.deepEqual(categories.find(c => c.name === 'operations').permissions.map(p => p.name), names)
  const role = { name: 'ops-reviewer', display_name: 'Operations reviewer' }
  await admin('admin/roles', 'POST', { ...role, permissions: ['invalid'] }, 400)
  const created = await admin('admin/roles', 'POST', role)
  const permissions = 'admin/roles/' + created.id + '/permissions'
  await admin(permissions, 'PUT', { permissions: names })
  await admin(permissions, 'PUT', { permissions: [names[1], 'invalid'] }, 400)
  assert.deepEqual((await admin(permissions)).permissions.toSorted(), names.toSorted())
  await admin(permissions, 'PUT', { permissions: [] })
  assert.deepEqual((await admin(permissions)).permissions, [])
  const security = 'settings/security'
  const before = await admin(security)
  assert.equal(before.audit_settings.auto_prune, false)
  await admin(security, 'PUT', { audit_settings: { auto_prune: true } }, 409)
  await admin(security, 'PUT', { audit_settings: { retention_days: 0 } }, 400)
  try {
    await admin(security, 'PUT', { audit_settings: { retention_days: 30 } })
    const after = await admin(security)
    assert.deepEqual(after, { ...before, audit_settings: { ...before.audit_settings, retention_days: 30 } })
    assert.equal((await admin('audit/maintenance')).retentionDays, 30)
  } finally {
    await admin(security, 'PUT', { audit_settings: before.audit_settings })
  }
}

export async function operationsChecks(url, session, fixture, grant) {
  await seedOperations(fixture)
  const { primary, secondary, admin, a } = session
  const report = await primary(reports)
  assert.equal(report.rows.length, 3)
  assert.equal(report.rows.find(r => r.source === 'kyverno').exceptions[0].state, 'declared')
  assert(report.rows.every(r => r.owner.uid && r.owner.name === 'api'))
  assert(!JSON.stringify(report).includes(marker))
  assert.equal((await secondary(reports)).sources.kyverno, 'missing')
  await admin(reports, 'GET', undefined, 400)
  await primary(reports + '&namespace=kube-system', 'GET', undefined, 400)
  await admin(claimPath, 'GET', undefined, 400)
  await secondary(claimPath, 'GET', undefined, 404)
  await primary(claimPath + '?uid=recreated', 'GET', undefined, 409)
  await primary('logs/history', 'POST', query(), 400)
  await primary(history, 'POST', { ...query(), logql: '{}' }, 400)
  await primary(history, 'POST', { ...query(), limit: 0 }, 400)
  assert.equal((await primary(history, 'POST', { ...query(), limit: undefined })).state, 'unconfigured')
  await primary(history + '&namespace=default', 'POST', query(), 400)
  await primary(history, 'POST', null, 400)
  assert.equal((await primary(history, 'POST', query())).state, 'unconfigured')
  const details = await primary(claimPath)
  assert.equal(details.snapshotState, 'ready')
  assert.equal(details.canCreate, true)
  assert.equal(details.attachments[0].node, 'fixture-node')
  assert.equal(details.consumers[0].name, 'test-db-0')
  assert.equal(details.classes[0].name, 'daily')
  assert(!JSON.stringify(details).includes(marker))
  for (const role of ['viewer', 'editor']) {
    const { allowed, other } = await grant(url, session, 'operations-' + role, role, 'default')
    const recovery = await allowed('storage/recovery/default')
    assert(!recovery.full && !recovery.canManage && !recovery.velero && !recovery.locations.length)
    await allowed('storage/recovery/kube-system', 'GET', undefined, 403)
    await allowed('storage/recovery/default/_preview', 'POST', {}, 403)
    await allowed('storage/recovery/default/sample/evidence', 'GET', undefined, 403)
    const restricted = await allowed(claimPath)
    assert(!restricted.canCreate && !restricted.volume && !restricted.driver)
    assert(!JSON.stringify(restricted).includes('fixture-node'))
    assert.equal(restricted.snapshotState, 'restricted')
    await allowed(createPath + '/_preview', 'POST', draft(details, 'forbidden'), 403)
    await allowed(createPath, 'POST', {}, 403)
    await allowed('storage/claims/kube-system/db', 'GET', undefined, 403)
    await allowed('audit/maintenance', 'GET', undefined, 403)
    await allowed('audit/deliveries/1/retry', 'POST', { confirm: true }, 403)
    await allowed('compliance/reports', 'GET', undefined, 403)
    assert.equal((await allowed(reports)).rows.length, 3)
    assert.equal((await allowed(history, 'POST', query())).state, 'unconfigured')
    await allowed('logs/history?namespace=kube-system', 'POST', query(), 403)
    await other(history, 'POST', query(), 403)
    await other(reports, 'GET', undefined, 403)
    await other(claimPath, 'GET', undefined, 403)
  }
  const editor = (await grant(url, session, 'storage-editor', 'editor', '')).allowed
  const viewer = (await grant(url, session, 'storage-viewer', 'viewer', '')).allowed
  assert.equal((await viewer(claimPath)).canCreate, false)
  await viewer(createPath + '/_preview', 'POST', draft(details, 'denied'), 403)
  const preview = createPath + '/_preview'
  const path = '/apis/snapshot.storage.k8s.io/v1/namespaces/default/volumesnapshots'
  await primary(preview, 'POST', { ...draft(details, 'invalid'), metadata: {} }, 400)
  const first = await editor(preview, 'POST', draft(details, 'first'))
  assert(first.dryRun && first.ticket && first.plan.deletionPolicy === 'Retain')
  assert.equal((await fixture(path)).items.length, 0)
  await primary(createPath, 'POST', { ticket: first.ticket }, 409)
  await editor(createPath, 'POST', { ticket: first.ticket, name: 'tampered' }, 400)
  const source = '/api/v1/namespaces/default/persistentvolumeclaims/db'
  const updated = await fixture(source)
  updated.metadata.labels = { changed: 'true' }
  await fixture(source, 'PUT', updated)
  await editor(createPath, 'POST', { ticket: first.ticket }, 409)
  assert.equal((await fixture(path)).items.length, 0)
  const fresh = await editor(claimPath)
  const next = await editor(preview, 'POST', draft(fresh, 'first'))
  const result = await editor(createPath, 'POST', { ticket: next.ticket })
  assert(result.submitted && result.clusterId === a)
  await editor(createPath, 'POST', { ticket: next.ticket }, 409)
  const items = (await fixture(path)).items
  assert.equal(items.length, 1)
  assert.equal(items[0].spec.source.persistentVolumeClaimName, 'db')
  assert.equal(items[0].metadata.annotations['cilikube.io/source-pvc-uid'], fresh.uid)
  const snap = (await viewer(claimPath)).snapshots[0]
  assert(snap.uidMatched && snap.state === 'pending')
  const events = await admin('audit/logs?object_uid=' + fresh.uid + '&page_size=100')
  assert(events.logs.some(row => row.details.change_stage === 'applied' && row.details.cluster_id === a))
  assert(!JSON.stringify(events).includes(next.ticket))
  const maintenance = await admin('audit/maintenance')
  assert(maintenance.database && !maintenance.enabled && !maintenance.autoPrune && maintenance.retentionDays === 90)
  await admin('audit/deliveries/1/retry', 'POST', {}, 400)
  await admin('audit/deliveries/1/retry', 'POST', { confirm: true }, 409)
  return fresh.uid
}

export async function receiverChecks(session, receiver) {
  const { primary, secondary, admin } = session
  const { events, queries } = receiver
  assert((await admin('audit/maintenance')).enabled)
  const log = await primary(history, 'POST', query())
  assert.equal(log.state, 'ready')
  assert.equal(log.lines[0].pod, 'deleted-api')
  assert.equal(log.lines[0].traceLink, 'https://traces.example/trace/0123456789abcdef')
  assert.equal(queries[0], '{namespace="default",pod="deleted-api",container="web",cluster="one"} |= "' + marker + '"')
  assert.equal((await secondary(history, 'POST', query())).state, 'unconfigured')
  const mixed = await primary(history, 'POST', { ...query(), contains: 'mismatch' })
  assert.equal(mixed.state, 'invalid')
  assert.equal(mixed.lines.length, 0)
  assert.equal(queries.length, 2)
  for (let i = 0; i < 80 && !events.some(e => e.event.resource === 'logs'); i++) await delay(100)
  assert(events.some(e => e.event.resource === 'logs' && e.event.method === 'POST' && e.event.clusterId === session.a))
  assert(events.every(e => e.matchesKey && e.event.schema === 'cilikube.audit.v1'))
  assert(!events.some(e => e.event.resource === 'storage'), 'previous events must not be backfilled')
  assert(!JSON.stringify(events).includes(marker))
  const audit = await admin('audit/logs?page_size=100')
  assert(!JSON.stringify(audit).includes(marker))
  assert(audit.logs.some(row => row.path === '/api/v1/logs/history' && row.resource_id === 'read'))
}
