import { useState } from 'react'
import { api, APIError, query, segment } from '../lib/api'
import { observedTime, quotaSummary } from '../lib/quota'
import { useGet, useList, type Refresh } from '../lib/hooks'
import type { Member, QuotaPool, QuotaPoolDetail } from '../lib/types'
import { Badge, Dialog, Field, Form, parseRefs, ReadStatus, Refs, value } from './common'

export function QuotaBadge({ pool, reserved }: { pool?: QuotaPool; reserved?: number }) {
  const summary = quotaSummary(pool, reserved)
  return <span className="badge" data-state={summary.level}>{summary.text}</span>
}

function nullableNumber(fields: FormData, name: string) {
  const raw = value(fields, name)
  if (raw === '') return null
  const number = Number(raw)
  if (!Number.isFinite(number) || number < 0) throw new APIError('invalid_request', 400)
  return number
}

const timeInput = (val?: string | null) => val ? new Date(Date.parse(val) - new Date(val).getTimezoneOffset() * 60_000).toISOString().slice(0, 16) : ''
const timeValue = (fields: FormData, name: string) => value(fields, name) ? new Date(value(fields, name)).toISOString() : null

function PoolEditor({ pool, close, done }: { pool?: QuotaPool; close: () => void; done: () => void }) {
  return <Dialog title={pool ? '编辑额度池' : '新建额度池'} onClose={close}>
    <Form submit={pool ? '保存' : '创建'} action={async fields => {
      const body = {
        name: value(fields, 'name').trim(), provider: value(fields, 'provider'), kind: value(fields, 'kind'),
        unit: value(fields, 'unit').trim(), limit_value: nullableNumber(fields, 'limit'),
        window_start: timeValue(fields, 'window'), reset_at: timeValue(fields, 'reset'),
      }
      await api(pool ? `/quota-pools/${segment(pool.id)}` : '/quota-pools', pool ? 'PATCH' : 'POST', {
        ...body, ...(pool ? { expected_version: pool.version } : { measurement: 'unknown' }),
      })
      done()
    }}>
      <div className="field-row">
        <Field name="name" initial={pool?.name} required>名称</Field>
        <Field name="provider" initial={pool?.provider}>提供方</Field>
      </div>
      <div className="field-row">
        <label>池类型<select name="kind" defaultValue={pool?.kind}><option value="window">周期</option><option value="budget">预算</option></select></label>
        <Field name="unit" initial={pool?.unit} required>单位</Field>
      </div>
      <label>上限<input name="limit" type="number" min="0" step="any" defaultValue={pool?.limit_value ?? ''} placeholder="未知" /></label>
      <div className="field-row">
        <label>窗口开始<input type="datetime-local" name="window" defaultValue={timeInput(pool?.window_start)} /></label>
        <label>重置时间<input type="datetime-local" name="reset" defaultValue={timeInput(pool?.reset_at)} /></label>
      </div>
    </Form>
  </Dialog>
}

export function CalibrationDialog({ pool, close, done }: { pool: QuotaPool; close: () => void; done: () => void }) {
  const [unknown, setUnknown] = useState(false)
  return <Dialog title={`手动校准 · ${pool.name}`} onClose={close}>
    <Form submit="提交校准" action={async fields => {
      const evidence = parseRefs(value(fields, 'evidence'))
      if (!evidence.length) throw new Error('请填写固定证据引用')
      const used_value = unknown ? null : nullableNumber(fields, 'used')
      if (!unknown && used_value === null) throw new APIError('invalid_request', 400)
      await api(`/quota-pools/${segment(pool.id)}/calibrate`, 'POST', {
        expected_version: pool.version, used_value, unit: pool.unit, reset_at: timeValue(fields, 'reset'), evidence,
      })
      done()
    }}>
      <label className="check"><input type="checkbox" checked={unknown} onChange={event => setUnknown(event.target.checked)} />置回未知</label>
      {!unknown && <label>已用额度 · {pool.unit}<input name="used" type="number" min="0" step="any" required /></label>}
      <label>重置时间<input type="datetime-local" name="reset" defaultValue={timeInput(pool.reset_at)} /></label>
      <Field name="evidence" multi required>证据引用 ID 或 SHA-256</Field>
    </Form>
  </Dialog>
}

