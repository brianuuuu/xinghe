import { useId, useRef, useState, type KeyboardEvent } from 'react'
import { api, APIError, segment } from '../lib/api'
import { activeTrigger, baseline, commands, isComposing, parseRefs, refText, suggestions, taskBaseRef, uniqueRefs, type Command, type Trigger } from '../lib/composer'
import { useAction, useGet, useList, type Refresh } from '../lib/hooks'
import type { Appointment, AssistantPolicy, FixedRef, InquirySummary, Member, ProjectDoc, QuotaPool, QuotaPoolDetail, Role, TaskDetail, TaskRow } from '../lib/types'
import { Assignment, assignmentFields } from './Assignment'
import { Badge, Check, ErrorBox, Field, Markdown, ReadStatus, value } from './common'
import { QuotaBadge } from './QuotaPools'
import { descendants, taskActions } from './TaskActions'

type Mode = 'static' | 'wake' | 'directive' | 'draft'
type Directive = 'assign' | 'supplement' | 'return' | 'cancel'
const directives: Directive[] = ['assign', 'supplement', 'return', 'cancel']
type Result = { summary?: InquirySummary; run_id?: string; draft_run_id?: string }

function Snapshot({ summary, onClose }: { summary: InquirySummary; onClose: () => void }) {
  return <article className="panel-card" style={{ maxWidth: 780, margin: '0 auto 6px' }} aria-label="静态询问快照">
    <div className="line">
      <strong>静态快照</strong>
      <Badge state={summary.business_state} />
      <small className="muted mono">修订 v{summary.current_revision} · 规格 v{summary.spec_revision}</small>
      {summary.latest_run_state && <Badge state={summary.latest_run_state} />}
      {summary.clarification_pending && <Badge state="blocked" />}
      <span className="spacer" />
      <button type="button" className="btn ghost sm" onClick={onClose} aria-label="关闭快照">✕</button>
    </div>
    {summary.block_reason && <p>{summary.block_reason}</p>}
    {summary.active_submission_id && <small className="muted">当前交付 <code>{summary.active_submission_id}</code></small>}
    {summary.latest_progress?.body && <Markdown source={summary.latest_progress.body} />}
  </article>
}

