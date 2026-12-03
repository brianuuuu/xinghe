import { useId, useState } from 'react'
import { api, segment } from '../lib/api'
import { baseline } from '../lib/composer'
import { laneName, layoutDAG } from '../lib/dag'
import { useGet, type Refresh } from '../lib/hooks'
import { openTask, workbench } from '../lib/router'
import type { Published, TaskChild, TaskChildrenGraph, TaskDetail } from '../lib/types'
import { assignmentFields, OptionalAssignment } from './Assignment'
import { Badge, Dialog, Field, Form, lines, ReadStatus, Refs, value } from './common'

export type FlowAction = 'child' | 'decompose' | 'summarize'
const titles: Record<FlowAction, string> = { child: '新增子任务', decompose: '拆解任务', summarize: '汇总提交' }

function Graph({ graph }: { graph: TaskChildrenGraph }) {
  const marker = useId()
  const layout = layoutDAG(graph)
  const percent = (width: number) => `${width / layout.width * 100}%`
  return <div className="dag-viewport" tabIndex={0} aria-label="子任务泳道图">
    <div className="dag" style={{ minWidth: Math.max(layout.width * 0.88, layout.lanes.length * 160), maxWidth: layout.width, height: layout.height }}>
      {layout.lanes.map((lane, index) => <div className="dag-lane" key={lane} title={lane}
        style={{ left: percent(layout.inset + layout.columnWidth * index), width: percent(layout.columnWidth) }}>{lane}</div>)}
      <svg aria-hidden="true" width="100%" height="100%" preserveAspectRatio="none" viewBox={`0 0 ${layout.width} ${layout.height}`}>
        <defs>{['waiting', 'ready'].map(state => <marker key={state} id={marker + state} markerWidth="7" markerHeight="7"
          refX="6" refY="3.5" orient="auto" markerUnits="userSpaceOnUse">
          <path d="M 0 0 L 7 3.5 L 0 7 Z" className="dag-arrow" data-ready={state === 'ready'} />
        </marker>)}</defs>
        {layout.paths.map(edge => <path className="dag-edge" data-ready={edge.ready} key={edge.from + ':' + edge.to}
          markerEnd={`url(#${marker}${edge.ready ? 'ready' : 'waiting'})`} d={edge.d} />)}
      </svg>
      {layout.nodes.map(({ child, x, y }) => <a className="dag-node" key={child.task_id}
        style={{ left: percent(x), top: y, width: percent(layout.cardWidth), height: layout.cardHeight }}
        href={workbench(child.project_id, child.task_id)} title={child.title}>
        <span className="cid mono">{child.task_id}</span>
        <strong>{child.title}</strong>
        <div className="line"><Badge state={child.business_state} /></div>
      </a>)}
    </div>
  </div>
}

function SpecFields({ id = '', required }: { id?: string; required: boolean }) {
  return <>
    <div className="field-row">
      <Field name={id + 'title'} required={required}>标题</Field>
      <Field name={id + 'lane'} placeholder="默认">泳道</Field>
    </div>
    <Field name={id + 'goal'} required={required} multi>目标</Field>
    <Field name={id + 'criteria'} required={required} multi>验收标准（每行一条）</Field>
  </>
}

function specFields(fields: FormData, id = '') {
  const lane = value(fields, id + 'lane').trim()
  return {
    title: value(fields, id + 'title'), goal: value(fields, id + 'goal'),
    acceptance_criteria: lines(value(fields, id + 'criteria')), kind: 'execution', ...(lane ? { presentation: { lane } } : {}),
  }
}

