import { useEffect, useState } from 'react'
import { query, segment } from '../lib/api'
import { compareMessages, readWatermark, saveWatermark, unreadMessages } from '../lib/composer'
import { useGet, useList, type Refresh } from '../lib/hooks'
import { openTask, workbench, type Route } from '../lib/router'
import type { AssistantPolicy, Draft, Member, Message, Project, ProjectSummary, TaskDetail, TaskRow } from '../lib/types'
import { Badge, date, Dialog, ErrorBox, label, Markdown, ReadStatus, Refs } from '../components/common'
import { Composer } from '../components/Composer'
import { TaskDecisions } from '../components/Decisions'
import { MoveProject } from '../components/MoveProject'
import { TaskActions, type TaskAction } from '../components/TaskActions'
import { TaskFlow, type FlowAction } from '../components/TaskFlow'
import { NewDraftDocument, ReviewLinks, TaskDocuments, TaskRuns, TaskSubmissions } from '../components/TaskPanels'
import { TaskEditor } from '../components/TaskEditor'

const messageKinds = ['assign', 'supplement', 'return', 'cancel', 'inquire_static', 'inquire_wake', 'report', 'help_block', 'deliver']
function Feed({ taskId, members, epoch }: { taskId: string; members: Member[]; epoch: number }) {
  const [kind, setKind] = useState('')
  const [member, setMember] = useState('')
  const [search, setSearch] = useState('')
  const [watermark, setWatermark] = useState(() => readWatermark(localStorage, taskId))
  const [jump, setJump] = useState('')
  const path = `/tasks/${segment(taskId)}/messages`
  const unfiltered = useList<Message>(path, epoch)
  const filtered = useList<Message>(kind || member || search.trim() ? query(path, { kind, member_id: member, q: search.trim() }) : '', epoch)
  const messages = kind || member || search.trim() ? filtered : unfiltered
  const rows = [...(messages.data ?? [])].sort(compareMessages)
  const unread = unreadMessages(unfiltered.data ?? [], watermark)
  useEffect(() => {
    if (!jump || kind || member || search.trim()) return
    const target = document.getElementById(`message-${jump}`)
    const latest = unfiltered.data && [...unfiltered.data].sort(compareMessages).at(-1)
    if (!target || !latest) return
    target.focus({ preventScroll: true })
    target.scrollIntoView({ block: 'start' })
    setWatermark(saveWatermark(localStorage, taskId, latest))
    setJump('')
  }, [jump, kind, member, search, taskId, unfiltered.data])
  return <section className="feed">
    <div className="section-head"><h2>协作消息</h2>
      <button disabled={!unread.first} onClick={() => {
        setJump(unread.first ?? '')
        setKind(''); setMember(''); setSearch('')
      }}>跳至未读 <span className="count">{unread.count}</span></button>
    </div>
      <div className="line">
        <select aria-label="消息频道" value={member} onChange={event => setMember(event.target.value)}>
          <option value="">全部频道</option>{members.map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
        </select>
        <select aria-label="消息类型" value={kind} onChange={event => setKind(event.target.value)}>
          <option value="">全部类型</option>{messageKinds.map(item => <option key={item} value={item}>{label(item)}</option>)}
        </select>
        <input className="search" aria-label="搜索消息" placeholder="搜索消息" value={search} onChange={event => setSearch(event.target.value)} />
      </div>
    <ReadStatus {...messages} />
    {messages.data?.length === 0 && <p className="empty">暂无协作消息</p>}
    {rows.map(message => <article key={message.id} className="message" id={`message-${message.id}`} tabIndex={-1}>
      <div className="line">
        <strong>{message.sender_type === 'admin' ? '管理员' : members.find(item => item.id === message.sender_id)?.name || message.sender_id}</strong>
        <Badge state={message.directive || message.report || '消息'} /><time dateTime={message.created_at}>{date(message.created_at)}</time>
      </div>
      {message.body && <Markdown source={message.body} />}
      {Boolean(message.refs?.length) && <Refs list={message.refs} />}
    </article>)}
  </section>
}

type Selection = 'document' | 'submission' | 'run'
function TaskCenter({ task, epoch, refresh, tasks, archived, projects, focus, policy }: {
  task: TaskDetail; epoch: number; refresh: Refresh; tasks: TaskRow[]; archived: boolean
  projects: Project[]; focus: string; policy?: AssistantPolicy
}) {
  const blocked = task.task.clarification_pending || Boolean(task.task.block_reason)
  const members = useList<Member>('/members', epoch)
  const [action, setAction] = useState<{ action: TaskAction; task: TaskDetail }>()
  const [flowAction, setFlowAction] = useState<{ action: FlowAction; task: TaskDetail }>()
  return <section className="content-pane task-center" aria-label="任务协作">
    <div className="task-heading stack">
      <div className="section-head">
        <div className="line"><h1>{task.title}</h1><Badge state={task.business_state} />{blocked && <Badge state="blocked" />}</div>
        {task.task.parent_task_id ? <a href={workbench(task.project_id, task.task.parent_task_id)}>返回父任务</a>
          : <MoveProject item={task} projects={projects} onMoved={id => { refresh(); openTask(id, task.task_id) }} />}
      </div>
      <div className="line muted">
        <code>{task.task_id}</code><span>规格 v{task.spec_revision}</span><span>修订 v{task.current_revision}</span>
        {task.active_submission && <span>当前交付 <code>{task.active_submission.id}</code></span>}
        {task.active_run && <Badge state={task.active_run.state} />}
      </div>
      {blocked && <div className="warning"><strong>{task.task.block_reason || '等待澄清'}</strong><Refs list={task.task.block_evidence_refs} /></div>}
      {task.readiness.reasons.filter(reason => reason !== 'terminal' && reason !== 'blocked').length > 0
        && <small className="muted">{task.readiness.reasons.filter(reason => reason !== 'terminal' && reason !== 'blocked').map(label).join(' · ')}</small>}
      {!archived && <TaskActions task={task} epoch={epoch} tasks={tasks} refresh={refresh} dialog={action} select={setAction} />}
      <ReviewLinks task={task} members={members.data ?? []} />
      <TaskDecisions key={focus} task={task} focus={focus} epoch={epoch} refresh={refresh} />
    </div>
    <TaskFlow task={task} epoch={epoch} archived={archived} assistant={Boolean(policy?.member_id)} refresh={refresh} dialog={flowAction} select={setFlowAction} />
    <Feed taskId={task.task_id} members={members.data ?? []} epoch={epoch} />
    <Composer task={task} tasks={tasks} members={members.data ?? []} epoch={epoch} policy={policy} archived={archived} refresh={refresh}
      onCommand={command => command === 'decompose' ? setFlowAction({ action: command, task }) : setAction({ action: command, task })} />
  </section>
}

function RightPanel({ task, tasks, draft, epoch, refresh, archived }: {
  task: TaskDetail; tasks: TaskRow[]; draft?: Draft; epoch: number; refresh: Refresh; archived: boolean
}) {
  const [tab, setTab] = useState<Selection>('document')
  return <aside className="inspector" aria-label="任务资料">
    <nav className="tabs inspector-tabs" aria-label="任务资料">
      {([['document', '文档'], ['submission', '交付'], ['run', '运行']] as const).map(([id, title]) =>
        <button key={id} aria-pressed={tab === id} onClick={() => setTab(id)}>{title}</button>)}
    </nav>
    <div className="inspector-body">
      {tab === 'document' && <TaskDocuments task={task} tasks={tasks} epoch={epoch} refresh={refresh} draft={draft} archived={archived}
        onDone={() => { if (draft) openTask(task.project_id, task.task_id) }} />}
      {tab === 'submission' && <TaskSubmissions task={task} epoch={epoch} />}
      {tab === 'run' && <TaskRuns task={task} epoch={epoch} refresh={refresh} />}
    </div>
  </aside>
}

export default function Workbench({ route, projects, epoch, refresh, policy }: {
  route: Route; projects: ReturnType<typeof useList<ProjectSummary>>; epoch: number; refresh: Refresh; policy?: AssistantPolicy
}) {
  const projectId = route.project || 'P-inbox'
  const project = projects.data?.find(item => item.id === projectId)
  const tasks = useList<TaskRow | Draft>(query('/tasks', { project_id: projectId }), epoch)
  const drafts = useList<Draft>(query('/drafts', { project_id: projectId, status: 'editing' }), epoch)
  const draft = useGet<Draft>(route.draft ? `/drafts/${segment(route.draft)}` : '', epoch)
  const taskId = route.task || draft.data?.task_id || ''
  const task = useGet<TaskDetail>(taskId ? `/tasks/${segment(taskId)}` : '', epoch)
  const formal = (tasks.data ?? []).filter((item): item is TaskRow => !('draft_id' in item))
  const [left, setLeft] = useState(true)
  const [right, setRight] = useState(true)
  const [newTask, setNewTask] = useState(false)
  const mismatch = task.data && task.data.project_id !== projectId
    || draft.data && (draft.data.project_id !== projectId || draft.data.task_id !== taskId)
  const editDraft = draft.data?.status === 'editing' ? draft.data : undefined
  const showTask = !mismatch && (!route.draft || editDraft) ? task.data : undefined
  const standaloneDraft = !mismatch && !taskId && editDraft
  return <>
    <div className="workbench-bar">
      <button aria-expanded={left} aria-controls="workbench-left" onClick={() => setLeft(!left)}>{left ? '◧ 收起任务栏' : '◧ 展开任务栏'}</button>
      <a href="#/">大厅</a><span className="muted">/</span><strong>{project?.name ?? projectId}</strong>
      {showTask && <><span className="muted">/</span><span className="breadcrumb-task">{showTask.title}</span></>}
      <span className="spacer" />
      {!left && <button disabled={!project || project.archived} onClick={() => setNewTask(true)}>＋ 新建任务</button>}
      <button aria-expanded={right} aria-controls="workbench-right" onClick={() => setRight(!right)}>{right ? '◨ 收起资料栏' : '◨ 展开资料栏'}</button>
    </div>
    {!left && <><ErrorBox error={tasks.error} retry={tasks.retry} /><ErrorBox error={drafts.error} retry={drafts.retry} /></>}
    <main className="workbench" data-left={left} data-right={right}>
      {left && <aside id="workbench-left" className="sidebar">
        <label>当前项目<select value={projectId} onChange={event => openTask(event.target.value)}>
          {!project && <option value={projectId}>{projectId}</option>}
          {projects.data?.map(item => <option key={item.id} value={item.id}>{item.name}{item.archived ? ' · 已归档' : ''}</option>)}
        </select></label>
        <ReadStatus {...projects} error={undefined} />
        <div className="section-head"><h2>任务</h2>
          <button disabled={!project || project.archived} onClick={() => setNewTask(true)}>＋ 新建任务</button>
        </div>
        <ReadStatus {...tasks} />
        <div className="stack">{formal.map(item => <a key={item.task_id} className="item"
          aria-current={item.task_id === taskId && !route.draft ? 'page' : undefined} href={workbench(projectId, item.task_id)}>
          <strong>{item.title}</strong><Badge state={item.business_state} />
        </a>)}</div>
        <h2>编辑中草稿</h2>
        <ReadStatus {...drafts} />
        <div className="stack">{drafts.data?.map(item => <a key={item.draft_id} className="item"
          aria-current={item.draft_id === route.draft ? 'page' : undefined} href={workbench(projectId, item.task_id, item.draft_id)}
          onClick={() => setRight(true)}>
          <strong>{item.draft_json.title || '未命名草稿'}</strong><small>v{item.version}</small>
        </a>)}</div>
      </aside>}
      {showTask ? <TaskCenter key={taskId} task={showTask} epoch={epoch} refresh={refresh} tasks={formal} archived={Boolean(project?.archived)}
        projects={projects.data ?? []} focus={route.decision} policy={policy} />
        : <section className="content-pane">
          <ReadStatus {...task} /><ReadStatus {...draft} />
          {mismatch && <ErrorBox error="任务或草稿不属于当前项目（invalid_request）" />}
          {draft.data && !editDraft && <ErrorBox error="草稿已发布或丢弃（invalid_transition）" />}
          {standaloneDraft && <><div className="section-head">
            <div className="line"><h1>{standaloneDraft.draft_json.title || '未命名草稿'}</h1><Badge state="editing" /></div>
            {standaloneDraft.draft_json.parent_task_id ? <a href={workbench(projectId, standaloneDraft.draft_json.parent_task_id)}>返回父任务</a>
              : <MoveProject item={standaloneDraft} projects={projects.data ?? []} onMoved={id => { refresh(); openTask(id, '', standaloneDraft.draft_id) }} />}
          </div>
            <Markdown source={standaloneDraft.raw_markdown || standaloneDraft.draft_json.goal} /></>}
          {!taskId && !route.draft && <p className="empty">选择任务或新建草稿</p>}
        </section>}
      {right && <div id="workbench-right" className="right-pane">
        {showTask && <RightPanel key={`${taskId}:${route.draft}`} task={showTask} tasks={formal} draft={editDraft}
          epoch={epoch} refresh={refresh} archived={Boolean(project?.archived)} />}
        {standaloneDraft && <aside className="inspector inspector-body"><h2>草稿文档</h2>
          <NewDraftDocument key={`${standaloneDraft.project_id}:${standaloneDraft.draft_id}`} draft={standaloneDraft} epoch={epoch} refresh={refresh} /></aside>}
      </div>}
    </main>
    {newTask && <Dialog title="新建任务" onClose={() => setNewTask(false)} drawer>
      <TaskEditor project={projectId} epoch={epoch} refresh={refresh}
        onSaved={id => { setNewTask(false); setRight(true); openTask(projectId, '', id) }}
        onPublish={id => { setNewTask(false); setRight(true); openTask(projectId, id) }} />
    </Dialog>}
  </>
}
