import { useState } from 'react'
import { api, segment } from '../lib/api'
import { useAction, useGet, useList, type Refresh } from '../lib/hooks'
import { effortLabel, harnessName } from '../lib/quota'
import type { Harness, HarnessSnapshot, Member, Probe, Revision, Role } from '../lib/types'
import { Badge, Check, Dialog, ErrorBox, Field, Form, initials, lines, ReadStatus, value } from './common'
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
  const [roleId, setRoleId] = useState(member?.default_role_id ?? '')
  const [roleTitle, setRoleTitle] = useState(member?.cli_config.role_title ?? '')
  const [rolePrompt, setRolePrompt] = useState(member?.cli_config.role_prompt ?? '')
  const [isOrchestrator, setIsOrchestrator] = useState(Boolean(member?.cli_config.is_orchestrator))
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

  function applyRolePreset(nextRoleId: string) {
    setRoleId(nextRoleId)
    const preset = roles.find(r => r.id === nextRoleId)
    if (!preset) return
    setRoleTitle(preset.name)
    const parts = [preset.responsibilities, preset.principles, preset.boundaries].filter(Boolean)
    if (parts.length > 0) setRolePrompt(parts.join('\n\n'))
    if (preset.id === 'assistant') setIsOrchestrator(true)
  }

  return <Dialog title={member ? `编辑成员 · ${member.name}` : '新增成员'} onClose={done}>
    <Form submit={member ? '保存成员' : '创建成员'} action={async fields => {
      const chosenModel = member ? member.model : (models.length > 0 ? model : value(fields, 'model').trim())
      const config = {
        name: value(fields, 'name'),
        default_role_id: roleId,
        quota_pool_id: member?.quota_pool_id ?? '',
        cli_config: {
          executable: value(fields, 'executable'),
          args: lines(value(fields, 'args')),
          reasoning_effort: effort,
          credential_ref: value(fields, 'credential_ref'),
          role_title: roleTitle.trim(),
          role_prompt: rolePrompt.trim(),
          is_orchestrator: isOrchestrator,
        },
        can_be_assistant: isOrchestrator || Boolean(member?.can_be_assistant),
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
        <label>角色预设<select value={roleId} onChange={event => applyRolePreset(event.target.value)}>
          <option value="">自定义</option>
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

      <label>角色名<input value={roleTitle} onChange={e => setRoleTitle(e.target.value)} /></label>
      <label>角色设定<textarea rows={4} value={rolePrompt} onChange={e => setRolePrompt(e.target.value)} /></label>
      <label className="check">
        <input type="checkbox" checked={isOrchestrator} onChange={e => setIsOrchestrator(e.target.checked)} />
        <span>设为默认总控 / 审核者</span>
      </label>

      <details>
        <summary>CLI 高级配置</summary>
        <div className="stack">
          <Field name="executable" initial={member?.cli_config.executable}>可执行文件</Field>
          <Field name="args" initial={member?.cli_config.args?.join('\n')} multi>参数（每行一个）</Field>
          <Field name="credential_ref" initial={member?.cli_config.credential_ref} placeholder="env:VARIABLE">凭据引用</Field>
        </div>
      </details>
    </Form>
  </Dialog>
}

function MemberCard({ member, role, harness, onEdit, refresh }: {
  member: Member; role?: Role; harness?: HarnessSnapshot; onEdit: () => void; refresh: Refresh
}) {
  const action = useAction()
  const [probe, setProbe] = useState<Probe>()
  const effort = member.cli_config.reasoning_effort
  const roleLabel = member.cli_config.role_title || role?.name
  return <article className="cfg-item">
    <div className="avatar">{initials(member.name)}</div>
    <div className="cfg-main">
      <div className="line">
        <b>{member.name}</b>
        <Badge state={member.enabled ? 'enabled' : 'disabled'} />
        {member.cli_config.is_orchestrator && <span className="pill brand">总控</span>}
        {roleLabel && <span className="pill gray">{roleLabel}</span>}
      </div>
      <small className="mono">{[member.harness, member.model, effort].filter(Boolean).join(' · ')}</small>
      {member.cli_config.role_prompt && <small style={{ color: 'var(--text-sub)' }}>{member.cli_config.role_prompt.slice(0, 120)}{member.cli_config.role_prompt.length > 120 ? '…' : ''}</small>}
      <div className="line">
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
        <dt>版本</dt><dd>{probe.capabilities?.version || '—'}</dd>
        <dt>可执行文件</dt><dd><code>{probe.capabilities?.native_executable || '—'}</code></dd>
      </dl>}
    </div>
  </article>
}

function RoleEditor({ id, close, refresh }: { id: string; close: () => void; refresh: Refresh }) {
  const role = useGet<{ structured: Revision['structured'] }>(id ? `/roles/${segment(id)}` : '', 0)
  const baseline = role.data?.structured.role
  return <Dialog title={id ? '编辑角色预设' : '新建角色预设'} onClose={close} drawer>
    <ReadStatus {...role} />
    {(!id || baseline) && <Form submit={id ? '保存预设' : '创建预设'} action={async fields => {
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
      {baseline && <Check name="keep" initial>保存为新修订</Check>}
    </Form>}
  </Dialog>
}

function RolePresetsDrawer({ roles, onEdit, onClose }: {
  roles: Role[]; onEdit: (id: string) => void; onClose: () => void
}) {
  return <Dialog title="角色预设" onClose={onClose} drawer>
    <div className="line">
      <span className="muted">共 {roles.length} 个预设</span>
      <span className="spacer" />
      <button type="button" className="btn sm primary" onClick={() => onEdit('')}>＋ 新建预设</button>
    </div>
    <div className="stack">
      {roles.map(role => <button type="button" className="role-card" key={role.id} onClick={() => onEdit(role.id)}>
        <div className="line">
          <b>{role.name}</b>
          <span className="spacer" />
          <small className="muted mono">v{role.current_revision}</small>
        </div>
        <p>{role.responsibilities || role.principles || role.boundaries || '—'}</p>
      </button>)}
    </div>
  </Dialog>
}

export function Management({ epoch, refresh, harnesses }: {
  epoch: number; refresh: Refresh; harnesses: HarnessSnapshot[]
}) {
  const [section, setSection] = useState<{ type: 'member'; member?: Member } | { type: 'roles' } | { type: 'role'; id: string }>()
  const roles = useList<Role>('/roles', epoch)
  const members = useList<Member>('/members', epoch)
  const close = () => setSection(undefined)

  return <main className="management">
    <section>
      <div className="section-head">
        <h2>团队成员</h2>
        <div className="actions">
          <button type="button" className="btn sm ghost" onClick={() => setSection({ type: 'roles' })}>角色预设</button>
          <button type="button" className="btn sm primary" onClick={() => setSection({ type: 'member' })}>＋ 新增成员</button>
        </div>
      </div>
      <ReadStatus {...members} /><ReadStatus {...roles} />
      {members.data?.length === 0 && <div className="empty-card">
        <span>暂无成员</span>
        <button type="button" className="btn sm primary" onClick={() => setSection({ type: 'member' })}>＋ 新增成员</button>
      </div>}
      <div className="cfg-list">
        {members.data?.map(member => <MemberCard key={member.id} member={member} refresh={refresh}
          role={roles.data?.find(r => r.id === member.default_role_id)}
          harness={harnesses.find(h => h.harness === member.harness)}
          onEdit={() => setSection({ type: 'member', member })} />)}
      </div>
    </section>

    <HarnessQuotaSection harnesses={harnesses} members={members.data ?? []} onRefresh={refresh} />

    {section?.type === 'member' && <MemberEditor member={section.member} roles={roles.data ?? []} harnesses={harnesses} refresh={refresh} done={() => { close(); refresh() }} />}
    {section?.type === 'roles' && <RolePresetsDrawer roles={roles.data ?? []} onEdit={id => setSection({ type: 'role', id })} onClose={close} />}
    {section?.type === 'role' && <RoleEditor id={section.id} close={() => setSection({ type: 'roles' })} refresh={refresh} />}
  </main>
}
