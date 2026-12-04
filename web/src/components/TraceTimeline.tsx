import { useCallback, useEffect, useMemo, useState } from 'react'
import { api, saveDownload, segment } from '../lib/api'
import { errorText, useAction } from '../lib/hooks'
import type {
  Member, Message, StreamEntry, TaskDetail, TaskTraces, TracedReview, TracedRun, TracedSubmission,
} from '../lib/types'
import { Badge, ErrorBox, initials, label, Markdown, Refs, shortTime } from './common'

const streamKindLabel: Record<StreamEntry['kind'], string> = {
  thinking: '思考',
  command: '命令',
  file: '文件',
  tool: '工具',
  message: '输出',
  result: '结果',
  error: '错误',
  log: '日志',
}

function UnifiedDiff({ patch }: { patch: string }) {
  const lines = useMemo(() => patch.split('\n'), [patch])
  return <div className="diff mono">
    {lines.map((line, i) => {
      const kind = line.startsWith('+') && !line.startsWith('+++') ? 'added'
        : line.startsWith('-') && !line.startsWith('---') ? 'removed'
        : (line.startsWith('@@') || line.startsWith('diff --git')) ? 'meta' : undefined
      return <span key={i} data-diff={kind}>{line || ' '}</span>
    })}
  </div>
}

