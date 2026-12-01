import { useState } from 'react'
import { api, APIError, segment } from '../lib/api'
import { useAction, type Refresh } from '../lib/hooks'
import type { Draft, Published, TaskDetail, TaskSpec } from '../lib/types'
import { ErrorBox, Field, lines, parseRefs, refText, value } from './common'

export function TaskEditor({ project, draft, task, refresh, onPublish, onSaved, onDiscard }: {
  project: string; draft?: Draft; task?: TaskDetail; refresh: Refresh
  onPublish: (id: string) => void; onSaved?: (id: string) => void; onDiscard?: () => void
}) {
  const initial = task?.revision.structured.task
  const savedSpec = draft?.draft_json
  const [saved, setSaved] = useState(draft && { draft_id: draft.draft_id, version: draft.version })
  const baseline = useState(task && {
    revisionId: task.revision_id, expected_revision: task.current_revision, expected_spec_revision: task.spec_revision,
  })[0]
  const { busy, error, run } = useAction()
  const stale = Boolean(task && (draft?.base_revision_id ?? baseline?.revisionId) !== task.revision_id)
  async function save(spec: TaskSpec, raw_markdown: string) {
    const result = saved
      ? await api<NonNullable<typeof saved>>(`/drafts/${segment(saved.draft_id)}`, 'PATCH', {
          expected_version: saved.version, patch: spec, raw_markdown,
        })
      : await api<{ draft_id: string; version: number }>('/drafts', 'POST', {
          project_id: project, partial_fields: spec, raw_markdown,
          ...(task ? { task_id: task.task_id, base_revision_id: baseline?.revisionId } : {}),
        })
    setSaved(result)
    refresh()
    return result
  }

  return <form onSubmit={event => {
    event.preventDefault()
    const fields = new FormData(event.currentTarget)
    const submitter = (event.nativeEvent as SubmitEvent).submitter as HTMLButtonElement | null
    const publish = submitter?.value === 'publish'
    void run(async () => {
      const spec: TaskSpec = {
        title: value(fields, 'title').trim(), goal: value(fields, 'goal').trim(),
        acceptance_criteria: lines(value(fields, 'criteria')), file_scope: lines(value(fields, 'scope')),
        assignment_reason: value(fields, 'why'), inputs: parseRefs(value(fields, 'inputs')),
        depends_on: lines(value(fields, 'depends')),
      }
      if (publish && (!spec.title || !spec.goal || !spec.acceptance_criteria?.length)) {
        throw new Error('发布需要标题、目标和至少一条验收标准。')
      }
      if (publish && stale) throw new APIError('version_conflict', 409)
      const raw_markdown = value(fields, 'raw')
      if (publish && !saved && !task) {
        const result = await api<Published>('/tasks', 'POST', { project_id: project, spec, assign: false, raw_markdown })
        refresh()
        onPublish(result.task_id)
        return
      }
      const current = await save(spec, raw_markdown)
      if (!publish) {
        onSaved?.(current.draft_id)
        return
      }
      if (task && baseline) {
        await api(`/tasks/${segment(task.task_id)}/publish`, 'POST', {
          draft_id: current.draft_id, draft_version: current.version, assign: false,
          expected_revision: baseline.expected_revision, expected_spec_revision: baseline.expected_spec_revision,
        })
        onPublish(task.task_id)
      } else {
        const result = await api<Published>(`/drafts/${segment(current.draft_id)}/publish`, 'POST', {
          expected_version: current.version, assign: false,
        })
        onPublish(result.task_id)
      }
      refresh()
    })
  }}>
    <fieldset disabled={busy}>
      <Field name="title" initial={savedSpec?.title ?? initial?.task.title}>标题</Field>
      <Field name="goal" initial={savedSpec?.goal ?? initial?.goal} multi>目标</Field>
      <Field name="criteria" initial={(savedSpec ? savedSpec.acceptance_criteria : initial?.acceptance_criteria)?.join('\n')} multi>验收标准（每行一条）</Field>
      <details>
        <summary>范围与引用</summary>
        <Field name="scope" initial={(savedSpec ? savedSpec.file_scope : initial?.task.file_scope)?.join('\n')} multi>文件范围（每行一条）</Field>
        <Field name="why" initial={savedSpec?.assignment_reason ?? initial?.assignment_reason}>分配理由</Field>
        <Field name="depends" initial={(savedSpec ? savedSpec.depends_on : initial?.task.depends_on)?.join('\n')} multi>前置任务 ID（每行一条）</Field>
        <Field name="inputs" initial={(savedSpec ? savedSpec.inputs : initial?.task.inputs)?.map(refText).join('\n')} multi>固定输入 ID 或 SHA-256（每行一条）</Field>
        <Field name="raw" initial={draft?.raw_markdown} multi>Markdown 草稿笔记</Field>
      </details>
      <ErrorBox error={error || (stale ? '草稿基线已变化（version_conflict）' : '')} />
      <div className="actions">
        <button value="save">{busy ? '提交中…' : '保存草稿'}</button>
        <button value="publish" className="primary" disabled={stale}>发布任务</button>
        {saved && onDiscard && <button type="button" className="danger" onClick={() => void run(async () => {
          await api(`/drafts/${segment(saved.draft_id)}`, 'DELETE', { expected_version: saved.version })
          refresh()
          onDiscard()
        })}>丢弃草稿</button>}
        {saved && <small className="muted">草稿 v{saved.version}</small>}
      </div>
    </fieldset>
  </form>
}
