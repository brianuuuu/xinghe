import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { api, query, segment } from '../lib/api'
import { useAction, useGet, useList, type Refresh } from '../lib/hooks'
import { formatResetCountdown, harnessName, quotaSourceInfo, windowTone } from '../lib/quota'
import { openTask, workbench, type Route } from '../lib/router'
import type {
  ChatDispatchResult, Draft, FlowMode, HarnessSnapshot, Member, ProjectSummary, Role, Run, State, Submission, TaskDetail, TaskRow,
} from '../lib/types'
import { Badge, Dialog, ErrorBox, initials, label, lines, ReadStatus, Refs, shortTime } from '../components/common'
import { Composer } from '../components/Composer'
import { MoveProject } from '../components/MoveProject'
import { FlowDialogs, TaskFlow, type FlowAction } from '../components/TaskFlow'
import { NewDraftDocument, RunInspectorView, SubmissionDetailView, TaskDocuments, UploadArtifactDialog } from '../components/TaskPanels'
import { TraceTimeline } from '../components/TraceTimeline'

type CenterTab = 'feed' | 'board' | 'doc'
type ArtFilter = 'all' | 'delivery' | 'review' | 'run'
type PreviewItem =
  | { kind: 'delivery'; id: string; title: string }
  | { kind: 'run'; id: string; title: string }

function LeftColumn({ members, roles, runs, harnesses, activeMember, onSelectMember, onSyncHarnesses, syncing }: {
  members: Member[]; roles: Role[]; runs: Run[]; harnesses: HarnessSnapshot[]
  activeMember: string; onSelectMember: (id: string) => void
  onSyncHarnesses: () => void; syncing: boolean
}) {
  const roleMap = useMemo(() => new Map(roles.map(r => [r.id, r.name])), [roles])
  const runningMembers = useMemo(() => new Set(
    runs.filter(r => ['queued', 'starting', 'running'].includes(r.state)).map(r => r.member_id),
  ), [runs])

  return <aside className="col left" aria-label="成员与额度">
    <div className="sec">
      <div className="sec-title">
        <span>成员 · {members.length}</span>
      </div>
      {members.length === 0 && <p className="muted" style={{ padding: '4px 7px', fontSize: 12 }}>暂无成员</p>}
      {members.map(member => {
        const working = runningMembers.has(member.id)
        const isOrch = Boolean(member.cli_config.is_orchestrator)
        const selected = activeMember === member.id
        const dotClass = working ? 'dot run' : member.enabled ? 'dot ok' : 'dot'
        const roleName = member.cli_config.role_title || roleMap.get(member.default_role_id)
        const modelText = [member.harness, member.model, member.cli_config.reasoning_effort].filter(Boolean).join(' · ')
        return <div key={member.id} className="member-wrap">
          <button type="button"
            className={['member', selected && 'active', !member.enabled && 'is-offline'].filter(Boolean).join(' ')}
            aria-pressed={selected}
            title={selected ? '点击取消筛选' : `筛选并选定 ${member.name}`}
            onClick={() => onSelectMember(selected ? '' : member.id)}>
            <div className="avatar">{initials(member.name)}</div>
            <span className={dotClass} aria-hidden="true" />
            <div className="m-body">
              <div className="m-top">
                <span className="m-name">{member.name}</span>
                {isOrch ? <span className="pill brand">总控</span> : roleName && <span className="role">{roleName}</span>}
              </div>
              <div className="m-state-row">
                <span className={working ? 'm-st-work' : member.enabled ? 'm-st-idle' : 'm-st-off'}>
                  {working ? '执行中' : member.enabled ? '空闲' : '已停用'}
                </span>
                <span className="m-model mono" title={modelText}>{modelText}</span>
              </div>
            </div>
          </button>
        </div>
      })}
    </div>

    <div className="sec">
      <div className="sec-title">
        <span>额度</span>
        <button type="button" className="act" disabled={syncing} onClick={onSyncHarnesses}>{syncing ? '同步中…' : '刷新'}</button>
      </div>
      {harnesses.length === 0 && <p className="muted" style={{ padding: '4px 7px', fontSize: 12 }}>等待采集…</p>}
      {harnesses.map(item => {
        const src = quotaSourceInfo(item.quota.source)
        const windows = (item.quota.windows ?? []).slice(0, 4)
        const bound = members.filter(m => m.harness === item.harness)
        return <div className="quota" key={item.harness}>
          <div className="q-head">
            <span>{harnessName(item.harness)}</span>
            <small>{item.quota.plan_type ? item.quota.plan_type.toUpperCase() : src.text}</small>
          </div>
          {windows.length > 0 ? <div className="q-wins-compact">
            {windows.map(win => {
              const tone = windowTone(win.remaining_percent)
              const countdown = formatResetCountdown(win.reset_at)
              return <div key={win.name} className="q-win-mini">
                <div className="q-foot">
                  <span>{win.name}</span>
                  <span className="mono">{win.remaining_percent}%</span>
                </div>
                <div className="bar">
                  <i className={tone === 'ok' ? '' : tone} style={{ width: `${Math.max(0, Math.min(100, win.remaining_percent))}%` }} />
                </div>
                {countdown && <div className="q-who">{countdown}后重置</div>}
              </div>
            })}
          </div> : <div className="q-foot" style={{ marginTop: 6 }}>
            <span className="badge" data-state={item.quota.source === 'unsupported' ? 'archived' : src.state}>
              {item.quota.source === 'unsupported' ? '暂不支持自动采集' : '未知'}
            </span>
          </div>}
          {bound.length > 0 && <div className="q-who">{bound.map(m => m.name).join('、')}</div>}
        </div>
      })}
    </div>
  </aside>
}

