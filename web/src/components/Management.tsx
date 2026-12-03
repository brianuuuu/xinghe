import { useState } from 'react'
import { api, segment } from '../lib/api'
import { useAction, useGet, useList, type Refresh } from '../lib/hooks'
import { effortLabel, harnessName } from '../lib/quota'
import type { Appointment, AssistantPolicy, Harness, HarnessSnapshot, Member, Probe, Revision, Role } from '../lib/types'
import { Badge, Check, Dialog, ErrorBox, Field, Form, initials, lines, ReadStatus, value } from './common'
import { AssistantPolicyCard, PolicyEditorDialog } from './AssistantPolicy'
import { HarnessQuotaBadge, HarnessQuotaSection } from './QuotaPools'

function MemberEditor({ member, roles, harnesses, refresh, done }: {
  member?: Member; roles: Role[]; harnesses: HarnessSnapshot[]; refresh: Refresh; done: () => void
}) {
  const [harness, setHarness] = useState<Harness>(member?.harness ?? 'codex')
  const snap = harnesses.find(h => h.harness === harness)
  const models = snap?.models ?? []
  const [model, setModel] = useState(() => member?.model ?? models[0]?.id ?? '')
  const selectedModel = models.find(item => item.id === model)
  const efforts = selectedModel?.reasoning_efforts ?? []
  const [effort, setEffort] = useState(() => member?.cli_config.reasoning_effort ?? selectedModel?.default_reasoning_effort ?? '')
  const sync = useAction()

  function changeHarness(next: Harness) {
    setHarness(next)
    const nextModels = harnesses.find(h => h.harness === next)?.models ?? []
    const first = nextModels[0]
    setModel(first?.id ?? '')
    setEffort(first?.default_reasoning_effort ?? '')
  }

  function changeModel(nextModelId: string) {
    setModel(nextModelId)
    const found = models.find(item => item.id === nextModelId)
    setEffort(found?.default_reasoning_effort ?? '')
  }

  return <Dialog title={member ? `编辑成员 · ${member.name}` : '新增成员'} onClose={done}>
    <Form submit={member ? '保存成员' : '创建成员'} action={async fields => {
      const chosenModel = member ? member.model : (models.length > 0 ? model : value(fields, 'model').trim())
      const config = {
        name: value(fields, 'name'),
        default_role_id: value(fields, 'role'),
        quota_pool_id: member?.quota_pool_id ?? '',
        cli_config: {
          executable: value(fields, 'executable'),
          args: lines(value(fields, 'args')),
          reasoning_effort: effort,
          credential_ref: value(fields, 'credential_ref'),
        },
        can_be_assistant: fields.has('assistant'),
      }
      await api(member ? `/members/${segment(member.id)}` : '/members', member ? 'PATCH' : 'POST', {
        ...config, ...(member ? { expected_version: member.version } : { harness, model: chosenModel }),
      })
      done()
    }}>
      <Field name="name" initial={member?.name} required>名称</Field>
      {member ? <dl className="facts">
        <dt>Harness</dt><dd className="mono">{harnessName(member.harness)}</dd>
        <dt>固定模型</dt><dd className="mono">{member.model}</dd>
      </dl> : <div className="field-row">
        <label>Harness<select value={harness} onChange={event => changeHarness(event.target.value as Harness)}>
          <option value="codex">Codex</option>
          <option value="antigravity">Antigravity</option>
        </select></label>
        {models.length > 0 ? <label>固定模型
          <select value={model} onChange={event => changeModel(event.target.value)} required>
            {!models.some(item => item.id === model) && <option value="">选择模型</option>}
            {models.map(item => <option key={item.id} value={item.id}>{item.display_name} ({item.id})</option>)}
          </select>
        </label> : <Field name="model" initial={model} required>固定模型</Field>}
      </div>}

      <div className="field-row">
        <label>思考强度
          <select value={effort} onChange={event => setEffort(event.target.value)}>
            <option value="">默认</option>
            {efforts.map(opt => <option key={opt.effort} value={opt.effort}>{effortLabel(opt.effort)}</option>)}
            {effort && !efforts.some(opt => opt.effort === effort) && <option value={effort}>{effortLabel(effort)}</option>}
          </select>
        </label>
        <label>默认角色<select name="role" defaultValue={member?.default_role_id}>
          <option value="">无</option>
          {roles.filter(role => !role.archived || role.id === member?.default_role_id).map(role =>
            <option key={role.id} value={role.id}>{role.name}</option>)}
        </select></label>
      </div>

      {!member && <div className="line">
        <button type="button" className="btn sm ghost" disabled={sync.busy} onClick={() => void sync.run(async () => {
          await api('/harnesses/refresh', 'POST')
          refresh()
        })}>{sync.busy ? '刷新模型中…' : '刷新模型列表'}</button>
        {models.length > 0 && <small className="muted">已同步 {models.length} 个模型</small>}
      </div>}
      <ErrorBox error={sync.error} />

      <Check name="assistant" initial={member?.can_be_assistant}>允许担任助理</Check>
      <details>
        <summary>CLI 配置</summary>
        <div className="stack">
          <Field name="executable" initial={member?.cli_config.executable}>可执行文件</Field>
          <Field name="args" initial={member?.cli_config.args?.join('\n')} multi>参数（每行一个）</Field>
          <Field name="credential_ref" initial={member?.cli_config.credential_ref} placeholder="env:VARIABLE">凭据引用</Field>
        </div>
      </details>
    </Form>
  </Dialog>
}

