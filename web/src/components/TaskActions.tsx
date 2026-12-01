import { useState } from 'react'
import { api, APIError, segment } from '../lib/api'
import { useList, type Refresh } from '../lib/hooks'
import type { Appointment, Commit, Member, Role, TaskDetail, TaskRow } from '../lib/types'
import { Check, Dialog, Field, Form, label, lines, parseRefs, ReadStatus, Refs, value } from './common'

type Action = 'assign' | 'supplement' | 'return' | 'accept' | 'cancel'
const titles: Record<Action, string> = { assign: '分配任务', supplement: '补充任务', return: '退回交付', accept: '验收任务', cancel: '取消任务' }
const terminal = (task: TaskRow) => task.business_state === 'accepted' || task.business_state === 'cancelled'
function descendants(tasks: TaskRow[], id: string) {
  const parents = new Set([id])
  const result: TaskRow[] = []
  const children = new Map<string, TaskRow[]>()
  for (const task of tasks) {
    const siblings = children.get(task.parent_task_id) ?? []
    siblings.push(task)
    children.set(task.parent_task_id, siblings)
  }
  const queue = [id]
  for (const parent of queue) {
    for (const child of children.get(parent) ?? []) {
      if (parents.has(child.task_id)) continue
      parents.add(child.task_id)
      queue.push(child.task_id)
      if (!terminal(child)) result.push(child)
    }
  }
  return result
}

function Assignment({ epoch }: { epoch: number }) {
  const members = useList<Member>('/members?enabled=true', epoch)
  const appointments = useList<Appointment>('/appointments?revoked=false', epoch)
  const roles = useList<Role>('/roles', epoch)
  const [member, setMember] = useState('')
  return <>
    <ReadStatus {...members} /><ReadStatus {...appointments} /><ReadStatus {...roles} />
    <label>承办成员<select name="member" required value={member} onChange={event => setMember(event.target.value)}>
      <option value="">选择成员</option>
      {members.data?.map(item => <option key={item.id} value={item.id}>{item.name} · {item.model}</option>)}
    </select></label>
    <label>固定任命修订<select key={member} name="appointment" defaultValue="" required>
      <option value="">选择任命</option>
      {appointments.data?.filter(item => item.member_id === member).map(item => <option key={item.id} value={item.current_revision_id}>
        {roles.data?.find(role => role.id === item.role_id)?.name || item.role_id} · v{item.current_revision} · {item.current_revision_id}
      </option>)}
    </select></label>
    <Check name="quota">额度未知时仍允许分配</Check>
  </>
}

function Supplement({ task }: { task: TaskDetail }) {
  const [patch, setPatch] = useState(false)
  const [resolve, setResolve] = useState(false)
  const spec = task.revision.structured.task
  return <>
    <Field name="body" multi required={!patch && !resolve}>补充说明</Field>
    <label className="check"><input type="checkbox" checked={patch} onChange={event => setPatch(event.target.checked)} />修订规格</label>
    {patch && <>
      <Field name="title" initial={task.title} required>标题</Field>
      <Field name="goal" initial={spec?.goal} required multi>目标</Field>
      <Field name="criteria" initial={spec?.acceptance_criteria?.join('\n')} required multi>验收标准（每行一条）</Field>
      <Field name="scope" initial={task.task.file_scope?.join('\n')} multi>文件范围（每行一条）</Field>
    </>}
    {(task.task.clarification_pending || task.task.block_reason) && <label className="check">
      <input type="checkbox" name="resolve" checked={resolve} onChange={event => setResolve(event.target.checked)} />解除阻塞
    </label>}
    <Field name="evidence" multi required={resolve}>证据 ID 或 SHA-256（每行一条）</Field>
  </>
}

