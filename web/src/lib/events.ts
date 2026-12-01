import { APIError, API_ROOT, responseError } from './api.ts'
import type { Event, StateCursor } from './types.ts'

type Frame = { id: string; event: string; data: string }
export function createFrameParser() {
  let buffer = ''
  let id = ''
  let event = ''
  let data: string[] = []
  return (chunk: string): Frame[] => {
    buffer += chunk
    const frames: Frame[] = []
    let offset = 0
    const newline = /\r\n|[\r\n]/g
    for (let match = newline.exec(buffer); match; match = newline.exec(buffer)) {
      if (match[0] === '\r' && newline.lastIndex === buffer.length) break
      const line = buffer.slice(offset, match.index)
      offset = newline.lastIndex
      if (line === '') {
        if (data.length) frames.push({ id, event: event || 'message', data: data.join('\n') })
        id = ''
        event = ''
        data = []
      } else if (!line.startsWith(':')) {
        const colon = line.indexOf(':')
        const field = colon === -1 ? line : line.slice(0, colon)
        const value = colon === -1 ? '' : line.slice(colon + 1).replace(/^ /, '')
        if (field === 'data') data.push(value)
        if (field === 'event') event = value
        if (field === 'id' && !value.includes('\0')) id = value
      }
    }
    buffer = buffer.slice(offset)
    return frames
  }
}

const cursorId = (value: StateCursor) => `${value.service_generation}:${value.read_at_seq}`
export function computeReconnectDelay(attempt: number, rand: () => number = Math.random) {
  const ceiling = Math.min(30_000, 1000 * 2 ** Math.max(0, attempt))
  return Math.floor(ceiling * (0.5 + Math.min(1, Math.max(0, rand())) * 0.5))
}

function wait(delay: number, signal: AbortSignal) {
  if (signal.aborted) return Promise.resolve()
  return new Promise<void>(resolve => {
    const done = () => {
      clearTimeout(timer)
      signal.removeEventListener('abort', done)
      resolve()
    }
    const timer = setTimeout(done, delay)
    signal.addEventListener('abort', done, { once: true })
  })
}
export type Connection = 'connecting' | 'connected' | 'reconnecting'
type EventOptions = {
  initial?: StateCursor
  signal: AbortSignal
  onEvent: (event: Event) => void
  onReset: (signal: AbortSignal) => Promise<StateCursor>
  onUnauthorized: () => void
  onConnection?: (state: Connection) => void
  onError?: (error: unknown) => void
  sleep?: typeof wait
}

export async function connectEvents(options: EventOptions) {
  const { signal } = options
  let watermark = options.initial
  let needsSnapshot = !watermark
  let attempt = 0
  let disconnectedAt: number | undefined
  options.onConnection?.('connecting')
  while (!signal.aborted) {
    try {
      if (needsSnapshot || (disconnectedAt !== undefined && Date.now() - disconnectedAt >= 30_000)) {
        watermark = await options.onReset(signal)
        needsSnapshot = false
        disconnectedAt = undefined
      }
      if (signal.aborted) return
      const headers = new Headers({ Accept: 'text/event-stream' })
      if (watermark) headers.set('Last-Event-ID', cursorId(watermark))
      const response = await fetch(API_ROOT + '/events', { headers, credentials: 'same-origin', cache: 'no-store', redirect: 'error', signal })
      if (response.status === 401) {
        options.onUnauthorized()
        return
      }
      if (!response.ok) throw await responseError(response)
      if (!response.body || !response.headers.get('Content-Type')?.startsWith('text/event-stream')) {
        throw new APIError('invalid_response', response.status)
      }

      const reader = response.body.getReader()
      const cancel = () => { void reader.cancel().catch(() => undefined) }
      signal.addEventListener('abort', cancel, { once: true })
      const decoder = new TextDecoder()
      const parse = createFrameParser()
      options.onConnection?.('connected')
      try {
        while (!signal.aborted && !needsSnapshot) {
          const chunk = await reader.read()
          if (chunk.done || signal.aborted) break
          for (const frame of parse(decoder.decode(chunk.value, { stream: true }))) {
            if (signal.aborted) break
            if (frame.event === 'reset_required') {
              needsSnapshot = true
              break
            }
            const event = JSON.parse(frame.data) as Event
            if (event?.schema_version !== 1 || !Number.isSafeInteger(event.seq) || event.seq < 1
              || !Number.isSafeInteger(event.service_generation) || event.service_generation < 1
              || event.event_id !== frame.id || frame.id !== `${event.service_generation}:${event.seq}`
              || event.type !== frame.event) throw new APIError('invalid_response', response.status)
            if (watermark?.service_generation !== event.service_generation) {
              needsSnapshot = true
              break
            }
            if (event.seq <= watermark.read_at_seq) continue
            options.onEvent(event)
            watermark = { service_generation: event.service_generation, read_at_seq: event.seq }
          }
          if (!needsSnapshot) {
            attempt = 0
            disconnectedAt = undefined
          }
        }
      } finally {
        signal.removeEventListener('abort', cancel)
        await reader.cancel().catch(() => undefined)
        reader.releaseLock()
      }
      if (needsSnapshot && !signal.aborted) {
        options.onConnection?.('reconnecting')
        continue
      }
    } catch (error) {
      if (signal.aborted) return
      if (error instanceof APIError && error.status === 401) {
        options.onUnauthorized()
        return
      }
      options.onError?.(error)
    }
    if (signal.aborted) return
    disconnectedAt ??= Date.now()
    options.onConnection?.('reconnecting')
    await (options.sleep ?? wait)(computeReconnectDelay(attempt++), signal)
  }
}
