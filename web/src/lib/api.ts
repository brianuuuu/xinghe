type Envelope<T> = { ok: boolean; data: T; error: { code: string } | null }
const messages: Record<string, string> = { unauthorized: '会话已失效', forbidden: '安全校验失败', forbidden_origin: '来源校验失败', forbidden_host: '地址校验失败', version_conflict: '草稿已更新，请重新打开', idempotency_conflict: '请求键冲突', invalid_request: '请检查标题、目标与验收标准', rate_limited: '请求过于频繁，请稍后重试', precondition_required: '缺少版本或请求键', storage_unavailable: '存储暂不可用' }
export class APIError extends Error { constructor(public code: string) { super(messages[code] ?? code) } }
let csrf = sessionStorage.getItem('xinghe.csrf') ?? ''
export function clearSession() { csrf = ''; sessionStorage.removeItem('xinghe.csrf') }
export function requestKey() { if (crypto.randomUUID) return crypto.randomUUID(); const b = crypto.getRandomValues(new Uint8Array(16)); b[6] = (b[6] & 15) | 64; b[8] = (b[8] & 63) | 128; const s = Array.from(b, n => n.toString(16).padStart(2, '0')).join(''); return `${s.slice(0,8)}-${s.slice(8,12)}-${s.slice(12,16)}-${s.slice(16,20)}-${s.slice(20)}` }
export async function api<T>(path: string, method = 'GET', body?: unknown): Promise<T> {
 const headers: Record<string,string> = {}; if (method !== 'GET') { headers['Content-Type'] = 'application/json'; headers['X-CSRF-Token'] = csrf; headers['Idempotency-Key'] = requestKey() }
 const response = await fetch('/api/v1' + path, { method, credentials: 'same-origin', headers, body: body === undefined ? undefined : JSON.stringify(body) })
 const e: Envelope<T> = await response.json(); if (!e.ok) throw new APIError(e.error?.code ?? 'storage_unavailable'); return e.data
}
export async function login(credential: string) { const result = await api<{csrf_token: string}>('/auth/session', 'POST', {bootstrap_credential: credential}); csrf = result.csrf_token; sessionStorage.setItem('xinghe.csrf', csrf) }
export async function markdown(id: string) { const r = await fetch(`/api/v1/revisions/${encodeURIComponent(id)}?format=markdown`, {credentials:'same-origin'}); if (!r.ok) { const e = await r.json(); throw new APIError(e.error?.code ?? 'storage_unavailable') } return r.text() }
