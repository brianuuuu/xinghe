import { useState } from 'react'
import { api, APIError, segment } from '../lib/api'
import { baseline } from '../lib/composer'
import type { Refresh } from '../lib/hooks'
import type { Commit, TaskDetail, TaskRow } from '../lib/types'
import { Check, Dialog, Field, Form, label, lines, parseRefs, Refs, value } from './common'
import { Assignment, assignmentFields } from './Assignment'

export type TaskAction = 'assign' | 'supplement' | 'return' | 'accept' | 'cancel' | 'review'
const titles: Record<TaskAction, string> = {
  assign: '分配', supplement: '补充', return: '退回', accept: '验收', cancel: '取消', review: '发起评审',
}
const dialogTitles: Record<TaskAction, string> = {
  assign: '分配任务', supplement: '补充任务', return: '退回交付', accept: '验收任务', cancel: '取消任务', review: '发起评审',
}
const terminal = (task: TaskRow) => task.business_state === 'accepted' || task.business_state === 'cancelled'

export function descendants(tasks: TaskRow[], id: string) {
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
  action: TaskAction; task: TaskDetail; epoch: number; allTasks: TaskRow[]; onClose: () => void
  onComplete: (result: Commit) => void
}) {
  const children = descendants(allTasks, task.task_id)
  const submission = task.active_submission
  const aggregate = task.task.kind === 'group' || task.task.kind === 'acceptance'
  const reviews = (task.reviews ?? []).filter(review => review.valid && review.current_target
    && review.outcome === 'completed' && review.review_submission_id)
  const requiresOverride = !aggregate && (task.business_state === 'reviewing' || reviews.length === 0)
  const [assignReview, setAssignReview] = useState(false)

  return <Dialog title={dialogTitles[action]} onClose={onClose} drawer>
    <p className="muted mono">{task.title} · 修订 v{task.current_revision} · 规格 v{task.spec_revision}</p>
    <Form submit={dialogTitles[action]} danger={action === 'cancel' || action === 'return'} action={async fields => {
      const body = value(fields, 'body').trim()
      const reason = value(fields, 'reason').trim()
      const evidence = parseRefs(value(fields, 'evidence'))
      if ((action === 'cancel' || action === 'return' || action === 'accept' && requiresOverride) && !reason) {
        throw new APIError('invalid_request', 400)
      }
      const payloads = {
        assign: assignmentFields(fields),
        supplement: {
          body, resolve_block: fields.has('resolve'), evidence_refs: evidence,
          ...(fields.has('title') ? {
            spec_patch: {
              title: value(fields, 'title'), goal: value(fields, 'goal'),
              acceptance_criteria: lines(value(fields, 'criteria')), file_scope: lines(value(fields, 'scope')),
            },
          } : {}),
        },
        return: { submission_id: value(fields, 'submission'), reason, required_changes: value(fields, 'changes') },
        accept: {
          submission_id: value(fields, 'submission'), review_submission_id: value(fields, 'review'), reason, override: fields.has('override'),
          ...(aggregate ? { aggregate_refs: task.task.inputs ?? [] } : {}),
        },
        cancel: {
          reason, cancel_children: children.filter(child => fields.getAll('child').includes(child.task_id)).map(child => ({
            task_id: child.task_id, ...baseline(child),
          })),
        },
        review: {
          submission_id: submission?.id, reviewer_id: value(fields, 'member'), appointment_revision_id: value(fields, 'appointment'),
          assign_review: assignReview, unknown_quota_ack: fields.has('quota'),
        },
      }
      const result = await api<Commit>(`/tasks/${segment(task.task_id)}/${action}`, 'POST', {
        ...baseline(task), ...payloads[action],
      })
      onComplete(result)
    }}>
      {action === 'assign' && <Assignment epoch={epoch} />}
      {action === 'review' && submission && <>
        <p>固定交付 <code>{submission.id}</code></p>
        <label className="check"><input type="checkbox" checked={assignReview} onChange={event => setAssignReview(event.target.checked)} />立即分配评审</label>
        <Assignment epoch={epoch} exclude={submission.member_id} quota={assignReview} />
      </>}
      {action === 'supplement' && <Supplement task={task} />}
      {(action === 'return' || action === 'accept') && submission && <label>当前交付
        <select name="submission" required defaultValue={submission.id}>
          <option value={submission.id}>{submission.id} · {label(submission.outcome)}</option>
        </select>
      </label>}
      {action === 'accept' && aggregate && <Refs list={task.task.inputs} />}
      {action === 'accept' && !aggregate && (requiresOverride
        ? <Check name="override" required>越过评审直接验收</Check>
        : <label>评审交付<select name="review" required defaultValue="">
          <option value="">选择有效评审</option>
          {reviews.map(review => <option key={review.review_task_id} value={review.review_submission_id}>{review.reviewer_id} · {review.review_submission_id}</option>)}
        </select></label>)}
      {(action === 'return' || action === 'accept' || action === 'cancel') && <Field name="reason" multi required={action !== 'accept' || requiresOverride}>
        {action === 'accept' && requiresOverride ? '直接验收理由' : '理由'}
      </Field>}
      {action === 'return' && <Field name="changes" multi required>修改要求</Field>}
      {action === 'cancel' && children.length > 0 && <fieldset className="drawer-sec"><legend className="muted">同时取消所选子任务</legend>
        {children.map(child => <label className="check" key={child.task_id}>
          <input type="checkbox" name="child" value={child.task_id} />{child.title} · v{child.spec_revision}
        </label>)}
      </fieldset>}
    </Form>
  </Dialog>
}

export function taskActions(task: TaskDetail): [TaskAction, boolean][] {
  const state = task.business_state
  const hasSubmission = Boolean(task.active_submission)
  const canAccept = task.readiness.acceptable || hasSubmission && ['submitted', 'reviewing', 'awaiting_acceptance'].includes(state)
  if (['accepted', 'cancelled'].includes(state)) return []
  return [
    ['assign', task.readiness.assignable], ['supplement', true],
    ['return', hasSubmission && ['submitted', 'reviewing', 'awaiting_acceptance'].includes(state)],
    ['review', task.task.kind === 'execution' && task.active_submission?.outcome === 'completed'
      && ['submitted', 'reviewing', 'awaiting_acceptance'].includes(state)],
    ['accept', canAccept && !task.task.clarification_pending && !task.task.block_reason], ['cancel', true],
  ]
}

export function TaskActions({ task, epoch, tasks, refresh, dialog, select }: {
  task: TaskDetail; epoch: number; tasks: TaskRow[]; refresh: Refresh
  dialog?: { action: TaskAction; task: TaskDetail }; select: (dialog?: { action: TaskAction; task: TaskDetail }) => void
}) {
  const [notice, setNotice] = useState('')
  const actions = taskActions(task)
  return <>
    {actions.map(([action, available]) => <button type="button" key={action} disabled={!available}
      className={action === 'assign' && available ? 'btn sm primary' : action === 'cancel' ? 'btn sm danger' : 'btn sm'}
      onClick={() => { setNotice(''); select({ action, task }) }}>{titles[action]}</button>)}
    {notice && <span className="pill warn" role="status">{notice}</span>}
    {dialog && <ActionDialog action={dialog.action} task={dialog.task} allTasks={tasks} epoch={epoch} onClose={() => select()}
      onComplete={result => {
        select()
        if (result.run_stop_status && result.run_stop_status !== 'none') setNotice(`运行停机 · ${label(result.run_stop_status)}`)
        refresh()
      }} />}
  </>
}
