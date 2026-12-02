// @ts-expect-error Node's built-in modules are available without @types/node.
import { test } from 'node:test'
// @ts-expect-error Node's built-in modules are available without @types/node.
import assert from 'node:assert/strict'
import { observedTime, quotaSummary } from './quota.ts'
import type { QuotaPool } from './types.ts'

const pool = { limit_value: 10, used_value: 5, unit: '次', measurement: 'calibrated' } as QuotaPool
test('any unknown measurement stays unknown, including a zero used value without a limit', () => {
  for (const input of [undefined, { ...pool, limit_value: null, used_value: 0 }, { ...pool, used_value: null },
    { ...pool, measurement: 'unknown' as const }]) {
    assert.deepEqual(quotaSummary(input), { text: '未知', available: null, fraction: null, level: 'unknown' })
  }
})
test('known quota accounts for reserved work, bounds availability at zero and reports occupancy', () => {
  assert.deepEqual(quotaSummary(pool, 3), { text: '余量 2 次', available: 2, fraction: 0.8, level: 'quota_low' })
  assert.deepEqual(quotaSummary(pool, 7), { text: '余量 0 次', available: 0, fraction: 1, level: 'quota_empty' })
  assert.equal(quotaSummary({ ...pool, used_value: 0 }).level, 'quota_ready')
  assert.equal(quotaSummary({ ...pool, reserved_estimate: 4 }).available, 1)
})
test('observer time formats valid ISO instants and preserves unknown values', () => {
  assert.equal(observedTime(null), '未知')
  assert.equal(observedTime('invalid'), '未知')
  const time = '2026-12-02T02:30:00Z'
  assert.equal(observedTime(time), new Date(time).toLocaleString('zh-CN', { hour12: false }))
})
