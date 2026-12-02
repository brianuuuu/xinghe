// @ts-expect-error Node's built-in modules are available without @types/node.
import { test } from 'node:test'
// @ts-expect-error Node's built-in modules are available without @types/node.
import assert from 'node:assert/strict'
import { layoutDAG } from './dag.ts'
import type { TaskChild, TaskChildrenGraph } from './types.ts'

function node(task_id: string, lane?: string, order?: number): TaskChild {
  return { task_id, title: task_id, project_id: 'P-1', business_state: 'published', revision_id: 'REV-' + task_id,
    current_revision: 1, spec_revision: 1, parent_task_id: 'T-1', kind: 'execution', depends_on: null,
    active_submission_id: '', presentation: lane ? { lane, order } : null }
}
test('lane positions and cross-lane paths are stable with non-overlapping node geometry', () => {
  const graph: TaskChildrenGraph = {
    tasks: [node('C', 'work', 3), node('B', 'review', 1), node('A', 'work', 1)],
    edges: [{ from: 'A', to: 'B' }, { from: 'A', to: 'C' }],
    readiness: { B: { assignable: true, summarizable: false, acceptable: false, reasons: [] } },
  }
  const layout = layoutDAG(graph)
  assert.deepEqual(layout, layoutDAG({ ...graph, tasks: [...graph.tasks].reverse(), edges: [...graph.edges!].reverse() }))
  assert.deepEqual(layout.lanes, ['review', 'work'])
  const a = layout.nodes.find(item => item.child.task_id === 'A')!
  const c = layout.nodes.find(item => item.child.task_id === 'C')!
  assert.equal(a.column, c.column)
  assert.equal(a.row, 0)
  assert.ok(a.y + layout.cardHeight < c.y)
  const cross = layout.paths[0]
  assert.equal(cross.start.x, a.x + layout.cardWidth)
  assert.equal(cross.end.x, layout.nodes.find(item => item.child.task_id === 'B')!.x)
  assert.equal(cross.ready, true)
  assert.match(cross.d, /^M [\d.]+ [\d.]+ H [\d.]+ V [\d.]+ H [\d.]+ V [\d.]+ H [\d.]+$/)
  assert.notEqual(layout.paths[0].d, layout.paths[1].d)
})
test('empty graphs and isolated nodes have no dependency paths', () => {
  const empty = layoutDAG({ tasks: [], edges: null, readiness: {} })
  assert.deepEqual(empty.nodes, [])
  assert.deepEqual(empty.paths, [])
  const isolated = layoutDAG({ tasks: [node('孤立')], edges: [], readiness: {} })
  assert.equal(isolated.nodes[0].lane, '默认')
  assert.equal(isolated.paths.length, 0)
})
