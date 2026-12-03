import type { Envelope, ErrorInfo, List, ObjectRef, Session, SessionExchange } from './types.ts'

export const API_ROOT = '/api/v1'
const csrfKey = 'xinghe.csrf'
const messages: Record<string, string> = {
  unauthorized: '会话已失效，请重新登录', forbidden_origin: '请求来源校验失败', forbidden_host: '访问地址校验失败',
  forbidden_cross_member: '成员间禁止直接通信', assistant_confirmation_required: '需要管理员确认该版本',
  forbidden: '无权执行或读取该资源', not_found: '找不到资源', invalid_request: '请求无效，请检查输入',
  precondition_required: '缺少请求键或版本基线', version_conflict: '版本已变化，请重新打开表单',
  lease_lost: '执行租约已失效', invalid_submission: '交付校验失败', file_scope_violation: '修改超出允许范围',
  workdir_locked: '工作目录被运行占用', snapshot_aborted: '目录快照未完成', input_changed: '固定输入已变化，请重新授权',
  run_unknown: '运行状态未知，需要人工核验', idempotency_conflict: '幂等请求冲突',
  invalid_transition: '当前状态不允许此操作', dependency_unmet: '前置依赖未满足',
  deletion_approval_required: '解绑需要明确审批', quota_exceeded: '额度不足', quota_unknown: '额度未知，需要明确确认',
  unsupported_capability: 'CLI 或模型能力不受支持', payload_too_large: '内容超过大小限制',
  rate_limited: '请求过于频繁，请稍后再试', object_missing: '引用对象缺失', integrity_error: '对象完整性校验失败',
  storage_unavailable: '存储暂不可用', not_ready: '服务尚未就绪', network_error: '无法连接服务',
  invalid_response: '服务返回了无法读取的响应',
}
export const errorLabel = (code: string) => Object.hasOwn(messages, code) ? messages[code] : '操作失败'

export class APIError extends Error {
  readonly code: string
  readonly status: number
  readonly info?: ErrorInfo

  constructor(code: string, status: number, info?: ErrorInfo) {
    super(`${errorLabel(code)}（${code}）`)
    this.name = 'APIError'
    this.code = code
    this.status = status
    this.info = info
  }
}

const listeners = new Set<() => void>()
export function onSessionExpired(listener: () => void) {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
}
export function clearSession() {
  globalThis.sessionStorage?.removeItem(csrfKey)
}
export function expireSession() {
  clearSession()
  for (const listener of listeners) listener()
}

export const segment = encodeURIComponent
export function query(path: string, params: Record<string, string | number | boolean | undefined>) {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== '') search.set(key, String(value))
  }
  return search.size ? `${path}?${search}` : path
}

function writeHeaders(): Headers {
  return new Headers({
    'X-CSRF-Token': globalThis.sessionStorage?.getItem(csrfKey) ?? '',
    'Idempotency-Key': crypto.randomUUID(),
  })
}

export async function responseError(response: Response, authExchange = false): Promise<APIError> {
  if (response.status === 401) {
    if (authExchange) clearSession()
    else expireSession()
  }
  const envelope = await response.json().catch(() => null) as Envelope<unknown> | null
  const info = envelope?.error ?? undefined
  return new APIError(response.status === 401 ? 'unauthorized' : info?.code ?? 'invalid_response', response.status, info)
}

