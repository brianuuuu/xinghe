import { useState } from 'react'
import { api, segment } from '../lib/api'
import { useAction, useGet, useList, type Refresh } from '../lib/hooks'
import type { Appointment, Member, Probe, QuotaPool, Revision, Role } from '../lib/types'
import { Badge, Check, Dialog, ErrorBox, Field, Form, lines, ReadStatus, value } from './common'
import { AssistantPolicy } from './AssistantPolicy'
import { QuotaBadge, QuotaPools } from './QuotaPools'

function MemberEditor({ member, roles, pools, done }: { member?: Member; roles: Role[]; pools: QuotaPool[]; done: () => void }) {
  const initial = member?.quota_pool_id ?? ''
  const [pool, setPool] = useState(initial && !pools.some(item => item.id === initial) ? 'manual' : initial)
  return <Dialog title={member ? `编辑成员 · ${member.name}` : '新增成员'} onClose={done}>
    <Form submit={member ? '保存成员' : '创建成员'} action={async fields => {
      const config = {
        name: value(fields, 'name'), default_role_id: value(fields, 'role'), quota_pool_id: pool === 'manual' ? value(fields, 'pool').trim() : pool,
        cli_config: {
          executable: value(fields, 'executable'), args: lines(value(fields, 'args')),
          credential_ref: value(fields, 'credential_ref'),
        },
        can_be_assistant: fields.has('assistant'),
      }
      await api(member ? `/members/${segment(member.id)}` : '/members', member ? 'PATCH' : 'POST', {
        ...config, ...(member ? { expected_version: member.version } : { harness: value(fields, 'harness'), model: value(fields, 'model') }),
      })
      done()
    }}>
      <Field name="name" initial={member?.name} required>名称</Field>
      {member ? <dl className="facts"><dt>Harness</dt><dd>{member.harness}</dd><dt>模型</dt><dd>{member.model}</dd></dl> : <div className="field-grid">
        <label>Harness<select name="harness"><option value="codex">Codex</option><option value="antigravity">Antigravity</option></select></label>
        <Field name="model" required>固定模型</Field>
      </div>}
      <label>默认角色<select name="role" defaultValue={member?.default_role_id}>
        <option value="">无</option>{roles.filter(role => !role.archived || role.id === member?.default_role_id).map(role =>
          <option key={role.id} value={role.id}>{role.name}</option>)}
      </select></label>
      <label>共享额度池<select value={pool} onChange={event => setPool(event.target.value)}>
        <option value="">无</option>
        {pools.filter(item => !item.archived || item.id === initial).map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
        <option value="manual">手动输入 ID</option>
      </select></label>
      {pool === 'manual' && <Field name="pool" initial={initial}>额度池 ID</Field>}
      <Check name="assistant" initial={member?.can_be_assistant}>允许担任助理</Check>
      <details>
        <summary>CLI 配置</summary>
        <Field name="executable" initial={member?.cli_config.executable}>可执行文件</Field>
        <Field name="args" initial={member?.cli_config.args?.join('\n')} multi>参数（每行一个）</Field>
        <Field name="credential_ref" initial={member?.cli_config.credential_ref} placeholder="env:VARIABLE">凭据引用</Field>
      </details>
    </Form>
  </Dialog>
}

function MemberCard({ member, pool, onEdit, refresh }: { member: Member; pool?: QuotaPool; onEdit: () => void; refresh: Refresh }) {
  const action = useAction()
  const [probe, setProbe] = useState<Probe>()
  return <article className="panel-card stack">
    <div className="line"><strong>{member.name}</strong><Badge state={member.enabled ? 'enabled' : 'disabled'} /></div>
    <span className="muted">{member.harness} · {member.model}</span>
    <div className="line"><small>{pool?.name || member.quota_pool_id || '未绑定额度池'}</small><QuotaBadge pool={pool} /></div>
    <div className="actions">
      <button type="button" disabled={action.busy} onClick={onEdit}>编辑</button>
      <button type="button" disabled={action.busy} onClick={() => void action.run(async () => {
        await api(`/members/${segment(member.id)}`, 'PATCH', { expected_version: member.version, enabled: !member.enabled })
        refresh()
      })}>{member.enabled ? '停用' : '启用'}</button>
      <button type="button" disabled={action.busy} onClick={() => void action.run(async () => {
        setProbe(undefined)
        setProbe(await api<Probe>(`/members/${segment(member.id)}/probe`, 'POST', { expected_version: member.version }))
      })}>CLI 检测</button>
    </div>
    <ErrorBox error={action.error} />
    {probe && <dl className="facts">
      <dt>检测</dt><dd><code>{probe.probe_id}</code></dd>
      <dt>版本</dt><dd>{probe.capabilities?.version || '—'}</dd>
      <dt>可执行文件</dt><dd><code>{probe.capabilities?.native_executable || '—'}</code></dd>
      <dt>能力</dt><dd>{[probe.capabilities?.supports_schema && 'Schema', probe.capabilities?.supports_stdin && 'stdin'].filter(Boolean).join(' · ') || '—'}</dd>
    </dl>}
  </article>
}

function RoleEditor({ id, close, refresh }: { id: string; close: () => void; refresh: Refresh }) {
  const role = useGet<{ structured: Revision['structured'] }>(id ? `/roles/${segment(id)}` : '', 0)
  const baseline = role.data?.structured.role
  return <Dialog title={id ? '修订角色模板' : '新建角色模板'} onClose={close} drawer>
    <ReadStatus {...role} />
    {(!id || baseline) && <Form submit={id ? '保存角色修订' : '创建角色模板'} action={async fields => {
      await api(id ? `/roles/${segment(id)}` : '/roles', id ? 'PATCH' : 'POST', {
        name: value(fields, 'name'), responsibilities: value(fields, 'responsibilities'),
        principles: value(fields, 'principles'), boundaries: value(fields, 'boundaries'),
        ...(baseline ? { expected_revision: baseline.current_revision } : {}),
      })
      refresh()
      close()
    }}>
      <Field name="name" initial={baseline?.name} required>名称</Field>
      <Field name="responsibilities" initial={baseline?.responsibilities} multi>职责</Field>
      <Field name="principles" initial={baseline?.principles} multi>原则与方法</Field>
      <Field name="boundaries" initial={baseline?.boundaries} multi>边界</Field>
    </Form>}
  </Dialog>
}

function AppointmentEditor({ id, roles, members, close, refresh }: {
  id: string; roles: Role[]; members: Member[]; close: () => void; refresh: Refresh
}) {
  const appointment = useGet<{ structured: Revision['structured']; revisions: Revision[] | null }>(id ? `/appointments/${segment(id)}` : '', 0)
  const baseline = appointment.data?.structured.appointment
  return <Dialog title={id ? '任命详情' : '发布任命'} onClose={close} drawer>
    <ReadStatus {...appointment} />
    {baseline && <dl className="facts">
      <dt>成员</dt><dd>{members.find(member => member.id === baseline.member_id)?.name || baseline.member_id}</dd>
      <dt>角色</dt><dd>{roles.find(role => role.id === baseline.role_id)?.name || baseline.role_id}</dd>
      <dt>历史任命</dt><dd>{appointment.data?.revisions?.map(revision => <div key={revision.id}><code>v{revision.rev_num} · {revision.id}</code></div>)}</dd>
    </dl>}
    {(!id || baseline && !baseline.revoked_at) && <Form submit={baseline ? '发布修订' : '发布任命'} action={async fields => {
      await api(id ? `/appointments/${segment(id)}` : '/appointments', id ? 'PATCH' : 'POST', {
        role_revision_id: value(fields, 'role'), responsibilities: value(fields, 'responsibilities'),
        methods: value(fields, 'methods'), boundaries: value(fields, 'boundaries'),
        ...(baseline ? { expected_revision: baseline.current_revision } : { member_id: value(fields, 'member') }),
      })
      refresh()
      close()
    }}>
      {!baseline && <label>成员<select name="member" defaultValue="" required>
        <option value="" disabled>选择成员</option>{members.map(member => <option key={member.id} value={member.id}>{member.name}</option>)}
      </select></label>}
      <label>固定角色修订<select name="role" defaultValue={baseline?.role_revision_id ?? ''} required>
        {!baseline && <option value="" disabled>选择角色修订</option>}
        {baseline && <option value={baseline.role_revision_id}>当前引用 · {baseline.role_revision_id}</option>}
        {roles.filter(role => !role.archived && (!baseline || role.id === baseline.role_id && role.current_revision_id !== baseline.role_revision_id))
          .map(role => <option key={role.id} value={role.current_revision_id}>{role.name} · v{role.current_revision}</option>)}
      </select></label>
      <Field name="responsibilities" initial={baseline?.responsibilities} multi>职责补充</Field>
      <Field name="methods" initial={baseline?.methods} multi>方法</Field>
      <Field name="boundaries" initial={baseline?.boundaries} multi>边界</Field>
    </Form>}
    {baseline && !baseline.revoked_at && <details className="panel-card">
      <summary>撤销任命</summary>
      <Form submit="撤销任命" danger action={async () => {
        await api(`/appointments/${segment(id)}`, 'PATCH', { revoked: true, expected_revision: baseline.current_revision })
        refresh()
        close()
      }}><Check name="confirm" required>确认撤销当前任命</Check></Form>
    </details>}
  </Dialog>
}

export function Management({ mode, epoch, refresh }: { mode: 'members' | 'roles' | 'pools' | 'assistant'; epoch: number; refresh: Refresh }) {
  if (mode === 'pools') return <main><QuotaPools epoch={epoch} refresh={refresh} /></main>
  if (mode === 'assistant') return <main><AssistantPolicy epoch={epoch} refresh={refresh} /></main>
  return <MemberManagement mode={mode} epoch={epoch} refresh={refresh} />
}

function MemberManagement({ mode, epoch, refresh }: { mode: 'members' | 'roles'; epoch: number; refresh: Refresh }) {
  const [section, setSection] = useState<{ type: 'member'; member?: Member } | { type: 'role' | 'appointment'; id: string }>()
  const roles = useList<Role>('/roles', epoch)
  const members = useList<Member>('/members', epoch)
  const pools = useList<QuotaPool>(mode === 'members' ? '/quota-pools' : '', epoch)
  const appointments = useList<Appointment>(mode === 'roles' ? '/appointments' : '', epoch)
  const close = () => setSection(undefined)
  return <main className="management">
    {mode === 'members' ? <section className="content-pane">
      <div className="section-head"><h1>共享成员</h1><button className="primary" onClick={() => setSection({ type: 'member' })}>＋ 新增成员</button></div>
      <ReadStatus {...members} /><ReadStatus {...roles} /><ReadStatus {...pools} />
      {members.data?.length === 0 && <p className="muted">暂无成员</p>}
      <div className="cards">{members.data?.map(member => <MemberCard key={member.id} member={member} refresh={refresh}
        pool={pools.data?.find(pool => pool.id === member.quota_pool_id)}
        onEdit={() => setSection({ type: 'member', member })} />)}</div>
    </section> : <>
      <section className="content-pane">
        <div className="section-head"><h1>角色模板</h1><button onClick={() => setSection({ type: 'role', id: '' })}>＋ 新建角色</button></div>
        <ReadStatus {...roles} />
        <div className="stack">{roles.data?.map(role => <button className="item" key={role.id} onClick={() => setSection({ type: 'role', id: role.id })}>
          <strong>{role.name}</strong><small>v{role.current_revision}</small>
        </button>)}</div>
      </section>
      <section className="content-pane">
        <div className="section-head"><h1>成员任命</h1><button className="primary" onClick={() => setSection({ type: 'appointment', id: '' })}>＋ 发布任命</button></div>
        <ReadStatus {...appointments} /><ReadStatus {...members} />
        <div className="stack">{appointments.data?.map(item => <button className="item" key={item.id}
          onClick={() => setSection({ type: 'appointment', id: item.id })}>
          <strong>{members.data?.find(member => member.id === item.member_id)?.name || item.member_id}</strong>
          <span>{roles.data?.find(role => role.id === item.role_id)?.name || item.role_id}</span>
          <small>{item.revoked_at ? '已撤销' : `v${item.current_revision}`}</small>
        </button>)}</div>
      </section>
    </>}
    {section?.type === 'member' && <MemberEditor member={section.member} roles={roles.data ?? []} pools={pools.data ?? []} done={() => { close(); refresh() }} />}
    {section?.type === 'role' && <RoleEditor id={section.id} close={close} refresh={refresh} />}
    {section?.type === 'appointment' && <AppointmentEditor id={section.id} close={close} refresh={refresh} roles={roles.data ?? []} members={members.data ?? []} />}
  </main>
}
