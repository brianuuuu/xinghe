import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { api, query, segment } from '../lib/api'
import { compareMessages, readWatermark, saveWatermark, unreadMessages } from '../lib/composer'
import { useAction, useGet, useList, type Refresh } from '../lib/hooks'
import { formatResetCountdown, harnessName, quotaSourceInfo, windowTone } from '../lib/quota'
import { openTask, workbench, type Route } from '../lib/router'
import type { AssistantPolicy, Draft, HarnessSnapshot, Member, Message, ProjectSummary, Role, Run, State, Submission, TaskDetail, TaskRow } from '../lib/types'
import { Badge, Dialog, ErrorBox, initials, label, Markdown, ReadStatus, Refs, RevisionPreview, shortTime } from '../components/common'
import { PolicyEditorDialog } from '../components/AssistantPolicy'
import { Composer } from '../components/Composer'
import { TaskDecisions } from '../components/Decisions'
import { MoveProject } from '../components/MoveProject'
import { TaskActions, type TaskAction } from '../components/TaskActions'
import { FlowDialogs, TaskFlow, type FlowAction } from '../components/TaskFlow'
import { NewDraftDocument, RunInspectorView, SubmissionDetailView, TaskDocuments, UploadArtifactDialog } from '../components/TaskPanels'
import { TaskEditor } from '../components/TaskEditor'

const messageKinds = ['assign', 'supplement', 'return', 'cancel', 'inquire_static', 'inquire_wake', 'report', 'help_block', 'deliver']
type CenterTab = 'feed' | 'board' | 'doc'
type ArtFilter = 'all' | 'delivery' | 'review' | 'appt' | 'run'
type PreviewItem =
  | { kind: 'delivery'; id: string; title: string }
  | { kind: 'run'; id: string; title: string }
  | { kind: 'appt'; id: string; title: string }

