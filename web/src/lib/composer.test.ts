// @ts-expect-error Node's built-in modules are available without @types/node.
import { test } from 'node:test'
// @ts-expect-error Node's built-in modules are available without @types/node.
import assert from 'node:assert/strict'
import { activeTrigger, commands, isComposing, parseRefs, readWatermark, saveWatermark, suggestions, unreadMessages, uniqueRefs } from './composer.ts'
import type { Appointment, Member, Message, QuotaPool, Role } from './types.ts'

test('member suggestions match the name, ID and appointment role with quota summaries', () => {
  const members = [
    { id: 'M-1', name: '青岚', default_role_id: '', quota_pool_id: 'Q-1' },
    { id: 'M-2', name: '青松', default_role_id: 'R-1', quota_pool_id: 'Q-2' },
  ] as Member[]
  const roles = [{ id: 'R-1', name: '测试员' }] as Role[]
  const appointments = [{ member_id: 'M-1', role_id: 'R-1', revoked_at: null }] as Appointment[]
  const pools = [
    { id: 'Q-1', limit_value: 20, used_value: 8, unit: '次', measurement: 'reported' },
    { id: 'Q-2', limit_value: null, used_value: 0, unit: '次', measurement: 'unknown' },
  ] as QuotaPool[]
  const find = (query: string) => suggestions(activeTrigger('@' + query, 1 + query.length)!, members, roles, pools, appointments)
  assert.deepEqual(find('测试').map(item => item.detail), ['测试员 · 余量 12 次', '测试员 · 未知'])
  assert.deepEqual(find('m-1').map(item => item.text), ['青岚'])
  assert.deepEqual(find('青松').map(item => item.id), ['M-2'])
  assert.deepEqual(activeTrigger('请 @青岚 核对', 4), { kind: '@', start: 2, end: 5, query: '青' })
  assert.equal(activeTrigger('user@example.com', 16), undefined)
})

test('slash triggers are caret-aware and all commands have explicit matches', () => {
  assert.deepEqual(activeTrigger('先 /supplement 后续', 6), { kind: '/', start: 2, end: 13, query: 'sup' })
  assert.deepEqual(suggestions(activeTrigger('/', 1)!, [], [], []).map(item => item.id), Object.keys(commands))
  assert.deepEqual(suggestions(activeTrigger('/rev', 4)!, [], [], []).map(item => item.id), ['review'])
  assert.equal(activeTrigger('https://example.com', 12), undefined)
})

test('IME guards select and submit against composition state and legacy Enter key codes', () => {
  for (const event of [{ isComposing: true }, { keyCode: 229 }, { isComposing: false }]) {
    assert.equal(isComposing(true, event), true)
  }
  assert.equal(isComposing(false, { isComposing: true }), true)
  assert.equal(isComposing(false, { keyCode: 229 }), true)
  assert.equal(isComposing(false, { isComposing: false, keyCode: 13 }), false)
})

test('fixed references serialize with one typed identity and stable deduplication', () => {
  const hash = 'a'.repeat(64)
  const parsed = parseRefs(` REV-1\nsubmission_id:SUB-1\nSUB-1\n${hash}\nREV-1\n object_hash:${hash}\n`)
  assert.deepEqual(parsed, [{ revision_id: 'REV-1' }, { submission_id: 'SUB-1' }, { object_hash: hash }])
  assert.deepEqual(JSON.parse(JSON.stringify(uniqueRefs([...parsed, {}]))), parsed)
})
test('watermarks preserve chronological ordering across time zones and fractional seconds', () => {
  const store = new Map<string, string>()
  const storage = {
    getItem: (key: string) => store.get(key) ?? null,
    setItem: (key: string, value: string) => { store.set(key, value) },
  }
  const messages = [
    { id: 'c', created_at: '2026-12-02T01:00:00.101Z' },
    { id: 'b', created_at: '2026-12-02T09:00:00.10+08:00' },
    { id: 'a', created_at: '2026-12-02T01:00:00.1Z' },
  ] as Message[]
  assert.deepEqual(unreadMessages(messages), { count: 3, first: 'a' })
  saveWatermark(storage, 'task-1', messages[1])
  assert.deepEqual(unreadMessages(messages, readWatermark(storage, 'task-1')), { count: 1, first: 'c' })
  assert.equal(saveWatermark(storage, 'task-1', messages[2]).id, 'b')
  assert.equal(readWatermark(storage, 'task-2'), undefined)
})
