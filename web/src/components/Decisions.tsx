import { useEffect, useRef, useState } from 'react'
import { api, APIError, query, segment } from '../lib/api'
import { useAction, useGet, useList, type Refresh } from '../lib/hooks'
import { workbench } from '../lib/router'
import type { Decision, Draft, TaskDetail, TaskRow } from '../lib/types'
import { Badge, Check, Dialog, ErrorBox, Field, Form, ReadStatus, value } from './common'

type DecisionTask = Pick<TaskRow, 'task_id' | 'title' | 'project_id'>
const kindName = (item: Decision) => item.kind === 'need_clarification' ? '澄清' : '提案'

function jsonObject(input: string) {
  const parsed: unknown = JSON.parse(input)
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) throw new Error('请输入 JSON 对象')
  return parsed
}

function DecisionEdit({ decision, refresh, reload }: { decision: Decision; refresh: Refresh; reload: Refresh }) {
  const [mode, setMode] = useState<'edit' | 'confirm' | 'reject'>('edit')
  const [dirty, setDirty] = useState(false)
  const [conflict, setConflict] = useState(false)
  const action = useAction()
  const clarification = decision.kind === 'need_clarification'
  const path = `/decisions/${segment(decision.decision_id)}`
  const pending = decision.status === 'pending_confirm'

  async function write(suffix: string, method: 'PATCH' | 'POST', body: object) {
    try {
      await api(path + suffix, method, { expected_version: decision.version, ...body })
      refresh()
      reload()
    } catch (error) {
      if (error instanceof APIError && ['input_changed', 'version_conflict'].includes(error.code)) setConflict(true)
      throw error
    }
  }

  return <div className="stack">
    {decision.intent && <p>{decision.intent}</p>}
    {decision.action && <p>动作 <code>{decision.action}</code></p>}
    <ul className="refs">{decision.base_refs.map((ref, index) =>
      <li key={index}><code>{ref.revision_id || ref.target} · v{ref.current_revision || ref.version}{ref.submission_id && ` · ${ref.submission_id}`}</code></li>)}</ul>
    {!pending && <>
      {decision.questions?.map(question => <p key={question}>{question}{decision.answers?.[question] && ` · ${decision.answers[question]}`}</p>)}
      <pre>{JSON.stringify(clarification ? decision.partial_fields : decision.payload, null, 2)}</pre>
    </>}
    {(decision.status === 'stale' || conflict) && <div className="warning" role="status">
      <span>基线已变更</span>
      <button type="button" className="btn sm" onClick={() => { setConflict(false); setMode('edit'); reload() }}>刷新</button>
    </div>}
    {pending && !conflict && <>
      <form hidden={mode !== 'edit'} onChange={() => setDirty(true)} onSubmit={event => {
        event.preventDefault()
        const fields = new FormData(event.currentTarget)
        void action.run(async () => {
          await write('', 'PATCH', clarification
            ? { partial_fields: jsonObject(value(fields, 'json')), answers: Object.fromEntries((decision.questions ?? []).map((question, index) => [question, value(fields, `answer-${index}`)])) }
            : { payload: jsonObject(value(fields, 'json')) })
          setDirty(false)
        })
      }}>
        <fieldset disabled={action.busy}>
          {clarification && decision.questions?.map((question, index) =>
            <Field key={index} name={`answer-${index}`} initial={decision.answers?.[question]} multi>{question}</Field>)}
          <Field name="json" multi initial={JSON.stringify((clarification ? decision.partial_fields : decision.payload) ?? {}, null, 2)}>
            {clarification ? '部分字段 JSON' : '提案内容 JSON'}
          </Field>
          <div className="actions">
            <button className="btn sm" disabled={!dirty}>保存候选</button>
            <button type="button" className="btn sm primary" disabled={dirty} onClick={() => setMode('confirm')}>{clarification ? '确认澄清' : '确认提案'}</button>
            <button type="button" className="btn sm danger" onClick={() => setMode('reject')}>拒绝</button>
          </div>
        </fieldset>
      </form>
      {mode === 'confirm' && <Form submit={clarification ? '提交澄清' : '执行提案'} action={() =>
        write('/confirm', 'POST', { confirmed: true, base_refs: decision.base_refs })}>
        <Check name="confirm" required>确认候选 v{decision.version}</Check>
        <div><button type="button" className="btn sm ghost" onClick={() => setMode('edit')}>返回编辑</button></div>
      </Form>}
      {mode === 'reject' && <Form submit="确认拒绝" danger action={fields =>
        write('/reject', 'POST', { reason: value(fields, 'reason').trim() })}>
        <Field name="reason" required multi>拒绝理由</Field>
        <div><button type="button" className="btn sm ghost" onClick={() => setMode('edit')}>返回编辑</button></div>
      </Form>}
    </>}
    <ErrorBox error={conflict ? undefined : action.error} />
  </div>
}

