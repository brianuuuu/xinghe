import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { api, APIError, expireSession, login, logout, onSessionExpired } from './lib/api'
import { connectEvents, type Connection } from './lib/events'
import { errorText, useAction, useList } from './lib/hooks'
import { nextTheme, savedTheme, setTheme, themeGlyph, themeLabel, type Theme } from './lib/theme'
import { readRoute } from './lib/router'
import type { HarnessSnapshot, ProjectSummary, Session, State } from './lib/types'
import { ErrorBox } from './components/common'
import { Jobs, knownExports, rememberExports } from './components/Jobs'
import { DecisionDrawer } from './components/Decisions'
import Launcher from './pages/Launcher'
import Workbench from './pages/Workbench'
import './styles/theme.css'
import './styles/workspace.css'

const stars: [number, number, number, 'dim' | 'bright' | 'twinkle' | 'slow'][] = [
  [96, 128, 1.2, 'dim'], [184, 72, 1.5, 'twinkle'], [260, 210, 1.1, 'dim'], [342, 118, 1.6, 'bright'],
  [456, 86, 1.1, 'dim'], [524, 198, 1.3, 'slow'], [642, 108, 1.4, 'dim'], [784, 68, 1.6, 'twinkle'],
  [918, 152, 1.2, 'dim'], [1048, 94, 1.7, 'bright'], [1174, 178, 1.2, 'slow'], [1316, 116, 1.5, 'dim'],
  [124, 344, 1.4, 'slow'], [218, 438, 1.1, 'dim'], [310, 316, 1.5, 'bright'], [152, 578, 1.3, 'dim'],
  [276, 684, 1.6, 'twinkle'], [412, 622, 1.1, 'dim'], [544, 738, 1.5, 'dim'], [696, 784, 1.2, 'slow'],
  [842, 718, 1.6, 'bright'], [968, 664, 1.2, 'dim'], [1114, 742, 1.5, 'twinkle'], [1268, 646, 1.3, 'dim'],
  [1352, 488, 1.5, 'bright'], [1238, 356, 1.1, 'dim'], [1142, 274, 1.4, 'slow'], [1368, 254, 1.2, 'dim'],
  [82, 746, 1.5, 'dim'], [468, 286, 1.0, 'dim'], [996, 392, 1.1, 'dim'], [1292, 796, 1.4, 'slow'],
]

function GalaxyBackdrop() {
  return <svg className="galaxy-svg" viewBox="0 0 1440 900" preserveAspectRatio="xMidYMid slice" aria-hidden="true">
    <g transform="translate(720 450) rotate(-24)">
      <ellipse className="galaxy-orbit" rx="680" ry="210" />
      <ellipse className="galaxy-orbit" rx="480" ry="145" strokeDasharray="3 7" />
      <ellipse className="galaxy-orbit" rx="880" ry="290" strokeOpacity="0.6" />
      <circle className="galaxy-star-bright" cx="445" cy="-54" r="3" />
      <circle className="galaxy-star-bright" cx="-495" cy="144" r="2.4" />
      <circle className="galaxy-star" cx="655" cy="56" r="2" />
    </g>
    {stars.map(([cx, cy, r, kind], i) => <circle key={i} cx={cx} cy={cy} r={r}
      className={kind === 'bright' ? 'galaxy-star-bright' : kind === 'twinkle' ? 'galaxy-star-bright galaxy-twinkle'
        : kind === 'slow' ? 'galaxy-star galaxy-twinkle-slow' : 'galaxy-star'} />)}
    <path className="galaxy-star-bright galaxy-twinkle" d="M248 164l2.2 6.8 6.8 2.2-6.8 2.2-2.2 6.8-2.2-6.8-6.8-2.2 6.8-2.2z" />
    <path className="galaxy-star-bright galaxy-twinkle-slow" d="M1196 686l1.8 5.4 5.4 1.8-5.4 1.8-1.8 5.4-1.8-5.4-5.4-1.8 5.4-1.8z" />
    <path className="galaxy-star" d="M1120 156l1.4 4.2 4.2 1.4-4.2 1.4-1.4 4.2-1.4-4.2-4.2-1.4 4.2-1.4z" />
  </svg>
}

function Login({ loadError, themeButton, onLogin }: { loadError: string; themeButton: ReactNode; onLogin: (session: Session) => void }) {
  const action = useAction()
  return <div className="login-shell">
    <GalaxyBackdrop />
    <div className="login-theme">{themeButton}</div>
    <form className="login" onSubmit={event => {
      event.preventDefault()
      const fields = new FormData(event.currentTarget)
      const username = String(fields.get('username') ?? '').trim()
      const password = String(fields.get('password') ?? '')
      void action.run(async () => onLogin(await login(username, password)))
    }}>
      <div className="login-brand">
        <img src="./logo.svg" alt="星河" />
        <h1>星河</h1>
      </div>
      <label>用户名<input name="username" autoComplete="username" required autoFocus /></label>
      <label>密码<input name="password" type="password" autoComplete="current-password" required /></label>
      <ErrorBox error={action.error || loadError} />
      <button className="btn primary login-submit" disabled={action.busy}>{action.busy ? '登录中…' : '登录'}</button>
    </form>
  </div>
}

