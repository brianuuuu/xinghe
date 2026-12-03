import { Fragment, useMemo, useState, type ReactNode } from 'react'
import { query, segment } from '../lib/api'
import { useGet, useList, type Refresh } from '../lib/hooks'
import { openTask, workbench } from '../lib/router'
import type { Draft, ProjectSummary, State, TaskRow, TaskView } from '../lib/types'
import { Badge, Dialog, ReadStatus } from '../components/common'
import { Management } from '../components/Management'
import { MoveProject } from '../components/MoveProject'
import { NewProject, ProjectSettings } from '../components/ProjectSettings'
import { TaskEditor } from '../components/TaskEditor'

const views: [TaskView, string][] = [
  ['all', '全部'], ['pending', '待处理'], ['active', '进行中'], ['draft', '草稿'], ['done', '已完成'], ['cancelled', '已取消'],
]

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
  const [target, setTarget] = useState('P-inbox')

  const project = useGet<ProjectSummary>(selected ? `/projects/${segment(selected)}` : '', epoch)
  const tasks = useList<TaskRow | Draft>(query('/tasks', { project_id: selected, view, q: search.trim() }), epoch)

  const projectList = projects.data ?? []
  const active = useMemo(() =>
    projectList.filter(p => !p.archived).sort((a, b) => Number(b.is_inbox) - Number(a.is_inbox)),
    [projectList])
  const archived = useMemo(() => projectList.filter(p => p.archived), [projectList])
  const memberNames = useMemo(() => new Map(snapshot.members.map(m => [m.id, m.name])), [snapshot.members])
  const projectNames = useMemo(() => new Map(projectList.map(p => [p.id, p.name])), [projectList])

  const pendingByProject = useMemo(() => {
    const taskProject = new Map(snapshot.tasks.map(t => [t.task_id, t.project_id]))
    const counts = new Map<string, number>()
    for (const d of snapshot.decisions) {
      if (d.status !== 'pending_confirm') continue
      const pid = taskProject.get(d.task_id)
      if (pid) counts.set(pid, (counts.get(pid) ?? 0) + 1)
    }
    return counts
  }, [snapshot.decisions, snapshot.tasks])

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

  function projectItem(item: ProjectSummary) {
    const pendingCnt = pendingByProject.get(item.id) ?? 0
    return <button type="button" className={selected === item.id ? 'project-option on' : 'project-option'}
      key={item.id} onClick={() => select(item.id)}>
      <span>{item.name}</span>
      {pendingCnt > 0 && <span className="pill warn">{pendingCnt}</span>}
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
          <button type="button" className="btn sm primary" disabled={Boolean(selected && (!project.data || project.data.archived))}
            onClick={() => { setTarget(selected || 'P-inbox'); setCreateTask(true) }}>＋ 新建任务</button>
        </div>
        {project.data?.goal && <div className="proj-goal" title={project.data.goal}>{project.data.goal}</div>}
      </div>

      <div className="proj-toolbar">
        <nav className="seg-tabs" aria-label="筛选任务">
          {views.map(([id, name]) => <button type="button" key={id} className={view === id ? 'on' : ''} onClick={() => setView(id)}>{name}</button>)}
        </nav>
        <input className="table-search" aria-label="搜索当前任务列表" placeholder="搜索任务…" value={search} onChange={event => setSearch(event.target.value)} />
        <span className="c-meta">共 {rows.length} 项</span>
      </div>

      <div className="proj-scroll">
        <ReadStatus {...tasks} />
        {!tasks.loading && rows.length === 0 && <div className="empty-card">
          <span>暂无任务</span>
          {!(selected && project.data?.archived) && <button type="button" className="btn sm primary"
            onClick={() => { setTarget(selected || 'P-inbox'); setCreateTask(true) }}>＋ 新建任务</button>}
        </div>}
        {rows.length > 0 && <table className="ptable">
          <thead>
            <tr>
              <th>任务</th>
              <th>所属项目</th>
              <th>承办成员</th>
              <th>状态</th>
              <th>版本</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            {rows.map(item => {
              const draft = 'draft_id' in item
              const key = draft ? item.draft_id : item.task_id
              const title = draft ? item.draft_json.title || '未命名草稿' : item.title
              const children = draft ? [] : (childrenByParent.get(item.task_id) ?? [])
              const isExpanded = Boolean(expanded[key])
              const ownerId = draft ? item.draft_json.owner_member_id : item.owner_member_id
              const owner = ownerId ? (memberNames.get(ownerId) ?? ownerId) : '未分配'
              return <Fragment key={key}>
                <tr className="pt-row">
                  <td>
                    <div className="pt-title-cell">
                      {children.length > 0 ? <button type="button" className="pt-exp" aria-expanded={isExpanded}
                        title={isExpanded ? '收起子任务' : `展开 ${children.length} 个子任务`}
                        onClick={() => setExpanded(prev => ({ ...prev, [key]: !prev[key] }))}>{isExpanded ? '▾' : '▸'}</button>
                        : <span className="pt-exp" aria-hidden="true" />}
                      <a className="pt-link" href={workbench(item.project_id, item.task_id, draft ? item.draft_id : '')}>{title}</a>
                      <span className="pt-id mono">{draft ? item.draft_id : item.task_id}</span>
                      {children.length > 0 && <span className="count">{children.length}</span>}
                    </div>
                  </td>
                  <td>{projectNames.get(item.project_id) || item.project_id}</td>
                  <td>{owner}</td>
                  <td><Badge state={draft ? item.status : item.business_state} /></td>
                  <td className="mono">v{draft ? item.version : item.spec_revision}</td>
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
    {createTask && <Dialog title="新建任务" onClose={() => setCreateTask(false)} wide>
      <label>所属项目<select value={target} onChange={event => setTarget(event.target.value)}>
        {active.map(p => <option key={p.id} value={p.id}>{p.name}</option>)}
      </select></label>
      <TaskEditor key={target} project={target} epoch={epoch} refresh={refresh}
        onSaved={id => { setCreateTask(false); openTask(target, '', id) }}
        onPublish={id => { setCreateTask(false); openTask(target, id) }} />
    </Dialog>}
  </main>
}

export default function Launcher({ projects, snapshot, epoch, refresh, pendingButton, topRight, banner }: {
  projects: ReturnType<typeof useList<ProjectSummary>>; snapshot: State; epoch: number; refresh: Refresh
  pendingButton: ReactNode; topRight: ReactNode; banner: ReactNode
}) {
  const [tab, setTab] = useState<'projects' | 'members' | 'roles'>('projects')
  return <>
    <header className="topbar">
      <a href="#/" className="logo"><img src="./logo.svg" alt="星河" />星河</a>
      <nav className="launcher-tabs" aria-label="全局管理">
        <button type="button" className={tab === 'projects' ? 'on' : ''} aria-current={tab === 'projects' ? 'page' : undefined} onClick={() => setTab('projects')}>项目</button>
        <button type="button" className={tab === 'members' ? 'on' : ''} aria-current={tab === 'members' ? 'page' : undefined} onClick={() => setTab('members')}>成员与额度</button>
        <button type="button" className={tab === 'roles' ? 'on' : ''} aria-current={tab === 'roles' ? 'page' : undefined} onClick={() => setTab('roles')}>角色与任命</button>
      </nav>
      <div className="spacer" />
      {pendingButton}
      {topRight}
    </header>
    {banner}
    {tab === 'projects'
      ? <Projects projects={projects} snapshot={snapshot} epoch={epoch} refresh={refresh} />
      : <Management key={tab} mode={tab} epoch={epoch} refresh={refresh} policy={snapshot.assistant_policy} harnesses={snapshot.harnesses ?? []} />}
  </>
}