function formatArgv(argv: string[] | null | undefined): string {
  if (!argv?.length) return ''
  return argv.map(part => (/[\s"'`]/.test(part) ? JSON.stringify(part) : part)).join(' ')
}

function TraceRunCard({ run, memberName, refresh }: {
  run: TracedRun; memberName: string; refresh: () => void
}) {
  const stopAction = useAction()
  const [copied, setCopied] = useState(false)
  const active = ['queued', 'starting', 'running', 'stopping'].includes(run.state)
  const failed = run.state === 'failed' || run.state === 'unknown'
  const entries = run.stream_entries ?? []
  const trace = run.trace
  const specLine = [
    trace?.harness || run.harness,
    trace?.model || run.model,
    trace?.reasoning_effort || run.reasoning_effort,
  ].filter(Boolean).join(' · ')
  const cmdText = formatArgv(trace?.command_argv)
  const cardCls = ['trace-card', failed && 'is-failed', run.state === 'exited' && 'is-done'].filter(Boolean).join(' ')

  return <article className={cardCls} aria-label="CLI 指令与实时过程">
    <div className="tc-head">
      <span className="pill run">CLI</span>
      <b>{memberName}</b>
      {specLine && <span className="tc-meta mono">{specLine}</span>}
      <Badge state={run.state} />
      <span className="spacer" />
      <time className="tc-meta mono" dateTime={run.created_at}>{shortTime(run.created_at)}</time>
      {active && <button type="button" className="btn sm danger" disabled={stopAction.busy}
        onClick={() => void stopAction.run(async () => {
          await api(`/runs/${segment(run.id)}/stop`, 'POST', { reason: '用户手动停止' })
          refresh()
        })}>{stopAction.busy ? '停止中…' : '■ 停止'}</button>}
    </div>

    <div className="tc-body">
      <ErrorBox error={stopAction.error} />
      {trace && <details>
        <summary>CLI 指令与 Prompt</summary>
        <div className="stack">
          {cmdText && <div className="tc-cmd mono">{cmdText}</div>}
          {trace.workdir && <div className="tc-meta mono">workdir: {trace.workdir}</div>}
          {trace.prompt_text && <div className="stack">
            <div className="line">
              <small className="muted">下发 Prompt</small>
              <span className="spacer" />
              <button type="button" className="btn sm ghost" onClick={() => {
                void navigator.clipboard?.writeText(trace.prompt_text)
                setCopied(true)
                setTimeout(() => setCopied(false), 1500)
              }}>{copied ? '已复制' : '复制'}</button>
            </div>
            <pre className="logs mono">{trace.prompt_text}</pre>
          </div>}
        </div>
      </details>}

      {entries.length > 0 ? <details open={active}>
        <summary>{active ? `实时过程流 · ${entries.length} 条` : `执行过程 · ${entries.length} 条`}</summary>
        <div className="stream-list">
          {entries.map(item => <div key={item.seq} className="stream-row">
            <span className="stream-kind" data-kind={item.kind}>{streamKindLabel[item.kind] ?? item.kind}</span>
            <div className="stream-main">
              <div className={item.kind === 'command' ? 'mono' : undefined}>{item.title}</div>
              {item.detail && item.detail !== item.title && <pre className="stream-detail mono">{item.detail}</pre>}
            </div>
          </div>)}
        </div>
      </details> : active && <div className="tc-meta">等待 CLI 输出流…</div>}
    </div>
  </article>
}

function DeliveryReportCard({
  sub, task, hasWorkdir, isActiveSub, archived, refresh, onReviewed,
}: {
  sub: TracedSubmission; task: TaskDetail; hasWorkdir: boolean; isActiveSub: boolean; archived: boolean
  refresh: () => void; onReviewed: () => void
}) {
  const action = useAction()
  const [returning, setReturning] = useState(false)
  const [returnReason, setReturnReason] = useState('')
  const canAct = !archived && isActiveSub && ['submitted', 'reviewing', 'awaiting_acceptance'].includes(task.business_state)
  const failed = sub.outcome === 'failed'
  const cardCls = ['delivery-card', failed && 'is-failed'].filter(Boolean).join(' ')

  function downloadReport() {
    const content = sub.report_markdown ?? ''
    saveDownload(new Blob([content], { type: 'text/markdown;charset=utf-8' }), `report-${task.task_id}-${sub.id}.md`)
  }

  return <article className={cardCls} aria-label="交付说明文件">
    <div className="tc-head">
      <span className={failed ? 'pill err' : 'pill ok'}>report.md</span>
      <b>{sub.member_name || sub.member_id}</b>
      <Badge state={sub.outcome} />
      {sub.git_commit_sha && <span className="pill ok mono">commit {sub.git_commit_sha}</span>}
      <span className="spacer" />
      <time className="tc-meta mono" dateTime={sub.created_at}>{shortTime(sub.created_at)}</time>
      {sub.report_markdown && <button type="button" className="btn sm ghost" onClick={downloadReport}>下载 .md</button>}
    </div>

    <div className="tc-body">
      <ErrorBox error={action.error} />
      {sub.report_markdown
        ? <Markdown source={sub.report_markdown} />
        : <p className="muted">无说明内容</p>}

      {(sub.git_diff_stat || sub.git_diff_patch) && <details>
        <summary>代码变更 Diff</summary>
        <div className="stack">
          {sub.git_diff_stat && <pre className="tc-cmd mono">{sub.git_diff_stat}</pre>}
          {sub.git_diff_patch && <UnifiedDiff patch={sub.git_diff_patch} />}
        </div>
      </details>}

      {canAct && <div className="dc-actions">
        <button type="button" className="btn sm primary" disabled={action.busy}
          onClick={() => void action.run(async () => {
            await api(`/tasks/${segment(task.task_id)}/approve`, 'POST', { commit: false })
            refresh()
          })}>✓ 通过</button>
        {hasWorkdir && <button type="button" className="btn sm" disabled={action.busy}
          onClick={() => void action.run(async () => {
            await api(`/tasks/${segment(task.task_id)}/approve`, 'POST', { commit: true })
            refresh()
          })}>✓ 通过并提交</button>}
        <button type="button" className="btn sm" disabled={action.busy}
          onClick={() => void action.run(async () => {
            await api(`/tasks/${segment(task.task_id)}/send-review`, 'POST', {})
            onReviewed()
          })}>送审</button>
        <button type="button" className="btn sm ghost" disabled={action.busy}
          onClick={() => setReturning(!returning)}>退回</button>
      </div>}

      {returning && <form className="stack" onSubmit={event => {
        event.preventDefault()
        const reason = returnReason.trim()
        if (!reason) return
        void action.run(async () => {
          await api(`/tasks/${segment(task.task_id)}/return`, 'POST', {
            expected_revision: task.current_revision,
            expected_spec_revision: task.spec_revision,
            submission_id: sub.id,
            reason,
            required_changes: reason,
          })
          setReturning(false)
          setReturnReason('')
          refresh()
        })
      }}>
        <textarea rows={2} aria-label="退回修改意见" value={returnReason} onChange={e => setReturnReason(e.target.value)} required />
        <div className="actions">
          <button className="btn sm danger" disabled={action.busy || !returnReason.trim()}>确认退回</button>
          <button type="button" className="btn sm ghost" onClick={() => setReturning(false)}>取消</button>
        </div>
      </form>}
    </div>
  </article>
}

function ReviewReportCard({ review }: { review: TracedReview }) {
  if (!review.report_markdown) return null
  return <article className="delivery-card is-review" aria-label="评审说明文件">
    <div className="tc-head">
      <span className="pill brand">评审报告</span>
      <b>{review.reviewer_name || review.reviewer_id}</b>
      <Badge state={review.outcome || review.business_state} />
      <span className="spacer" />
      {review.created_at && <time className="tc-meta mono" dateTime={review.created_at}>{shortTime(review.created_at)}</time>}
      <button type="button" className="btn sm ghost" onClick={() => {
        saveDownload(new Blob([review.report_markdown ?? ''], { type: 'text/markdown;charset=utf-8' }), `review-${review.review_task_id}.md`)
      }}>下载 .md</button>
    </div>
    <div className="tc-body">
      <Markdown source={review.report_markdown} />
    </div>
  </article>
}

type TimelineItem =
  | { kind: 'msg'; ts: string; key: string; msg: Message }
  | { kind: 'run'; ts: string; key: string; run: TracedRun }
  | { kind: 'sub'; ts: string; key: string; sub: TracedSubmission }
  | { kind: 'review'; ts: string; key: string; review: TracedReview }

export function TraceTimeline({
  task, members, memberFilter, searchQuery, hasWorkdir, archived, epoch, refresh,
}: {
  task: TaskDetail; members: Member[]; memberFilter: string; searchQuery: string
  hasWorkdir: boolean; archived: boolean; epoch: number; refresh: () => void
}) {
  const [data, setData] = useState<TaskTraces>()
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [pollTick, setPollTick] = useState(0)

  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const res = await api<TaskTraces>(`/tasks/${segment(task.task_id)}/traces`, 'GET', undefined, signal)
      if (!signal?.aborted) {
        setData(res)
        setError('')
        setLoading(false)
      }
    } catch (err) {
      if (!signal?.aborted) {
        setError(errorText(err))
        setLoading(false)
      }
    }
  }, [task.task_id])

  useEffect(() => {
    const controller = new AbortController()
    void load(controller.signal)
    return () => controller.abort()
  }, [load, epoch, pollTick])

  const hasActiveRun = Boolean(
    task.active_run || data?.runs.some(r => ['queued', 'starting', 'running', 'stopping'].includes(r.state)),
  )

  useEffect(() => {
    if (!hasActiveRun) return
    const timer = setInterval(() => setPollTick(n => n + 1), 1200)
    return () => clearInterval(timer)
  }, [hasActiveRun])

  const memberMap = useMemo(() => new Map(members.map(m => [m.id, m.name])), [members])
  const term = searchQuery.trim().toLowerCase()

  const timeline = useMemo(() => {
    if (!data) return [] as TimelineItem[]
    const subRuns = new Set(data.submissions.map(s => s.run_id))
    const items: TimelineItem[] = []
    for (const m of data.messages) {
      // Skip auto-generated member delivery one-liner when the full report.md card is shown for the same run.
      if (m.sender_type === 'member' && m.report === 'deliver' && m.run_id && subRuns.has(m.run_id)) continue
      if (memberFilter && m.sender_id !== memberFilter && m.target_id !== memberFilter) continue
      if (term && !`${m.body} ${m.sender_id} ${m.target_id}`.toLowerCase().includes(term)) continue
      items.push({ kind: 'msg', ts: m.created_at, key: `msg:${m.id}`, msg: m })
    }
    for (const r of data.runs) {
      if (memberFilter && r.member_id !== memberFilter) continue
      if (term && !`${r.member_name ?? ''} ${r.model ?? ''} ${r.trace?.prompt_text ?? ''}`.toLowerCase().includes(term)) continue
      items.push({ kind: 'run', ts: r.created_at, key: `run:${r.id}`, run: r })
    }
    for (const s of data.submissions) {
      if (memberFilter && s.member_id !== memberFilter) continue
      if (term && !`${s.member_name ?? ''} ${s.report_markdown ?? ''}`.toLowerCase().includes(term)) continue
      items.push({ kind: 'sub', ts: s.created_at, key: `sub:${s.id}`, sub: s })
    }
    for (const rv of data.reviews) {
      if (!rv.report_markdown) continue
      if (memberFilter && rv.reviewer_id !== memberFilter) continue
      if (term && !`${rv.reviewer_name ?? ''} ${rv.report_markdown}`.toLowerCase().includes(term)) continue
      items.push({ kind: 'review', ts: rv.created_at || new Date().toISOString(), key: `rv:${rv.review_task_id}:${rv.review_submission_id ?? ''}`, review: rv })
    }
    items.sort((a, b) => a.ts.localeCompare(b.ts))
    return items
  }, [data, memberFilter, term])

  return <div className="view">
    <div className="feed">
      <ErrorBox error={error} retry={() => setPollTick(n => n + 1)} />
      {loading && !data && <p className="muted" role="status">加载中…</p>}
      {!loading && timeline.length === 0 && <div className="empty-state">暂无协作留痕</div>}

      {timeline.map(item => {
        if (item.kind === 'msg') {
          const message = item.msg
          const isAdmin = message.sender_type === 'admin'
          const senderName = isAdmin ? '管理员' : (memberMap.get(message.sender_id) || message.sender_id)
          const targetName = message.target_id ? (memberMap.get(message.target_id) || message.target_id) : ''
          const body = message.body.replace(/^assign\n/, '')
          if (isAdmin) {
            return <article key={item.key} className="msg me" id={`message-${message.id}`}>
              <div className="me-wrap">
                <div className="bubble">
                  {body ? <Markdown source={body} /> : <span className="muted">{label(message.directive || 'assign')}</span>}
                  {Boolean(message.refs?.length) && <div style={{ marginTop: 6 }}><Refs list={message.refs} /></div>}
                </div>
                <div className="me-meta">
                  {targetName && <span>→ {targetName}</span>}
                  <time dateTime={message.created_at}>{shortTime(message.created_at)}</time>
                </div>
              </div>
            </article>
          }
          return <article key={item.key} className="msg" id={`message-${message.id}`}>
            <div className="avatar">{initials(senderName)}</div>
            <div className="msg-body">
              <div className="msg-head">
                <b>{senderName}</b>
                {message.report && <Badge state={message.report} />}
                <time dateTime={message.created_at}>{shortTime(message.created_at)}</time>
              </div>
              <div className="bubble">
                {body && <Markdown source={body} />}
                {Boolean(message.refs?.length) && <div style={{ marginTop: 6 }}><Refs list={message.refs} /></div>}
              </div>
            </div>
          </article>
        }

        if (item.kind === 'run') {
          const name = item.run.member_name || memberMap.get(item.run.member_id) || item.run.member_id
          return <TraceRunCard key={item.key} run={item.run} memberName={name} refresh={() => { refresh(); setPollTick(n => n + 1) }} />
        }

        if (item.kind === 'sub') {
          return <DeliveryReportCard key={item.key} sub={item.sub} task={task}
            hasWorkdir={hasWorkdir} isActiveSub={item.sub.id === task.active_submission?.id}
            archived={archived} refresh={() => { refresh(); setPollTick(n => n + 1) }}
            onReviewed={() => { refresh(); setPollTick(n => n + 1) }} />
        }

        return <ReviewReportCard key={item.key} review={item.review} />
      })}
    </div>
  </div>
}
