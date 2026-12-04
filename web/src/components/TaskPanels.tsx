import { useState } from 'react'
import { api, errorLabel, query, saveDownload, segment, uploadArtifact } from '../lib/api'
import { useAction, useGet, useList, useMarkdown, type Refresh } from '../lib/hooks'
import { openTask } from '../lib/router'
import type { Draft, Logs, LogStream, Member, ObjectRef, Revision, RevisionDiff, RunDetail, Submission, TaskDetail, TaskRow } from '../lib/types'
import { ArtifactLinks, Badge, date, Dialog, ErrorBox, Field, Form, label, Markdown, parseRefs, ReadStatus, RevisionPreview, value } from './common'
import { TaskEditor } from './TaskEditor'

function RevisionCompare({ revisions, current }: { revisions: Revision[]; current: string }) {
  const [from, setFrom] = useState(revisions.find(item => item.id !== current)?.id ?? '')
  const [to, setTo] = useState(current)
  const diff = useGet<RevisionDiff>(from && to && from !== to
    ? query('/diff', { from_revision_id: from, to_revision_id: to }) : '', 0)
  const options = revisions.map(item => <option key={item.id} value={item.id}>v{item.rev_num} · {date(item.created_at)}</option>)
  return <section className="stack">
    <div className="field-row">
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

export function TaskDocuments({ task, tasks, members, epoch, refresh, draft, archived, onDone }: {
  task: TaskDetail; tasks: TaskRow[]; members: Member[]; epoch: number; refresh: Refresh
  draft?: Draft; archived: boolean; onDone: () => void
}) {
  const [mode, setMode] = useState<'preview' | 'edit' | 'diff'>(draft ? 'edit' : 'preview')
  const [revision, setRevision] = useState('')
  const revisions = useList<Revision>(`/tasks/${segment(task.task_id)}/revisions`, epoch)
  const selected = revision || task.revision_id
  const source = useMarkdown(mode === 'preview' ? selected : '')
  const history = [...(revisions.data ?? [])].sort((a, b) => b.rev_num - a.rev_num)
  const editable = !archived && !['accepted', 'cancelled'].includes(task.business_state)
  const ownerName = members.find(m => m.id === task.task.owner_member_id)?.name || task.task.owner_member_id || '未分配'

  return <div className="doc">
    <div className="doc-bar">
      <select aria-label="文档修订" value={revision} onChange={event => { setRevision(event.target.value); setMode('preview') }}>
        <option value="">当前修订 · v{task.current_revision}</option>
        {history.map(item => <option key={item.id} value={item.id}>v{item.rev_num} · {date(item.created_at)}</option>)}
      </select>
      <button type="button" className={mode === 'preview' ? 'btn sm active' : 'btn sm ghost'} onClick={() => setMode('preview')}>正文</button>
      <button type="button" className={mode === 'diff' ? 'btn sm active' : 'btn sm ghost'} disabled={history.length < 2} onClick={() => setMode(mode === 'diff' ? 'preview' : 'diff')}>版本对比</button>
      {editable && <button type="button" className={mode === 'edit' ? 'btn sm primary' : 'btn sm'} onClick={() => setMode(mode === 'edit' ? 'preview' : 'edit')}>
        {mode === 'edit' ? '返回预览' : '编辑文档'}
      </button>}
      <div className="spacer" />
      <button type="button" className="btn sm ghost" disabled={source.data === undefined} onClick={() => {
        if (source.data !== undefined) saveDownload(new Blob([source.data], { type: 'text/plain;charset=utf-8' }), `${selected}.md`)
      }}>下载 .md</button>
    </div>

    <div className="front">
      <div><b>任务 ID</b>：<span className="mono">{task.task_id}</span></div>
      <div><b>状态</b>：{label(task.business_state)}</div>
      <div><b>规格 / 修订</b>：<span className="mono">v{task.spec_revision} / v{task.current_revision}</span></div>
      <div><b>承办成员</b>：{ownerName}</div>
      {task.task.file_scope?.length ? <div><b>修改范围</b>：<span className="mono">{task.task.file_scope.join(', ')}</span></div> : null}
      {task.task.depends_on?.length ? <div><b>前置依赖</b>：<span className="mono">{task.task.depends_on.join(', ')}</span></div> : null}
      {task.active_submission && <div><b>当前交付</b>：<span className="mono">{task.active_submission.id}</span></div>}
    </div>

    <ReadStatus {...revisions} />
    {mode === 'diff' && history.length > 1 && <RevisionCompare revisions={history} current={task.revision_id} />}
    {mode === 'preview' && <>
      <ReadStatus {...source} />
      {source.data !== undefined && <div className="doc-paper"><Markdown source={source.data} /></div>}
    </>}
    {mode === 'edit' && editable && <div className="panel-card">
      <TaskEditor key={draft?.draft_id ?? task.task_id} project={task.project_id} task={task} draft={draft}
        tasks={tasks} epoch={epoch} refresh={refresh} onDiscard={() => { setMode('preview'); onDone() }}
        onPublish={() => { setRevision(''); setMode('preview'); onDone() }} />
    </div>}
  </div>
}

export function SubmissionDetailView({ id, activeId, epoch }: { id: string; activeId?: string; epoch: number }) {
  const [filter, setFilter] = useState('')
  const detail = useGet<Submission>(id ? `/submissions/${segment(id)}` : '', epoch)
  const term = filter.trim().toLowerCase()
  const artifacts = detail.data?.artifact_refs?.filter(file =>
    [file.path, file.object.sha256, file.object.media_type].some(part => part.toLowerCase().includes(term))) ?? []
  const patch = detail.data?.patch_object_hash
  const showPatch = patch && [patch, '交付补丁', 'text/x-diff'].some(part => part.includes(term))

  return <div className="stack">
    <ReadStatus {...detail} />
    {detail.data && <>
      <div className="drawer-sec">
        <div className="line">
          <Badge state={detail.data.outcome} />
          {detail.data.id === activeId && <span className="pill ok">当前交付</span>}
          <small className="muted mono">规格 v{detail.data.spec_revision}</small>
        </div>
        <dl className="facts">
          <dt>交付 ID</dt><dd className="mono">{detail.data.id}</dd>
          <dt>成员</dt><dd className="mono">{detail.data.member_id}</dd>
          <dt>运行</dt><dd className="mono">{detail.data.run_id}</dd>
          <dt>提交时间</dt><dd>{date(detail.data.created_at)}</dd>
        </dl>
      </div>
      {detail.data.report_revision_id && <div className="drawer-sec">
        <RevisionPreview id={detail.data.report_revision_id} />
      </div>}
      <div className="drawer-sec">
        <input type="search" aria-label="筛选产物" placeholder="筛选文件名、哈希或类型…" value={filter} onChange={event => setFilter(event.target.value)} />
        {term && !artifacts.length && !showPatch && <small className="muted">无匹配产物</small>}
        <ArtifactLinks artifacts={artifacts} context={{ submissionId: detail.data.id }} />
        {showPatch && <ArtifactLinks artifacts={[{ path: '交付补丁', object: { sha256: patch } }]} context={{ submissionId: detail.data.id }} />}
      </div>
    </>}
  </div>
}

export function UploadArtifactDialog({ onClose }: { onClose: () => void }) {
  const [uploaded, setUploaded] = useState<ObjectRef>()
  const upload = useAction()
  return <Dialog title="上传附件" onClose={onClose}>
    <form onSubmit={event => {
      event.preventDefault()
      const file = new FormData(event.currentTarget).get('file')
      setUploaded(undefined)
      if (file instanceof File && file.name) void upload.run(async () => setUploaded(await uploadArtifact(file)))
    }}>
      <fieldset disabled={upload.busy}>
        <label>选择文件<input name="file" type="file" required /></label>
        <div className="form-actions"><button className="btn primary">{upload.busy ? '上传中…' : '上传'}</button></div>
      </fieldset>
    </form>
    <ErrorBox error={upload.error} />
    {uploaded && <div className="drawer-sec" role="status">
      <div className="line"><span className="pill ok">已上传</span><small className="muted">{uploaded.size.toLocaleString()} B · {uploaded.media_type}</small></div>
      <code>{uploaded.sha256}</code>
    </div>}
  </Dialog>
}

function RunLogs({ path, epoch }: { path: string; epoch: number }) {
  const [stream, setStream] = useState<LogStream>('all')
  const [cursors, setCursors] = useState([''])
  const log = useGet<Logs>(query(`${path}/logs`, { stream, cursor: cursors.at(-1), limit: 50 }), epoch)
  return <section className="stack">
    <div className="section-head">
      <h3>脱敏日志</h3>
      <select aria-label="日志流" style={{ width: 'auto' }} value={stream} onChange={event => { setStream(event.target.value as LogStream); setCursors(['']) }}>
        <option value="all">全部</option><option value="stdout">stdout</option><option value="stderr">stderr</option>
      </select>
    </div>
    <ReadStatus {...log} />
    {log.data && <pre className="logs">{log.data.lines.map(line =>
      <span className="log-line" key={`${line.stream}:${line.line}`}><span className="muted">{line.stream} {line.line + 1} </span>{line.text}</span>)}
      {log.data.lines.length === 0 && '暂无日志'}</pre>}
    <div className="actions">
      <button type="button" className="btn sm" disabled={cursors.length === 1} onClick={() => setCursors(values => values.slice(0, -1))}>上一页</button>
      <button type="button" className="btn sm" disabled={!log.data?.next_cursor} onClick={() => {
        const next = log.data?.next_cursor
        if (next) setCursors(values => [...values, next])
      }}>下一页</button>
      <button type="button" className="btn sm ghost" onClick={log.retry}>刷新日志</button>
      <small className="muted">第 {cursors.length} 页</small>
    </div>
  </section>
}

export function RunInspectorView({ id, epoch, refresh }: { id: string; epoch: number; refresh: Refresh }) {
  const path = `/runs/${segment(id)}`
  const runReq = useGet<RunDetail>(path, epoch)
  const run = runReq.data
  const [action, setAction] = useState<'stop' | 'resolve'>()
  if (!run) return <ReadStatus {...runReq} />
  const processing = !['exited', 'failed', 'stopping', 'unknown'].includes(run.state)

  return <div className="stack">
    <div className="drawer-sec">
      <div className="line"><Badge state={run.state} /><code className="muted">{run.id}</code></div>
      <dl className="facts">
        <dt>任务规格</dt><dd>v{run.spec_revision} · <code>{run.task_revision_id}</code></dd>
        <dt>成员</dt><dd className="mono">{run.member_id}</dd>
        <dt>执行租约</dt><dd>{run.lease?.run_id === run.id
          ? <>代次 {run.lease.epoch} · {run.lease.expires_at && date(run.lease.expires_at)}</> : '无当前租约'}</dd>
        <dt>服务代号</dt><dd>{run.service_generation}</dd>
        <dt>进程</dt><dd>{run.process_identity ? `PID ${run.process_identity.pid}` : '—'}</dd>
        <dt>基线快照</dt><dd><code>{run.base_snapshot_hash || '—'}</code></dd>
        <dt>结果快照</dt><dd><code>{run.result_snapshot_hash || '—'}</code></dd>
        {run.exit_code !== null && <><dt>退出码</dt><dd>{run.exit_code}</dd></>}
      </dl>
      {run.errors.map(code => <ErrorBox key={code} error={`${errorLabel(code)}（${code}）`} />)}
      <div className="actions">
        {processing && <button type="button" className="btn sm danger" onClick={() => setAction(action === 'stop' ? undefined : 'stop')}>停止运行</button>}
        {run.state === 'unknown' && <button type="button" className="btn sm" onClick={() => setAction(action === 'resolve' ? undefined : 'resolve')}>处置未知运行</button>}
      </div>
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
    </div>
    {run.trace && <div className="drawer-sec">
      <div className="line">
        <b>CLI 指令与 Prompt</b>
        <span className="pill gray mono">{[run.trace.harness, run.trace.model, run.trace.reasoning_effort].filter(Boolean).join(' · ')}</span>
        {run.trace.git_commit_sha && <span className="pill ok mono">commit {run.trace.git_commit_sha}</span>}
      </div>
      {run.trace.command_argv?.length ? <pre className="tc-cmd mono">{run.trace.command_argv.join(' ')}</pre> : null}
      {run.trace.prompt_text && <details>
        <summary>下发 Prompt 原文</summary>
        <pre className="logs mono">{run.trace.prompt_text}</pre>
      </details>}
      {run.trace.git_diff_stat && <details>
        <summary>代码变更摘要</summary>
        <pre className="tc-cmd mono">{run.trace.git_diff_stat}</pre>
      </details>}
    </div>}
    <RunLogs path={path} epoch={epoch} />
  </div>
}

export function NewDraftDocument({ draft, epoch, refresh }: { draft: Draft; epoch: number; refresh: Refresh }) {
  return <TaskEditor key={draft.draft_id} draft={draft} project={draft.project_id} epoch={epoch} refresh={refresh}
    onPublish={id => openTask(draft.project_id, id)} onDiscard={() => openTask(draft.project_id)} />
}