export function PoolDetailDrawer({ id, epoch, refresh, close }: { id: string; epoch: number; refresh: Refresh; close: () => void }) {
  const path = `/quota-pools/${segment(id)}`
  const [cursor, setCursor] = useState('')
  const [mode, setMode] = useState<'edit' | 'calibrate' | 'archive'>()
  const detail = useGet<QuotaPoolDetail>(query(path, { cursor, limit: 30 }), epoch)
  const pool = detail.data?.pool
  const display = quotaSummary(pool, detail.data?.reserved_estimate)
  function done() {
    setMode(undefined)
    setCursor('')
    detail.retry()
    refresh()
  }
  return <>
    <Dialog title={pool?.name ?? '额度池详情'} onClose={close} drawer>
      <ReadStatus {...detail} />
      {pool && detail.data && <>
        <div className="drawer-sec">
          <div className="line">
            <QuotaBadge pool={pool} reserved={detail.data.reserved_estimate} />
            {pool.archived && <Badge state="archived" />}
            <small className="muted mono">v{pool.version}</small>
          </div>
          {display.fraction !== null && <div className="quota-meter">
            <i className={display.fraction >= 0.9 ? 'err' : display.fraction >= 0.75 ? 'warn' : ''} style={{ width: `${Math.round(display.fraction * 100)}%` }} />
          </div>}
          <dl className="facts">
            <dt>类型</dt><dd>{pool.kind === 'window' ? '周期' : '预算'} · {pool.provider || '—'}</dd>
            <dt>已用 / 上限</dt><dd>{display.fraction === null ? '未知' : `${pool.used_value} / ${pool.limit_value} ${pool.unit}`}</dd>
            <dt>预留估算</dt><dd>{detail.data.reserved_estimate} {pool.unit}</dd>
            <dt>观测时间</dt><dd>{observedTime(detail.data.observed_at)}</dd>
            <dt>重置时间</dt><dd>{observedTime(pool.reset_at)}</dd>
          </dl>
          <div className="actions">
            <button type="button" className="btn sm" onClick={() => setMode('edit')}>编辑</button>
            <button type="button" className="btn sm primary" onClick={() => setMode('calibrate')} disabled={pool.archived}>手动校准</button>
            <button type="button" className="btn sm danger" onClick={() => setMode('archive')}>{pool.archived ? '恢复' : '归档'}</button>
          </div>
        </div>
        <div className="section-head"><h3>用量流水</h3></div>
        {!detail.data.usage_records?.length && <p className="muted">暂无流水</p>}
        <div className="stack">
          {detail.data.usage_records?.map(record => <article className="panel-card" key={record.id}>
            <div className="line">
              <Badge state={record.kind} />
              <strong>{record.amount === null ? '未知' : `${record.amount} ${record.unit}`}</strong>
              <span className="spacer" />
              <time className="muted" dateTime={record.created_at}>{observedTime(record.created_at)}</time>
            </div>
            {(record.member_id || record.run_id) && <small className="muted mono">{[record.member_id, record.run_id].filter(Boolean).join(' · ')}</small>}
            <Refs list={record.evidence} />
          </article>)}
        </div>
        {(cursor || detail.data.next_cursor) && <div className="actions">
          {cursor && <button type="button" className="btn sm" onClick={() => setCursor('')}>返回首页</button>}
          {detail.data.next_cursor && <button type="button" className="btn sm" onClick={() => setCursor(detail.data!.next_cursor)}>下一页</button>}
        </div>}
      </>}
    </Dialog>
    {pool && mode === 'edit' && <PoolEditor pool={pool} close={() => setMode(undefined)} done={done} />}
    {pool && mode === 'calibrate' && <CalibrationDialog pool={pool} close={() => setMode(undefined)} done={done} />}
    {pool && mode === 'archive' && <Dialog title={`${pool.archived ? '恢复' : '归档'} · ${pool.name}`} onClose={() => setMode(undefined)}>
      <Form submit={pool.archived ? '确认恢复' : '确认归档'} danger={!pool.archived} action={async () => {
        await api(path, 'PATCH', { expected_version: pool.version, archived: !pool.archived })
        done()
      }}>{null}</Form>
    </Dialog>}
  </>
}

export function QuotaPoolsSection({ epoch, refresh, members }: { epoch: number; refresh: Refresh; members: Member[] }) {
  const list = useList<QuotaPool>('/quota-pools', epoch)
  const [selected, setSelected] = useState('')
  const [calibrating, setCalibrating] = useState<QuotaPool>()
  const [editing, setEditing] = useState<QuotaPool>()
  const [create, setCreate] = useState(false)

  return <section>
    <div className="section-head">
      <h2>共享额度池</h2>
      <button type="button" className="btn sm" onClick={() => setCreate(true)}>＋ 新建额度池</button>
    </div>
    <ReadStatus {...list} />
    {list.data?.length === 0 && <p className="muted">暂无额度池</p>}
    <div className="cfg-list">
      {list.data?.map(pool => {
        const display = quotaSummary(pool, pool.reserved_estimate)
        const bound = members.filter(member => member.quota_pool_id === pool.id)
        return <article className="cfg-item" key={pool.id}>
          <div className="cfg-main">
            <div className="line">
              <b>{pool.name}</b>
              <QuotaBadge pool={pool} />
              {pool.archived && <Badge state="archived" />}
              <span className="spacer" />
              <small className="mono">v{pool.version}</small>
            </div>
            <small>{pool.kind === 'window' ? '周期' : '预算'}{pool.provider ? ` · ${pool.provider}` : ''} · {pool.unit}
              {pool.reserved_estimate ? ` · 预留 ${pool.reserved_estimate}` : ''}
              {pool.reset_at ? ` · 重置 ${observedTime(pool.reset_at)}` : ''}</small>
            {display.fraction !== null && <div className="quota-meter">
              <i className={display.fraction >= 0.9 ? 'err' : display.fraction >= 0.75 ? 'warn' : ''} style={{ width: `${Math.round(display.fraction * 100)}%` }} />
            </div>}
            {bound.length > 0 && <small>绑定成员：{bound.map(m => m.name).join('、')}</small>}
            <div className="card-actions">
              <button type="button" className="btn sm" disabled={pool.archived} onClick={() => setCalibrating(pool)}>手动校准</button>
              <button type="button" className="btn sm" onClick={() => setSelected(pool.id)}>查看详情</button>
              <button type="button" className="btn sm ghost" onClick={() => setEditing(pool)}>编辑</button>
            </div>
          </div>
        </article>
      })}
    </div>
    {selected && <PoolDetailDrawer id={selected} epoch={epoch} refresh={refresh} close={() => setSelected('')} />}
    {calibrating && <CalibrationDialog pool={calibrating} close={() => setCalibrating(undefined)} done={() => { setCalibrating(undefined); refresh() }} />}
    {editing && <PoolEditor pool={editing} close={() => setEditing(undefined)} done={() => { setEditing(undefined); refresh() }} />}
    {create && <PoolEditor close={() => setCreate(false)} done={() => { setCreate(false); refresh() }} />}
  </section>
}