function RightColumn({ task, members, searchQuery, epoch, archived, onOpenPreview, onUpload, onDecompose, onGotoBoard }: {
  task: TaskDetail; members: Member[]; searchQuery: string; epoch: number; archived: boolean
  onOpenPreview: (item: PreviewItem) => void; onUpload: () => void; onDecompose: () => void; onGotoBoard: () => void
}) {
  const [filter, setFilter] = useState<ArtFilter>('all')
  const submissions = useList<Submission>(`/tasks/${segment(task.task_id)}/submissions`, epoch)
  const runs = useList<Run>(query('/runs', { task_id: task.task_id }), epoch)
  const memberMap = useMemo(() => new Map(members.map(m => [m.id, m.name])), [members])
  const term = searchQuery.trim().toLowerCase()

  const items = useMemo(() => {
    const list: { key: string; kind: Exclude<ArtFilter, 'all'>; ico: string; name: string; meta: string; onClick: () => void; href?: string }[] = []
    const subs = [...(submissions.data ?? [])].sort((a, b) => b.created_at.localeCompare(a.created_at))
    for (const sub of subs) {
      const who = memberMap.get(sub.member_id) || sub.member_id
      list.push({
        key: `sub:${sub.id}`, kind: 'delivery', ico: 'MD',
        name: `report.md${sub.id === task.active_submission?.id ? ' · 当前' : ''}`,
        meta: `${who} · ${label(sub.outcome)} · ${shortTime(sub.created_at)}`,
        onClick: () => onOpenPreview({ kind: 'delivery', id: sub.id, title: `交付说明 · ${sub.id}` }),
      })
    }
    for (const rev of task.reviews ?? []) {
      const who = memberMap.get(rev.reviewer_id) || rev.reviewer_id
      list.push({
        key: `rev:${rev.review_task_id}`, kind: 'review', ico: '审',
        name: `评审 · ${who}`,
        meta: label(rev.business_state),
        href: workbench(task.project_id, rev.review_task_id),
        onClick: () => {},
      })
    }
    const runRows = [...(runs.data ?? [])].sort((a, b) => b.created_at.localeCompare(a.created_at))
    for (const run of runRows) {
      const who = memberMap.get(run.member_id) || run.member_id
      list.push({
        key: `run:${run.id}`, kind: 'run', ico: 'CLI',
        name: run.id,
        meta: `${who} · ${label(run.state)} · ${shortTime(run.created_at)}`,
        onClick: () => onOpenPreview({ kind: 'run', id: run.id, title: `CLI 运行 · ${run.id}` }),
      })
    }
    return list.filter(item => (filter === 'all' || item.kind === filter)
      && (!term || `${item.name} ${item.meta} ${item.ico}`.toLowerCase().includes(term)))
  }, [submissions.data, runs.data, task, memberMap, filter, term, onOpenPreview])

  const writable = !archived && !['accepted', 'cancelled'].includes(task.business_state)
  const doneSteps = task.children.filter(c => c.business_state === 'accepted').length

  return <aside className="col right" aria-label="步骤与交付留痕">
    <div className="r-subtasks" style={{ borderTop: 0, borderBottom: '1px solid var(--sep)', maxHeight: '42%' }}>
      <div className="sec-title">
        <span>步骤 · {doneSteps}/{task.children.length}</span>
        <span className="act-row">
          {writable && <button type="button" className="act" onClick={onDecompose}>＋ 拆解</button>}
          <button type="button" className="act" onClick={onGotoBoard}>步骤流</button>
        </span>
      </div>
      {task.children.length === 0 && <p className="muted" style={{ padding: '4px 7px', fontSize: 12 }}>暂无拆解步骤</p>}
      {task.children.map(child => {
        const ico = child.business_state === 'accepted' ? { sym: '✓', cls: 'st-ico ok' }
          : child.business_state === 'cancelled' ? { sym: '×', cls: 'st-ico' }
          : ['needs_revision', 'awaiting_acceptance'].includes(child.business_state) ? { sym: '!', cls: 'st-ico warn' }
          : { sym: '●', cls: 'st-ico run' }
        return <a key={child.task_id} className="st" href={workbench(child.project_id, child.task_id)}>
          <span className={ico.cls}>{ico.sym}</span>
          <span className="st-name">{child.title}</span>
          <span className="st-who">{memberMap.get(child.owner_member_id) || '待派'}</span>
        </a>
      })}
    </div>

    <div className="r-arts">
      <div className="r-head">
        <div className="row">
          <b>交付留痕</b>
          <div className="line">
            <small>{items.length}</small>
            <button type="button" className="btn ghost sm" style={{ height: 20, padding: '0 5px', fontSize: 11 }} onClick={onUpload}>＋ 附件</button>
          </div>
        </div>
        <div className="ftabs">
          {([['all', '全部'], ['delivery', 'report.md'], ['review', '评审'], ['run', 'CLI']] as const).map(([id, text]) =>
            <button type="button" key={id} className={filter === id ? 'on' : ''} onClick={() => setFilter(id)}>{text}</button>)}
        </div>
      </div>
      <div className="alist">
        <ReadStatus {...submissions} /><ReadStatus {...runs} />
        {!submissions.loading && !runs.loading && items.length === 0 && <p className="muted" style={{ padding: '12px 8px', fontSize: 12 }}>暂无交付文件</p>}
        {items.map(item => item.href ? (
          <a key={item.key} className="aitem" href={item.href}>
            <span className="aico">{item.ico}</span>
            <div className="a-body"><div className="a-name">{item.name}</div><div className="a-meta">{item.meta}</div></div>
          </a>
        ) : (
          <button type="button" key={item.key} className="aitem" onClick={item.onClick}>
            <span className="aico">{item.ico}</span>
            <div className="a-body"><div className="a-name">{item.name}</div><div className="a-meta">{item.meta}</div></div>
          </button>
        ))}
      </div>
    </div>
  </aside>
}