export function Composer({ task, tasks, members, epoch, policy, refresh, archived, onCommand }: {
  task: TaskDetail; tasks: TaskRow[]; members: Member[]; epoch: number; policy?: AssistantPolicy
  refresh: Refresh; archived: boolean; onCommand: (command: 'review' | 'accept' | 'decompose') => void
}) {
  const [mode, setMode] = useState<Mode>('static')
  const [directive, setDirective] = useState<Directive>('supplement')
  const [extra, setExtra] = useState<'review' | 'accept' | 'decompose'>()
  const [body, setBody] = useState('')
  const [target, setTarget] = useState(task.task.owner_member_id)
  const [trigger, setTrigger] = useState<Trigger>()
  const [active, setActive] = useState(0)
  const composing = useRef(false)
  const input = useRef<HTMLTextAreaElement>(null)
  const form = useRef<HTMLFormElement>(null)
  const suggestionId = useId()
  const [refs, setRefs] = useState<FixedRef[]>([])
  const [result, setResult] = useState<Result>()
  const [showRefs, setShowRefs] = useState(false)
  const [refInput, setRefInput] = useState('')
  const action = useAction()
  const roles = useList<Role>('/roles', epoch)
  const appointments = useList<Appointment>('/appointments?revoked=false', epoch)
  const pools = useList<QuotaPool>('/quota-pools', epoch)
  const docs = useList<ProjectDoc>(showRefs ? `/projects/${segment(task.project_id)}/docs?archived=false` : '', epoch)
  const assistantPoolId = members.find(member => member.id === policy?.member_id)?.quota_pool_id
  const assistantPool = useGet<QuotaPoolDetail>(mode === 'draft' && assistantPoolId ? `/quota-pools/${segment(assistantPoolId)}?limit=1` : '', epoch)
  const choices = trigger ? suggestions(trigger, members, roles.data ?? [], pools.data ?? [], appointments.data).slice(0, 8) : []
  const available = new Map(taskActions(task))
  const terminal = ['accepted', 'cancelled'].includes(task.business_state)
  const mutable = !archived && !terminal
  const canWake = mutable && !task.active_run && ['execution', 'review'].includes(task.task.kind)

  function command(id: Command) {
    setExtra(undefined)
    switch (id) {
      case 'inquire': setMode('static'); break
      case 'wake': setMode('wake'); break
      case 'draft': setMode('draft'); break
      case 'review': case 'accept': case 'decompose':
        setMode('directive')
        setExtra(id)
        break
      default:
        setMode('directive')
        setDirective(id)
    }
  }
  function updateTrigger(text: string, caret: number) {
    if (!composing.current) {
      setTrigger(activeTrigger(text, caret))
      setActive(0)
    }
  }
  function choose(item: typeof choices[number]) {
    if (!trigger || composing.current) return
    const inserted = trigger.kind === '@' ? `@${item.id} ` : ''
    if (trigger.kind === '@') setTarget(item.id)
    else command(item.id as Command)
    setBody(body.slice(0, trigger.start) + inserted + body.slice(trigger.end))
    setTrigger(undefined)
    const caret = trigger.start + inserted.length
    requestAnimationFrame(() => { input.current?.focus(); input.current?.setSelectionRange(caret, caret) })
  }
  function keyboard(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (isComposing(composing.current, event.nativeEvent)) return
    if (choices.length && ['ArrowUp', 'ArrowDown'].includes(event.key)) {
      event.preventDefault()
      setActive(index => (index + (event.key === 'ArrowDown' ? 1 : -1) + choices.length) % choices.length)
    } else if (event.key === 'Escape' && trigger) {
      event.preventDefault()
      setTrigger(undefined)
    } else if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault()
      const choice = choices[active] ?? choices[0]
      if (choice) choose(choice)
      else form.current?.requestSubmit()
    }
  }

  const useAssignment = !extra && (mode === 'wake' || mode === 'directive' && directive === 'assign')
  const targetMember = mode === 'directive' && directive !== 'assign' ? task.task.owner_member_id : target
  const disabled = mode === 'draft' ? archived || !policy?.member_id : mode === 'wake' ? !canWake
    : mode === 'directive' ? !mutable || (extra === 'decompose' ? false : !available.get(extra ?? directive))
      || !extra && !useAssignment && !targetMember : !targetMember
  const childRows = mode === 'directive' && directive === 'cancel' && !extra ? descendants(tasks, task.task_id) : []
  const needsExtra = useAssignment || showRefs
    || (mode === 'draft' && Boolean(policy?.member_id))
    || (mode === 'directive' && !extra && (directive === 'return' || directive === 'cancel'
      || (directive === 'supplement' && Boolean(task.task.clarification_pending || task.task.block_reason))))

  return <div className="composer" aria-label="协作输入器">
    {result?.summary && <Snapshot summary={result.summary} onClose={() => setResult(undefined)} />}
    {(result?.draft_run_id || (result?.run_id && !result.summary)) && <div className="line" style={{ maxWidth: 780, margin: '0 auto 6px' }} role="status">
      <span className="pill run">{result.draft_run_id ? '起草已排队' : '运行已排队'}</span>
      <code className="muted">{result.draft_run_id || result.run_id}</code>
      <button type="button" className="btn ghost sm" onClick={() => setResult(undefined)}>✕</button>
    </div>}
    {action.error && <div style={{ maxWidth: 780, margin: '0 auto 6px' }}><ErrorBox error={action.error} /></div>}

    <form ref={form} className="composer-box"
      onCompositionStart={() => { composing.current = true; setTrigger(undefined) }}
      onCompositionEnd={() => { composing.current = false }}
      onSubmit={event => {
        event.preventDefault()
        if (composing.current || disabled) return
        if (extra) { onCommand(extra); return }
        const fields = new FormData(event.currentTarget)
        const path = `/tasks/${segment(task.task_id)}`
        void action.run(async () => {
          const text = body.trim()
          if (mode === 'draft' && !text) throw new APIError('invalid_request', 400)
          const assignment = assignmentFields(fields)
          let response: Result
          if (mode === 'draft') {
            response = await api('/decisions', 'POST', {
              mode: 'assistant', task_id: task.task_id, intent: text, refs,
              base_refs: [{ target: 'assistant_policy', version: policy?.version }, taskBaseRef(task)],
              unknown_quota_ack: fields.has('quota'),
            })
          } else if (mode === 'directive') {
            const resolve = directive === 'supplement' && fields.has('resolve')
            if (directive === 'supplement' && !resolve && !text) throw new APIError('invalid_request', 400)
            response = await api(path + '/messages', 'POST', {
              ...baseline(task), directive, body: text, refs: resolve ? [] : refs, target_member_id: useAssignment ? assignment.member_id : targetMember,
              ...(useAssignment ? { appointment_revision_id: assignment.appointment_revision_id, unknown_quota_ack: assignment.unknown_quota_ack } : {}),
              ...(resolve ? { evidence_refs: refs, resolve_block: true } : {}),
              ...(directive === 'return' ? { submission_id: task.active_submission?.id, reason: value(fields, 'reason').trim(), required_changes: value(fields, 'changes').trim() } : {}),
              ...(directive === 'cancel' ? {
                reason: value(fields, 'reason').trim(), cancel_children: childRows
                  .filter(child => fields.getAll('child').includes(child.task_id)).map(child => ({ task_id: child.task_id, ...baseline(child) })),
              } : {}),
            })
          } else {
            response = await api(path + '/inquire', 'POST', {
              mode, body: text, refs,
              ...(mode === 'wake' ? { ...assignment, ...baseline(task) } : { member_id: targetMember }),
            })
          }
          setResult(response)
          setBody('')
          setRefs([])
          setTrigger(undefined)
          refresh()
        })
      }}>
      {choices.length > 0 && <div className="suggest" id={suggestionId} role="listbox">
        {choices.map((item, index) => <button type="button" key={item.id}
          className={index === active ? 's-item on' : 's-item'}
          onMouseDown={event => event.preventDefault()}
          onClick={() => choose(item)}>
          <b>{item.text}</b>
          <span className="s-right"><small>{item.detail}</small></span>
        </button>)}
      </div>}

      {refs.length > 0 && <div className="ref-chips">
        {refs.map(ref => <span className="ref-chip" key={JSON.stringify(ref)}>
          <code className="mono">{refText(ref)}</code>
          <button type="button" aria-label={`移除引用 ${refText(ref)}`} onClick={() => setRefs(refs.filter(item => item !== ref))}>×</button>
        </span>)}
      </div>}

      <fieldset disabled={action.busy} style={{ gap: 4 }}>
        <textarea ref={input} className="composer-input" rows={2} aria-label="协作内容" placeholder="@ 成员，/ 指令…" value={body}
          aria-controls={choices.length ? suggestionId : undefined}
          onCompositionEnd={event => { composing.current = false; updateTrigger(event.currentTarget.value, event.currentTarget.selectionStart) }}
          onKeyDown={keyboard}
          onChange={event => {
            const text = event.target.value
            const slash = /^\/(\w+)\s/.exec(text)
            if (!isComposing(composing.current, event.nativeEvent as InputEvent) && slash && Object.hasOwn(commands, slash[1])) {
              command(slash[1] as Command)
              setBody(text.slice(slash[0].length))
              setTrigger(undefined)
              return
            }
            setBody(text)
            updateTrigger(text, event.currentTarget.selectionStart)
          }}
          onClick={event => updateTrigger(event.currentTarget.value, event.currentTarget.selectionStart)}
          onKeyUp={event => {
            if (['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) updateTrigger(event.currentTarget.value, event.currentTarget.selectionStart)
          }} />

        {needsExtra && <div className="composer-extra">
          {useAssignment && <Assignment key={target} epoch={epoch} initial={target} />}
          {mode === 'draft' && policy?.member_id && <div className="line">
            <QuotaBadge pool={assistantPool.data?.pool} reserved={assistantPool.data?.reserved_estimate} />
            <Check name="quota">确认以未知额度起草</Check>
          </div>}
          {mode === 'directive' && !extra && directive === 'supplement' && (task.task.clarification_pending || task.task.block_reason) &&
            <Check name="resolve">解除阻塞</Check>}
          {mode === 'directive' && !extra && (directive === 'return' || directive === 'cancel') && <Field name="reason" required multi>理由</Field>}
          {mode === 'directive' && !extra && directive === 'return' && <Field name="changes" required multi>修改要求</Field>}
          {childRows.length > 0 && <div className="line">
            <small className="muted">同时取消：</small>
            {childRows.map(child => <label className="check" key={child.task_id}><input type="checkbox" name="child" value={child.task_id} />{child.title}</label>)}
          </div>}
          {showRefs && <div className="line">
            <select aria-label="添加固定引用" style={{ width: 'auto' }} value="" onChange={event => {
              const [kind, id] = event.target.value.split(':', 2)
              if (id) setRefs(uniqueRefs([...refs, kind === 'r' ? { revision_id: id } : { submission_id: id }]))
            }}>
              <option value="">选择引用</option>
              <option value={`r:${task.revision_id}`}>当前任务修订 · v{task.current_revision}</option>
              {task.active_submission && <option value={`s:${task.active_submission.id}`}>当前交付</option>}
              {docs.data?.map(doc => <option value={`r:${doc.current_revision_id}`} key={doc.id}>{doc.name} · v{doc.current_revision}</option>)}
            </select>
            <ReadStatus {...docs} />
            <input style={{ width: 200 }} aria-label="引用 ID 或 SHA-256" placeholder="引用 ID 或 SHA-256" value={refInput}
              onKeyDown={event => { if (event.key === 'Enter' && !isComposing(composing.current, event.nativeEvent)) event.preventDefault() }}
              onChange={event => setRefInput(event.target.value)} />
            <button type="button" className="btn sm" disabled={!parseRefs(refInput).length} onClick={() => {
              setRefs(uniqueRefs([...refs, ...parseRefs(refInput)]))
              setRefInput('')
            }}>添加</button>
          </div>}
        </div>}

        <div className="composer-bar">
          <select aria-label="输入模式" value={mode} onChange={event => { setExtra(undefined); setMode(event.target.value as Mode) }}>
            <option value="static">静态询问</option>
            <option value="wake" disabled={!canWake}>唤醒询问</option>
            <option value="directive" disabled={!mutable}>发送指令</option>
            <option value="draft" disabled={!policy?.member_id || archived}>助理起草</option>
          </select>
          {mode === 'directive' && <select aria-label="指令" value={extra ?? directive} onChange={event => command(event.target.value as Command)}>
            {[...directives, 'review', 'accept', 'decompose'].map(id => <option key={id} value={id}
              disabled={id !== 'decompose' && !available.get(id as Directive)}>{commands[id as Command]}</option>)}
          </select>}
          {mode === 'static' && <select aria-label="询问成员" value={target} onChange={event => setTarget(event.target.value)}>
            <option value="">选择成员</option>{members.map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
          </select>}
          {mode === 'directive' && !extra && directive !== 'assign' && <span className="c-meta">
            → {members.find(member => member.id === targetMember)?.name || targetMember || '未分配'}
          </span>}
          <button type="button" className={showRefs ? 'btn sm active' : 'btn sm ghost'} aria-expanded={showRefs} onClick={() => setShowRefs(!showRefs)}>引用</button>
          <div className="spacer" />
          <button className="btn sm primary" disabled={disabled}>
            {action.busy ? '提交中…' : extra ? commands[extra]
              : mode === 'static' ? '查询快照' : mode === 'wake' ? '确认唤醒' : mode === 'draft' ? '请求起草' : '发送'}
          </button>
        </div>
      </fieldset>
    </form>
  </div>
}
