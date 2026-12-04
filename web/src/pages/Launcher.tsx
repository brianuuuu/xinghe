import { Fragment, useMemo, useState, type ReactNode } from 'react'
import { api, query, segment } from '../lib/api'
import { useAction, useGet, useList, type Refresh } from '../lib/hooks'
import { openTask, workbench } from '../lib/router'
import type { ChatDispatchResult, Draft, FlowMode, Member, ProjectSummary, State, TaskRow, TaskView } from '../lib/types'
import { Badge, Dialog, ErrorBox, lines, ReadStatus } from '../components/common'
import { Management } from '../components/Management'
import { MoveProject } from '../components/MoveProject'
import { NewProject, ProjectSettings } from '../components/ProjectSettings'

const views: [TaskView, string][] = [
  ['all', '全部'], ['active', '进行中'], ['pending', '待开始'], ['done', '已完成'], ['cancelled', '已取消'],
]

function QuickStartDialog({
  projects, initialProject, members, onClose, onStarted,
}: {
  projects: ProjectSummary[]; initialProject: string; members: Member[]
  onClose: () => void; onStarted: (projectId: string, taskId: string) => void
}) {
  const enabled = useMemo(() => members.filter(m => m.enabled), [members])
  const defaultMember = useMemo(() =>
    enabled.find(m => m.cli_config.is_orchestrator)?.id ?? enabled[0]?.id ?? '', [enabled])
  const [projectId, setProjectId] = useState(initialProject || 'P-inbox')
  const [body, setBody] = useState('')
  const [target, setTarget] = useState(defaultMember)
  const [flowMode, setFlowMode] = useState<FlowMode>('step')
  const [planSteps, setPlanSteps] = useState(false)
  const [title, setTitle] = useState('')
  const [scope, setScope] = useState('')
  const action = useAction()

  return <Dialog title="新建任务" onClose={onClose} wide>
    <form onSubmit={event => {
      event.preventDefault()
      if (!body.trim()) return
      void action.run(async () => {
        const res = await api<ChatDispatchResult>(`/projects/${segment(projectId)}/chat`, 'POST', {
          title: title.trim(),
          body: body.trim(),
          target_member_id: target,
          flow_mode: flowMode,
          plan_steps: planSteps,
          file_scope: lines(scope),
        })
        onStarted(projectId, res.task_id)
      })
    }}>
      <fieldset disabled={action.busy}>
        <div className="field-row">
          <label>所属项目<select value={projectId} onChange={e => setProjectId(e.target.value)}>
            {projects.map(p => <option key={p.id} value={p.id}>{p.name}</option>)}
          </select></label>
          <label>发给成员<select value={target} onChange={e => setTarget(e.target.value)} required>
            {enabled.length === 0 && <option value="">无可用成员</option>}
            {enabled.map(m => <option key={m.id} value={m.id}>
              {m.name}{m.cli_config.is_orchestrator ? ' (总控)' : ''} · {m.model}
            </option>)}
          </select></label>
        </div>

        <label>任务内容<textarea rows={5} value={body} onChange={e => setBody(e.target.value)} required autoFocus /></label>

        <div className="line">
          <select className="flow-pill-select" aria-label="流转节奏" value={flowMode} onChange={e => setFlowMode(e.target.value as FlowMode)}>
            <option value="step">单步确认</option>
            <option value="auto">自动流转</option>
            <option value="auto_commit">自动+提交</option>
          </select>
          <label className="check">
            <input type="checkbox" checked={planSteps} onChange={e => setPlanSteps(e.target.checked)} />
            <span>先拆解步骤</span>
          </label>
        </div>

        <details>
          <summary>高级选项</summary>
          <div className="stack">
            <label>任务标题<input value={title} onChange={e => setTitle(e.target.value)} /></label>
            <label>文件范围（每行一个）<textarea rows={2} value={scope} onChange={e => setScope(e.target.value)} /></label>
          </div>
        </details>

        <ErrorBox error={action.error} />
        <div className="form-actions">
          <button type="button" className="btn ghost" onClick={onClose}>取消</button>
          <button className="btn primary" disabled={action.busy || !body.trim() || !target}>
            {action.busy ? '下发中…' : '发送并执行'}
          </button>
        </div>
      </fieldset>
    </form>
  </Dialog>
}