function QuickNewTaskModal({ projectId, members, onClose, onStarted }: {
  projectId: string; members: Member[]; onClose: () => void; onStarted: (taskId: string) => void
}) {
  const enabled = useMemo(() => members.filter(m => m.enabled), [members])
  const [body, setBody] = useState('')
  const [target, setTarget] = useState(() => enabled.find(m => m.cli_config.is_orchestrator)?.id ?? enabled[0]?.id ?? '')
  const [flowMode, setFlowMode] = useState<FlowMode>('step')
  const [planSteps, setPlanSteps] = useState(false)
  const [scope, setScope] = useState('')
  const action = useAction()

  return <Dialog title="新建任务" onClose={onClose} wide>
    <form onSubmit={e => {
      e.preventDefault()
      if (!body.trim() || !target) return
      void action.run(async () => {
        const res = await api<ChatDispatchResult>(`/projects/${segment(projectId)}/chat`, 'POST', {
          body: body.trim(), target_member_id: target, flow_mode: flowMode, plan_steps: planSteps, file_scope: lines(scope),
        })
        onStarted(res.task_id)
      })
    }}>
      <fieldset disabled={action.busy}>
        <label>发给成员<select value={target} onChange={e => setTarget(e.target.value)} required>
          {enabled.length === 0 && <option value="">无可用成员</option>}
          {enabled.map(m => <option key={m.id} value={m.id}>{m.name}{m.cli_config.is_orchestrator ? ' (总控)' : ''}</option>)}
        </select></label>
        <label>任务内容<textarea rows={4} value={body} onChange={e => setBody(e.target.value)} required autoFocus /></label>
        <div className="line">
          <select className="flow-pill-select" value={flowMode} onChange={e => setFlowMode(e.target.value as FlowMode)}>
            <option value="step">单步确认</option>
            <option value="auto">自动流转</option>
            <option value="auto_commit">自动+提交</option>
          </select>
          <label className="check"><input type="checkbox" checked={planSteps} onChange={e => setPlanSteps(e.target.checked)} /><span>拆解步骤</span></label>
        </div>
        <details>
          <summary>高级选项</summary>
          <label>文件范围（每行一个）<textarea rows={2} value={scope} onChange={e => setScope(e.target.value)} /></label>
        </details>
        <ErrorBox error={action.error} />
        <div className="form-actions">
          <button type="button" className="btn ghost" onClick={onClose}>取消</button>
          <button className="btn primary" disabled={action.busy || !body.trim() || !target}>{action.busy ? '下发中…' : '发送并执行'}</button>
        </div>
      </fieldset>
    </form>
  </Dialog>
}

