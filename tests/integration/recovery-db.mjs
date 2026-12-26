import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { client } from './testClient.mjs'
import { draft } from './operations.mjs'

// Called only by ha.test.mjs. The fixture creates a private PostgreSQL on a
// socket in a disposable directory and checks its Docker mount before exec.
// Fixed database and archive names. Never accept a DSN or a backup from disk.
export async function restoreDatabase({ pg, startReplica, source, token, changed, clusterId, projectId, api }) {
  const target = 'ck_restore_test'
  const archive = '/tmp/ck-rehearsal.dump'
  const sql = (db, query) => pg('psql', '-XAt', '-v', 'ON_ERROR_STOP=1', '-d', db, '-c', query).toString().trim()
  const restored = query => sql(target, query)
  const login = (url, username, password) => client(url)('auth/login', 'POST', { username, password })
  const sourceAdmin = client(source.url, token, clusterId)
  const username = 'recovery-reader'
  const password = 'Drill1!' + randomUUID()
  await sourceAdmin('admin/users', 'POST', {
    username, roles: 'viewer', email: username + '@example.org', password, confirmPassword: password,
  })
  const reader = await login(source.url, username, password)
  const grant = await sourceAdmin('admin/access-grants', 'POST', {
    user_id: reader.user.id, cluster_id: clusterId, namespace: 'default',
  })
  await sourceAdmin('admin/access-grants/' + grant.id, 'DELETE')
  const locked = { unrestricted: false, grants: [] }
  assert.deepEqual(await client(source.url, reader.token)('me/access'), locked)

  // A rollback must not make a pending confirmation usable again.
  const claim = 'storage/claims/default/db'
  const submit = claim + '/snapshots'
  const old = await sourceAdmin(submit + '/_preview', 'POST', draft(await sourceAdmin(claim), 'dr-before-backup'))
  const snapshots = async () => (await api('/apis/snapshot.storage.k8s.io/v1/namespaces/default/volumesnapshots'))
    .items.map(obj => obj.metadata.uid).sort()
  const originals = await snapshots()
  const ledger = "SELECT id, status, revision, (SELECT count(*) FROM rollout_events e WHERE e.rollout_id = r.id) FROM upgrade_rollouts r ORDER BY id"
  const history = sql('postgres', ledger)
  assert(history.includes('|succeeded|'))
  const auditPath = 'audit/logs?object_uid=' + projectId
  const prior = (await sourceAdmin(auditPath)).logs.find(row => row.path === '/api/v1/admin/projects')
  assert(prior?.id)
  const captured = performance.now()
  pg('pg_dump', '--format=custom', '--file', archive, 'postgres')
  pg('pg_restore', '--list', archive)
  const marker = await sourceAdmin('admin/teams', 'POST', { name: 'After backup' })
  const began = performance.now()
  pg('createdb', '--template=template0', target)
  pg('pg_restore', '--exit-on-error', '--single-transaction', '--no-owner', '-d', target, archive)
  assert.equal(restored('SELECT current_database()'), target)
  for (const table of ['replicas', 'user_sessions', 'confirmations', 'audit_deliveries']) {
    assert(Number(restored('SELECT count(*) FROM ' + table)) > 0, 'Missing backup fixture for ' + table)
  }
  // Simulate one interrupted delivery on the copy only. Keep the event ID
  // and history for human reconciliation with the receiver.
  restored("UPDATE audit_deliveries SET state = 'sending' WHERE audit_id = (SELECT min(audit_id) FROM audit_deliveries)")
  restored(`BEGIN;
    DO $$ BEGIN IF current_database() <> 'ck_restore_test' THEN RAISE EXCEPTION 'wrong target'; END IF; END $$;
    TRUNCATE replicas, job_leases, user_sessions, auth_challenges, confirmations;
    UPDATE audit_deliveries SET state='failed', issue='recovery_review', lease=''
      WHERE state IN ('pending', 'retry', 'sending');
    COMMIT`)
  const reviewed = restored("SELECT event_id, attempts FROM audit_deliveries WHERE issue='recovery_review' ORDER BY audit_id")
  assert(reviewed.length > 0)
  for (const table of ['replicas', 'job_leases', 'user_sessions', 'auth_challenges', 'confirmations']) {
    assert.equal(restored('SELECT count(*) FROM ' + table), '0')
  }

  let firstReady
  for (let attempt = 0; attempt < 2; attempt++) {
    const instance = await startReplica({ database: target, rehearsal: true })
    try {
      for (const stale of [reader.token, token]) {
        await client(instance.url, stale)('profile', 'GET', undefined, 401)
      }
      const admin = await login(instance.url, 'admin', changed)
      const read = client(instance.url, admin.token, clusterId)
      assert.equal(await read('clusters/active'), clusterId)
      assert.equal((await read('admin/availability')).replicas.length, 1)
      assert.equal((await read('me/projects/' + projectId)).namespaceCount, 2)
      assert(!(await read('admin/teams')).some(row => row.id === marker.id))
      assert((await read(auditPath)).logs.some(row => row.id === prior.id && row.path === prior.path))
      await read(submit, 'POST', { ticket: old.ticket }, 409)
      assert.deepEqual(await snapshots(), originals)
      const account = await login(instance.url, username, password)
      const restricted = client(instance.url, account.token, clusterId)
      assert.deepEqual(await restricted('me/access'), locked)
      assert.deepEqual(await restricted('clusters'), [])
      await restricted('namespaces/default/configmaps', 'GET', undefined, 403)
      await restricted('admin/availability', 'GET', undefined, 403)
      assert.equal(restored(ledger), history)
      assert.equal(restored("SELECT event_id, attempts FROM audit_deliveries WHERE issue='recovery_review' ORDER BY audit_id"), reviewed)
      firstReady ??= performance.now()
    } finally {
      await instance.stop()
    }
  }
  // The source remains independent. Its sessions and post-backup rows survive.
  assert((await sourceAdmin('admin/teams')).some(row => row.id === marker.id))
  assert.equal(await sourceAdmin('clusters/active'), clusterId)
  assert.equal(sql('postgres', ledger), history)
  assert.deepEqual(await client(source.url, reader.token)('me/access'), locked)
  console.info('Isolated PostgreSQL rehearsal, ms from dump start to restore start and from restore start to verified access:',
    Math.ceil(began - captured), Math.ceil(firstReady - began))
}
