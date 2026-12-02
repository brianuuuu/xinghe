import { quotaSummary } from './quota.ts'
import type { Appointment, FixedRef, Member, Message, QuotaPool, Role, TaskDetail, VersionExpectation } from './types.ts'

export const commands = {
  assign: '分配任务', inquire: '静态询问', wake: '唤醒询问', supplement: '补充任务',
  review: '发起评审', return: '退回交付', accept: '验收任务', cancel: '取消任务',
  decompose: '拆解任务', draft: '助理起草',
} as const
export type Command = keyof typeof commands
export type Trigger = { kind: '@' | '/'; start: number; end: number; query: string }
export function activeTrigger(text: string, caret: number): Trigger | undefined {
  const match = /(?:^|\s)([@/])([^\s@/]*)$/.exec(text.slice(0, caret))
  if (!match) return
  const end = caret + (text.slice(caret).match(/^[^\s@/]*/)?.[0].length ?? 0)
  return { kind: match[1] as Trigger['kind'], start: caret - match[2].length - 1, end, query: match[2].toLowerCase() }
}
export function suggestions(trigger: Trigger, members: Member[], roles: Role[], pools: QuotaPool[], appointments: Appointment[] = []) {
  if (trigger.kind === '/') {
    return (Object.keys(commands) as Command[]).filter(id => id.startsWith(trigger.query) || commands[id].includes(trigger.query))
      .map(id => ({ id, text: '/' + id, detail: commands[id] }))
  }
  return members.flatMap(member => {
    const roleIds = new Set([member.default_role_id, ...appointments.filter(item => item.member_id === member.id && !item.revoked_at).map(item => item.role_id)])
    const memberRoles = roles.filter(role => roleIds.has(role.id))
    if (![member.id, member.name, ...memberRoles.flatMap(role => [role.name, role.id])].some(value => value.toLowerCase().includes(trigger.query))) return []
    const pool = pools.find(item => item.id === member.quota_pool_id)
    return [{ id: member.id, text: member.name, detail: [...memberRoles.map(role => role.name), quotaSummary(pool).text].join(' · ') }]
  })
}
export function isComposing(composing: boolean, event: { isComposing?: boolean; keyCode?: number }) {
  return composing || event.isComposing === true || event.keyCode === 229
}

const refFields = ['revision_id', 'submission_id', 'object_hash'] as const
export function uniqueRefs(refs: FixedRef[]): FixedRef[] {
  const result = new Map<string, FixedRef>()
  for (const ref of refs) {
    const key = refFields.find(field => ref[field]?.trim())
    if (!key) continue
    const value = ref[key]!.trim()
    result.set(key + ':' + value, { [key]: value })
  }
  return [...result.values()]
}
export function parseRefs(input: string): FixedRef[] {
  return uniqueRefs(input.split(/\r?\n/).map(entry => {
    const ref = entry.trim()
    for (const field of refFields) {
      if (ref.startsWith(field + ':')) return { [field]: ref.slice(field.length + 1) }
    }
    if (/^[a-f0-9]{64}$/.test(ref)) return { object_hash: ref }
    if (/^(S|SUB)-/.test(ref)) return { submission_id: ref }
    return { revision_id: ref }
  }))
}
export const refText = (ref: FixedRef) => ref.revision_id || ref.submission_id || ref.object_hash || ''
export function baseline(task: Pick<TaskDetail, 'current_revision' | 'spec_revision'>) {
  return { expected_revision: task.current_revision, expected_spec_revision: task.spec_revision }
}
export function taskBaseRef(task: TaskDetail): VersionExpectation {
  return { doc_type: task.revision.doc_type, doc_id: task.task_id, revision_id: task.revision_id,
    current_revision: task.current_revision, spec_revision: task.spec_revision, submission_id: task.task.active_submission_id }
}

export type Watermark = { id: string; created_at: string }
const readKey = (task: string) => 'xinghe.read.' + task
const timestamp = (value: string) => new Date(value).toISOString().slice(0, 19) + '.' + (value.match(/\.(\d+)/)?.[1] ?? '').padEnd(9, '0')
export const compareMessages = (a: Watermark, b: Watermark) => timestamp(a.created_at).localeCompare(timestamp(b.created_at)) || a.id.localeCompare(b.id)
export function readWatermark(storage: Pick<Storage, 'getItem'>, task: string): Watermark | undefined {
  try {
    const value = JSON.parse(storage.getItem(readKey(task)) ?? 'null')
    if (typeof value?.id === 'string' && typeof value?.created_at === 'string' && Number.isFinite(Date.parse(value.created_at))) return value
  } catch { /* Storage may be unavailable. */ }
}
export function saveWatermark(storage: Pick<Storage, 'getItem' | 'setItem'>, task: string, message: Watermark) {
  const previous = readWatermark(storage, task)
  const next = previous && compareMessages(previous, message) > 0
    ? previous : { id: message.id, created_at: message.created_at }
  try { storage.setItem(readKey(task), JSON.stringify(next)) } catch { /* In-memory watermarks still work. */ }
  return next
}
export function unreadMessages(messages: Message[], watermark?: Watermark) {
  const unread = messages.filter(message => !watermark || compareMessages(message, watermark) > 0).sort(compareMessages)
  return { count: unread.length, first: unread[0]?.id }
}