export default function Workbench({ route, projects, snapshot, epoch, refresh, pendingButton, topRight, banner }: {
  route: Route; projects: ReturnType<typeof useList<ProjectSummary>>; snapshot: State
  epoch: number; refresh: Refresh; pendingButton: ReactNode; topRight: ReactNode; banner: ReactNode
}) {
  const projectId = route.project || 'P-inbox'
  const project = projects.data?.find(item => item.id === projectId)
  const tasks = useList<TaskRow | Draft>(query('/tasks', { project_id: projectId }), epoch)
  const draft = useGet<Draft>(route.draft ? `/drafts/${segment(route.draft)}` : '', epoch)
  const taskId = route.task || draft.data?.task_id || ''
  const task = useGet<TaskDetail>(taskId ? `/tasks/${segment(taskId)}` : '', epoch)
  const syncHarnesses = useAction()
  const quickAction = useAction()

  const formal = useMemo(() => (tasks.data ?? []).filter((item): item is TaskRow => !('draft_id' in item)), [tasks.data])
  const [left, setLeft] = useState(true)
  const [right, setRight] = useState(true)
  const [centerTab, setCenterTab] = useState<CenterTab>(route.draft ? 'doc' : 'feed')
  const [memberChannel, setMemberChannel] = useState('')
  const [globalSearch, setGlobalSearch] = useState('')
  const [openPop, setOpenPop] = useState<'proj' | 'task' | null>(null)
  const [newTask, setNewTask] = useState(false)
  const [flowAction, setFlowAction] = useState<{ action: FlowAction; task: TaskDetail }>()
  const [preview, setPreview] = useState<PreviewItem>()
  const [uploadOpen, setUploadOpen] = useState(false)
  const crumbRef = useRef<HTMLElement>(null)

  useEffect(() => {
    setCenterTab(route.draft ? 'doc' : 'feed')
    setMemberChannel('')
    setOpenPop(null)
  }, [taskId, route.draft])

  useEffect(() => {
    if (!openPop) return
    const onDown = (event: MouseEvent) => {
      if (!crumbRef.current?.contains(event.target as Node)) setOpenPop(null)
    }
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape') setOpenPop(null) }
    window.addEventListener('mousedown', onDown)
    window.addEventListener('keydown', onKey)
    return () => { window.removeEventListener('mousedown', onDown); window.removeEventListener('keydown', onKey) }
  }, [openPop])

  const mismatch = task.data && task.data.project_id !== projectId
    || draft.data && (draft.data.project_id !== projectId || draft.data.task_id !== taskId)
  const editDraft = draft.data?.status === 'editing' ? draft.data : undefined
  const showTask = !mismatch && (!route.draft || editDraft) ? task.data : undefined
  const standaloneDraft = !mismatch && !taskId ? editDraft : undefined
  const archived = Boolean(project?.archived)
  const hasWorkdir = Boolean(project?.binding)
  const blocked = Boolean(showTask && (showTask.task.clarification_pending || showTask.task.block_reason))
  const memberName = memberChannel ? (snapshot.members.find(m => m.id === memberChannel)?.name || memberChannel) : ''
  const sortedProjects = useMemo(() =>
    [...(projects.data ?? [])].sort((a, b) => Number(a.archived) - Number(b.archived) || Number(b.is_inbox) - Number(a.is_inbox)),
    [projects.data])

  const mainClass = ['main', !left && 'hide-left', !right && 'hide-right'].filter(Boolean).join(' ')
  const canApprove = Boolean(showTask && !archived && showTask.active_submission && ['submitted', 'reviewing', 'awaiting_acceptance'].includes(showTask.business_state))

  return <>
    <header className="topbar">
      <a className="btn icon" href="#/" title="返回项目大厅" aria-label="返回项目大厅">←</a>
      <button type="button" className={left ? 'btn icon active' : 'btn icon'} aria-expanded={left}
        title={left ? '折叠左栏' : '展开左栏'} onClick={() => setLeft(!left)}>◧</button>
      <a href="#/" className="logo"><img src="./logo.svg" alt="星河" />星河</a>

      <nav className="crumb-nav" aria-label="项目与任务切换" ref={crumbRef}>
        <div className="pop-anchor">
          <button type="button" className="crumb-btn" aria-expanded={openPop === 'proj'} onClick={() => setOpenPop(openPop === 'proj' ? null : 'proj')}>
            <span>{project?.name ?? projectId}</span><span className="caret">▾</span>
          </button>
          {openPop === 'proj' && <div className="popover">
            <div className="pop-title">切换项目</div>
            {sortedProjects.map(item => <button type="button" key={item.id}
              className={item.id === projectId ? 'pop-opt on' : 'pop-opt'}
              onClick={() => { setOpenPop(null); openTask(item.id) }}>
              <div className="p-main">
                <b>{item.name}</b>
                <small>{item.archived ? '已归档 · ' : ''}{item.task_count} 项任务</small>
              </div>
              {item.is_inbox && <span className="pill gray">收件箱</span>}
            </button>)}
          </div>}
        </div>

        <span className="crumb-sep">/</span>

        <div className="pop-anchor">
          <button type="button" className="crumb-btn task-btn" aria-expanded={openPop === 'task'} onClick={() => setOpenPop(openPop === 'task' ? null : 'task')}>
            <span>{showTask?.title ?? standaloneDraft?.draft_json.title ?? '选择任务'}</span><span className="caret">▾</span>
          </button>
          {openPop === 'task' && <div className="popover">
            <div className="pop-title">
              <span>当前项目任务</span>
              <button type="button" className="btn sm primary" disabled={!project || archived}
                onClick={() => { setOpenPop(null); setNewTask(true) }}>＋ 新建</button>
            </div>
            {formal.length === 0 && <p className="muted" style={{ padding: '8px 6px', fontSize: 12 }}>暂无任务</p>}
            {formal.map(item => <a key={item.task_id}
              className={item.task_id === taskId && !route.draft ? 'pop-opt on' : 'pop-opt'}
              href={workbench(projectId, item.task_id)} onClick={() => setOpenPop(null)}>
              <div className="p-main">
                <b>{item.title}</b>
                <small className="mono">{item.task_id}</small>
              </div>
              <Badge state={item.business_state} />
            </a>)}
          </div>}
        </div>
      </nav>

      {pendingButton}
      <div className="spacer" />
      <div className="top-search">
        <span aria-hidden="true">⌕</span>
        <input type="search" aria-label="搜索消息与交付" placeholder="搜索消息、交付…" value={globalSearch} onChange={e => setGlobalSearch(e.target.value)} />
      </div>
      <button type="button" className="btn sm" disabled={!project || archived} onClick={() => setNewTask(true)}>＋ 新建</button>
      {topRight}
      <button type="button" className={right ? 'btn icon active' : 'btn icon'} aria-expanded={right}
        title={right ? '折叠右栏' : '展开右栏'} onClick={() => setRight(!right)}>◨</button>
    </header>

    {banner}
    {tasks.error && <div className="global-banner stack"><ErrorBox error={tasks.error} retry={tasks.retry} /></div>}

    <div className={mainClass}>
      <LeftColumn members={snapshot.members} roles={snapshot.roles} runs={snapshot.runs}
        harnesses={snapshot.harnesses ?? []}
        activeMember={memberChannel} onSelectMember={id => { setMemberChannel(id); if (id) setCenterTab('feed') }}
        syncing={syncHarnesses.busy}
        onSyncHarnesses={() => void syncHarnesses.run(async () => {
          await api('/harnesses/refresh', 'POST')
          refresh()
        })} />

      <section className="center" aria-label="三要素协作主区">
        {showTask ? <>
          <div className="c-head">
            <div className="c-title">
              <span className="t-label"># {showTask.title}</span>
              <span className="c-meta mono">{showTask.task_id}</span>
              <Badge state={showTask.active_run ? showTask.active_run.state : showTask.business_state} />
              {blocked && <Badge state="blocked" />}
              {showTask.workflow?.status_note && <span className="pill gray">{showTask.workflow.status_note}</span>}
              {memberChannel && <button type="button" className="filter-tag" onClick={() => setMemberChannel('')}>
                {memberName} ×
              </button>}
            </div>
            <div className="spacer" />
            <nav className="c-tabs" role="tablist" aria-label="工作台视图">
              <button type="button" role="tab" aria-selected={centerTab === 'feed'} className={centerTab === 'feed' ? 'on' : ''} onClick={() => setCenterTab('feed')}>协作留痕</button>
              <button type="button" role="tab" aria-selected={centerTab === 'board'} className={centerTab === 'board' ? 'on' : ''} onClick={() => setCenterTab('board')}>步骤流</button>
              <button type="button" role="tab" aria-selected={centerTab === 'doc'} className={centerTab === 'doc' ? 'on' : ''} onClick={() => setCenterTab('doc')}>任务文档</button>
            </nav>
          </div>

          <div className="c-action-bar">
            {showTask.task.parent_task_id
              ? <a className="btn sm ghost" href={workbench(showTask.project_id, showTask.task.parent_task_id)}>↑ 父任务</a>
              : <MoveProject item={showTask} projects={projects.data ?? []} onMoved={id => { refresh(); openTask(id, showTask.task_id) }} compact />}

            {!archived && <select className="flow-pill-select" aria-label="工作流转节奏"
              value={showTask.workflow?.flow_mode ?? 'step'}
              disabled={quickAction.busy}
              onChange={e => {
                const next = e.target.value as FlowMode
                void quickAction.run(async () => {
                  await api(`/tasks/${segment(showTask.task_id)}/workflow`, 'PATCH', { flow_mode: next })
                  refresh()
                })
              }}>
              <option value="step">单步确认</option>
              <option value="auto">自动流转</option>
              <option value="auto_commit">自动+提交</option>
            </select>}

            {canApprove && <>
              <button type="button" className="btn sm primary" disabled={quickAction.busy}
                onClick={() => void quickAction.run(async () => {
                  await api(`/tasks/${segment(showTask.task_id)}/approve`, 'POST', { commit: false })
                  refresh()
                })}>✓ 通过</button>
              {hasWorkdir && <button type="button" className="btn sm" disabled={quickAction.busy}
                onClick={() => void quickAction.run(async () => {
                  await api(`/tasks/${segment(showTask.task_id)}/approve`, 'POST', { commit: true })
                  refresh()
                })}>✓ 通过并提交</button>}
              <button type="button" className="btn sm" disabled={quickAction.busy}
                onClick={() => void quickAction.run(async () => {
                  await api(`/tasks/${segment(showTask.task_id)}/send-review`, 'POST', {})
                  refresh()
                })}>送审</button>
            </>}

            {showTask.active_run && <button type="button" className="btn sm danger" disabled={quickAction.busy}
              onClick={() => void quickAction.run(async () => {
                await api(`/runs/${segment(showTask.active_run!.id)}/stop`, 'POST', { reason: '用户手动停止' })
                refresh()
              })}>■ 停止运行</button>}

            {!archived && showTask.readiness.summarizable && <button type="button" className="btn sm primary"
              onClick={() => setFlowAction({ action: 'summarize', task: showTask })}>汇总提交</button>}

            <ErrorBox error={quickAction.error} />
          </div>

          {blocked && <div style={{ padding: '6px 16px 0' }}>
            <div className="warning">
              <strong>{showTask.task.block_reason || '需介入'}</strong>
              <Refs list={showTask.task.block_evidence_refs} />
            </div>
          </div>}

          {centerTab === 'feed' && <>
            <TraceTimeline key={showTask.task_id} task={showTask} members={snapshot.members}
              memberFilter={memberChannel} searchQuery={globalSearch} hasWorkdir={hasWorkdir}
              archived={archived} epoch={epoch} refresh={refresh} />
            <Composer key={showTask.task_id} task={showTask} members={snapshot.members}
              preferredMember={memberChannel} epoch={epoch} archived={archived} refresh={refresh} />
          </>}

          {centerTab === 'board' && <TaskFlow task={showTask} epoch={epoch} archived={archived} select={setFlowAction} />}

          {centerTab === 'doc' && <div className="view">
            <TaskDocuments task={showTask} tasks={formal} members={snapshot.members} epoch={epoch} refresh={refresh}
              draft={editDraft} archived={archived} onDone={() => { if (editDraft) openTask(showTask.project_id, showTask.task_id) }} />
          </div>}

          <FlowDialogs dialog={flowAction} epoch={epoch} assistant={Boolean(snapshot.assistant_policy?.member_id)} close={() => setFlowAction(undefined)} refresh={refresh} />
        </> : standaloneDraft ? <>
          <div className="c-head">
            <div className="c-title">
              <span className="t-label"># {standaloneDraft.draft_json.title || '未命名草稿'}</span>
              <span className="c-meta mono">{standaloneDraft.draft_id}</span>
              <Badge state="editing" />
            </div>
            <div className="spacer" />
            <MoveProject item={standaloneDraft} projects={projects.data ?? []} onMoved={id => { refresh(); openTask(id, '', standaloneDraft.draft_id) }} compact />
          </div>
          <div className="view">
            <div className="doc">
              <div className="panel-card">
                <NewDraftDocument key={`${standaloneDraft.project_id}:${standaloneDraft.draft_id}`} draft={standaloneDraft} epoch={epoch} refresh={refresh} />
              </div>
            </div>
          </div>
        </> : <div className="view">
          <div className="doc">
            <ReadStatus {...task} /><ReadStatus {...draft} />
            {mismatch && <ErrorBox error="任务不属于当前项目（invalid_request）" />}
            {!taskId && !route.draft && <div className="empty-card">
              <span>{formal.length > 0 ? '未选择任务' : '暂无任务'}</span>
              <div className="actions">
                {formal[0] && <a className="btn sm" href={workbench(projectId, formal[0].task_id)}>打开最近任务</a>}
                {!archived && <button type="button" className="btn sm primary" onClick={() => setNewTask(true)}>＋ 新建任务</button>}
              </div>
            </div>}
          </div>
        </div>}
      </section>

      {showTask ? <RightColumn task={showTask} members={snapshot.members} searchQuery={globalSearch}
        epoch={epoch} archived={archived} onOpenPreview={setPreview} onUpload={() => setUploadOpen(true)}
        onDecompose={() => setFlowAction({ action: 'decompose', task: showTask })}
        onGotoBoard={() => setCenterTab('board')} />
        : <aside className="col right" aria-label="步骤与交付留痕">
          <div className="r-head"><div className="row"><b>交付留痕</b><small>0</small></div></div>
          <p className="muted" style={{ padding: '12px 12px', fontSize: 12 }}>暂无交付</p>
        </aside>}
    </div>

    {newTask && <QuickNewTaskModal projectId={projectId} members={snapshot.members}
      onClose={() => setNewTask(false)}
      onStarted={id => { setNewTask(false); refresh(); openTask(projectId, id) }} />}

    {preview && <Dialog title={preview.title} onClose={() => setPreview(undefined)} drawer>
      {preview.kind === 'delivery' && <SubmissionDetailView id={preview.id} activeId={showTask?.active_submission?.id} epoch={epoch} />}
      {preview.kind === 'run' && <RunInspectorView id={preview.id} epoch={epoch} refresh={refresh} />}
    </Dialog>}

    {uploadOpen && <UploadArtifactDialog onClose={() => setUploadOpen(false)} />}
  </>
}