function ChildDialog({ task, graph, epoch, close, refresh }: {
  task: TaskDetail; graph: TaskChildrenGraph; epoch: number; close: () => void; refresh: Refresh
}) {
  const [mode, setMode] = useState('draft')
  return <Dialog title={titles.child} onClose={close} wide>
    <Form submit={mode === 'draft' ? '保存子任务草稿' : '发布子任务'} action={async fields => {
      const assign = mode === 'publish' && fields.has('assign')
      const result = await api<Published | { draft_id: string }>(`/tasks/${segment(task.task_id)}/children`, 'POST', {
        ...baseline(task), mode, spec: { ...specFields(fields), depends_on: fields.getAll('depends') },
        assign, assignment: assign ? assignmentFields(fields) : undefined,
      })
      refresh()
      close()
      if ('draft_id' in result) openTask(task.project_id, '', result.draft_id)
      else openTask(task.project_id, result.task_id)
    }}>
      <label>保存方式<select value={mode} onChange={event => setMode(event.target.value)}>
        <option value="draft">草稿</option><option value="publish">直接发布</option>
      </select></label>
      <SpecFields required={mode === 'publish'} />
      {graph.tasks.length > 0 && <label>前置子任务<select name="depends" multiple>
        {graph.tasks.map(child => <option key={child.task_id} value={child.task_id}>{child.title}</option>)}
      </select></label>}
      {mode === 'publish' && <OptionalAssignment epoch={epoch} />}
    </Form>
  </Dialog>
}

function DecomposeDialog({ task, graph, assistant, close, refresh }: {
  task: TaskDetail; graph: TaskChildrenGraph; assistant: boolean; close: () => void; refresh: Refresh
}) {
  const [mode, setMode] = useState('manual')
  const [ids, setIds] = useState([1])
  const [next, setNext] = useState(2)
  const [result, setResult] = useState<{ drafts?: { draft_id: string }[]; decision_id?: string }>()
  return <Dialog title={titles.decompose} onClose={close} drawer>
    {result ? <div className="stack">
      {result.drafts?.map((draft, index) => <a className="item" key={draft.draft_id} href={workbench(task.project_id, '', draft.draft_id)} onClick={close}>
        编辑子草稿 {index + 1} <code className="muted">{draft.draft_id}</code>
      </a>)}
      {result.decision_id && <a className="item" href={workbench(task.project_id, task.task_id, '', result.decision_id)} onClick={close}>
        查看拆解提案 <code className="muted">{result.decision_id}</code>
      </a>}
    </div> : <Form submit={mode === 'manual' ? '保存子草稿' : '生成 L1 提案'} action={async fields => {
      setResult(await api(`/tasks/${segment(task.task_id)}/decompose`, 'POST', {
        ...baseline(task), mode,
        ...(mode === 'assistant' ? { intent: value(fields, 'intent').trim() } : {
          children: ids.map(id => ({
            local_key: String(id), spec: specFields(fields, id + '-'),
            depends_on: fields.getAll(id + '-tasks'), depends_on_keys: fields.getAll(id + '-drafts'),
          })),
        }),
      }))
      refresh()
    }}>
      <label>拆解方式<select value={mode} onChange={event => setMode(event.target.value)}>
        <option value="manual">手动批量</option><option value="assistant" disabled={!assistant}>L1 助理提案</option>
      </select></label>
      {mode === 'assistant' ? <Field name="intent" multi required>拆解意图</Field> : <>
        {ids.map((id, index) => <fieldset className="drawer-sec" key={id}>
          <div className="section-head"><h3>子任务 {index + 1}</h3>
            <button type="button" className="btn sm ghost" disabled={ids.length <= 1} onClick={() => setIds(ids.filter(item => item !== id))}>移除</button></div>
          <SpecFields id={id + '-'} required />
          {graph.tasks.length > 0 && <label>前置子任务<select name={id + '-tasks'} multiple>
            {graph.tasks.map(child => <option key={child.task_id} value={child.task_id}>{child.title}</option>)}
          </select></label>}
          {ids.length > 1 && <label>批次内依赖<select name={id + '-drafts'} multiple>
            {ids.map((item, order) => item !== id && <option key={item} value={item}>子任务 {order + 1}</option>)}
          </select></label>}
        </fieldset>)}
        <div><button type="button" className="btn sm" onClick={() => { setIds([...ids, next]); setNext(next + 1) }}>＋ 子任务</button></div>
      </>}
    </Form>}
  </Dialog>
}

function SummarizeDialog({ task, children, close, refresh }: {
  task: TaskDetail; children: TaskChild[]; close: () => void; refresh: Refresh
}) {
  const [refs] = useState(() => children.filter(child => child.parent_task_id === task.task_id && child.business_state !== 'cancelled').flatMap(child => [
    { revision_id: child.revision_id }, ...(child.active_submission_id ? [{ submission_id: child.active_submission_id }] : []),
  ]))
  return <Dialog title={titles.summarize} onClose={close}>
    <Refs list={refs} />
    <Form submit="确认汇总" action={async fields => {
      await api(`/tasks/${segment(task.task_id)}/summarize`, 'POST', {
        ...baseline(task), summary: value(fields, 'summary'), aggregate_refs: refs,
      })
      refresh()
      close()
    }}><Field name="summary" multi>汇总说明</Field></Form>
  </Dialog>
}