function ActionDialog({ action, task, epoch, allTasks, onClose, onComplete }: {
  action: Action; task: TaskDetail; epoch: number; allTasks: TaskRow[]; onClose: () => void
  onComplete: (result: Commit) => void
}) {
  const children = descendants(allTasks, task.task_id)
  const reviewing = task.business_state === 'reviewing'
  const submission = task.active_submission
  const aggregate = task.task.kind === 'group' || task.task.kind === 'acceptance'
  return <Dialog title={titles[action]} onClose={onClose} drawer>
    <p className="muted">{task.title} · 修订 v{task.current_revision} · 规格 v{task.spec_revision}</p>
    <Form submit={titles[action]} danger={action === 'cancel' || action === 'return'} action={async fields => {
      const body = value(fields, 'body').trim()
      const reason = value(fields, 'reason').trim()
      const evidence = parseRefs(value(fields, 'evidence'))
      if ((action === 'cancel' || action === 'return' || action === 'accept' && reviewing) && !reason) {
        throw new APIError('invalid_request', 400)
      }
      const payloads = {
        assign: { member_id: value(fields, 'member'), appointment_revision_id: value(fields, 'appointment'), unknown_quota_ack: fields.has('quota') },
        supplement: { body, resolve_block: fields.has('resolve'), evidence_refs: evidence,
          ...(fields.has('title') ? { spec_patch: { title: value(fields, 'title'), goal: value(fields, 'goal'),
            acceptance_criteria: lines(value(fields, 'criteria')), file_scope: lines(value(fields, 'scope')) } } : {}) },
        return: { submission_id: value(fields, 'submission'), reason, required_changes: value(fields, 'changes') },
        accept: { submission_id: value(fields, 'submission'), reason, override: fields.has('override'),
          ...(aggregate ? { aggregate_refs: task.task.inputs ?? [] } : {}) },
        cancel: { reason, cancel_children: children.filter(child => fields.getAll('child').includes(child.task_id)).map(child => ({
          task_id: child.task_id, expected_revision: child.current_revision, expected_spec_revision: child.spec_revision,
        })) },
      }
      const result = await api<Commit>(`/tasks/${segment(task.task_id)}/${action}`, 'POST', {
        expected_revision: task.current_revision, expected_spec_revision: task.spec_revision, ...payloads[action],
      })
      onComplete(result)
    }}>
      {action === 'assign' && <Assignment epoch={epoch} />}
      {action === 'supplement' && <Supplement task={task} />}
      {(action === 'return' || action === 'accept') && submission && <label>当前交付
        <select name="submission" required defaultValue="">
          <option value="">选择当前交付</option><option value={submission.id}>{submission.id} · {label(submission.outcome)}</option>
        </select>
      </label>}
      {action === 'accept' && aggregate && <Refs list={task.task.inputs} />}
      {action === 'accept' && reviewing && <Check name="override" required>越过当前评审直接验收</Check>}
      {(action === 'return' || action === 'accept' || action === 'cancel') && <Field name="reason" multi required={action !== 'accept' || reviewing}>
        {action === 'accept' && reviewing ? '直接验收理由' : '理由'}
      </Field>}
      {action === 'return' && <Field name="changes" multi required>修改要求</Field>}
      {action === 'cancel' && children.length > 0 && <fieldset className="child-checks"><legend>同时取消所选子任务</legend>
        {children.map(child => <label className="check" key={child.task_id}>
          <input type="checkbox" name="child" value={child.task_id} />{child.title} · v{child.spec_revision}
        </label>)}
      </fieldset>}
    </Form>
  </Dialog>
}

export function TaskActions({ task, epoch, tasks, refresh }: {
  task: TaskDetail; epoch: number; tasks: TaskRow[]; refresh: Refresh
}) {
  const [dialog, setDialog] = useState<{ action: Action; task: TaskDetail; tasks: TaskRow[] }>()
  const [notice, setNotice] = useState('')
  const state = task.business_state
  const hasSubmission = Boolean(task.active_submission)
  const canAssign = task.readiness.ready && (state === 'published' || state === 'needs_revision')
    && ['execution', 'review'].includes(task.task.kind)
  const canAccept = (state === 'submitted' || state === 'awaiting_acceptance' || state === 'reviewing')
    && (hasSubmission || ['group', 'acceptance'].includes(task.task.kind))
    || task.task.kind === 'acceptance' && state === 'published'
  const actions: [Action, boolean][] = [
    ['assign', canAssign], ['supplement', true],
    ['return', hasSubmission && ['submitted', 'reviewing', 'awaiting_acceptance'].includes(state)],
    ['accept', canAccept && !task.task.clarification_pending], ['cancel', true],
  ]
  return <>
    {!['accepted', 'cancelled'].includes(state) && <div className="actions task-actions" aria-label="任务动作">
      {actions.map(([action, available]) => <button key={action} disabled={!available}
        className={action === 'assign' && available ? 'primary' : action === 'cancel' ? 'danger' : ''}
        onClick={() => { setNotice(''); setDialog({ action, task, tasks }) }}>{titles[action]}</button>)}
    </div>}
    {notice && <p className="muted" role="status">{notice}</p>}
    {dialog && <ActionDialog action={dialog.action} task={dialog.task} allTasks={dialog.tasks} epoch={epoch} onClose={() => setDialog(undefined)}
      onComplete={result => {
        setDialog(undefined)
        if (result.run_stop_status && result.run_stop_status !== 'none') setNotice(`运行停机状态 · ${label(result.run_stop_status)}`)
        refresh()
      }} />}
  </>
}
