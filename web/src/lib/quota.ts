import type { QuotaPool } from './types.ts'

const format = (value: number) => value.toLocaleString('zh-CN', { maximumFractionDigits: 4 })
export function quotaSummary(pool?: QuotaPool, reserved = pool?.reserved_estimate ?? 0) {
  if (!pool || pool.limit_value === null || pool.used_value === null || pool.measurement === 'unknown') {
    return { text: '未知', available: null, fraction: null, level: 'unknown' }
  }
  const occupied = pool.used_value + reserved
  const available = Math.max(0, pool.limit_value - occupied)
  const fraction = pool.limit_value > 0 ? Math.min(1, occupied / pool.limit_value) : 1
  return { text: `余量 ${format(available)} ${pool.unit}`, available, fraction,
    level: available === 0 ? 'quota_empty' : fraction >= 0.8 ? 'quota_low' : 'quota_ready' }
}
export function observedTime(value: string | null) {
  const time = value ? new Date(value) : undefined
  return time && Number.isFinite(time.valueOf()) ? time.toLocaleString('zh-CN', { hour12: false }) : '未知'
}