export function FlowDialogs({ dialog, epoch, assistant, close, refresh }: {
  dialog?: { action: FlowAction; task: TaskDetail }; epoch: number; assistant: boolean; close: () => void; refresh: Refresh
}) {
  const request = useGet<TaskChildrenGraph>(dialog ? `/tasks/${segment(dialog.task.task_id)}/children` : '', epoch)
  if (!dialog || !request.data) return null
  if (dialog.action === 'child') return <ChildDialog task={dialog.task} graph={request.data} epoch={epoch} close={close} refresh={refresh} />
  if (dialog.action === 'decompose') return <DecomposeDialog task={dialog.task} graph={request.data} assistant={assistant} close={close} refresh={refresh} />
  return <SummarizeDialog task={dialog.task} children={request.data.tasks} close={close} refresh={refresh} />
}

export function TaskFlow({ task, epoch, archived, select }: {
  task: TaskDetail; epoch: number; archived: boolean
  select: (dialog?: { action: FlowAction; task: TaskDetail }) => void
}) {
  const [view, setView] = useState<'dag' | 'list'>('dag')
  const request = useGet<TaskChildrenGraph>(`/tasks/${segment(task.task_id)}/children`, epoch)
  const graph = request.data
  const writable = !archived && !['accepted', 'cancelled'].includes(task.business_state)

  return <div className="view">
    <div className="board-head">
      <div className="line">
        <span className="c-meta">子任务 {graph?.tasks.length ?? 0} · 依赖 {graph?.edges?.length ?? 0}</span>
        {graph && graph.tasks.length > 0 && <nav className="seg-tabs" aria-label="子任务视图">
          <button type="button" className={view === 'dag' ? 'on' : ''} onClick={() => setView('dag')}>泳道图</button>
          <button type="button" className={view === 'list' ? 'on' : ''} onClick={() => setView('list')}>列表</button>
        </nav>}
      </div>
      {writable && <div className="actions">
        <button type="button" className="btn sm" disabled={!graph} onClick={() => select({ action: 'child', task })}>＋ 新增子任务</button>
        <button type="button" className="btn sm" disabled={!graph} onClick={() => select({ action: 'decompose', task })}>拆解任务</button>
        {task.readiness.summarizable && <button type="button" className="btn sm primary" disabled={!graph} onClick={() => select({ action: 'summarize', task })}>汇总提交</button>}
      </div>}
    </div>
    <div className="board">
      <ReadStatus {...request} />
      {graph && graph.tasks.length === 0 && <div className="empty-card">
        <span>暂无子任务</span>
        {writable && <div className="actions">
          <button type="button" className="btn sm primary" onClick={() => select({ action: 'child', task })}>＋ 新增子任务</button>
          <button type="button" className="btn sm" onClick={() => select({ action: 'decompose', task })}>拆解任务</button>
        </div>}
      </div>}
      {graph && graph.tasks.length > 0 && (view === 'dag' ? <Graph graph={graph} /> : <div className="stack" style={{ maxWidth: 760 }}>
        {graph.tasks.map(child => <a className="item" key={child.task_id} href={workbench(child.project_id, child.task_id)}>
          <div className="line">
            <span className="muted mono">{child.task_id}</span>
            <strong>{child.title}</strong>
          </div>
          <div className="line">
            <span className="pill gray">{laneName(child)}</span>
            <Badge state={child.business_state} />
          </div>
        </a>)}
        {graph.edges && graph.edges.length > 0 && <div className="panel-card">
          <small className="muted">依赖关系</small>
          {graph.edges.map(edge => <small key={edge.from + edge.to}>
            {graph.tasks.find(child => child.task_id === edge.from)?.title ?? edge.from} → {graph.tasks.find(child => child.task_id === edge.to)?.title ?? edge.to}
          </small>)}
        </div>}
      </div>)}
    </div>
  </div>
}
