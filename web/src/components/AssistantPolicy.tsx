import { useState } from 'react'
import { api } from '../lib/api'
import { useGet, useList, type Refresh } from '../lib/hooks'
import type { Appointment, AssistantPolicy as Policy, Member, Role } from '../lib/types'
import { Check, Dialog, Form, ReadStatus, RevisionPreview, value } from './common'

function PolicyEditor({ policy, epoch, close, done, clear }: {
  policy: Policy; epoch: number; close: () => void; done: (stale: number) => void; clear: boolean
}) {
  const members = useList<Member>(clear ? '' : '/members?enabled=true', epoch)
  const appointments = useList<Appointment>(clear ? '' : '/appointments?revoked=false', epoch)
  const roles = useList<Role>(clear ? '' : '/roles', epoch)
  const [member, setMember] = useState('')
  const eligible = members.data?.filter(item => item.enabled && item.can_be_assistant
    && appointments.data?.some(appointment => appointment.member_id === item.id && !appointment.revoked_at))
  return <Dialog title={clear ? '清空助理' : '切换助理'} onClose={close}>
    <ReadStatus {...members} /><ReadStatus {...appointments} /><ReadStatus {...roles} />
    <Form submit={clear ? '确认清空' : '保存助理'} action={async fields => {
      const result = await api<Policy & { stale_decisions: number }>('/assistant/policy', 'PUT', {
        expected_version: policy.version, level: 'L1', member_id: clear ? null : member,
        appointment_revision_id: clear ? null : value(fields, 'appointment'),
      })
      done(result.stale_decisions)
    }}>
      {clear ? <Check name="clear" required>切换为手动模式</Check> : <>
        <label>助理成员<select value={member} onChange={event => setMember(event.target.value)} required>
          <option value="">选择成员</option>
          {eligible?.map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
        </select></label>
        <label>固定任命<select key={member} name="appointment" required defaultValue="">
          <option value="">选择任命</option>
          {appointments.data?.filter(item => item.member_id === member && !item.revoked_at).map(item =>
            <option key={item.id} value={item.current_revision_id}>{roles.data?.find(role => role.id === item.role_id)?.name || item.role_id} · v{item.current_revision}</option>)}
        </select></label>
      </>}
    </Form>
  </Dialog>
}

export function AssistantPolicy({ epoch, refresh }: { epoch: number; refresh: Refresh }) {
  const policy = useGet<Policy>('/assistant/policy', epoch)
  const members = useList<Member>('/members', epoch)
  const [edit, setEdit] = useState<{ policy: Policy; clear: boolean }>()
  const [preview, setPreview] = useState('')
  const [notice, setNotice] = useState<number>()
  const current = policy.data
  return <section className="content-pane stack">
    <h1>助理策略</h1>
    <ReadStatus {...policy} /><ReadStatus {...members} />
    {current && <div className="panel-card stack">
      <dl className="facts">
        <dt>当前助理</dt><dd>{current.member_id ? members.data?.find(member => member.id === current.member_id)?.name || current.member_id : '无助理 · 手动模式'}</dd>
        <dt>固定任命</dt><dd>{current.appointment_revision_id ? <button onClick={() => setPreview(current.appointment_revision_id!)}>{current.appointment_revision_id}</button> : '—'}</dd>
        <dt>等级</dt><dd>L1 · L2 / L3 未开放</dd>
        <dt>策略版本</dt><dd>v{current.version}</dd>
      </dl>
      <div className="actions">
        <button onClick={() => setEdit({ policy: current, clear: false })}>{current.member_id ? '切换助理' : '设置助理'}</button>
        {current.member_id && <button className="danger" onClick={() => setEdit({ policy: current, clear: true })}>清空助理</button>}
      </div>
      {notice !== undefined && <p role="status">草稿失效 {notice} 条</p>}
    </div>}
    {edit && <PolicyEditor {...edit} epoch={epoch} close={() => setEdit(undefined)} done={stale => {
      setEdit(undefined); setNotice(stale); policy.retry(); refresh()
    }} />}
    {preview && <Dialog title="固定任命" onClose={() => setPreview('')} drawer><RevisionPreview id={preview} /></Dialog>}
  </section>
}
