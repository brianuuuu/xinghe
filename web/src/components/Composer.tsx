import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { api, segment } from '../lib/api'
import { activeTrigger, isComposing, refText, uniqueRefs, type Trigger } from '../lib/composer'
import { useAction, useList, type Refresh } from '../lib/hooks'
import type { ChatDispatchResult, FixedRef, FlowMode, Member, ProjectDoc, TaskDetail } from '../lib/types'
import { ErrorBox, ReadStatus } from './common'

export function Composer({ task, members, epoch, refresh, archived, preferredMember }: {
  task: TaskDetail; members: Member[]; epoch: number; refresh: Refresh; archived: boolean
  preferredMember?: string
}) {
  const enabledMembers = useMemo(() => members.filter(m => m.enabled), [members])
  const defaultTarget = useMemo(() => {
    if (preferredMember && enabledMembers.some(m => m.id === preferredMember)) return preferredMember
    if (task.task.owner_member_id && enabledMembers.some(m => m.id === task.task.owner_member_id)) return task.task.owner_member_id
    return enabledMembers.find(m => m.cli_config.is_orchestrator)?.id ?? enabledMembers[0]?.id ?? ''
  }, [preferredMember, task.task.owner_member_id, enabledMembers])

  const [body, setBody] = useState('')
  const [target, setTarget] = useState(defaultTarget)
  const [flowMode, setFlowMode] = useState<FlowMode>(task.workflow?.flow_mode ?? 'step')
  const [planSteps, setPlanSteps] = useState(false)
  const [refs, setRefs] = useState<FixedRef[]>([])
  const [showRefs, setShowRefs] = useState(false)
  const [trigger, setTrigger] = useState<Trigger>()
  const [active, setActive] = useState(0)
  const composing = useRef(false)
  const input = useRef<HTMLTextAreaElement>(null)
  const form = useRef<HTMLFormElement>(null)
  const suggestionId = useId()
  const action = useAction()
  const docs = useList<ProjectDoc>(showRefs ? `/projects/${segment(task.project_id)}/docs?archived=false` : '', epoch)

  useEffect(() => {
    if (preferredMember && enabledMembers.some(m => m.id === preferredMember)) {
      setTarget(preferredMember)
    } else if (!target && defaultTarget) {
      setTarget(defaultTarget)
    }
  }, [preferredMember, defaultTarget, enabledMembers, target])

  useEffect(() => {
    if (task.workflow?.flow_mode) setFlowMode(task.workflow.flow_mode)
  }, [task.workflow?.flow_mode])

  const choices = useMemo(() => {
    if (!trigger || trigger.kind !== '@') return []
    const q = trigger.query.toLowerCase()
    return enabledMembers.filter(m =>
      !q || m.name.toLowerCase().includes(q) || m.id.toLowerCase().includes(q) || m.harness.includes(q),
    ).slice(0, 8)
  }, [trigger, enabledMembers])

  const cancelled = task.business_state === 'cancelled'
  const busyRun = Boolean(task.active_run)
  const disabled = archived || cancelled || busyRun || !target || !body.trim()

  function updateTrigger(text: string, caret: number) {
    if (composing.current) return
    const t = activeTrigger(text, caret)
    setTrigger(t?.kind === '@' ? t : undefined)
    setActive(0)
  }

  function chooseMember(member: Member) {
    if (!trigger || composing.current) return
    setTarget(member.id)
    const next = body.slice(0, trigger.start) + body.slice(trigger.end)
    setBody(next)
    setTrigger(undefined)
    requestAnimationFrame(() => {
      input.current?.focus()
      input.current?.setSelectionRange(trigger.start, trigger.start)
    })
  }

  function keyboard(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (isComposing(composing.current, event.nativeEvent)) return
    if (choices.length && ['ArrowUp', 'ArrowDown'].includes(event.key)) {
      event.preventDefault()
      setActive(i => (i + (event.key === 'ArrowDown' ? 1 : -1) + choices.length) % choices.length)
    } else if (event.key === 'Escape' && trigger) {
      event.preventDefault()
      setTrigger(undefined)
    } else if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault()
      if (choices.length) chooseMember(choices[active] ?? choices[0])
      else if (!disabled) form.current?.requestSubmit()
    }
  }

  return <div className="composer" aria-label="对话指令输入">
    {action.error && <div style={{ maxWidth: 780, margin: '0 auto 6px' }}><ErrorBox error={action.error} /></div>}

    <form ref={form} className="composer-box"
      onCompositionStart={() => { composing.current = true; setTrigger(undefined) }}
      onCompositionEnd={() => { composing.current = false }}
      onSubmit={event => {
        event.preventDefault()
        if (composing.current || disabled) return
        const text = body.trim()
        void action.run(async () => {
          await api<ChatDispatchResult>(`/tasks/${segment(task.task_id)}/chat`, 'POST', {
            body: text,
            target_member_id: target,
            refs,
            flow_mode: flowMode,
            plan_steps: planSteps,
          })
          setBody('')
          setRefs([])
          setPlanSteps(false)
          setTrigger(undefined)
          refresh()
        })
      }}>
      {choices.length > 0 && <div className="suggest" id={suggestionId} role="listbox">
        {choices.map((item, index) => <button type="button" key={item.id}
          className={index === active ? 's-item on' : 's-item'}
          onMouseDown={e => e.preventDefault()}
          onClick={() => chooseMember(item)}>
          <b>{item.name}</b>
          <span className="s-right"><small className="mono">{item.harness} · {item.model}</small></span>
        </button>)}
      </div>}

      {refs.length > 0 && <div className="ref-chips">
        {refs.map(ref => <span className="ref-chip" key={JSON.stringify(ref)}>
          <code className="mono">{refText(ref)}</code>
          <button type="button" aria-label={`移除引用 ${refText(ref)}`} onClick={() => setRefs(refs.filter(item => item !== ref))}>×</button>
        </span>)}
      </div>}

      <fieldset disabled={action.busy} style={{ gap: 4 }}>
        <textarea ref={input} className="composer-input" rows={2} aria-label="输入指令"
          value={body}
          aria-controls={choices.length ? suggestionId : undefined}
          onCompositionEnd={e => { composing.current = false; updateTrigger(e.currentTarget.value, e.currentTarget.selectionStart) }}
          onKeyDown={keyboard}
          onChange={e => {
            setBody(e.target.value)
            updateTrigger(e.target.value, e.currentTarget.selectionStart)
          }}
          onClick={e => updateTrigger(e.currentTarget.value, e.currentTarget.selectionStart)} />

        {showRefs && <div className="composer-extra">
          <div className="line">
            <select aria-label="引用参考文档或交付" style={{ width: 'auto' }} value="" onChange={event => {
              const [kind, id] = event.target.value.split(':', 2)
              if (id) setRefs(uniqueRefs([...refs, kind === 'r' ? { revision_id: id } : { submission_id: id }]))
            }}>
              <option value="">选择文档或交付</option>
              {task.active_submission && <option value={`s:${task.active_submission.id}`}>当前交付 · report.md</option>}
              {docs.data?.map(doc => <option value={`r:${doc.current_revision_id}`} key={doc.id}>{doc.name} · v{doc.current_revision}</option>)}
            </select>
            <ReadStatus {...docs} />
          </div>
        </div>}

        <div className="composer-bar">
          <select aria-label="发给成员" value={target} onChange={e => setTarget(e.target.value)}>
            {enabledMembers.length === 0 && <option value="">无可用成员</option>}
            {enabledMembers.map(m => <option key={m.id} value={m.id}>
              {m.name}{m.cli_config.is_orchestrator ? ' (总控)' : ''}
            </option>)}
          </select>
          <select aria-label="工作流转节奏" value={flowMode} onChange={e => setFlowMode(e.target.value as FlowMode)}>
            <option value="step">单步确认</option>
            <option value="auto">自动流转</option>
            <option value="auto_commit">自动+提交</option>
          </select>
          <label className="check">
            <input type="checkbox" checked={planSteps} onChange={e => setPlanSteps(e.target.checked)} />
            <span>拆解步骤</span>
          </label>
          <button type="button" className={showRefs ? 'btn sm active' : 'btn sm ghost'} aria-expanded={showRefs}
            onClick={() => setShowRefs(!showRefs)}>引用</button>
          <div className="spacer" />
          {busyRun && <span className="c-meta">执行中</span>}
          <button className="btn sm primary" disabled={disabled}>
            {action.busy ? '下发中…' : '发送并执行'}
          </button>
        </div>
      </fieldset>
    </form>
  </div>
}
