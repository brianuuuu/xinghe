import { useEffect, useState } from 'react'
import { api, errorLabel, segment } from '../lib/api'
import { useGet } from '../lib/hooks'
import type { BackupJob, ExportJob, Project } from '../lib/types'
import { Badge, Dialog, Field, Form, ReadStatus, value } from './common'

const exportKey = 'xinghe.export-jobs'
export function knownExports(): string[] {
  try {
    const data: unknown = JSON.parse(sessionStorage.getItem(exportKey) ?? '[]')
    return Array.isArray(data) ? data.filter((id): id is string => typeof id === 'string') : []
  } catch {
    return []
  }
}
export function rememberExports(ids: string[]) {
  sessionStorage.setItem(exportKey, JSON.stringify(ids))
}

function JobSummary({ job }: { job: BackupJob | ExportJob }) {
  return <div className="drawer-sec">
    <div className="line"><Badge state={job.status} /><code>{job.job_id}</code></div>
    {job.errors?.map(code => <div key={code} className="error" role="alert">{errorLabel(code)}（{code}）</div>)}
    {job.manifest && <details>
      <summary>清单 · {job.manifest.verified_at || job.manifest.created_at}</summary>
      <pre>{JSON.stringify(job.manifest, null, 2)}</pre>
    </details>}
    {'download_ref' in job && job.download_ref && <div>导出目录 <code>{job.download_ref}</code></div>}
  </div>
}

export function Jobs({ project, projects, epoch, exports, addExport, onClose }: {
  project: string; projects: Project[]; epoch: number; exports: string[]; addExport: (id: string) => void; onClose: () => void
}) {
  const [mode, setMode] = useState<'backup' | 'export'>('backup')
  const [poll, setPoll] = useState(0)
  const [backupId, setBackupId] = useState('')
  const [exportId, setExportId] = useState('')
  const backups = useGet<{ items: BackupJob[] | null }>(mode === 'backup' ? '/backups' : '', epoch + poll)
  const backup = useGet<BackupJob>(mode === 'backup' && backupId ? `/backups/${segment(backupId)}` : '', epoch + poll)
  const job = useGet<ExportJob>(mode === 'export' && (exportId || exports[0])
    ? `/exports/full/${segment(exportId || exports[0])}` : '', epoch + poll)

  useEffect(() => {
    const timer = setInterval(() => setPoll(n => n + 1), 2500)
    return () => clearInterval(timer)
  }, [])

  return <Dialog title="备份与导出" onClose={onClose} drawer>
    <nav className="tabs" aria-label="作业类型">
      <button type="button" aria-pressed={mode === 'backup'} onClick={() => setMode('backup')}>一致性备份</button>
      <button type="button" aria-pressed={mode === 'export'} onClick={() => setMode('export')}>完整历史导出</button>
    </nav>
    {mode === 'backup' ? <>
      <div className="drawer-sec">
        <Form submit="请求备份" action={async fields => {
          const job = await api<BackupJob>('/backups', 'POST', { reason: value(fields, 'reason') })
          setBackupId(job.job_id)
          setPoll(n => n + 1)
        }}><Field name="reason">备份原因</Field></Form>
      </div>
      <ReadStatus {...backups} />
      <div className="stack">{backups.data?.items?.map(item => <button type="button" key={item.job_id} className="item"
        aria-pressed={backupId === item.job_id} onClick={() => setBackupId(item.job_id)}>
        <code>{item.job_id}</code><Badge state={item.status} />
      </button>)}</div>
      <ReadStatus {...backup} />{backup.data && <JobSummary job={backup.data} />}
    </> : <>
      <div className="drawer-sec">
        <Form submit="请求导出" action={async fields => {
          const job = await api<ExportJob>('/exports/full', 'POST', { project_id: value(fields, 'project'), reason: value(fields, 'reason') })
          addExport(job.job_id)
          setExportId(job.job_id)
          setPoll(n => n + 1)
        }}>
          <label>导出范围<select name="project" defaultValue={projects.some(item => item.id === project) ? project : ''}>
            <option value="">全库</option>{projects.map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
          </select></label>
          <Field name="reason">导出原因</Field>
        </Form>
      </div>
      <div className="drawer-sec">
        <form key={exportId || exports[0]} onSubmit={event => {
          event.preventDefault()
          const id = value(new FormData(event.currentTarget), 'id').trim()
          if (id) { setExportId(id); setPoll(n => n + 1) }
        }}>
          <label>导出作业 ID<input name="id" list="export-jobs" defaultValue={exportId || exports[0] || ''} required /></label>
          <datalist id="export-jobs">{exports.map(id => <option key={id} value={id} />)}</datalist>
          <div className="form-actions"><button className="btn sm">查询作业</button></div>
        </form>
      </div>
      <ReadStatus {...job} />{job.data && <JobSummary job={job.data} />}
    </>}
  </Dialog>
}
