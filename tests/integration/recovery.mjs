import assert from 'node:assert/strict'
import { checkAccessibility } from './accessibility.mjs'
import { execFileSync } from 'node:child_process'
import { cpSync, mkdirSync, mkdtempSync, rmSync } from 'node:fs'
import { readFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { register } from './operations.mjs'

const root = resolve(import.meta.dirname, '../..')
const path = 'storage/recovery/default'
const url = '/apis/velero.io/v1/namespaces/velero/'
const mover = '/apis/velero.io/v2alpha1/namespaces/velero/'
const sampleKey = 'cilikube.io/recovery-sample'
const ref = ({ name, uid, version }) => ({ name, uid, version })
const marker = 'omitted-fixture-secret'

async function createRestoredVolume(api, op) {
  const ns = '/api/v1/namespaces/' + op.target
  const metadata = { name: 'db', namespace: op.target, labels: { [sampleKey]: 'true', 'velero.io/restore-name': op.id } }
  const volumeName = 'volume-' + op.target
  const capacity = { storage: '10Gi' }
  const options = { accessModes: ['ReadWriteOnce'], storageClassName: 'test-csi' }
  const claim = await api(ns + '/persistentvolumeclaims', 'POST', { apiVersion: 'v1', kind: 'PersistentVolumeClaim', metadata,
    spec: { ...options, volumeName, resources: { requests: capacity } } })
  const pv = await api('/api/v1/persistentvolumes', 'POST', { apiVersion: 'v1', kind: 'PersistentVolume', metadata: { name: volumeName },
    spec: { ...options, capacity, csi: { driver: 'test.csi.example.org', volumeHandle: marker },
      claimRef: { name: 'db', namespace: op.target, uid: claim.metadata.uid } } })
  await api('/api/v1/persistentvolumes/' + volumeName + '/status', 'PUT', { ...pv, status: { phase: 'Bound' } })
  await api(ns + '/persistentvolumeclaims/db/status', 'PUT', { ...claim, status: { phase: 'Bound', capacity, accessModes: options.accessModes } })
  await api(ns + '/serviceaccounts', 'POST', { apiVersion: 'v1', kind: 'ServiceAccount', metadata: { name: 'probe' } })
  const pod = await api(ns + '/pods', 'POST', {
    apiVersion: 'v1', kind: 'Pod', metadata: { name: 'reader', namespace: op.target },
    spec: { serviceAccountName: 'probe', automountServiceAccountToken: false, nodeName: 'fixture-node',
      securityContext: { runAsNonRoot: true, seccompProfile: { type: 'RuntimeDefault' } },
      volumes: [{ name: 'sample', persistentVolumeClaim: { claimName: 'db' } }],
      containers: [{ name: 'probe', image: 'example.org/fixture:1', volumeMounts: [{ name: 'sample', mountPath: '/data' }],
        securityContext: { allowPrivilegeEscalation: false, capabilities: { drop: ['ALL'] } } }] },
  })
  await api(ns + '/pods/reader/status', 'PUT', { ...pod,
    status: { phase: 'Running', conditions: [{ type: 'Ready', status: 'True' }] } })
}

// The Kubernetes API, dry-run admission, marker files and application database
// are real. A local fixture stands in for Velero, the PV binder and kubelet.
export async function volumeChecks(session, api) {
  const { primary, secondary } = session
  assert.equal((await secondary(path)).sources.backups, 'missing')
  await Promise.all(['BackupStorageLocation', 'Backup', 'Restore', 'PodVolumeBackup', 'DataUpload', 'DataDownload']
    .map(kind => register(api, 'velero.io', kind.startsWith('Data') ? 'v2alpha1' : 'v1', kind, kind.toLowerCase() + 's')))
  await api('/api/v1/namespaces', 'POST', { apiVersion: 'v1', kind: 'Namespace', metadata: { name: 'velero' } })
  await api(url + 'backupstoragelocations', 'POST', {
    apiVersion: 'velero.io/v1', kind: 'BackupStorageLocation', metadata: { name: 'samples' },
    spec: { credential: { name: marker }, config: { key: marker } }, status: { phase: 'Available' },
  })
  const source = '/api/v1/namespaces/default/persistentvolumeclaims/db'
  const pvc = await api(source)
  pvc.metadata.labels[sampleKey] = 'true'
  await api(source, 'PUT', pvc)
  const data = await primary(path)
  assert.equal(data.claims[0].sample, true)
  assert.equal(data.snapshots[0].identity, 'matched')
  assert(!JSON.stringify(data).includes(marker))
  const location = ref(data.locations[0])
  const dir = mkdtempSync(join(tmpdir(), 'ck-drill-'))
  try {
    const tool = join(dir, 'check')
    execFileSync('go', ['build', '-o', tool, './cmd/volume-check'], { cwd: root })
    const src = join(dir, 'sample')
    const dst = join(dir, 'target')
    mkdirSync(src)
    const sample = JSON.parse(execFileSync(tool, ['-seed', '-dir', src]))
    const body = { action: 'backup', source: ref(data.claims[0]), location, sample }
    await primary(path + '/_preview', 'POST', { ...body, extra: {} }, 400)
    const preview = await primary(path + '/_preview', 'POST', body)
    assert.equal((await api(url + 'backups')).items.length, 0)
    await secondary(path, 'POST', { ticket: preview.ticket }, 409)
    const result = await primary(path, 'POST', { ticket: preview.ticket })
    await primary(path, 'POST', { ticket: preview.ticket }, 409)
    const backup = await api(url + 'backups/' + result.id)
    assert.deepEqual(backup.spec.includedResources, ['persistentvolumeclaims'])
    assert(backup.spec.snapshotMoveData && backup.spec.snapshotVolumes)
    assert.equal(backup.spec.labelSelector.matchLabels[sampleKey], 'true')
    // Simulate an object-store copy of a uniquely stamped file.
    const archive = join(dir, 'archive')
    cpSync(src, archive, { recursive: true })
    const status = { phase: 'Completed', startTimestamp: sample.sampleAt, completionTimestamp: new Date().toISOString() }
    const completed = await api(url + 'backups/' + result.id, 'PUT', { ...backup, status })
    const onlyConfig = (await primary(path)).points[0]
    assert(!onlyConfig.canRestore && onlyConfig.volumes.length === 0)
    const labels = { 'velero.io/backup-uid': result.uid, 'velero.io/pvc-uid': body.source.uid }
    await api(mover + 'datauploads', 'POST', {
      apiVersion: 'velero.io/v2alpha1', kind: 'DataUpload', metadata: { name: 'upload', labels },
      spec: { sourceNamespace: 'default', sourcePVC: 'db' }, status: { phase: 'Completed', snapshotID: marker },
    })
    const ready = (await primary(path)).points[0]
    assert(ready.canRestore && ready.volumes[0].hasData)
    assert(!JSON.stringify(ready).includes(marker))
    const target = 'ck-drill-test'
    const restore = { action: 'restore', location, source: ref(ready), target, rpo: 3600, rto: 3600 }
    await primary(path + '/_preview', 'POST', { ...restore, target: 'default' }, 400)
    const stale = await primary(path + '/_preview', 'POST', restore)
    const partial = await api(url + 'backups/' + result.id, 'PUT', { ...completed, status: { ...status, phase: 'PartiallyFailed' } })
    assert(!(await primary(path)).points[0].canRestore)
    await primary(path, 'POST', { ticket: stale.ticket }, 422)
    await api(url + 'backups/' + result.id, 'PUT', { ...partial, status })
    restore.source = ref((await primary(path)).points[0])
    const next = await primary(path + '/_preview', 'POST', restore)
    await api('/api/v1/namespaces/' + target, 'GET', undefined, 404)
    assert.equal((await api(url + 'restores')).items.length, 0)
    const op = await primary(path, 'POST', { ticket: next.ticket })
    await primary(path + '/_preview', 'POST', restore, 409)
    const drill = await api(url + 'restores/' + op.id)
    assert.deepEqual(drill.spec.includedResources, ['persistentvolumeclaims', 'datauploads.velero.io'])
    assert.deepEqual(drill.spec.namespaceMapping, { default: target })
    assert.equal(drill.spec.includeClusterResources, false)
    const policy = await api('/apis/networking.k8s.io/v1/namespaces/' + target + '/networkpolicies/ck-deny-all')
    assert.deepEqual(policy.spec.policyTypes, ['Ingress', 'Egress'])
    assert(!policy.spec.ingress && !policy.spec.egress)
    const evidence = path + '/' + op.id + '/evidence'
    await secondary(evidence, 'GET', undefined, 404)
    await primary(evidence.replace('/default/', '/kube-system/'), 'GET', undefined, 404)
    await primary(path + '/' + result.id + '/evidence', 'GET', undefined, 404)
    const before = await primary(evidence)
    assert.equal(before.mode, 'unverified')
    assert.equal(before.result, undefined)
    assert.equal(before.inventory.filter(item => item.state === 'unrecorded').length, 3)
    const check = path + '/' + op.id + '/verify'
    await api(url + 'restores/' + op.id, 'PUT', { ...drill, status })
    await primary(check, 'POST', { sample, pod: 'reader', simulated: true }, 422)
    cpSync(archive, dst, { recursive: true })
    await createRestoredVolume(api, op)
    await api(mover + 'datadownloads', 'POST', { apiVersion: 'velero.io/v2alpha1', kind: 'DataDownload',
      metadata: { name: 'download', labels: { 'velero.io/restore-uid': op.uid } },
      spec: { targetVolume: { namespace: target, pvc: 'db' }, sourceNamespace: 'default' }, status: { phase: 'Completed' } })
    const verify = { sample: JSON.parse(execFileSync(tool, ['-dir', dst])), pod: 'reader', simulated: true }
    const outcome = await primary(check, 'POST', verify)
    assert.equal(outcome.state, 'passed')
    await primary(check, 'POST', verify, 409)
    const refreshed = await primary(path)
    assert(refreshed.runs[0].verifiedAt && refreshed.runs[0].simulated)
    assert(refreshed.runs[0].checksumOK && refreshed.runs[0].readWriteOK && refreshed.runs[0].appReady)
    assert(outcome.rpoSeconds > 0 && outcome.rtoSeconds > 0)
    assert(!JSON.stringify(refreshed).includes(sample.sha256))
    const record = await primary(evidence)
    assert.equal(record.schema, 'cilikube.volume-drill.v1')
    assert.equal(record.uid, op.uid)
    assert.equal(record.mode, 'simulated')
    assert.equal(record.backupUid, result.uid)
    assert.equal(record.claimUid, body.source.uid)
    assert(record.uploadUid && record.downloadUid && record.backupCompletedAt)
    assert(record.result.checksumOK && record.result.rpoMet && record.result.rtoMet)
    assert.equal(record.inventory.length, 5)
    assert(record.inventory.every(item => item.uid && item.state === 'present'))
    assert(!JSON.stringify(record).includes(marker) && !JSON.stringify(record).includes(sample.sha256))

    // Only delete this disposable fixture's exact Pod. The evidence report
    // must preserve the old UID and never classify a replacement as owned.
    const probe = record.inventory.find(item => item.kind === 'Pod')
    const pods = '/api/v1/namespaces/' + op.target + '/pods'
    const actual = await api(pods + '/' + probe.name)
    assert.equal(actual.metadata.uid, probe.uid)
    await api(pods + '/' + probe.name, 'DELETE', {
      apiVersion: 'v1', kind: 'DeleteOptions', gracePeriodSeconds: 0, preconditions: { uid: probe.uid },
    })
    const removed = await primary(evidence)
    assert.equal(removed.inventory.find(item => item.kind === 'Pod').state, 'absent')
    const replacement = await api(pods, 'POST', { apiVersion: 'v1', kind: 'Pod', metadata: { name: probe.name }, spec: actual.spec })
    const after = await primary(evidence)
    assert.deepEqual(after.result, record.result)
    assert.equal(after.inventory.find(item => item.kind === 'Pod').state, 'changed')
    assert(!JSON.stringify(after).includes(replacement.metadata.uid))
    assert.equal((await api(source)).metadata.uid, body.source.uid)
  } finally { rmSync(dir, { recursive: true, force: true }) }
}

export async function drillDialog(page) {
  await page.getByRole('button', { name: 'Drill evidence', exact: true }).waitFor()
  await checkAccessibility(page, 'main')
  await page.getByRole('button', { name: 'Drill evidence', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Drill evidence' })
  await dialog.getByText('Simulated drill', { exact: true }).waitFor()
  await dialog.getByText('Identity or ownership changed', { exact: true }).waitFor()
  assert.equal(await dialog.getByText('Met', { exact: true }).count(), 2)
  await checkAccessibility(page, '[role="dialog"]')
  assert(await dialog.evaluate(node => node.scrollWidth <= node.clientWidth &&
    Array.from(node.querySelectorAll('div.overflow-auto')).every(element => element.scrollWidth <= element.clientWidth)))
  const [download] = await Promise.all([
    page.waitForEvent('download'), dialog.getByRole('button', { name: 'Export JSON' }).click(),
  ])
  const record = JSON.parse(await readFile(await download.path(), 'utf8'))
  assert.equal(record.schema, 'cilikube.volume-drill.v1')
  assert.equal(record.mode, 'simulated')
  assert.equal(record.inventory.find(row => row.kind === 'Pod').state, 'changed')
  assert(record.result.rpoMet && record.result.rtoMet)
  assert(record.unchecked.includes('physicalReclamation'))
  assert(!JSON.stringify(record).includes(marker))
  await page.keyboard.press('Escape')
  await dialog.waitFor({ state: 'detached' })
}
