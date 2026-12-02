import { useState } from 'react'
import { segment } from '../lib/api'
import { useGet, useList } from '../lib/hooks'
import { quotaSummary } from '../lib/quota'
import type { Appointment, Member, QuotaPoolDetail, Role } from '../lib/types'
import { Check, ReadStatus, value } from './common'

export function assignmentFields(fields: FormData) {
  return { member_id: value(fields, 'member'), appointment_revision_id: value(fields, 'appointment'), unknown_quota_ack: fields.has('quota') }
}

export function Assignment({ epoch, exclude, initial = '', quota = true }: {
  epoch: number; exclude?: string; initial?: string; quota?: boolean
}) {
  const members = useList<Member>('/members?enabled=true', epoch)
  const appointments = useList<Appointment>('/appointments?revoked=false', epoch)
  const roles = useList<Role>('/roles', epoch)
  const [member, setMember] = useState(initial)
  const options = members.data?.filter(item => item.enabled && item.id !== exclude)
  const pool = options?.find(item => item.id === member)?.quota_pool_id
  const detail = useGet<QuotaPoolDetail>(pool ? `/quota-pools/${segment(pool)}?limit=1` : '', epoch)
  const available = quotaSummary(detail.data?.pool, detail.data?.reserved_estimate)
  return <>
    <ReadStatus {...members} /><ReadStatus {...appointments} /><ReadStatus {...roles} />
    <label>承办成员<select name="member" required value={member} onChange={event => setMember(event.target.value)}>
      <option value="">选择成员</option>
      {options?.map(item => <option key={item.id} value={item.id}>{item.name} · {item.model}</option>)}
    </select></label>
    <label>固定任命修订<select key={member} name="appointment" defaultValue="" required>
      <option value="">选择任命</option>
      {appointments.data?.filter(item => item.member_id === member && !item.revoked_at).map(item => <option key={item.id} value={item.current_revision_id}>
        {roles.data?.find(role => role.id === item.role_id)?.name || item.role_id} · v{item.current_revision} · {item.current_revision_id}
      </option>)}
    </select></label>
    {member && <div className="line"><span>{detail.data?.pool.name || '共享额度'}</span><span className="badge" data-state={available.level}>{available.text}</span></div>}
    {quota && <Check name="quota">确认以未知额度启动</Check>}
  </>
}

export function OptionalAssignment({ epoch, label = '发布并立即分配' }: { epoch: number; label?: string }) {
  const [assign, setAssign] = useState(false)
  return <>
    <label className="check"><input name="assign" type="checkbox" checked={assign} onChange={event => setAssign(event.target.checked)} />{label}</label>
    {assign && <Assignment epoch={epoch} />}
  </>
}
