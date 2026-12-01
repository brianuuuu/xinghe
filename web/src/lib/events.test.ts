// @ts-expect-error Node's built-in modules are available without @types/node.
import { test } from 'node:test'
// @ts-expect-error Node's built-in modules are available without @types/node.
import assert from 'node:assert/strict'
import { computeReconnectDelay, connectEvents, createFrameParser } from './events.ts'

test('SSE parses chunked CRLF, multiple data lines and ignores comments', () => {
  const parse = createFrameParser()
  assert.deepEqual(parse(': ping\r\n\r\n'), [])
  assert.deepEqual(parse('id: 4:7\r'), [])
  assert.deepEqual(parse('\nevent: task.updated\r\ndata: first\r\ndata: second\r\n\r'), [])
  assert.deepEqual(parse('\n'), [{ id: '4:7', event: 'task.updated', data: 'first\nsecond' }])
  assert.deepEqual(parse('id: 4:100\n: ping\n\n'), [])
})

const frame = (seq: number, generation = 4) => {
  const id = `${generation}:${seq}`
  const event = { schema_version: 1, event_id: id, seq, service_generation: generation, type: 'task.updated' }
  return `id: ${id}\nevent: task.updated\ndata: ${JSON.stringify(event)}\n\n`
}
const stream = (body: string) => new Response(body, { headers: { 'Content-Type': 'text/event-stream' } })

test('deduplication and topic gaps advance the reconnect cursor, comments never advance it', async () => {
  const original = globalThis.fetch
  const controller = new AbortController()
  const cursors: (string | null)[] = []
  const events: number[] = []
  let unauthorized = 0
  try {
    globalThis.fetch = async (input, init) => {
      assert.equal(input, '/api/v1/events')
      assert.equal(init?.credentials, 'same-origin')
      assert.equal(init?.signal, controller.signal)
      cursors.push(new Headers(init?.headers).get('Last-Event-ID'))
      return cursors.length === 1
        ? stream(frame(3) + frame(5) + frame(5) + frame(4) + frame(18) + ': ping\n\nid: 4:90\n\n')
        : new Response(null, { status: 401 })
    }
    await connectEvents({
      initial: { service_generation: 4, read_at_seq: 3 }, signal: controller.signal,
      onEvent: event => { events.push(event.seq) }, onReset: async () => assert.fail('unexpected reset'),
      onUnauthorized: () => { unauthorized++ }, sleep: async () => {},
    })
    assert.deepEqual(events, [5, 18])
    assert.deepEqual(cursors, ['4:3', '4:18'])
    assert.equal(unauthorized, 1)
  } finally {
    globalThis.fetch = original
  }
})

test('reset_required rebuilds from /state before reconnecting on the returned generation and sequence', async () => {
  const original = globalThis.fetch
  const controller = new AbortController()
  const requests: string[] = []
  const delivered: number[] = []
  try {
    globalThis.fetch = async (input, init) => {
      if (input === '/api/v1/state') {
        requests.push('/state')
        return Response.json({ service_generation: 9, read_at_seq: 42 })
      }
      const cursor = new Headers(init?.headers).get('Last-Event-ID')
      requests.push(String(cursor))
      if (cursor === '4:6') return stream('event: reset_required\ndata: {"service_generation":9}\n\n' + frame(7))
      if (cursor === '9:42') return stream(frame(42, 9) + frame(50, 9))
      assert.fail(`bad cursor ${cursor}`)
      return new Response(null, { status: 500 })
    }
    await connectEvents({
      initial: { service_generation: 4, read_at_seq: 6 }, signal: controller.signal,
      onReset: async signal => {
        const response = await fetch('/api/v1/state', { signal })
        return response.json()
      },
      onEvent: event => { delivered.push(event.seq); controller.abort() },
      onUnauthorized: () => assert.fail('unexpected unauthorized'),
      sleep: async () => assert.fail('unexpected backoff'),
    })
    assert.deepEqual(requests, ['4:6', '/state', '9:42'])
    assert.deepEqual(delivered, [50])
  } finally {
    globalThis.fetch = original
  }
})

test('reconnect delay grows exponentially with bounded jitter', () => {
  assert.equal(computeReconnectDelay(0, () => 0), 500)
  assert.equal(computeReconnectDelay(3, () => 1), 8000)
  assert.equal(computeReconnectDelay(4, () => 0.5), 12000)
  assert.equal(computeReconnectDelay(120, () => 1), 30_000)
  for (const rand of [0, 0.5, 1]) {
    for (let attempt = 0; attempt < 80; attempt++) assert.ok(computeReconnectDelay(attempt, () => rand) <= 30_000)
  }
})
