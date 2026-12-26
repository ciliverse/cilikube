import assert from 'node:assert/strict'
import { test } from 'node:test'
import { canRetryDelivery, validAuditRetention } from '../src/lib/auditMaintenance.ts'

test('retention accepts only bounded integers, retry requires a live, eligible delivery', () => {
  for (const days of [1, 90, 3650]) assert(validAuditRetention(days))
  for (const days of [0, -5, 1.5, 3651, NaN, '90']) assert(!validAuditRetention(days))
  const data = { enabled: true, database: true, recent: [{ auditId: 5, canRetry: true }, { auditId: 4, canRetry: false }] }
  assert(canRetryDelivery(data, 5))
  for (const id of [0, 4, 6, NaN]) assert(!canRetryDelivery(data, id))
  for (const change of [{ enabled: false }, { database: false }, { recent: [] }]) assert(!canRetryDelivery({ ...data, ...change }, 5))
})
