import { useEffect, useId, useMemo, useRef, type ReactNode } from 'react'
import { downloadArtifact, artifactDownloadUrl } from '../lib/api'
import { refText } from '../lib/composer'
import { useAction, useMarkdown } from '../lib/hooks'
import { renderMarkdown } from '../lib/sanitize'
import type { FixedRef } from '../lib/types'

const labels: Record<string, string> = {
  published: '待开始', submitted: '待确认', reviewing: '审核中', needs_revision: '需介入',
  awaiting_acceptance: '待确认', accepted: '已完成', cancelled: '已取消', blocked: '需介入',
  unknown: '需介入', queued: '排队中', starting: '启动中', running: '执行中', stopping: '停止中',
  exited: '已完成', failed: '失败', completed: '已完成', editing: '草稿', discarded: '已丢弃',
  verified: '已验证', ready: '就绪', archived: '已归档', enabled: '已启用', disabled: '已停用',
  assign: '执行', inquire_static: '询问', inquire_wake: '唤醒', supplement: '追问', return: '退回',
  cancel: '取消', deliver: '交付', report: '进展', help_block: '阻塞', accept: '通过',
  step: '单步确认', auto: '自动流转', auto_commit: '自动+提交',
  planning: '拆解中', executing: '执行中', needs_attention: '需介入', idle: '等待中',
  missing: '缺失', degraded: '降级', terminal: '任务已结束', active_run: '执行中', dependency_pending: '等待前置步骤',
  pending_confirm: '待确认', confirmed: '已确认', rejected: '已拒绝', stale: '基线已变更',
  estimate: '估算', calibration: '校准', current_target: '当前交付', historical_target: '历史交付', invalid_review: '待有效评审',
  children_pending: '子步骤待完成', admin_only: '管理员节点', fixed_inputs_required: '缺少固定输入',
}
export { parseRefs, refText } from '../lib/composer'
export const label = (value: string) => Object.hasOwn(labels, value) ? labels[value] : value
export const date = (value: string) => new Date(value).toLocaleString('zh-CN', { hour12: false })
export const shortTime = (value: string) => new Date(value).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false })
export const lines = (value: string) => value.split(/\r?\n/).map(line => line.trim()).filter(Boolean)
export const value = (form: FormData, name: string) => String(form.get(name) ?? '')
export function initials(name: string): string {
  const clean = name.trim()
  if (!clean) return '?'
  const parts = clean.split(/[\s\-_]+/).filter(Boolean)
  if (parts.length >= 2) return (parts[0][0] + parts[1][0]).toUpperCase()
  return clean.slice(0, 2).toUpperCase()
}

export function Badge({ state }: { state: string }) {
  return <span className="badge" data-state={state}>{label(state)}</span>
}
export function ErrorBox({ error, retry }: { error?: string; retry?: () => void }) {
  return error ? <div className="error" role="alert"><span>{error}</span>{retry && <button type="button" className="btn sm" onClick={retry}>重试</button>}</div> : null
}
export function ReadStatus({ error, loading, retry }: { error?: string; loading: boolean; retry: () => void }) {
  return error ? <ErrorBox error={error} retry={retry} /> : loading ? <p className="muted" role="status">加载中…</p> : null
}
export function Dialog({ title, onClose, children, drawer = false, wide = false }: {
  title: string; onClose: () => void; children: ReactNode; drawer?: boolean; wide?: boolean
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const id = useId()
  useEffect(() => {
    const dialog = ref.current
    dialog?.showModal()
    return () => { dialog?.close() }
  }, [])
  return <dialog ref={ref} className={drawer ? 'drawer' : wide ? 'modal wide' : 'modal'} aria-labelledby={id}
    onCancel={event => { event.preventDefault(); onClose() }}
    onClick={event => {
      if (event.target !== event.currentTarget) return
      const { left, right, top, bottom } = event.currentTarget.getBoundingClientRect()
      if (event.clientX < left || event.clientX > right || event.clientY < top || event.clientY > bottom) onClose()
    }}>
    <section className="dialog-content">
      <div className="dialog-head">
        <h2 id={id}>{title}</h2>
        <button type="button" className="btn ghost sm" onClick={onClose} aria-label="关闭">✕</button>
      </div>
      <div className="dialog-body">{children}</div>
    </section>
  </dialog>
}
export function Form({ action, children, className = '', submit, danger = false }: {
  action: (fields: FormData) => Promise<void>; children: ReactNode; className?: string; submit: string; danger?: boolean
}) {
  const { busy, error, run } = useAction()
  return <form className={className} onSubmit={event => {
    event.preventDefault()
    const fields = new FormData(event.currentTarget)
    void run(() => action(fields))
  }}>
    <fieldset disabled={busy}>{children}
      <ErrorBox error={error} />
      <div className="form-actions"><button className={danger ? 'btn danger' : 'btn primary'}>{busy ? '提交中…' : submit}</button></div>
    </fieldset>
  </form>
}
export function Field({ name, children, initial, required, multi, placeholder }: {
  name: string; children: ReactNode; initial?: string; required?: boolean; multi?: boolean; placeholder?: string
}) {
  return <label>{children}{multi
    ? <textarea name={name} defaultValue={initial} required={required} placeholder={placeholder} rows={3} />
    : <input name={name} defaultValue={initial} required={required} placeholder={placeholder} />}</label>
}
export function Check({ name, children, required, initial }: { name: string; children: ReactNode; required?: boolean; initial?: boolean }) {
  return <label className="check"><input type="checkbox" name={name} required={required} defaultChecked={initial} />{children}</label>
}

export function Markdown({ source }: { source: string }) {
  const html = useMemo(() => renderMarkdown(source), [source])
  return <div className="markdown" dangerouslySetInnerHTML={{ __html: html }} />
}
export function RevisionPreview({ id }: { id: string }) {
  const document = useMarkdown(id)
  return <><ReadStatus {...document} />{document.data !== undefined && <Markdown source={document.data} />}</>
}
export function ArtifactLinks({ artifacts, context }: {
  artifacts: { path: string; object: { sha256: string; size?: number } }[]
  context: Parameters<typeof artifactDownloadUrl>[1]
}) {
  const { error, busy, run } = useAction()
  return <>
    <ErrorBox error={error} />
    <ul className="refs">{artifacts.map((file, index) => <li key={`${file.path}:${index}`}>
      {/^[a-f0-9]{64}$/.test(file.object.sha256) ? <a href={artifactDownloadUrl(file.object.sha256, context)} download
        aria-disabled={busy} onClick={event => {
          event.preventDefault()
          void run(() => downloadArtifact(file.object.sha256, context, file.path.split(/[\\/]/).at(-1) || file.object.sha256))
        }}>{file.path}</a> : <span className="error">无效附件（integrity_error）</span>}
      {file.object.size !== undefined && <small className="muted">{file.object.size.toLocaleString()} B</small>}
    </li>)}</ul>
  </>
}
export function Refs({ list }: { list?: FixedRef[] | null }) {
  if (!list?.length) return null
  return <ul className="refs">{list.map((ref, index) => <li key={index}><code>{refText(ref)}</code></li>)}</ul>
}
