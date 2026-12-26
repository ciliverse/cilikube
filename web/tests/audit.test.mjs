import { test } from 'node:test'
import assert from 'node:assert/strict'
import { auditDownload, auditParams, auditWindow, localMinute, readAuditFilters, validAuditFilters } from '../src/lib/audit.ts'

test('audit filters retain only supported keys and reject malformed correlation IDs', () => {
  const filters = readAuditFilters(new URLSearchParams('cluster_id=c1&namespace=default&object_uid=abc&token=hidden'))
  assert.deepEqual(auditParams(filters), { cluster_id: 'c1', namespace: 'default', object_uid: 'abc' })
  assert(validAuditFilters(filters))
  assert(!validAuditFilters({ ...filters, denials_only: 'unsupported' }))
  assert.deepEqual(auditParams(readAuditFilters(new URLSearchParams('denials_only=false'))), {})
  assert.deepEqual(auditParams(readAuditFilters(new URLSearchParams('denials_only=true'))), { denials_only: 'true' })
  assert(!validAuditFilters({ ...filters, approval_id: 'wrong' }))
  assert(!validAuditFilters({ ...filters, user_id: '-1' }))
  assert(validAuditFilters({ ...filters, batch_id: '94ab6db9-adf8-4c88-b57a-d35ce7ca7673' }))
})

test('audit presets move with time and a fixed window covers its final minute', () => {
  const now = Date.parse('2026-12-25T04:00:07Z')
  const live = { hours: 1 }
  assert.deepEqual(auditWindow(live, now), { start_time: '2026-12-25T03:00:07.000Z', end_time: '2026-12-25T04:00:07.000Z' })
  assert.notEqual(auditWindow(live, now + 60_000).end_time, auditWindow(live, now).end_time)
  const minute = localMinute(new Date(now))
  const fixed = auditWindow({ hours: 0, start: minute, end: minute })
  assert.equal(fixed.start_time, '2026-12-25T04:00:00.000Z')
  assert.equal(fixed.end_time, '2026-12-25T04:00:59.999Z')
  assert.equal(auditWindow({ hours: 0, start: minute, end: '' }), undefined)
  assert.equal(auditWindow({ hours: 0, start: minute, end: localMinute(new Date(now - 60_000)) }), undefined)
})

test('audit export keeps the current page and object links without request or personal data', () => {
  const row = {
    id: 1, ip_address: 'hidden', user_id: 123456, username: 'hidden', path: '/hidden', user_agent: 'hidden',
    details: { cluster_id: 'c1', object_uid: 'abc', batch_id: 'xyz', object_name: 'hidden',
      request_body: { password: 'hidden' }, query: 'hidden', changes: [
        { field: 'spec.replicas', values: ['1', '2', '2'] },
        { field: 'spec.minReadySeconds', values: ['3', 'hidden', '3'] },
        { field: 'spec.template.spec.containers.0.image', values: ['hidden'] },
      ] },
  }
  const output = auditDownload({ page: 2, page_size: 50, total: 51, logs: [row] }, auditWindow({ hours: 24 }))
  assert.equal(output.scope, 'page')
  assert.equal(output.page, 2)
  assert.equal(output.total, 51)
  assert.equal(output.rows[0].objectUid, 'abc')
  assert.equal(output.rows[0].batchId, 'xyz')
  assert.deepEqual(output.rows[0].changes[0].values, ['1', '2', '2'])
  assert(!JSON.stringify(output).includes('hidden'))
  assert(!JSON.stringify(output).includes('123456'))
  assert.equal(row.details.changes[1].values[1], 'hidden')
})
