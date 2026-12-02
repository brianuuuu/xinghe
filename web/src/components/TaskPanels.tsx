import { useState } from 'react'
import { api, errorLabel, query, saveDownload, segment, uploadArtifact } from '../lib/api'
import { useAction, useGet, useList, useMarkdown, type Refresh } from '../lib/hooks'
import { openTask, workbench } from '../lib/router'
import type { Draft, Logs, LogStream, Member, ObjectRef, Revision, RevisionDiff, Run, RunDetail, Submission, TaskDetail, TaskRow } from '../lib/types'
import { ArtifactLinks, Badge, date, Dialog, ErrorBox, Field, Form, Markdown, parseRefs, ReadStatus, RevisionPreview, value } from './common'
import { TaskEditor } from './TaskEditor'

function RevisionCompare({ revisions, current }: { revisions: Revision[]; current: string }) {
  const [from, setFrom] = useState(revisions.find(item => item.id !== current)?.id ?? '')
  const [to, setTo] = useState(current)
  const diff = useGet<RevisionDiff>(from && to && from !== to
    ? query('/diff', { from_revision_id: from, to_revision_id: to }) : '', 0)
  const options = revisions.map(item => <option key={item.id} value={item.id}>v{item.rev_num} · {date(item.created_at)}</option>)
  return <section className="stack">
    <div className="field-grid">
      <label>起始修订<select value={from} onChange={event => setFrom(event.target.value)}>{options}</select></label>
      <label>结束修订<select value={to} onChange={event => setTo(event.target.value)}>{options}</select></label>
    </div>
    <ReadStatus {...diff} />
    {diff.data && <pre className="diff">{diff.data.unified_diff.split('\n').map((line, index) => {
      const type = line.startsWith('+++ ') || line.startsWith('--- ') || line.startsWith('@@') ? 'meta'
        : line.startsWith('+') ? 'added' : line.startsWith('-') ? 'removed' : 'context'
      return <span key={index} data-diff={type}>{line || ' '}</span>
    })}</pre>}
  </section>
}

function AppointmentLink({ task }: { task: TaskDetail }) {
  const [preview, setPreview] = useState('')
  const id = task.task.appointment_revision_id
  return id ? <>
    <button onClick={() => setPreview(id)}>预览固定任命</button>
    {preview && <Dialog title="固定任命" onClose={() => setPreview('')} drawer>
      <code>{preview}</code><RevisionPreview id={preview} />
    </Dialog>}
  </> : null
}

export function ReviewLinks({ task, members }: { task: TaskDetail; members: Member[] }) {
  if (!task.reviews?.length) return null
  return <section className="stack">
    <h2>关联评审</h2>
    {task.reviews.map(review => <div className="line" key={review.review_task_id}>
      <a href={workbench(task.project_id, review.review_task_id)}>评审 · {members.find(member => member.id === review.reviewer_id)?.name || review.reviewer_id}</a>
      <Badge state={review.business_state} />
      <Badge state={review.current_target ? 'current_target' : 'historical_target'} />
      {review.valid ? <Badge state="verified" /> : <Badge state="invalid_review" />}
    </div>)}
  </section>
}

export function TaskDocuments({ task, tasks, epoch, refresh, draft, archived, onDone }: {
  task: TaskDetail; tasks: TaskRow[]; epoch: number; refresh: Refresh; draft?: Draft; archived: boolean; onDone: () => void
}) {
  const [mode, setMode] = useState<'preview' | 'edit' | 'diff'>(draft ? 'edit' : 'preview')
  const [revision, setRevision] = useState('')
  const revisions = useList<Revision>(`/tasks/${segment(task.task_id)}/revisions`, epoch)
  const selected = revision || task.revision_id
  const source = useMarkdown(mode === 'preview' ? selected : '')
  const history = [...(revisions.data ?? [])].sort((a, b) => b.rev_num - a.rev_num)
  const editable = !archived && !['accepted', 'cancelled'].includes(task.business_state)
  return <div className="stack">
    <nav className="tabs" aria-label="文档操作">
      <button aria-pressed={mode === 'preview'} onClick={() => setMode('preview')}>预览</button>
      {editable && <button aria-pressed={mode === 'edit'} onClick={() => setMode('edit')}>编辑草稿</button>}
      <button aria-pressed={mode === 'diff'} disabled={history.length < 2} onClick={() => setMode('diff')}>版本对比</button>
      <AppointmentLink task={task} />
    </nav>
    <ReadStatus {...revisions} />
    {mode === 'preview' && <>
      <div className="line">
        <select aria-label="文档修订" value={revision} onChange={event => setRevision(event.target.value)}>
          <option value="">当前修订 · v{task.current_revision}</option>
          {history.map(item => <option key={item.id} value={item.id}>v{item.rev_num} · {date(item.created_at)}</option>)}
        </select>
        <button disabled={source.data === undefined} onClick={() => {
          if (source.data !== undefined) saveDownload(new Blob([source.data], { type: 'text/plain;charset=utf-8' }), `${selected}.md`)
        }}>下载 .md</button>
      </div>
      <ReadStatus {...source} />
      {source.data !== undefined && <Markdown source={source.data} />}
    </>}
    {mode === 'edit' && editable && <TaskEditor key={draft?.draft_id ?? task.task_id} project={task.project_id} task={task} draft={draft}
      tasks={tasks} epoch={epoch} refresh={refresh} onDiscard={() => { setMode('preview'); onDone() }}
      onPublish={() => { setRevision(''); setMode('preview'); onDone() }} />}
    {mode === 'diff' && history.length > 1 && <RevisionCompare revisions={history} current={task.revision_id} />}
  </div>
}

