// @ts-expect-error Node's built-in modules are available without @types/node.
import { test } from 'node:test'
// @ts-expect-error Node's built-in modules are available without @types/node.
import assert from 'node:assert/strict'
import { all, api, APIError, fetchMarkdown, login, onSessionExpired, query, segment, uploadArtifact } from './api.ts'

const storage = new Map<string, string>()
Object.defineProperty(globalThis, 'sessionStorage', { configurable: true, value: {
  getItem: (key: string) => storage.get(key) ?? null,
  setItem: (key: string, value: string) => storage.set(key, value),
  removeItem: (key: string) => storage.delete(key),
} })

const ok = (data: unknown) => Response.json({ ok: true, data, error: null, meta: { request_id: 'r', service_generation: 1 } })
const failed = (code: string, status: number) => Response.json({
  ok: false, data: null, error: { code, message: code, retryable: status === 503, details: {} }, meta: { request_id: 'r', service_generation: 1 },
}, { status })

test('session exchange uses a JSON body and writes automatically carry session CSRF and fresh keys', async () => {
  const original = globalThis.fetch
  const queued: RequestInit[] = []
  const paths: string[] = []
  try {
    globalThis.fetch = async (url, init) => {
      paths.push(String(url))
      queued.push(init ?? {})
      return ok(String(url).endsWith('/auth/session')
        ? { csrf_token: 'csrf', token: 'cookie-only', principal_id: 'admin', expires_at: '', service_generation: 1 } : {})
    }
    const session = await login('admin', 'secret-pass')
    assert.doesNotMatch(JSON.stringify(session), /csrf|cookie-only/)
    await api('/projects', 'POST', { name: 'Test' })
    await api('/projects/p', 'PATCH', { expected_revision: 2 })
    await api('/projects')
    assert.equal(queued[0].body, '{"username":"admin","password":"secret-pass"}')
    assert.ok(paths.every(path => !/(secret-pass|csrf|cookie-only)/.test(path)))
    const [first, second, read] = queued.slice(1).map(init => new Headers(init.headers))
    assert.equal(first.get('X-CSRF-Token'), 'csrf')
    assert.equal(second.get('X-CSRF-Token'), 'csrf')
    assert.ok(first.get('Idempotency-Key'))
    assert.ok(second.get('Idempotency-Key'))
    assert.notEqual(first.get('Idempotency-Key'), second.get('Idempotency-Key'))
    assert.equal(read.has('X-CSRF-Token'), false)
    assert.ok(queued.every(init => init.credentials === 'same-origin'))
  } finally {
    globalThis.fetch = original
    sessionStorage.removeItem('xinghe.csrf')
  }
})

test('upload hashes the exact bytes and sends content and write headers', async () => {
  const original = globalThis.fetch
  sessionStorage.setItem('xinghe.csrf', 'upload-csrf')
  try {
    globalThis.fetch = async (url, init) => {
      const headers = new Headers(init?.headers)
      assert.equal(url, '/api/v1/artifacts')
      assert.equal(init?.method, 'POST')
      assert.equal(headers.get('Content-Type'), 'text/plain')
      assert.equal(headers.get('X-CSRF-Token'), 'upload-csrf')
      assert.ok(headers.get('Idempotency-Key'))
      assert.equal(headers.get('X-Content-SHA256'), 'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad')
      assert.equal(new TextDecoder().decode(init?.body as ArrayBuffer), 'abc')
      return ok({ sha256: headers.get('X-Content-SHA256'), size: 3, media_type: 'text/plain' })
    }
    assert.equal((await uploadArtifact(new Blob(['abc']), 'text/plain')).size, 3)
  } finally {
    globalThis.fetch = original
    sessionStorage.removeItem('xinghe.csrf')
  }
})

test('error envelopes expose localized diagnostics and protected 401 clears the session immediately', async () => {
  const original = globalThis.fetch
  const errors = [
    ['object_missing', 503, '引用对象缺失'], ['integrity_error', 503, '对象完整性校验失败'],
    ['workdir_locked', 409, '工作目录被运行占用'], ['storage_unavailable', 503, '存储暂不可用'],
    ['deletion_approval_required', 403, '解绑需要明确审批'], ['version_conflict', 409, '版本已变化'],
    ['input_changed', 409, '固定输入已变化'], ['quota_unknown', 409, '额度未知'],
    ['assistant_confirmation_required', 403, '需要管理员确认该版本'],
  ] as const
  let expired = 0
  const unsubscribe = onSessionExpired(() => { expired++ })
  try {
    for (const [code, status, text] of errors) {
      globalThis.fetch = async () => failed(code, status)
      await assert.rejects(api('/state'), (error: unknown) =>
        error instanceof APIError && error.status === status && error.code === code
        && error.info?.retryable === (status === 503) && error.message.includes(text))
    }
    sessionStorage.setItem('xinghe.csrf', 'stale')
    globalThis.fetch = async () => new Response('not JSON', { status: 401 })
    await assert.rejects(fetchMarkdown('REV-1'), (error: unknown) =>
      error instanceof APIError && error.status === 401 && error.code === 'unauthorized')
    assert.equal(expired, 1)
    assert.equal(sessionStorage.getItem('xinghe.csrf'), null)
  } finally {
    unsubscribe()
    globalThis.fetch = original
  }
})

test('decision filtering survives pagination and fixed-ID confirmation carries its baseline', async () => {
  const original = globalThis.fetch
  const base_refs = [{ target: 'assistant_policy', version: 2 }]
  const filters = query('/decisions', { status: 'pending_confirm', task_id: '任务 1' })
  const writes: RequestInit[] = []
  try {
    globalThis.fetch = async (url, init) => {
      const parsed = new URL(String(url), 'http://localhost')
      if (init?.method === 'POST') {
        assert.equal(parsed.pathname, `/api/v1/decisions/${segment('决策 1')}/confirm`)
        writes.push(init)
        return ok({ status: 'confirmed' })
      }
      assert.equal(parsed.pathname, '/api/v1/decisions')
      assert.equal(parsed.searchParams.get('status'), 'pending_confirm')
      assert.equal(parsed.searchParams.get('task_id'), '任务 1')
      const next = parsed.searchParams.get('cursor') === 'next'
      return ok({ items: [next ? 'second' : 'first'], next_cursor: next ? '' : 'next', read_at_seq: 5 })
    }
    assert.deepEqual(await all(filters), ['first', 'second'])
    await api(`/decisions/${segment('决策 1')}/confirm`, 'POST', { expected_version: 3, base_refs, confirmed: true })
    assert.deepEqual(JSON.parse(String(writes[0].body)), { expected_version: 3, base_refs, confirmed: true })
    assert.ok(new Headers(writes[0].headers).get('Idempotency-Key'))
  } finally {
    globalThis.fetch = original
  }
})
