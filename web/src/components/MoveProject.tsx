import { useState } from 'react'
import { api, segment } from '../lib/api'
import { baseline } from '../lib/composer'
import type { Draft, Project, TaskDetail, TaskRow } from '../lib/types'
import { Dialog, Form, value } from './common'

type Movable = Draft | TaskRow | TaskDetail
function canMove(item: Movable) {
  if ('draft_id' in item) return item.status === 'editing' && !item.task_id && !item.draft_json.parent_task_id
  return !('task' in item ? item.task.parent_task_id : item.parent_task_id)
}

export function MoveProject({ item, projects, onMoved, compact = false }: {
  item: Movable; projects: Project[]; onMoved: (project: string) => void; compact?: boolean
}) {
  const [moving, setMoving] = useState<Movable>()
  const targets = projects.filter(project => !project.archived && project.id !== item.project_id)
  if (!canMove(item) || !targets.length) return null
  const draft = moving && 'draft_id' in moving
  return <>
    <button type="button" className={compact ? 'btn sm ghost' : 'btn sm'} onClick={() => setMoving(item)}>移动项目</button>
    {moving && <Dialog title="移动项目" onClose={() => setMoving(undefined)}>
      <strong>{draft ? moving.draft_json.title || '未命名草稿' : moving.title}</strong>
      <Form submit="确认移动" action={async fields => {
        const project_id = value(fields, 'project')
        await api(draft ? `/drafts/${segment(moving.draft_id)}` : `/tasks/${segment(moving.task_id)}`, 'PATCH', {
          project_id, ...(draft ? { expected_version: moving.version } : baseline(moving)),
        })
        setMoving(undefined)
        onMoved(project_id)
      }}>
        <label>目标项目<select required name="project" defaultValue="">
          <option value="">选择项目</option>
          {targets.map(project => <option key={project.id} value={project.id}>{project.name}</option>)}
        </select></label>
      </Form>
    </Dialog>}
  </>
}
