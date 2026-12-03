import type { Harness, HarnessQuota, QuotaPool, QuotaWindow } from './types.ts'

const format = (value: number) => value.toLocaleString('zh-CN', { maximumFractionDigits: 4 })

export function quotaSummary(pool?: QuotaPool, reserved = pool?.reserved_estimate ?? 0) {
  if (!pool || pool.limit_value === null || pool.used_value === null || pool.measurement === 'unknown') {
    return { text: '未知', available: null, fraction: null, level: 'unknown' }
  }
  const occupied = pool.used_value + reserved
  const available = Math.max(0, pool.limit_value - occupied)
  const fraction = pool.limit_value > 0 ? Math.min(1, occupied / pool.limit_value) : 1
  return {
    text: `余量 ${format(available)} ${pool.unit}`, available, fraction,
    level: available === 0 ? 'quota_empty' : fraction >= 0.8 ? 'quota_low' : 'quota_ready',
  }
}

export function observedTime(value: string | null) {
  const time = value ? new Date(value) : undefined
  return time && Number.isFinite(time.valueOf()) ? time.toLocaleString('zh-CN', { hour12: false }) : '未知'
}

export function harnessName(harness: Harness): string {
  return harness === 'codex' ? 'Codex' : 'Antigravity'
}

const effortNames: Record<string, string> = {
  none: '关闭 (none)',
  minimal: '极低 (minimal)',
  low: '低 (low)',
  medium: '中 (medium)',
  high: '高 (high)',
  xhigh: '超高 (xhigh)',
  max: '最高 (max)',
  ultra: '极限 (ultra)',
}

export function effortLabel(effort: string): string {
  return Object.hasOwn(effortNames, effort) ? effortNames[effort] : effort
}

const sourceNames: Record<HarnessQuota['source'], { text: string; state: string }> = {
  online: { text: '在线', state: 'completed' },
  local: { text: '本地快照', state: 'estimated' },
  api_key: { text: 'API Key', state: 'archived' },
  missing: { text: '未登录', state: 'unknown' },
  invalid: { text: '凭据异常', state: 'failed' },
  unsupported: { text: '暂不支持', state: 'archived' },
  error: { text: '获取失败', state: 'failed' },
}

export function quotaSourceInfo(source?: HarnessQuota['source']) {
  if (!source || !Object.hasOwn(sourceNames, source)) return { text: '未知', state: 'unknown' }
  return sourceNames[source]
}

// Matches CodexPulse thresholds: >=20% normal, 10%-<20% warn, <10% err.
export function windowTone(remainingPercent: number): 'ok' | 'warn' | 'err' {
  if (remainingPercent < 10) return 'err'
  if (remainingPercent < 20) return 'warn'
  return 'ok'
}

export function formatResetCountdown(resetAt: string | null, nowMs = Date.now()): string {
  if (!resetAt) return ''
  const ts = Date.parse(resetAt)
  if (!Number.isFinite(ts)) return ''
  const secs = Math.floor((ts - nowMs) / 1000)
  if (secs <= 0) return '即将重置'
  const mins = Math.ceil(secs / 60)
  if (mins >= 1440) {
    const days = Math.floor(mins / 1440)
    const hours = Math.floor((mins % 1440) / 60)
    return `${days} 天 ${hours} 小时`
  }
  if (mins >= 60) {
    const hours = Math.floor(mins / 60)
    const remMins = mins % 60
    return remMins > 0 ? `${hours} 小时 ${remMins} 分` : `${hours} 小时`
  }
  return `${mins} 分钟`
}

export function formatResetClock(resetAt: string | null): string {
  if (!resetAt) return ''
  const d = new Date(resetAt)
  if (!Number.isFinite(d.valueOf())) return ''
  const mm = String(d.getMonth() + 1).padStart(2, '0')
  const dd = String(d.getDate()).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  const mi = String(d.getMinutes()).padStart(2, '0')
  return `${mm}-${dd} ${hh}:${mi}`
}

export function tightestWindow(windows?: QuotaWindow[] | null): QuotaWindow | undefined {
  if (!windows?.length) return undefined
  return windows.reduce((min, cur) => (cur.remaining_percent < min.remaining_percent ? cur : min), windows[0])
}