async function request(path: string, init: RequestInit): Promise<Response> {
  if (!path.startsWith('/') || path.startsWith('//') || /[\\#]/.test(path)) {
    throw new APIError('invalid_request', 0)
  }
  const target = new URL(API_ROOT + path, 'http://localhost')
  if (!target.pathname.startsWith(API_ROOT + '/')) throw new APIError('invalid_request', 0)
  try {
    return await fetch(target.pathname + target.search, { ...init, credentials: 'same-origin', redirect: 'error', cache: 'no-store' })
  } catch (error) {
    if (init.signal?.aborted) throw error
    throw new APIError('network_error', 0)
  }
}
async function json<T>(path: string, init: RequestInit, authExchange = false): Promise<T> {
  const response = await request(path, init)
  if (!response.ok) throw await responseError(response, authExchange)
  const result = await response.json().catch(() => null) as Envelope<T> | null
  if (result?.ok !== true || !Object.hasOwn(result, 'data')) {
    const code = result?.error?.code ?? 'invalid_response'
    if (code === 'unauthorized') {
      if (authExchange) clearSession()
      else expireSession()
    }
    throw new APIError(code, response.status, result?.error ?? undefined)
  }
  return result.data as T
}

type Method = 'GET' | 'POST' | 'PATCH' | 'PUT' | 'DELETE'
export function api<T>(path: string, method: Method = 'GET', body?: unknown, signal?: AbortSignal): Promise<T> {
  const headers = method === 'GET' ? new Headers() : writeHeaders()
  if (body !== undefined) headers.set('Content-Type', 'application/json')
  return json<T>(path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body), signal })
}

export async function all<T>(path: string, signal?: AbortSignal): Promise<T[]> {
  const items: T[] = []
  let cursor = ''
  do {
    const params = new URLSearchParams({ limit: '200', cursor })
    const page = await api<List<T>>(`${path}${path.includes('?') ? '&' : '?'}${params}`, 'GET', undefined, signal)
    items.push(...page.items)
    cursor = page.next_cursor
  } while (cursor)
  return items
}

export async function login(username: string, password: string): Promise<Session> {
  const { csrf_token, principal_id, expires_at, service_generation } = await json<SessionExchange>('/auth/session', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username, password }),
  }, true)
  globalThis.sessionStorage?.setItem(csrfKey, csrf_token)
  return { principal_id, expires_at, service_generation }
}
export async function logout() {
  await api('/auth/session', 'DELETE')
  clearSession()
}
export async function fetchMarkdown(revisionId: string, signal?: AbortSignal) {
  const result = await request(`/revisions/${segment(revisionId)}?format=markdown`, { signal })
  if (!result.ok) throw await responseError(result)
  if (!result.headers.get('Content-Type')?.startsWith('text/markdown')) throw new APIError('invalid_response', result.status)
  return result.text()
}
export async function uploadArtifact(file: Blob, mediaType = file.type || 'application/octet-stream') {
  if (file.size > 50 * 1024 * 1024) throw new APIError('payload_too_large', 413)
  const buffer = await file.arrayBuffer()
  const digest = await crypto.subtle.digest('SHA-256', buffer)
  const hash = Array.from(new Uint8Array(digest), b => b.toString(16).padStart(2, '0')).join('')
  const headers = writeHeaders()
  headers.set('Content-Type', mediaType)
  headers.set('X-Content-SHA256', hash)
  return json<ObjectRef>('/artifacts', { method: 'POST', headers, body: buffer })
}

type ArtifactContext = { submissionId: string; revisionId?: never } | { revisionId: string; submissionId?: never }
export function artifactDownloadUrl(hash: string, ctx: ArtifactContext) {
  const submissionId = ctx?.submissionId?.trim()
  const revisionId = ctx?.revisionId?.trim()
  if (!/^[a-f0-9]{64}$/.test(hash) || Boolean(submissionId) === Boolean(revisionId)) {
    throw new APIError('invalid_request', 0)
  }
  return query(`${API_ROOT}/artifacts/${hash}`, submissionId ? { submission_id: submissionId } : { revision_id: revisionId })
}
export async function downloadArtifact(hash: string, ctx: ArtifactContext, name: string) {
  const response = await request(artifactDownloadUrl(hash, ctx).slice(API_ROOT.length), {})
  if (!response.ok) throw await responseError(response)
  if (!response.headers.get('Content-Disposition')?.toLowerCase().startsWith('attachment')
    || !response.headers.get('Content-Type')?.startsWith('application/octet-stream')) {
    throw new APIError('invalid_response', response.status)
  }
  saveDownload(await response.blob(), name)
}
export function saveDownload(blob: Blob, name: string) {
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = name
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