function Projects({ projects, snapshot, epoch, refresh }: {
  projects: ReturnType<typeof useList<ProjectSummary>>; snapshot: State; epoch: number; refresh: Refresh
}) {
  const [selected, select] = useState('P-inbox')
  const [showArchived, setShowArchived] = useState(false)
  const [search, setSearch] = useState('')
  const [view, setView] = useState<TaskView>('all')
  const [expanded, setExpanded] = useState<Record<string, boolean>>({})
  const [newProject, setNewProject] = useState(false)
  const [settings, setSettings] = useState<ProjectSummary>()
  const [createTask, setCreateTask] = useState(false)

  const enabledMembers = useMemo(() => snapshot.members.filter(m => m.enabled), [snapshot.members])
  const defaultMember = useMemo(() =>
    enabledMembers.find(m => m.cli_config.is_orchestrator)?.id ?? enabledMembers[0]?.id ?? '', [enabledMembers])
  const [quickBody, setQuickBody] = useState('')
  const [quickTarget, setQuickTarget] = useState('')
  const [quickMode, setQuickMode] = useState<FlowMode>('step')
  const [quickPlan, setQuickPlan] = useState(false)
  const quickSend = useAction()

  const project = useGet<ProjectSummary>(selected ? `/projects/${segment(selected)}` : '', epoch)
  const tasks = useList<TaskRow | Draft>(query('/tasks', { project_id: selected, view, q: search.trim() }), epoch)

  const projectList = projects.data ?? []
  const active = useMemo(() =>
    projectList.filter(p => !p.archived).sort((a, b) => Number(b.is_inbox) - Number(a.is_inbox)),
    [projectList])
  const archived = useMemo(() => projectList.filter(p => p.archived), [projectList])
  const memberNames = useMemo(() => new Map(snapshot.members.map(m => [m.id, m.name])), [snapshot.members])
  const projectNames = useMemo(() => new Map(projectList.map(p => [p.id, p.name])), [projectList])

  const childrenByParent = useMemo(() => {
    const map = new Map<string, TaskRow[]>()
    for (const t of snapshot.tasks) {
      if (!t.parent_task_id) continue
      const list = map.get(t.parent_task_id) ?? []
      list.push(t)
      map.set(t.parent_task_id, list)
    }
    return map
  }, [snapshot.tasks])

  const rows = useMemo(() => {
    const list = tasks.data ?? []
    const visibleIds = new Set(list.filter((item): item is TaskRow => !('draft_id' in item)).map(t => t.task_id))
    return list.filter(item => {
      if ('draft_id' in item) return true
      return !item.parent_task_id || !visibleIds.has(item.parent_task_id)
    })
  }, [tasks.data])

  const totalTasks = useMemo(() => projectList.reduce((sum, p) => sum + p.task_count, 0), [projectList])
  const targetMember = quickTarget || defaultMember
  const targetProject = selected || 'P-inbox'
  const canStart = !(selected && project.data?.archived)

  function projectItem(item: ProjectSummary) {
    return <button type="button" className={selected === item.id ? 'project-option on' : 'project-option'}
      key={item.id} onClick={() => select(item.id)}>
      <span>{item.name}</span>
      <small>{item.task_count}</small>
    </button>
  }

  return <main className="launch-page">
    <aside className="project-sidebar">
      <div className="section-head" style={{ marginBottom: 10 }}>
        <h2>项目</h2>
        <button type="button" className="btn sm" onClick={() => setNewProject(true)}>＋ 新建</button>
      </div>
      <ReadStatus {...projects} error={undefined} />
      {active.map(projectItem)}
      {archived.length > 0 && <>
        <div className="pop-sep" />
        <button type="button" className="project-option" aria-expanded={showArchived} onClick={() => setShowArchived(!showArchived)}>
          <span className="muted">{showArchived ? '▾' : '▸'} 已归档</span>
          <small>{archived.length}</small>
        </button>
        {showArchived && archived.map(projectItem)}
      </>}
      <div className="pop-sep" />
      <button type="button" className={!selected ? 'project-option on' : 'project-option'} onClick={() => select('')}>
        <span>全部任务</span>
        <small>{totalTasks}</small>
      </button>
    </aside>

    <section className="project-main">
      <ReadStatus {...project} />
      <div className="proj-head">
        <div className="proj-head-top">
          <h1>{project.data?.name ?? (selected ? selected : '全部任务')}</h1>
          {project.data?.archived && <Badge state="archived" />}
          {project.data?.is_inbox && <span className="pill gray">收件箱</span>}
          {!selected && <span className="pill run">未结束 · {snapshot.counts.pending ?? 0}</span>}
          {project.data?.binding && <code className="proj-dir" title={project.data.binding.canonical_workdir}>{project.data.binding.canonical_workdir}</code>}
          <div className="spacer" />
          {project.data && <button type="button" className="btn sm" onClick={() => setSettings(project.data)}>项目设置</button>}
          <button type="button" className="btn sm primary" disabled={!canStart}
            onClick={() => setCreateTask(true)}>＋ 新建任务</button>
        </div>
        {project.data?.goal && <div className="proj-goal" title={project.data.goal}>{project.data.goal}</div>}
      </div>

      {canStart && <form className="quick-chat" onSubmit={event => {
        event.preventDefault()
        if (!quickBody.trim() || !targetMember) return
        void quickSend.run(async () => {
          const res = await api<ChatDispatchResult>(`/projects/${segment(targetProject)}/chat`, 'POST', {
            body: quickBody.trim(),
            target_member_id: targetMember,
            flow_mode: quickMode,
            plan_steps: quickPlan,
          })
          setQuickBody('')
          refresh()
          openTask(targetProject, res.task_id)
        })
      }}>
        <div className="quick-chat-box">
          <textarea rows={2} aria-label="输入任务指令" value={quickBody} onChange={e => setQuickBody(e.target.value)}
            onKeyDown={e => {
              if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault()
                if (quickBody.trim() && targetMember && !quickSend.busy) e.currentTarget.form?.requestSubmit()
              }
            }} />
          <div className="quick-chat-bar">
            <select aria-label="发给成员" value={targetMember} onChange={e => setQuickTarget(e.target.value)}>
              {enabledMembers.length === 0 && <option value="">请先添加成员</option>}
              {enabledMembers.map(m => <option key={m.id} value={m.id}>
                {m.name}{m.cli_config.is_orchestrator ? ' (总控)' : ''}
              </option>)}
            </select>
            <select aria-label="流转节奏" value={quickMode} onChange={e => setQuickMode(e.target.value as FlowMode)}>
              <option value="step">单步确认</option>
              <option value="auto">自动流转</option>
              <option value="auto_commit">自动+提交</option>
            </select>
            <label className="check">
              <input type="checkbox" checked={quickPlan} onChange={e => setQuickPlan(e.target.checked)} />
              <span>拆解步骤</span>
            </label>
            <div className="spacer" />
            <button className="btn sm primary" disabled={quickSend.busy || !quickBody.trim() || !targetMember}>
              {quickSend.busy ? '下发中…' : '发送并执行'}
            </button>
          </div>
        </div>
        <ErrorBox error={quickSend.error} />
      </form>}

      <div className="proj-toolbar">
        <nav className="seg-tabs" aria-label="筛选任务">
          {views.map(([id, name]) => <button type="button" key={id} className={view === id ? 'on' : ''} onClick={() => setView(id)}>{name}</button>)}
        </nav>
        <input className="table-search" aria-label="搜索任务" placeholder="搜索任务…" value={search} onChange={event => setSearch(event.target.value)} />
        <span className="c-meta">共 {rows.length} 项</span>
      </div>

      <div className="proj-scroll">
        <ReadStatus {...tasks} />
        {!tasks.loading && rows.length === 0 && <div className="empty-card">
          <span>暂无任务</span>
        </div>}
        {rows.length > 0 && <table className="ptable">
          <thead>
            <tr>
              <th>任务</th>
              <th>所属项目</th>
              <th>执行成员</th>
              <th>状态</th>
              <th>步骤</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            {rows.map(item => {
              const draft = 'draft_id' in item
              const key = draft ? item.draft_id : item.task_id
              const title = draft ? item.draft_json.title || '未命名草稿' : item.title
              const children = draft ? [] : (childrenByParent.get(item.task_id) ?? [])
              const doneChildren = children.filter(c => c.business_state === 'accepted').length
              const isExpanded = Boolean(expanded[key])
              const ownerId = draft ? item.draft_json.owner_member_id : item.owner_member_id
              const owner = ownerId ? (memberNames.get(ownerId) ?? ownerId) : '未分配'
              return <Fragment key={key}>
                <tr className="pt-row">
                  <td>
                    <div className="pt-title-cell">
                      {children.length > 0 ? <button type="button" className="pt-exp" aria-expanded={isExpanded}
                        title={isExpanded ? '收起步骤' : `展开 ${children.length} 个步骤`}
                        onClick={() => setExpanded(prev => ({ ...prev, [key]: !prev[key] }))}>{isExpanded ? '▾' : '▸'}</button>
                        : <span className="pt-exp" aria-hidden="true" />}
                      <a className="pt-link" href={workbench(item.project_id, item.task_id, draft ? item.draft_id : '')}>{title}</a>
                      <span className="pt-id mono">{draft ? item.draft_id : item.task_id}</span>
                    </div>
                  </td>
                  <td>{projectNames.get(item.project_id) || item.project_id}</td>
                  <td>{owner}</td>
                  <td><Badge state={draft ? item.status : item.business_state} /></td>
                  <td className="mono">{children.length > 0 ? `${doneChildren}/${children.length}` : '—'}</td>
                  <td><MoveProject item={item} projects={projectList} onMoved={refresh} compact /></td>
                </tr>
                {isExpanded && children.length > 0 && <tr className="pt-subrow">
                  <td colSpan={6}>
                    <div className="pt-sublist">
                      {children.map(child => <a key={child.task_id} className="pt-subitem" href={workbench(child.project_id, child.task_id)}>
                        <Badge state={child.business_state} />
                        <strong>{child.title}</strong>
                        <span className="pt-id mono">{child.task_id}</span>
                        <span className="spacer" />
                        <span className="muted">{child.owner_member_id ? (memberNames.get(child.owner_member_id) ?? child.owner_member_id) : '未分配'}</span>
                      </a>)}
                    </div>
                  </td>
                </tr>}
              </Fragment>
            })}
          </tbody>
        </table>}
      </div>
    </section>

    {newProject && <NewProject refresh={refresh} onClose={() => setNewProject(false)}
      onCreated={id => { setNewProject(false); select(id) }} />}
    {settings && <ProjectSettings project={settings} epoch={epoch} refresh={refresh} onClose={() => setSettings(undefined)} />}
    {createTask && <QuickStartDialog projects={active} initialProject={targetProject} members={snapshot.members}
      onClose={() => setCreateTask(false)}
      onStarted={(pid, tid) => { setCreateTask(false); refresh(); openTask(pid, tid) }} />}
  </main>
}