function MemberCard({ member, role, harness, isAssistant, onEdit, onAssistant, refresh }: {
  member: Member; role?: Role; harness?: HarnessSnapshot; isAssistant: boolean
  onEdit: () => void; onAssistant: () => void; refresh: Refresh
}) {
  const action = useAction()
  const [probe, setProbe] = useState<Probe>()
  const effort = member.cli_config.reasoning_effort
  return <article className="cfg-item">
    <div className="avatar">{initials(member.name)}</div>
    <div className="cfg-main">
      <div className="line">
        <b>{member.name}</b>
        <Badge state={member.enabled ? 'enabled' : 'disabled'} />
        {isAssistant && <button type="button" className="pill brand" onClick={onAssistant}>助理 L1 ▾</button>}
        {!isAssistant && member.can_be_assistant && <span className="pill gray">可任助理</span>}
      </div>
      <small className="mono">{[member.harness, member.model, effort].filter(Boolean).join(' · ')}</small>
      <div className="line">
        {role?.name && <small>默认角色 {role.name}</small>}
        <HarnessQuotaBadge harness={harness} />
      </div>
      <div className="card-actions">
        <button type="button" className="btn sm" disabled={action.busy} onClick={onEdit}>编辑</button>
        <button type="button" className="btn sm" disabled={action.busy} onClick={() => void action.run(async () => {
          await api(`/members/${segment(member.id)}`, 'PATCH', { expected_version: member.version, enabled: !member.enabled })
          refresh()
        })}>{member.enabled ? '停用' : '启用'}</button>
        <button type="button" className="btn sm" disabled={action.busy} onClick={() => void action.run(async () => {
          setProbe(undefined)
          setProbe(await api<Probe>(`/members/${segment(member.id)}/probe`, 'POST', { expected_version: member.version }))
        })}>CLI 检测</button>
      </div>
      <ErrorBox error={action.error} />
      {probe && <dl className="facts" style={{ marginTop: 6 }}>
        <dt>检测</dt><dd><code>{probe.probe_id}</code></dd>
        <dt>版本</dt><dd>{probe.capabilities?.version || '—'}</dd>
        <dt>可执行文件</dt><dd><code>{probe.capabilities?.native_executable || '—'}</code></dd>
        <dt>能力</dt><dd>{[probe.capabilities?.supports_schema && 'Schema', probe.capabilities?.supports_stdin && 'stdin'].filter(Boolean).join(' · ') || '—'}</dd>
      </dl>}
    </div>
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
    {baseline && <div className="drawer-sec">
      <dl className="facts">
        <dt>成员</dt><dd>{members.find(member => member.id === baseline.member_id)?.name || baseline.member_id}</dd>
        <dt>角色</dt><dd>{roles.find(role => role.id === baseline.role_id)?.name || baseline.role_id}</dd>
        <dt>历史任命</dt><dd>{appointment.data?.revisions?.map(revision => <div key={revision.id}><code>v{revision.rev_num} · {revision.id}</code></div>)}</dd>
      </dl>
    </div>}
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
    {baseline && !baseline.revoked_at && <details className="drawer-sec">
      <summary>撤销任命</summary>
      <Form submit="撤销任命" danger action={async () => {
        await api(`/appointments/${segment(id)}`, 'PATCH', { revoked: true, expected_revision: baseline.current_revision })
        refresh()
        close()
      }}><Check name="confirm" required>确认撤销当前任命</Check></Form>
    </details>}
  </Dialog>
}