function SignedIn({ session, themeButton, onLogout }: {
  session: Session; themeButton: ReactNode; onLogout: () => void
}) {
  const [route, setRoute] = useState(readRoute)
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
    const update = () => setRoute(readRoute())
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
      onError: err => setError(errorText(err)),
    })
    return () => {
      controller.abort()
      if (timer) clearTimeout(timer)
    }
  }, [loadState, refresh])

  useEffect(() => {
    if (!request) return
    const controller = new AbortController()
    void loadState(controller.signal).catch(err => {
      if (!controller.signal.aborted) {
        setEpoch(n => n + 1)
        setError(errorText(err))
      }
    })
    return () => controller.abort()
  }, [request, loadState])

  useEffect(() => {
    if (!snapshot) return
    const pendingSync = Boolean(snapshot.harnesses?.some(h => !h.synced_at))
    const controller = new AbortController()
    const pull = () => {
      void api<{ items: HarnessSnapshot[] }>('/harnesses', 'GET', undefined, controller.signal).then(res => {
        if (!controller.signal.aborted && Array.isArray(res.items)) {
          setSnapshot(prev => prev ? { ...prev, harnesses: res.items } : prev)
        }
      }).catch(() => { /* Background poll ignores transient errors. */ })
    }
    const initial = pendingSync ? setTimeout(pull, 2500) : undefined
    const interval = setInterval(pull, 60_000)
    return () => {
      controller.abort()
      if (initial) clearTimeout(initial)
      clearInterval(interval)
    }
  }, [Boolean(snapshot), Boolean(snapshot?.harnesses?.some(h => !h.synced_at))])

  const readError = error || action.error
  const pendingCount = snapshot?.counts.pending_decisions ?? 0
  const pendingButton = <button type="button" className={pendingCount ? 'pending-btn' : 'pending-btn empty'} onClick={() => setDecisions(true)}>
    待决策 · {pendingCount}
  </button>

  const topRight = <>
    <span className="conn-pill" role="status" title={connection === 'connected' ? '实时连接正常' : connection === 'connecting' ? '正在建立实时连接' : '连接中断，正在重连'}>
      <i className="conn-dot" data-connection={connection} aria-hidden="true" />
      <span>{connection === 'connected' ? '实时连接' : connection === 'connecting' ? '连接中' : '重连中'}</span>
    </span>
    <button type="button" className="btn ghost sm" onClick={() => setJobs(true)}>备份 / 导出</button>
    {themeButton}
    <span className="user-chip" title="当前登录用户">{session.principal_id}</span>
    <button type="button" className="btn ghost sm" disabled={action.busy}
      onClick={() => void action.run(async () => { await logout(); onLogout() })}>登出</button>
  </>

  const globalBanner = (readError || projects.error) ? <div className="global-banner stack">
    <ErrorBox error={readError} retry={error ? refresh : undefined} />
    <ErrorBox error={projects.error} retry={projects.retry} />
  </div> : null

  return <>
    {!snapshot && <>
      <header className="topbar">
        <a href="#/" className="logo"><img src="./logo.svg" alt="星河" />星河</a>
        <div className="spacer" />
        {topRight}
      </header>
      {globalBanner}
      <div className="login-shell"><p className="muted" role="status">正在加载工作区…</p></div>
    </>}
    {snapshot && (route.page === 'workbench'
      ? <Workbench key={route.project || 'P-inbox'} route={route} projects={projects} snapshot={snapshot}
          epoch={epoch} refresh={refresh} pendingButton={pendingButton} topRight={topRight} banner={globalBanner} />
      : <Launcher projects={projects} snapshot={snapshot} epoch={epoch} refresh={refresh}
          pendingButton={pendingButton} topRight={topRight} banner={globalBanner} />)}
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
  const [theme, chooseTheme] = useState<Theme>(savedTheme)

  useEffect(() => {
    setTheme(theme)
    if (theme !== 'system' || !window.matchMedia) return
    const query = window.matchMedia('(prefers-color-scheme: light)')
    const sync = () => setTheme('system')
    query.addEventListener('change', sync)
    return () => query.removeEventListener('change', sync)
  }, [theme])

  useEffect(() => {
    const controller = new AbortController()
    const unsubscribe = onSessionExpired(() => {
      setLoadError('会话已失效，请重新登录。')
      setSession(null)
    })
    void api<Session>('/auth/session', 'GET', undefined, controller.signal).then(
      result => { if (!controller.signal.aborted) setSession(result) },
      err => {
        if (controller.signal.aborted) return
        setLoadError(err instanceof APIError && err.status === 401 ? '' : errorText(err))
        setSession(null)
      },
    )
    return () => { controller.abort(); unsubscribe() }
  }, [])

  const themeButton = <button type="button" className="btn icon"
    aria-label={`切换主题（当前：${themeLabel(theme)}）`}
    title={`主题：${themeLabel(theme)}`}
    onClick={() => chooseTheme(nextTheme(theme))}>
    {themeGlyph(theme)}
  </button>

  return <div className="shell">
    {session ? <SignedIn session={session} themeButton={themeButton} onLogout={() => { setLoadError(''); setSession(null) }} />
      : session === null ? <Login loadError={loadError} themeButton={themeButton} onLogin={setSession} />
      : <div className="login-shell">
        <GalaxyBackdrop />
        <div className="login-theme">{themeButton}</div>
        <p className="muted" style={{ position: 'relative', zIndex: 1 }} role="status">正在检查会话…</p>
      </div>}
  </div>
}