export function TaskSubmissions({ task, epoch }: { task: TaskDetail; epoch: number }) {
  const [selected, setSelected] = useState('')
  const [filter, setFilter] = useState('')
  const [uploaded, setUploaded] = useState<ObjectRef>()
  const upload = useAction()
  const list = useList<Submission>(`/tasks/${segment(task.task_id)}/submissions`, epoch)
  const rows = [...(list.data ?? [])].sort((a, b) => b.created_at.localeCompare(a.created_at))
  const id = selected || task.active_submission?.id || rows[0]?.id
  const detail = useGet<Submission>(id ? `/submissions/${segment(id)}` : '', epoch)
  const term = filter.trim().toLowerCase()
  const artifacts = detail.data?.artifact_refs?.filter(file =>
    [file.path, file.object.sha256, file.object.media_type].some(part => part.toLowerCase().includes(term))) ?? []
  const patch = detail.data?.patch_object_hash
  const showPatch = patch && [patch, '交付补丁', 'text/x-diff'].some(part => part.includes(term))

  return <div className="stack">
    <div className="actions"><AppointmentLink task={task} /></div>
    <ReadStatus {...list} />
    {list.data?.length === 0 && <p className="muted">暂无交付</p>}
    {rows.length > 0 && <label>交付记录<select value={id ?? ''} onChange={event => setSelected(event.target.value)}>
      {rows.map(item => <option key={item.id} value={item.id}>{date(item.created_at)} · {item.id}</option>)}
    </select></label>}
    <ReadStatus {...detail} />
    {detail.data && <section className="panel-card stack">
      <div className="line">
        <Badge state={detail.data.outcome} />
        {detail.data.id === task.active_submission?.id && <small className="count">当前交付</small>}
        <small>规格 v{detail.data.spec_revision}</small>
      </div>
      <div className="muted">{detail.data.member_id} · {detail.data.run_id}</div>
      {detail.data.report_revision_id && <RevisionPreview id={detail.data.report_revision_id} />}
      <input type="search" aria-label="筛选产物" placeholder="文件名、哈希或类型" value={filter} onChange={event => setFilter(event.target.value)} />
      {term && !artifacts.length && !showPatch && <small className="muted">无匹配产物</small>}
      <ArtifactLinks artifacts={artifacts} context={{ submissionId: detail.data.id }} />
      {showPatch && <ArtifactLinks
        artifacts={[{ path: '交付补丁', object: { sha256: patch } }]}
        context={{ submissionId: detail.data.id }} />}
    </section>}
    <details className="panel-card">
      <summary>管理员附件上传</summary>
      <form onSubmit={event => {
        event.preventDefault()
        const file = new FormData(event.currentTarget).get('file')
        setUploaded(undefined)
        if (file instanceof File && file.name) void upload.run(async () => setUploaded(await uploadArtifact(file)))
      }}>
        <fieldset disabled={upload.busy}>
          <label>文件<input name="file" type="file" required /></label>
          <button>{upload.busy ? '上传中…' : '上传附件'}</button>
        </fieldset>
      </form>
      <ErrorBox error={upload.error} />
      {uploaded && <div className="stack" role="status">
        <strong>已上传 · 待引用</strong><code>{uploaded.sha256}</code><small>{uploaded.size.toLocaleString()} B · {uploaded.media_type}</small>
      </div>}
    </details>
  </div>
}

function RunLogs({ path, epoch }: { path: string; epoch: number }) {
  const [stream, setStream] = useState<LogStream>('all')
  const [cursors, setCursors] = useState([''])
  const log = useGet<Logs>(query(`${path}/logs`, { stream, cursor: cursors.at(-1), limit: 50 }), epoch)
  return <section className="stack">
    <div className="section-head"><h3>脱敏日志</h3>
      <select aria-label="日志流" value={stream} onChange={event => { setStream(event.target.value as LogStream); setCursors(['']) }}>
        <option value="all">全部</option><option value="stdout">stdout</option><option value="stderr">stderr</option>
      </select>
    </div>
    <ReadStatus {...log} />
    {log.data && <pre className="logs">{log.data.lines.map(line =>
      <span className="log-line" key={`${line.stream}:${line.line}`}><span className="muted">{line.stream} {line.line + 1} </span>{line.text}</span>)}
      {log.data.lines.length === 0 && '暂无日志'}</pre>}
    <div className="actions">
      <button disabled={cursors.length === 1} onClick={() => setCursors(values => values.slice(0, -1))}>上一页</button>
      <button disabled={!log.data?.next_cursor} onClick={() => {
        const next = log.data?.next_cursor
        if (next) setCursors(values => [...values, next])
      }}>下一页</button>
      <button onClick={log.retry}>刷新日志</button>
      <small className="muted">第 {cursors.length} 页</small>
    </div>
  </section>
}