export function Management({ mode, epoch, refresh, policy, harnesses }: {
  mode: 'members' | 'roles'; epoch: number; refresh: Refresh; policy?: AssistantPolicy; harnesses: HarnessSnapshot[]
}) {
  const [section, setSection] = useState<{ type: 'member'; member?: Member } | { type: 'role' | 'appointment'; id: string }>()
  const [asstEdit, setAsstEdit] = useState<{ policy: AssistantPolicy; clear: boolean }>()
  const [asstNotice, setAsstNotice] = useState<number>()
  const roles = useList<Role>('/roles', epoch)
  const members = useList<Member>('/members', epoch)
  const appointments = useList<Appointment>(mode === 'roles' ? '/appointments' : '', epoch)
  const close = () => setSection(undefined)

  return <main className="management">
    {mode === 'members' ? <>
      <section>
        <div className="section-head">
          <h2>共享成员</h2>
          <div className="actions">
            {policy && <button type="button" className="btn sm ghost" onClick={() => setAsstEdit({ policy, clear: false })}>
              {policy.member_id ? '切换助理 L1' : '设置助理 L1'}
            </button>}
            {policy?.member_id && <button type="button" className="btn sm ghost" onClick={() => setAsstEdit({ policy, clear: true })}>清空助理</button>}
            <button type="button" className="btn sm primary" onClick={() => setSection({ type: 'member' })}>＋ 新增成员</button>
          </div>
        </div>
        {asstNotice !== undefined && <small className="muted" role="status">草稿失效 {asstNotice} 条</small>}
        <ReadStatus {...members} /><ReadStatus {...roles} />
        {members.data?.length === 0 && <p className="muted">暂无成员</p>}
        <div className="cfg-list">
          {members.data?.map(member => <MemberCard key={member.id} member={member} refresh={refresh}
            role={roles.data?.find(r => r.id === member.default_role_id)}
            harness={harnesses.find(h => h.harness === member.harness)}
            isAssistant={policy?.member_id === member.id}
            onEdit={() => setSection({ type: 'member', member })}
            onAssistant={() => policy && setAsstEdit({ policy, clear: false })} />)}
        </div>
      </section>
      <HarnessQuotaSection harnesses={harnesses} members={members.data ?? []} onRefresh={refresh} />
    </> : <>
      <section>
        <div className="section-head">
          <h2>角色模板</h2>
          <button type="button" className="btn sm" onClick={() => setSection({ type: 'role', id: '' })}>＋ 新建角色</button>
        </div>
        <ReadStatus {...roles} />
        {roles.data?.length === 0 && <p className="muted">暂无角色模板</p>}
        <div className="role-grid">
          {roles.data?.map(role => <button type="button" className="role-card" key={role.id} onClick={() => setSection({ type: 'role', id: role.id })}>
            <div className="line">
              <b>{role.name}</b>
              <span className="spacer" />
              <small className="muted mono">v{role.current_revision}</small>
            </div>
            <p>{role.responsibilities || role.principles || role.boundaries || '—'}</p>
          </button>)}
        </div>
      </section>
      <section>
        <AssistantPolicyCard epoch={epoch} refresh={refresh} />
        <div className="section-head" style={{ marginTop: 8 }}>
          <h2>已发布任命</h2>
          <button type="button" className="btn sm primary" onClick={() => setSection({ type: 'appointment', id: '' })}>＋ 发布任命</button>
        </div>
        <ReadStatus {...appointments} /><ReadStatus {...members} />
        {appointments.data?.length === 0 && <p className="muted">暂无任命</p>}
        <div className="cfg-list">
          {appointments.data?.map(item => {
            const memberName = members.data?.find(member => member.id === item.member_id)?.name || item.member_id
            const roleName = roles.data?.find(role => role.id === item.role_id)?.name || item.role_id
            return <article className="cfg-item" key={item.id}>
              <div className="avatar">{initials(memberName)}</div>
              <div className="cfg-main">
                <div className="line">
                  <b>{memberName}</b>
                  <span className="pill gray">{roleName}</span>
                  {item.revoked_at ? <Badge state="cancelled" /> : <span className="pill ok mono">v{item.current_revision}</span>}
                  <span className="spacer" />
                  <button type="button" className="btn sm" onClick={() => setSection({ type: 'appointment', id: item.id })}>详情</button>
                </div>
                <small className="mono">{item.current_revision_id}</small>
              </div>
            </article>
          })}
        </div>
      </section>
    </>}
    {section?.type === 'member' && <MemberEditor member={section.member} roles={roles.data ?? []} harnesses={harnesses} refresh={refresh} done={() => { close(); refresh() }} />}
    {section?.type === 'role' && <RoleEditor id={section.id} close={close} refresh={refresh} />}
    {section?.type === 'appointment' && <AppointmentEditor id={section.id} close={close} refresh={refresh} roles={roles.data ?? []} members={members.data ?? []} />}
    {asstEdit && <PolicyEditorDialog {...asstEdit} epoch={epoch} close={() => setAsstEdit(undefined)} done={stale => {
      setAsstEdit(undefined); setAsstNotice(stale); refresh()
    }} />}
  </main>
}
