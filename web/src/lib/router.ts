export type Route = { page: 'launcher' | 'workbench'; project: string; task: string; draft: string; decision: string }

export function readRoute(): Route {
  const [path, search] = window.location.hash.slice(1).split('?', 2)
  const params = new URLSearchParams(search)
  return {
    page: path === '/workbench' ? 'workbench' : 'launcher',
    project: params.get('project') || '',
    task: params.get('task') || '',
    draft: params.get('draft') || '',
    decision: params.get('decision') || '',
  }
}
export function workbench(project: string, task = '', draft = '', decision = '') {
  const search = new URLSearchParams({ project })
  if (task) search.set('task', task)
  if (draft) search.set('draft', draft)
  if (decision) search.set('decision', decision)
  return `#/workbench?${search}`
}
export function openTask(project: string, task = '', draft = '') {
  window.location.hash = workbench(project, task, draft)
}
