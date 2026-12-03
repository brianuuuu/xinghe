import { api } from '../lib/api'
import { useAction, type Refresh } from '../lib/hooks'
import {
  formatResetClock, formatResetCountdown, harnessName, observedTime,
  quotaSourceInfo, quotaSummary, tightestWindow, windowTone,
} from '../lib/quota'
import type { HarnessSnapshot, Member, QuotaPool } from '../lib/types'
import { ErrorBox } from './common'

export function QuotaBadge({ pool, reserved }: { pool?: QuotaPool; reserved?: number }) {
  const summary = quotaSummary(pool, reserved)
  return <span className="badge" data-state={summary.level}>{summary.text}</span>
}

export function HarnessQuotaBadge({ harness }: { harness?: HarnessSnapshot }) {
  const win = tightestWindow(harness?.quota.windows)
  if (!harness || !win) {
    const src = quotaSourceInfo(harness?.quota.source)
    return <span className="badge" data-state={src.state}>{src.text}</span>
  }
  const tone = windowTone(win.remaining_percent)
  const state = tone === 'err' ? 'quota_empty' : tone === 'warn' ? 'quota_low' : 'quota_ready'
  return <span className="badge" data-state={state}>{win.name} · 剩余 {win.remaining_percent}%</span>
}

export function HarnessQuotaSection({ harnesses, members, onRefresh }: {
  harnesses: HarnessSnapshot[]; members: Member[]; onRefresh: Refresh
}) {
  const sync = useAction()
  const list = harnesses.length > 0 ? harnesses : []

  return <section>
    <div className="section-head">
      <h2>Harness 额度与模型</h2>
      <button type="button" className="btn sm" disabled={sync.busy} onClick={() => void sync.run(async () => {
        await api('/harnesses/refresh', 'POST')
        onRefresh()
      })}>{sync.busy ? '同步中…' : '刷新'}</button>
    </div>
    <ErrorBox error={sync.error} />
    {list.length === 0 && <p className="muted">等待首次采集…</p>}
    <div className="cfg-list">
      {list.map(item => {
        const src = quotaSourceInfo(item.quota.source)
        const bound = members.filter(m => m.harness === item.harness)
        const models = item.models ?? []
        const windows = item.quota.windows ?? []
        return <article className="cfg-item" key={item.harness}>
          <div className="cfg-main">
            <div className="line">
              <b>{harnessName(item.harness)}</b>
              {item.quota.plan_type && <span className="pill brand">{item.quota.plan_type.toUpperCase()}</span>}
              <span className="badge" data-state={src.state}>{src.text}</span>
              {item.quota.limit_reached && <span className="pill err">已触达上限</span>}
              <span className="spacer" />
              {item.cli_version && <small className="mono">{item.cli_version}</small>}
            </div>

            {(item.quota.account_label || item.quota.observed_at || item.synced_at) && <small>
              {[
                item.quota.account_label,
                item.quota.observed_at ? `采样 ${observedTime(item.quota.observed_at)}` : (item.synced_at ? `同步 ${observedTime(item.synced_at)}` : ''),
              ].filter(Boolean).join(' · ')}
            </small>}

            {windows.length > 0 ? <div className="q-wins">
              {windows.map(win => {
                const tone = windowTone(win.remaining_percent)
                const countdown = formatResetCountdown(win.reset_at)
                const clock = formatResetClock(win.reset_at)
                return <div className="q-win" key={win.name}>
                  <div className="line">
                    <span className="q-win-name">{win.name}</span>
                    <span className="spacer" />
                    <span className="mono q-win-pct">剩余 {win.remaining_percent}%</span>
                  </div>
                  <div className="quota-meter">
                    <i className={tone === 'ok' ? '' : tone} style={{ width: `${Math.max(0, Math.min(100, win.remaining_percent))}%` }} />
                  </div>
                  {(clock || countdown) && <small>
                    重置 {[clock, countdown && `剩余 ${countdown}`].filter(Boolean).join(' · ')}
                  </small>}
                </div>
              })}
            </div> : <div className="line" style={{ marginTop: 4 }}>
              <span className="badge" data-state={item.quota.source === 'unsupported' ? 'archived' : 'unknown'}>
                {item.quota.source === 'unsupported' ? '暂不支持自动采集' : '未知'}
              </span>
              {item.quota.error && <small>{item.quota.error}</small>}
            </div>}

            {windows.length > 0 && item.quota.error && <small className="muted">{item.quota.error}</small>}

            {item.quota.has_credits && <small>
              Credits：{item.quota.unlimited ? '无限' : (item.quota.credit_balance || '已开启')}
            </small>}

            {bound.length > 0 && <small>成员：{bound.map(m => m.name).join('、')}</small>}

            <details style={{ marginTop: 6 }}>
              <summary>模型与思考强度 · {models.length}</summary>
              {models.length === 0 ? <small className="muted">{item.models_error || '暂无模型'}</small> : <div className="model-catalog">
                {models.map(model => <div className="model-row" key={model.id}>
                  <div className="line">
                    <b>{model.display_name}</b>
                    <small className="mono">{model.id}</small>
                  </div>
                  {Boolean(model.reasoning_efforts?.length) && <div className="line" style={{ gap: 4 }}>
                    {model.reasoning_efforts?.map(opt => <span key={opt.effort}
                      className={opt.effort === model.default_reasoning_effort ? 'pill brand mono' : 'pill gray mono'}>
                      {opt.effort}
                    </span>)}
                  </div>}
                </div>)}
              </div>}
            </details>
          </div>
        </article>
      })}
    </div>
  </section>
}