function LeftColumn({ members, roles, runs, harnesses, policy, activeMember, onSelectMember, onOpenAssistant, onSyncHarnesses, syncing }: {
  members: Member[]; roles: Role[]; runs: Run[]; harnesses: HarnessSnapshot[]; policy?: AssistantPolicy
  activeMember: string; onSelectMember: (id: string) => void
  onOpenAssistant: () => void; onSyncHarnesses: () => void; syncing: boolean
}) {
  const roleMap = useMemo(() => new Map(roles.map(r => [r.id, r.name])), [roles])
  const runningMembers = useMemo(() => new Set(
    runs.filter(r => ['queued', 'starting', 'running'].includes(r.state)).map(r => r.member_id)
  ), [runs])

  return <aside className="col left" aria-label="成员与额度">
    <div className="sec">
      <div className="sec-title">
        <span>成员 · {members.length}</span>
        {policy && !policy.member_id && <button type="button" className="act" onClick={onOpenAssistant}>设助理</button>}
      </div>
      {members.length === 0 && <p className="muted" style={{ padding: '4px 7px', fontSize: 12 }}>暂无成员</p>}
      {members.map(member => {
        const working = runningMembers.has(member.id)
        const isAsst = policy?.member_id === member.id
        const selected = activeMember === member.id
        const dotClass = working ? 'dot run' : member.enabled ? 'dot ok' : 'dot'
        const roleName = roleMap.get(member.default_role_id)
        const modelText = [member.harness, member.model, member.cli_config.reasoning_effort].filter(Boolean).join(' · ')
        return <div key={member.id} className={isAsst ? 'member-wrap has-asst' : 'member-wrap'}>
          <button type="button"
            className={['member', selected && 'active', !member.enabled && 'is-offline'].filter(Boolean).join(' ')}
            aria-pressed={selected}
            title={selected ? '点击取消频道筛选' : `仅查看 ${member.name} 的协作消息`}
            onClick={() => onSelectMember(selected ? '' : member.id)}>
            <div className="avatar">{initials(member.name)}</div>
            <span className={dotClass} aria-hidden="true" />
            <div className="m-body">
              <div className="m-top">
                <span className="m-name">{member.name}</span>
                {roleName && !isAsst && <span className="role">{roleName}</span>}
              </div>
              <div className="m-state-row">
                <span className={working ? 'm-st-work' : member.enabled ? 'm-st-idle' : 'm-st-off'}>
                  {working ? '工作中' : member.enabled ? '空闲' : '已停用'}
                </span>
                <span className="m-model mono" title={modelText}>{modelText}</span>
              </div>
            </div>
          </button>
          {isAsst && <button type="button" className="role asst-trigger" onClick={onOpenAssistant}>助理 L1 ▾</button>}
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

function CollaborationFeed({ task, members, memberFilter, searchQuery, focus, epoch, refresh, onClearMember }: {
  task: TaskDetail; members: Member[]; memberFilter: string; searchQuery: string
  focus: string; epoch: number; refresh: Refresh; onClearMember: () => void
}) {
  const [kind, setKind] = useState('')
  const [watermark, setWatermark] = useState(() => readWatermark(localStorage, task.task_id))
  const [jump, setJump] = useState('')
  const path = `/tasks/${segment(task.task_id)}/messages`
  const term = searchQuery.trim()
  const hasFilter = Boolean(kind || memberFilter || term)
  const unfiltered = useList<Message>(path, epoch)
  const filtered = useList<Message>(hasFilter ? query(path, { kind, member_id: memberFilter, q: term }) : '', epoch)
  const messages = hasFilter ? filtered : unfiltered
  const rows = useMemo(() => [...(messages.data ?? [])].sort(compareMessages), [messages.data])
  const unread = useMemo(() => unreadMessages(unfiltered.data ?? [], watermark), [unfiltered.data, watermark])
  const memberMap = useMemo(() => new Map(members.map(m => [m.id, m.name])), [members])

  useEffect(() => {
    if (!jump || hasFilter) return
    const target = document.getElementById(`message-${jump}`)
    const latest = unfiltered.data && [...unfiltered.data].sort(compareMessages).at(-1)
    if (!target || !latest) return
    target.focus({ preventScroll: true })
    target.scrollIntoView({ block: 'start' })
    setWatermark(saveWatermark(localStorage, task.task_id, latest))
    setJump('')
  }, [jump, hasFilter, task.task_id, unfiltered.data])

  return <>
    <div className="view">
      <div className="feed">
        <div className="feed-toolbar">
          <select aria-label="消息类型" value={kind} onChange={event => setKind(event.target.value)}>
            <option value="">全部类型</option>
            {messageKinds.map(item => <option key={item} value={item}>{label(item)}</option>)}
          </select>
          {term && <span className="pill brand">搜索：{term}</span>}
          <div className="spacer" />
          {unread.count > 0 && <button type="button" className="btn sm ghost" onClick={() => {
            setJump(unread.first ?? '')
            setKind('')
            onClearMember()
          }}>标为已读 · {unread.count}</button>}
        </div>

        <TaskDecisions key={focus} task={task} focus={focus} epoch={epoch} refresh={refresh} />
        <ReadStatus {...messages} />
        {!messages.loading && rows.length === 0 && <div className="empty-state">暂无协作消息</div>}

        {rows.map(message => {
          const isAdmin = message.sender_type === 'admin'
          const senderName = isAdmin ? '管理员' : (memberMap.get(message.sender_id) || message.sender_id)
          const targetName = message.target_id ? (memberMap.get(message.target_id) || message.target_id) : ''
          const tag = message.directive || message.report || ''
          if (isAdmin) {
            return <article key={message.id} className="msg me" id={`message-${message.id}`} tabIndex={-1}>
              <div className="me-wrap">
                <div className="bubble">
                  {message.body ? <Markdown source={message.body} /> : <span className="muted">{tag ? label(tag) : '已发送'}</span>}
                  {Boolean(message.refs?.length) && <div style={{ marginTop: 6 }}><Refs list={message.refs} /></div>}
                </div>
                <div className="me-meta">
                  {tag && <Badge state={tag} />}
                  {targetName && <span>→ {targetName}</span>}
                  <time dateTime={message.created_at}>{shortTime(message.created_at)}</time>
                </div>
              </div>
            </article>
          }
          return <article key={message.id} className="msg" id={`message-${message.id}`} tabIndex={-1}>
            <div className="avatar">{initials(senderName)}</div>
            <div className="msg-body">
              <div className="msg-head">
                <b>{senderName}</b>
                {tag && <Badge state={tag} />}
                <time dateTime={message.created_at}>{shortTime(message.created_at)}</time>
              </div>
              <div className="bubble">
                {message.body && <Markdown source={message.body} />}
                {Boolean(message.refs?.length) && <div style={{ marginTop: 6 }}><Refs list={message.refs} /></div>}
              </div>
            </div>
          </article>
        })}
      </div>
    </div>
    {unread.count > 0 && !hasFilter && <button type="button" className="unread-jump" onClick={() => setJump(unread.first ?? '')}>
      ↓ {unread.count} 条未读消息
    </button>}
  </>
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
        key: `sub:${sub.id}`, kind: 'delivery', ico: '交付',
        name: `${sub.id}${sub.id === task.active_submission?.id ? ' · 当前' : ''}`,
        meta: `${who} · ${label(sub.outcome)} · v${sub.spec_revision}`,
        onClick: () => onOpenPreview({ kind: 'delivery', id: sub.id, title: `交付 · ${sub.id}` }),
      })
    }
    for (const rev of task.reviews ?? []) {
      const who = memberMap.get(rev.reviewer_id) || rev.reviewer_id
      list.push({
        key: `rev:${rev.review_task_id}`, kind: 'review', ico: '评审',
        name: `评审 · ${who}`,
        meta: `${label(rev.business_state)} · ${rev.valid ? '有效' : '待有效评审'}`,
        href: workbench(task.project_id, rev.review_task_id),
        onClick: () => {},
      })
    }
    if (task.task.appointment_revision_id) {
      list.push({
        key: `appt:${task.task.appointment_revision_id}`, kind: 'appt', ico: '任命',
        name: '固定任命快照',
        meta: task.task.appointment_revision_id,
        onClick: () => onOpenPreview({ kind: 'appt', id: task.task.appointment_revision_id, title: '固定任命' }),
      })
    }
    const runRows = [...(runs.data ?? [])].sort((a, b) => b.created_at.localeCompare(a.created_at))
    for (const run of runRows) {
      const who = memberMap.get(run.member_id) || run.member_id
      list.push({
        key: `run:${run.id}`, kind: 'run', ico: '运行',
        name: `${run.id}`,
        meta: `${who} · ${label(run.state)} · ${shortTime(run.created_at)}`,
        onClick: () => onOpenPreview({ kind: 'run', id: run.id, title: `运行 · ${run.id}` }),
      })
    }
    return list.filter(item => (filter === 'all' || item.kind === filter)
      && (!term || `${item.name} ${item.meta} ${item.ico}`.toLowerCase().includes(term)))
  }, [submissions.data, runs.data, task, memberMap, filter, term, onOpenPreview])

  const writable = !archived && !['accepted', 'cancelled'].includes(task.business_state)

  return <aside className="col right" aria-label="产物与子任务">
    <div className="r-arts">
      <div className="r-head">
        <div className="row">
          <b>产物</b>
          <div className="line">
            <small>{items.length}</small>
            <button type="button" className="btn ghost sm" style={{ height: 20, padding: '0 5px', fontSize: 11 }} onClick={onUpload}>＋ 上传</button>
          </div>
        </div>
        <div className="ftabs">
          {([['all', '全部'], ['delivery', '交付'], ['review', '评审'], ['appt', '任命'], ['run', '运行']] as const).map(([id, text]) =>
            <button type="button" key={id} className={filter === id ? 'on' : ''} onClick={() => setFilter(id)}>{text}</button>)}
        </div>
      </div>
      <div className="alist">
        <ReadStatus {...submissions} /><ReadStatus {...runs} />
        {!submissions.loading && !runs.loading && items.length === 0 && <p className="muted" style={{ padding: '12px 8px', fontSize: 12 }}>暂无产物</p>}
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

    <div className="r-subtasks">
      <div className="sec-title">
        <span>子任务 · {task.children.length}</span>
        <span className="act-row">
          {writable && <button type="button" className="act" onClick={onDecompose}>＋ 拆解</button>}
          <button type="button" className="act" onClick={onGotoBoard}>任务流</button>
        </span>
      </div>
      {task.children.length === 0 && <p className="muted" style={{ padding: '4px 7px', fontSize: 12 }}>暂无子任务</p>}
      {task.children.map(child => {
        const ico = child.business_state === 'accepted' ? { sym: '✓', cls: 'st-ico ok' }
          : child.business_state === 'cancelled' ? { sym: '×', cls: 'st-ico' }
          : ['needs_revision', 'awaiting_acceptance'].includes(child.business_state) ? { sym: '!', cls: 'st-ico warn' }
          : { sym: '●', cls: 'st-ico run' }
        return <a key={child.task_id} className="st" href={workbench(child.project_id, child.task_id)}>
          <span className={ico.cls}>{ico.sym}</span>
          <span className="st-name">{child.title}</span>
          <span className="st-who">{memberMap.get(child.owner_member_id) || '未分配'}</span>
        </a>
      })}
    </div>
  </aside>
}

