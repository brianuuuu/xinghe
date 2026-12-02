import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { api, APIError, expireSession, login, logout, onSessionExpired } from './lib/api'
import { connectEvents, type Connection } from './lib/events'
import { errorText, useAction, useList } from './lib/hooks'
import { savedTheme, setTheme, type Theme } from './lib/theme'
import { readRoute, workbench } from './lib/router'
import type { ProjectSummary, Session, State } from './lib/types'
import { ErrorBox } from './components/common'
import { Jobs, knownExports, rememberExports } from './components/Jobs'
import { DecisionDrawer } from './components/Decisions'
import Launcher from './pages/Launcher'
import Workbench from './pages/Workbench'
import './styles/theme.css'
import './styles/workspace.css'

function Login({ loadError, onLogin }: { loadError: string; onLogin: (session: Session) => void }) {
  const action = useAction()
  return <form className="login" onSubmit={event => {
    event.preventDefault()
    const input = event.currentTarget.elements.namedItem('credential') as HTMLInputElement
    const credential = input.value.trim()
    input.value = ''
    void action.run(async () => onLogin(await login(credential)))
  }}>
    <h1>管理员登录</h1>
    <label>本机一次性凭据<input name="credential" type="password" autoComplete="off" required /></label>
    <ErrorBox error={action.error || loadError} />
    <button className="primary" disabled={action.busy}>{action.busy ? '登录中…' : '登录'}</button>
  </form>
}

function Topbar({ picker, page, workspace, children }: {
  picker: ReactNode; page?: 'launcher' | 'workbench'; workspace?: string; children?: ReactNode
}) {
  return <header className="topbar">
    <a href="#/" className="brand"><img src="./logo.svg" alt="" /><strong>星河</strong></a>
    {page && <nav aria-label="工作区" className="top-nav">
      <a href="#/" aria-current={page === 'launcher' ? 'page' : undefined}>大厅</a>
      <a href={workspace} aria-current={page === 'workbench' ? 'page' : undefined}>工作台</a>
    </nav>}
    <span className="spacer" />{picker}{children}
  </header>
}

function SignedIn({ picker, onLogout }: { picker: ReactNode; onLogout: () => void }) {
  const [route, setRoute] = useState(readRoute)
  const [workspace, setWorkspace] = useState(() => route.page === 'workbench' ? window.location.hash : workbench('P-inbox'))
  const [snapshot, setSnapshot] = useState<State>()
  const [epoch, setEpoch] = useState(0)
  const [connection, setConnection] = useState<Connection>('connecting')
  const [error, setError] = useState('')
  const latestRead = useRef(0)
  const [jobs, setJobs] = useState(false)
  const [decisions, setDecisions] = useState(false)
  const [exports, setExports] = useState(knownExports)
  const action = useAction()
  const [request, setRequest] = useState(0)
  const refresh = useCallback(() => setRequest(n => n + 1), [])
  const projects = useList<ProjectSummary>(snapshot ? '/projects' : '', epoch)

  useEffect(() => {
    const update = () => {
      const next = readRoute()
      setRoute(next)
      if (next.page === 'workbench') setWorkspace(window.location.hash)
    }
    if (!window.location.hash) window.history.replaceState(null, '', '#/')
    window.addEventListener('hashchange', update)
    return () => window.removeEventListener('hashchange', update)
  }, [])

  const loadState = useCallback(async (signal: AbortSignal) => {
    const read = ++latestRead.current
    const state = await api<State>('/state?limit=200', 'GET', undefined, signal)
    if (!signal.aborted && read === latestRead.current) {
      setSnapshot(previous => previous && previous.service_generation === state.service_generation
        && previous.read_at_seq > state.read_at_seq ? previous : state)
      setEpoch(n => n + 1)
      setError('')
    }
    return state
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    let timer: ReturnType<typeof setTimeout> | undefined
    void connectEvents({
      signal: controller.signal,
      onReset: async signal => {
        if (timer) clearTimeout(timer)
        timer = undefined
        return loadState(signal)
      },
      onEvent: () => {
        if (timer) return
        timer = setTimeout(() => { timer = undefined; refresh() }, 150)
      },
      onUnauthorized: expireSession,
      onConnection: setConnection,
      onError: error => setError(errorText(error)),
    })
    return () => {
      controller.abort()
      if (timer) clearTimeout(timer)
    }
  }, [loadState, refresh])

  useEffect(() => {
    if (!request) return
    const controller = new AbortController()
    void loadState(controller.signal).catch(error => {
      if (!controller.signal.aborted) {
        setEpoch(n => n + 1)
        setError(errorText(error))
      }
    })
    return () => controller.abort()
  }, [request, loadState])

  const readError = error || action.error
  return <>
    <Topbar picker={picker} page={route.page} workspace={workspace}>
      <span className="connection" data-connection={connection} role="status">
        {connection === 'connected' ? '实时连接' : connection === 'connecting' ? '连接中' : '正在重连'}
      </span>
      <button className="line" onClick={() => setDecisions(true)}>待决策 <span className="count">{snapshot?.counts.pending_decisions ?? 0}</span></button>
      <button onClick={() => setJobs(true)}>备份 / 导出</button>
      <button disabled={action.busy} onClick={() => void action.run(async () => { await logout(); onLogout() })}>登出</button>
    </Topbar>
    <ErrorBox error={readError} retry={error ? refresh : undefined} />
    <ErrorBox error={projects.error} retry={projects.retry} />
    {snapshot && (route.page === 'workbench'
      ? <Workbench key={route.project || 'P-inbox'} route={route} projects={projects} epoch={epoch} refresh={refresh} policy={snapshot.assistant_policy} />
      : <Launcher projects={projects} epoch={epoch} refresh={refresh} pending={snapshot.counts.pending ?? 0} />)}
    {decisions && <DecisionDrawer epoch={epoch} refresh={refresh} close={() => setDecisions(false)} />}
    {jobs && <Jobs project={route.project} projects={projects.data ?? snapshot?.projects ?? []} epoch={epoch} exports={exports}
      addExport={id => {
        const ids = [id, ...exports.filter(value => value !== id)]
        rememberExports(ids)
        setExports(ids)
      }} onClose={() => setJobs(false)} />}
  </>
}

export default function App() {
  const [session, setSession] = useState<Session | null>()
  const [loadError, setLoadError] = useState('')
  const [theme, chooseTheme] = useState(savedTheme)
  useEffect(() => { setTheme(theme) }, [theme])
  useEffect(() => {
    const controller = new AbortController()
    const unsubscribe = onSessionExpired(() => {
      setLoadError('会话已失效，请重新登录。')
      setSession(null)
    })
    void api<Session>('/auth/session', 'GET', undefined, controller.signal).then(
      result => { if (!controller.signal.aborted) setSession(result) },
      error => {
        if (controller.signal.aborted) return
        setLoadError(error instanceof APIError && error.status === 401 ? '' : errorText(error))
        setSession(null)
      },
    )
    return () => { controller.abort(); unsubscribe() }
  }, [])

  const picker = <select aria-label="主题" value={theme} onChange={event => chooseTheme(event.target.value as Theme)}>
    <option value="system">跟随系统</option><option value="light">浅色</option><option value="dark">深色</option>
  </select>
  return <div className="shell">{session ? <SignedIn picker={picker} onLogout={() => { setLoadError(''); setSession(null) }} /> : <>
    <Topbar picker={picker} />
    {session === null ? <Login loadError={loadError} onLogin={setSession} /> : <p className="login" role="status">正在检查会话…</p>}
  </>}</div>
}
