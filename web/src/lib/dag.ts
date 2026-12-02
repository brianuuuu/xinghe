import type { TaskChildrenGraph } from './types.ts'

const cardWidth = 152
const cardHeight = 74
const inset = 12
const heading = 44
const order = (presentation: Record<string, unknown> | null) => typeof presentation?.order === 'number' && Number.isFinite(presentation.order) ? presentation.order : 0
export const laneName = (child: TaskChildrenGraph['tasks'][number]) =>
  typeof child.presentation?.lane === 'string' && child.presentation.lane.trim() || '默认'
export function layoutDAG(graph: TaskChildrenGraph) {
  const children = [...graph.tasks].sort((a, b) =>
    order(a.presentation) - order(b.presentation) || a.task_id.localeCompare(b.task_id))
  const lanes = [...new Set(children.map(laneName))].sort((a, b) => a.localeCompare(b))
  const rows = new Map<string, number>()
  const edges = [...(graph.edges ?? [])].sort((a, b) => a.from.localeCompare(b.from) || a.to.localeCompare(b.to))
  const channel = Math.max(20, edges.length * 6 + 12)
  const columnWidth = cardWidth + channel * 2
  const rowHeight = cardHeight + channel
  const nodes = children.map(child => {
    const lane = laneName(child)
    const column = lanes.indexOf(lane)
    const row = rows.get(lane) ?? 0
    rows.set(lane, row + 1)
    return { child, lane, row, column, x: inset + column * columnWidth + channel, y: heading + row * rowHeight }
  })
  const byId = new Map(nodes.map(node => [node.child.task_id, node]))
  const paths = edges.flatMap((edge, index) => {
    const from = byId.get(edge.from)
    const to = byId.get(edge.to)
    if (!from || !to || from === to) return []
    const offset = (index + 1) * 6
    const outgoing = from.x + cardWidth + offset
    const incoming = to.x - offset
    const anchor = ((index + 1) / (edges.length + 1)) * (cardHeight - 12) + 6
    const y1 = from.y + anchor
    const y2 = to.y + anchor
    const track = from.y + cardHeight + offset
    return [{ ...edge, start: { x: from.x + cardWidth, y: y1 }, end: { x: to.x, y: y2 },
      d: `M ${from.x + cardWidth} ${y1} H ${outgoing} V ${track} H ${incoming} V ${y2} H ${to.x}`,
      ready: graph.readiness[edge.to]?.assignable ?? false }]
  })
  return { lanes, nodes, paths, cardWidth, cardHeight, columnWidth, inset,
    width: lanes.length * columnWidth + inset * 2,
    height: heading + Math.max(0, ...rows.values()) * rowHeight }
}