export default function Workbench({ route, projects, snapshot, epoch, refresh, pendingButton, topRight, banner }: {
  route: Route; projects: ReturnType<typeof useList<ProjectSummary>>; snapshot: State
  epoch: number; refresh: Refresh; pendingButton: ReactNode; topRight: ReactNode; banner: ReactNode
}) {
  const projectId = route.project || 'P-inbox'
  const project = projects.data?.find(item => item.id === projectId)
  const tasks = useList<TaskRow | Draft>(query('/tasks', { project_id: projectId }), epoch)
  const drafts = useList<Draft>(query('/drafts', { project_id: projectId, status: 'editing' }), epoch)
  const draft = useGet<Draft>(route.draft ? `/drafts/${segment(route.draft)}` : '', epoch)
  const taskId = route.task || draft.data?.task_id || ''
  const task = useGet<TaskDetail>(taskId ? `/tasks/${segment(taskId)}` : '', epoch)
  const syncHarnesses = useAction()

  const formal = useMemo(() => (tasks.data ?? []).filter((item): item is TaskRow => !('draft_id' in item)), [tasks.data])
  const [left, setLeft] = useState(true)
  const [right, setRight] = useState(true)
  const [centerTab, setCenterTab] = useState<CenterTab>(route.draft ? 'doc' : 'feed')
  const [memberChannel, setMemberChannel] = useState('')
  const [globalSearch, setGlobalSearch] = useState('')
  const [openPop, setOpenPop] = useState<'proj' | 'task' | null>(null)
  const [newTask, setNewTask] = useState(false)
  const [taskAction, setTaskAction] = useState<{ action: TaskAction; task: TaskDetail }>()
  const [flowAction, setFlowAction] = useState<{ action: FlowAction; task: TaskDetail }>()
  const [preview, setPreview] = useState<PreviewItem>()
  const [uploadOpen, setUploadOpen] = useState(false)
  const [asstOpen, setAsstOpen] = useState(false)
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
  const blocked = Boolean(showTask && (showTask.task.clarification_pending || showTask.task.block_reason))
  const memberName = memberChannel ? (snapshot.members.find(m => m.id === memberChannel)?.name || memberChannel) : ''
  const sortedProjects = useMemo(() =>
    [...(projects.data ?? [])].sort((a, b) => Number(a.archived) - Number(b.archived) || Number(b.is_inbox) - Number(a.is_inbox)),
    [projects.data])

  const mainClass = ['main', !left && 'hide-left', !right && 'hide-right'].filter(Boolean).join(' ')
  const policy = snapshot.assistant_policy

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
            {formal.length === 0 && !drafts.data?.length && <p className="muted" style={{ padding: '8px 6px', fontSize: 12 }}>暂无任务或草稿</p>}
            {formal.length > 0 && <>
              <div className="pop-lbl">正式任务 · {formal.length}</div>
              {formal.map(item => <a key={item.task_id}
                className={item.task_id === taskId && !route.draft ? 'pop-opt on' : 'pop-opt'}
                href={workbench(projectId, item.task_id)} onClick={() => setOpenPop(null)}>
                <div className="p-main">
                  <b>{item.title}</b>
                  <small className="mono">{item.task_id} · v{item.spec_revision}</small>
                </div>
                <Badge state={item.business_state} />
              </a>)}
            </>}
            {Boolean(drafts.data?.length) && <>
              <div className="pop-sep" />
              <div className="pop-lbl">编辑中草稿 · {drafts.data?.length}</div>
              {drafts.data?.map(item => <a key={item.draft_id}
                className={item.draft_id === route.draft ? 'pop-opt on' : 'pop-opt'}
                href={workbench(projectId, item.task_id, item.draft_id)} onClick={() => setOpenPop(null)}>
                <div className="p-main">
                  <b>{item.draft_json.title || '未命名草稿'}</b>
                  <small className="mono">{item.draft_id} · v{item.version}</small>
                </div>
                <Badge state="editing" />
              </a>)}
            </>}
          </div>}
        </div>
      </nav>

      {pendingButton}
      <div className="spacer" />
      <div className="top-search">
        <span aria-hidden="true">⌕</span>
        <input type="search" aria-label="搜索消息与产物" placeholder="搜索消息、产物…" value={globalSearch} onChange={e => setGlobalSearch(e.target.value)} />
      </div>
      <button type="button" className="btn sm" disabled={!project || archived} onClick={() => setNewTask(true)}>＋ 新建</button>
      {topRight}
      <button type="button" className={right ? 'btn icon active' : 'btn icon'} aria-expanded={right}
        title={right ? '折叠右栏' : '展开右栏'} onClick={() => setRight(!right)}>◨</button>
    </header>

    {banner}
    {(tasks.error || drafts.error) && <div className="global-banner stack">
      <ErrorBox error={tasks.error} retry={tasks.retry} />
      <ErrorBox error={drafts.error} retry={drafts.retry} />
    </div>}

    <div className={mainClass}>
      <LeftColumn members={snapshot.members} roles={snapshot.roles} runs={snapshot.runs}
        harnesses={snapshot.harnesses ?? []} policy={policy}
        activeMember={memberChannel} onSelectMember={id => { setMemberChannel(id); if (id) setCenterTab('feed') }}
        onOpenAssistant={() => setAsstOpen(true)}
        syncing={syncHarnesses.busy}
        onSyncHarnesses={() => void syncHarnesses.run(async () => {
          await api('/harnesses/refresh', 'POST')
          refresh()
        })} />

      <section className="center" aria-label="任务协作主区">
        {showTask ? <>
          <div className="c-head">
            <div className="c-title">
              <span className="t-label"># {showTask.title}</span>
              <span className="c-meta mono">{showTask.task_id}</span>
              <span className="c-meta">· {showTask.children.length} 子任务</span>
              <Badge state={showTask.business_state} />
              {blocked && <Badge state="blocked" />}
              {memberChannel && <button type="button" className="filter-tag" title="清除成员筛选" onClick={() => setMemberChannel('')}>
                {memberName} ×
              </button>}
            </div>
            <div className="spacer" />
            <nav className="c-tabs" role="tablist" aria-label="工作台视图">
              <button type="button" role="tab" aria-selected={centerTab === 'feed'} className={centerTab === 'feed' ? 'on' : ''} onClick={() => setCenterTab('feed')}>协作交互</button>
              <button type="button" role="tab" aria-selected={centerTab === 'board'} className={centerTab === 'board' ? 'on' : ''} onClick={() => setCenterTab('board')}>任务流</button>
              <button type="button" role="tab" aria-selected={centerTab === 'doc'} className={centerTab === 'doc' ? 'on' : ''} onClick={() => setCenterTab('doc')}>任务文档</button>
            </nav>
          </div>

          <div className="c-action-bar">
            {showTask.task.parent_task_id
              ? <a className="btn sm ghost" href={workbench(showTask.project_id, showTask.task.parent_task_id)}>↑ 父任务</a>
              : <MoveProject item={showTask} projects={projects.data ?? []} onMoved={id => { refresh(); openTask(id, showTask.task_id) }} compact />}
            {!archived && <TaskActions task={showTask} epoch={epoch} tasks={formal} refresh={refresh} dialog={taskAction} select={setTaskAction} />}
            {!archived && showTask.readiness.summarizable && <button type="button" className="btn sm primary"
              onClick={() => setFlowAction({ action: 'summarize', task: showTask })}>汇总提交</button>}
            {showTask.active_run && <Badge state={showTask.active_run.state} />}
            {showTask.readiness.reasons.filter(r => r !== 'terminal' && r !== 'blocked').length > 0 && <span className="c-meta">
              {showTask.readiness.reasons.filter(r => r !== 'terminal' && r !== 'blocked').map(label).join(' · ')}
            </span>}
          </div>

          {blocked && <div style={{ padding: '6px 16px 0' }}>
            <div className="warning">
              <strong>{showTask.task.block_reason || '等待澄清'}</strong>
              <Refs list={showTask.task.block_evidence_refs} />
            </div>
          </div>}

          {centerTab === 'feed' && <>
            <CollaborationFeed key={showTask.task_id} task={showTask} members={snapshot.members}
              memberFilter={memberChannel} searchQuery={globalSearch} focus={route.decision}
              epoch={epoch} refresh={refresh} onClearMember={() => setMemberChannel('')} />
            <Composer key={showTask.task_id} task={showTask} tasks={formal} members={snapshot.members}
              epoch={epoch} policy={policy} archived={archived} refresh={refresh}
              onCommand={cmd => cmd === 'decompose' ? setFlowAction({ action: cmd, task: showTask }) : setTaskAction({ action: cmd, task: showTask })} />
          </>}

          {centerTab === 'board' && <TaskFlow task={showTask} epoch={epoch} archived={archived} select={setFlowAction} />}

          {centerTab === 'doc' && <div className="view">
            <TaskDocuments task={showTask} tasks={formal} members={snapshot.members} epoch={epoch} refresh={refresh}
              draft={editDraft} archived={archived} onDone={() => { if (editDraft) openTask(showTask.project_id, showTask.task_id) }} />
          </div>}

          <FlowDialogs dialog={flowAction} epoch={epoch} assistant={Boolean(policy?.member_id)} close={() => setFlowAction(undefined)} refresh={refresh} />
        </> : standaloneDraft ? <>
          <div className="c-head">
            <div className="c-title">
              <span className="t-label"># {standaloneDraft.draft_json.title || '未命名草稿'}</span>
              <span className="c-meta mono">{standaloneDraft.draft_id}</span>
              <Badge state="editing" />
            </div>
            <div className="spacer" />
            {standaloneDraft.draft_json.parent_task_id
              ? <a className="btn sm ghost" href={workbench(projectId, standaloneDraft.draft_json.parent_task_id)}>↑ 父任务</a>
              : <MoveProject item={standaloneDraft} projects={projects.data ?? []} onMoved={id => { refresh(); openTask(id, '', standaloneDraft.draft_id) }} compact />}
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
            {mismatch && <ErrorBox error="任务或草稿不属于当前项目（invalid_request）" />}
            {draft.data && !editDraft && <ErrorBox error="草稿已发布或丢弃（invalid_transition）" />}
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
        : <aside className="col right" aria-label="产物与子任务">
          <div className="r-head"><div className="row"><b>产物</b><small>0</small></div></div>
          <p className="muted" style={{ padding: '12px 12px', fontSize: 12 }}>暂无产物</p>
        </aside>}
    </div>

    {newTask && <Dialog title="新建任务" onClose={() => setNewTask(false)} wide>
      <TaskEditor project={projectId} epoch={epoch} refresh={refresh}
        onSaved={id => { setNewTask(false); openTask(projectId, '', id) }}
        onPublish={id => { setNewTask(false); openTask(projectId, id) }} />
    </Dialog>}

    {preview && <Dialog title={preview.title} onClose={() => setPreview(undefined)} drawer>
      {preview.kind === 'delivery' && <SubmissionDetailView id={preview.id} activeId={showTask?.active_submission?.id} epoch={epoch} />}
      {preview.kind === 'run' && <RunInspectorView id={preview.id} epoch={epoch} refresh={refresh} />}
      {preview.kind === 'appt' && <><code className="muted">{preview.id}</code><RevisionPreview id={preview.id} /></>}
    </Dialog>}

    {uploadOpen && <UploadArtifactDialog onClose={() => setUploadOpen(false)} />}
    {asstOpen && policy && <PolicyEditorDialog policy={policy} epoch={epoch} clear={false} close={() => setAsstOpen(false)}
      done={() => { setAsstOpen(false); refresh() }} />}
  </>
}
