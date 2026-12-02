import { useState } from 'react'
import { query, segment } from '../lib/api'
import { useGet, useList, type Refresh } from '../lib/hooks'
import { openTask, workbench } from '../lib/router'
import type { Draft, ProjectSummary, TaskRow, TaskView } from '../lib/types'
import { Badge, Dialog, ReadStatus } from '../components/common'
import { Management } from '../components/Management'
import { MoveProject } from '../components/MoveProject'
import { NewProject, ProjectSettings } from '../components/ProjectSettings'
import { TaskEditor } from '../components/TaskEditor'

const views: [TaskView, string][] = [
  ['all', '全部'], ['pending', '待处理'], ['active', '运行中'], ['draft', '草稿'], ['done', '已完成'], ['cancelled', '已取消'],
]
function Projects({ projects, epoch, refresh, pending }: {
  projects: ReturnType<typeof useList<ProjectSummary>>; epoch: number; refresh: Refresh; pending: number
}) {
  const [selected, select] = useState('')
  const [projectQuery, setProjectQuery] = useState('')
  const [showArchived, setShowArchived] = useState(false)
  const [search, setSearch] = useState('')
  const [view, setView] = useState<TaskView>('all')
  const [newProject, setNewProject] = useState(false)
  const [settings, setSettings] = useState<ProjectSummary>()
  const [createTask, setCreateTask] = useState(false)
  const [target, setTarget] = useState('P-inbox')
  const project = useGet<ProjectSummary>(selected ? `/projects/${segment(selected)}` : '', epoch)
  const tasks = useList<TaskRow | Draft>(query('/tasks', { project_id: selected, view, q: search.trim() }), epoch)
  const matches = projects.data?.filter(project => project.name.toLocaleLowerCase().includes(projectQuery.trim().toLocaleLowerCase())
    || project.id.toLocaleLowerCase().includes(projectQuery.trim().toLocaleLowerCase())) ?? []
  const archived = matches.filter(project => project.archived)
  const active = matches.filter(project => !project.archived).sort((a, b) => Number(b.is_inbox) - Number(a.is_inbox))
  function projectItem(project: ProjectSummary) {
    return <button className="project-item" key={project.id} aria-pressed={selected === project.id} onClick={() => select(project.id)}>
      <span className="project-symbol" aria-hidden="true">{project.is_inbox ? '⌂' : '◇'}</span>
      <span><strong>{project.name}</strong><small>{project.binding ? '已绑定目录' : '未绑定目录'}</small></span>
      <span className="count">{project.task_count}</span>
    </button>
  }
  return <main className="launcher">
    <aside className="sidebar projects">
      <div className="section-head"><h2>项目</h2><button onClick={() => setNewProject(true)}>＋ 新建</button></div>
      <input className="search" aria-label="搜索项目" placeholder="搜索项目" value={projectQuery} onChange={event => setProjectQuery(event.target.value)} />
      <ReadStatus {...projects} error={undefined} />
      <button className="project-item" aria-pressed={!selected} onClick={() => select('')}>
        <span className="project-symbol" aria-hidden="true">▤</span><strong>全部任务</strong>
      </button>
      <div className="stack">{active.map(projectItem)}</div>
      <button className="archive-toggle" aria-expanded={showArchived} onClick={() => setShowArchived(!showArchived)}>
        {showArchived ? '▾' : '▸'} 归档项目 · {archived.length}
      </button>
      {showArchived && <div className="stack">{archived.map(projectItem)}</div>}
    </aside>
    <section className="content-pane launcher-content">
      <ReadStatus {...project} />
      <div className="project-heading">
        <div className="section-head">
          <div className="line"><h1>{project.data?.name ?? (selected ? '项目' : '全部任务')}</h1>
            {project.data?.archived && <Badge state="archived" />}
            {!selected && <small className="count">未结束 {pending}</small>}
          </div>
          <div className="actions">
            {project.data && <button onClick={() => setSettings(project.data)}>项目设置</button>}
            <button className="primary" disabled={Boolean(selected && (!project.data || project.data.archived))}
              onClick={() => { setTarget(selected || 'P-inbox'); setCreateTask(true) }}>＋ 新建任务</button>
          </div>
        </div>
        {project.data?.goal && <p className="muted">{project.data.goal}</p>}
        {project.data?.binding && <code className="muted">{project.data.binding.canonical_workdir}</code>}
      </div>
      <div className="list-toolbar">
        <nav className="tabs" aria-label="筛选任务">{views.map(([id, name]) =>
          <button key={id} aria-pressed={view === id} onClick={() => setView(id)}>{name}</button>)}</nav>
        <input className="search" aria-label="搜索任务" placeholder="搜索任务" value={search} onChange={event => setSearch(event.target.value)} />
      </div>
      <ReadStatus {...tasks} />
      {tasks.data?.length === 0 && <p className="empty">暂无任务</p>}
      {Boolean(tasks.data?.length) && <div className="task-table">
        <div className="task-row table-head"><span>任务</span><span>项目</span><span>状态</span><span>版本</span><span>操作</span></div>
        {tasks.data?.map(item => {
          const draft = 'draft_id' in item
          const title = draft ? item.draft_json.title || '未命名草稿' : item.title
          return <div key={draft ? item.draft_id : item.task_id} className="task-row">
            <a href={workbench(item.project_id, item.task_id, draft ? item.draft_id : '')}><strong>{title}</strong></a>
            <span>{projects.data?.find(project => project.id === item.project_id)?.name || item.project_id}</span>
            <Badge state={draft ? item.status : item.business_state} />
            <small>v{draft ? item.version : item.spec_revision}</small>
            <div className="row-action"><MoveProject item={item} projects={projects.data ?? []} onMoved={refresh} /></div>
          </div>
        })}
      </div>}
    </section>
    {newProject && <NewProject refresh={refresh} onClose={() => setNewProject(false)}
      onCreated={id => { setNewProject(false); select(id) }} />}
    {settings && <ProjectSettings project={settings} epoch={epoch} refresh={refresh} onClose={() => setSettings(undefined)} />}
    {createTask && <Dialog title="新建任务" onClose={() => setCreateTask(false)} drawer>
      <label>所属项目<select value={target} onChange={event => setTarget(event.target.value)}>
        {projects.data?.filter(project => !project.archived).map(project => <option key={project.id} value={project.id}>{project.name}</option>)}
      </select></label>
      <TaskEditor key={target} project={target} epoch={epoch} refresh={refresh}
        onSaved={id => { setCreateTask(false); openTask(target, '', id) }}
        onPublish={id => { setCreateTask(false); openTask(target, id) }} />
    </Dialog>}
  </main>
}

export default function Launcher(props: Parameters<typeof Projects>[0]) {
  const [tab, setTab] = useState<'projects' | 'members' | 'roles' | 'pools' | 'assistant'>('projects')
  return <>
    <nav className="launcher-tabs tabs" aria-label="大厅导航">
      <button aria-pressed={tab === 'projects'} onClick={() => setTab('projects')}>项目与任务</button>
      <button aria-pressed={tab === 'members'} onClick={() => setTab('members')}>共享成员</button>
      <button aria-pressed={tab === 'pools'} onClick={() => setTab('pools')}>共享额度池</button>
      <button aria-pressed={tab === 'assistant'} onClick={() => setTab('assistant')}>助理策略</button>
      <button aria-pressed={tab === 'roles'} onClick={() => setTab('roles')}>角色与任命</button>
    </nav>
    {tab === 'projects' ? <Projects {...props} /> : <Management key={tab} mode={tab} epoch={props.epoch} refresh={props.refresh} />}
  </>
}