function RunInspector({ run, epoch, refresh }: { run: RunDetail; epoch: number; refresh: Refresh }) {
  const path = `/runs/${segment(run.id)}`
  const [action, setAction] = useState<'stop' | 'resolve'>()
  const processing = !['exited', 'failed', 'stopping', 'unknown'].includes(run.state)
  return <section className="panel-card stack">
    <div className="line"><Badge state={run.state} /><code>{run.id}</code></div>
    <dl className="facts">
      <dt>任务规格</dt><dd>v{run.spec_revision} · <code>{run.task_revision_id}</code></dd>
      <dt>成员</dt><dd><code>{run.member_id}</code></dd>
      <dt>执行租约</dt><dd>{run.lease?.run_id === run.id
        ? <>代次 {run.lease.epoch} · {run.lease.expires_at && date(run.lease.expires_at)}</> : '无当前租约'}</dd>
      <dt>服务代号</dt><dd>{run.service_generation}</dd>
      <dt>进程</dt><dd>{run.process_identity ? `PID ${run.process_identity.pid}` : '—'}</dd>
      <dt>基线快照</dt><dd><code>{run.base_snapshot_hash || '—'}</code></dd>
      <dt>结果快照</dt><dd><code>{run.result_snapshot_hash || '—'}</code></dd>
      {run.exit_code !== null && <><dt>退出码</dt><dd>{run.exit_code}</dd></>}
    </dl>
    {run.errors.map(code => <ErrorBox key={code} error={`${errorLabel(code)}（${code}）`} />)}
    {processing && <button className="danger" onClick={() => setAction(action === 'stop' ? undefined : 'stop')}>停止运行</button>}
    {run.state === 'unknown' && <button onClick={() => setAction(action === 'resolve' ? undefined : 'resolve')}>处置未知运行</button>}
    {action === 'stop' && <Form submit="确认停止" danger action={async fields => {
      await api(`${path}/stop`, 'POST', { reason: value(fields, 'reason').trim() })
      setAction(undefined)
      refresh()
    }}><Field name="reason" required multi>停机原因</Field></Form>}
    {action === 'resolve' && <Form submit="提交处置" action={async fields => {
      await api(`${path}/resolve`, 'POST', {
        expected_state: 'unknown', evidence: parseRefs(value(fields, 'evidence')), resolution: value(fields, 'resolution'),
      })
      setAction(undefined)
      refresh()
    }}>
      <Field name="evidence" required multi>核验证据 ID 或 SHA-256（每行一条）</Field>
      <label>确认终态<select name="resolution" required defaultValue="">
        <option value="">选择终态</option><option value="exited">已退出</option><option value="failed">失败</option>
      </select></label>
    </Form>}
    <RunLogs path={path} epoch={epoch} />
  </section>
}

export function TaskRuns({ task, epoch, refresh }: { task: TaskDetail; epoch: number; refresh: Refresh }) {
  const [selected, setSelected] = useState('')
  const runs = useList<Run>(query('/runs', { task_id: task.task_id }), epoch)
  const sorted = [...(runs.data ?? [])].sort((a, b) => b.created_at.localeCompare(a.created_at))
  const id = selected || task.active_run?.id || sorted[0]?.id || task.latest_run?.id
  const run = useGet<RunDetail>(id ? `/runs/${segment(id)}` : '', epoch)
  return <div className="stack">
    <ReadStatus {...runs} />
    {runs.data?.length === 0 && <p className="muted">暂无运行</p>}
    {sorted.length > 0 && <label>运行记录<select value={id ?? ''} onChange={event => setSelected(event.target.value)}>
      {sorted.map(row => <option key={row.id} value={row.id}>{date(row.created_at)} · {row.id}</option>)}
    </select></label>}
    <ReadStatus {...run} />{run.data && <RunInspector key={run.data.id} run={run.data} epoch={epoch} refresh={refresh} />}
  </div>
}

export function NewDraftDocument({ draft, epoch, refresh }: { draft: Draft; epoch: number; refresh: Refresh }) {
  return <TaskEditor key={draft.draft_id} draft={draft} project={draft.project_id} epoch={epoch} refresh={refresh}
    onPublish={id => openTask(draft.project_id, id)} onDiscard={() => openTask(draft.project_id)} />
}