export function DecisionCard({ item, task, epoch, refresh, onJump, defaultOpen }: {
  item: Decision; task?: DecisionTask; epoch: number; refresh: Refresh; onJump?: () => void; defaultOpen?: boolean
}) {
  const [open, setOpen] = useState(defaultOpen ?? Boolean(!onJump))
  const card = useRef<HTMLElement>(null)
  const detail = useGet<Decision>(open ? `/decisions/${segment(item.decision_id)}` : '', epoch)
  const decision = detail.data ?? item

  useEffect(() => {
    if (defaultOpen) card.current?.scrollIntoView({ block: 'nearest' })
  }, [defaultOpen])

  return <article className="decision-card" ref={card}>
    <div className="section-head">
      <div className="line">
        <strong>{kindName(decision)}</strong>
        <Badge state={decision.status} />
        {onJump && decision.task_id && <span className="sub">{task?.title || decision.task_id}</span>}
      </div>
      <div className="actions">
        {onJump && task && <a className="btn sm ghost" href={workbench(task.project_id, task.task_id, '', decision.decision_id)} onClick={onJump}>打开任务</a>}
        <button type="button" className="btn sm ghost" aria-expanded={open} onClick={() => setOpen(!open)}>{open ? '收起' : '展开'}</button>
      </div>
    </div>
    {!open && <p className="sub">{decision.questions?.[0] || decision.intent || decision.action}</p>}
    {open && <><ReadStatus {...detail} />
      {detail.data && <DecisionEdit key={detail.data.version} decision={detail.data} refresh={refresh} reload={detail.retry} />}</>}
  </article>
}

export function DecisionDrawer({ epoch, refresh, close }: { epoch: number; refresh: Refresh; close: () => void }) {
  const [status, setStatus] = useState('pending_confirm')
  const list = useList<Decision>(query('/decisions', { status }), epoch)
  const tasks = useList<TaskRow | Draft>('/tasks?view=all', epoch)
  const known = new Map((tasks.data ?? []).filter((item): item is TaskRow => !('draft_id' in item)).map(task => [task.task_id, task]))
  return <Dialog title="待决策" onClose={close} drawer>
    <nav className="tabs" aria-label="决策筛选">
      <button type="button" aria-pressed={status === 'pending_confirm'} onClick={() => setStatus('pending_confirm')}>待确认</button>
      <button type="button" aria-pressed={status === ''} onClick={() => setStatus('')}>全部</button>
    </nav>
    <ReadStatus {...list} /><ReadStatus {...tasks} />
    {list.data?.length === 0 && <p className="muted">暂无决策</p>}
    <div className="stack">
      {list.data?.map(item => <DecisionCard key={item.decision_id} item={item}
        task={known.get(item.task_id)} epoch={epoch} refresh={refresh} onJump={close} />)}
    </div>
  </Dialog>
}

export function TaskDecisions({ task, focus, epoch, refresh }: { task: TaskDetail; focus: string; epoch: number; refresh: Refresh }) {
  const list = useList<Decision>(query('/decisions', { task_id: task.task_id }), epoch)
  const decisions = list.data ?? task.decisions
  const visible = decisions.filter(d => d.status === 'pending_confirm' || d.decision_id === focus)
  if (!visible.length) return <ReadStatus {...list} loading={false} />
  return <div className="stack">
    <ReadStatus {...list} loading={false} />
    {visible.map(item => <DecisionCard key={item.decision_id} item={item} epoch={epoch} refresh={refresh}
      defaultOpen={item.decision_id === focus || item.status === 'pending_confirm'} />)}
  </div>
}