export default function Launcher({ projects, snapshot, epoch, refresh, pendingButton, topRight, banner }: {
  projects: ReturnType<typeof useList<ProjectSummary>>; snapshot: State; epoch: number; refresh: Refresh
  pendingButton: ReactNode; topRight: ReactNode; banner: ReactNode
}) {
  const [tab, setTab] = useState<'projects' | 'members'>('projects')
  return <>
    <header className="topbar">
      <a href="#/" className="logo"><img src="./logo.svg" alt="星河" />星河</a>
      <nav className="launcher-tabs" aria-label="全局管理">
        <button type="button" className={tab === 'projects' ? 'on' : ''} aria-current={tab === 'projects' ? 'page' : undefined} onClick={() => setTab('projects')}>项目</button>
        <button type="button" className={tab === 'members' ? 'on' : ''} aria-current={tab === 'members' ? 'page' : undefined} onClick={() => setTab('members')}>成员与额度</button>
      </nav>
      <div className="spacer" />
      {pendingButton}
      {topRight}
    </header>
    {banner}
    {tab === 'projects'
      ? <Projects projects={projects} snapshot={snapshot} epoch={epoch} refresh={refresh} />
      : <Management epoch={epoch} refresh={refresh} harnesses={snapshot.harnesses ?? []} />}
  </>
}
