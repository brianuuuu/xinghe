import { useState } from 'react'
import { api, APIError, segment, uploadArtifact } from '../lib/api'
import { useGet, useList, type Refresh } from '../lib/hooks'
import type { ArtifactRef, Commit, ProjectBinding, ProjectDoc, ProjectSummary } from '../lib/types'
import { ArtifactLinks, Badge, Check, Dialog, Field, Form, lines, Markdown, ReadStatus, value } from './common'

export function NewProject({ refresh, onClose, onCreated }: {
  refresh: Refresh; onClose: () => void; onCreated: (id: string) => void
}) {
  return <Dialog title="新建项目" onClose={onClose}>
    <Form submit="创建项目" action={async fields => {
      const local_workdir = value(fields, 'workdir').trim()
      const result = await api<Commit>('/projects', 'POST', {
        name: value(fields, 'name'), goal: value(fields, 'goal'),
        ...(local_workdir ? { binding: { local_workdir, exclude_rules: [] } } : {}),
      })
      refresh()
      onCreated(result.entity_id)
    }}>
      <Field name="name" required placeholder="例如：xinghe">名称</Field>
      <Field name="goal" multi placeholder="持续目标与边界">目标</Field>
      <Field name="workdir" placeholder="例如：D:\code\project">工作目录（可选）</Field>
    </Form>
  </Dialog>
}

function Unbind({ project, binding, close, done }: {
  project: ProjectSummary; binding: ProjectBinding; close: () => void; done: () => void
}) {
  return <Dialog title="审批解绑工作目录" onClose={close}>
    <dl className="facts">
      <dt>项目</dt><dd>{project.name} <code className="muted">{project.id}</code></dd>
      <dt>目录</dt><dd><code>{binding.canonical_workdir}</code></dd>
      <dt>影响</dt><dd>解除该项目的执行目录绑定，磁盘文件保留。</dd>
      <dt>绑定版本</dt><dd className="mono">v{binding.version}</dd>
    </dl>
    <Form submit="批准解绑" danger action={async fields => {
      const reason = value(fields, 'reason').trim()
      if (!reason || !fields.has('confirm')) {
        throw new APIError('deletion_approval_required', 403)
      }
      await api(`/projects/${segment(project.id)}/binding`, 'DELETE', {
        expected_version: binding.version, reason,
        approval: { operation: 'delete_binding', project_id: project.id, version: binding.version, confirmed: true },
      })
      done()
    }}>
      <Field name="reason" required multi>解绑原因</Field>
      <Check name="confirm" required>批准解除此绑定</Check>
    </Form>
  </Dialog>
}

type DocContent = {
  revision_id: string; raw_markdown: string; content_sha256: string; read_at_seq: number
  structured: { ProjectDoc: { Body: string; ArtifactRefs: { Path: string; Object: { SHA256: string; Size: number; MediaType: string } }[] | null } | null }
}

function SharedDoc({ path, doc, epoch, done }: { path: string; doc?: ProjectDoc; epoch: number; done: () => void }) {
  const request = useGet<DocContent>(doc ? `/revisions/${segment(doc.current_revision_id)}` : '', epoch)
  const [mode, setMode] = useState<'edit' | 'archive' | 'preview'>(doc ? 'preview' : 'edit')
  const [pendingArtifact, setPendingArtifact] = useState<ArtifactRef>()
  const existing = request.data?.structured.ProjectDoc?.ArtifactRefs?.map(file => ({
    path: file.Path,
    object: { sha256: file.Object.SHA256, size: file.Object.Size, media_type: file.Object.MediaType },
  })) ?? []

  return <section className="drawer-sec">
    {doc && <nav className="tabs" aria-label="资料动作">
      <button type="button" aria-pressed={mode === 'preview'} onClick={() => setMode('preview')}>预览</button>
      {!doc.archived && <>
        <button type="button" aria-pressed={mode === 'edit'} onClick={() => setMode('edit')}>修订</button>
        <button type="button" aria-pressed={mode === 'archive'} onClick={() => setMode('archive')}>归档</button>
      </>}
    </nav>}
    <ReadStatus {...request} />
    {mode === 'preview' && doc && request.data && <>
      <Markdown source={request.data.raw_markdown} />
      <ArtifactLinks artifacts={existing} context={{ revisionId: doc.current_revision_id }} />
    </>}
    {mode === 'edit' && (!doc || request.data) && <Form submit={doc ? '保存修订' : '添加资料'} action={async fields => {
      const file = fields.get('attachment')
      let attachment = pendingArtifact
      if (file instanceof File && file.name && (!attachment || attachment.path !== file.name)) {
        attachment = { path: file.name, object: await uploadArtifact(file) }
        setPendingArtifact(attachment)
      }
      const artifact_refs = attachment ? [...existing.filter(file => file.path !== attachment.path), attachment] : existing
      await api(doc ? `${path}/${segment(doc.id)}` : path, doc ? 'PATCH' : 'POST', {
        name: value(fields, 'name'), body: value(fields, 'body'),
        ...(attachment ? { artifact_refs } : {}), ...(doc ? { expected_revision: doc.current_revision } : {}),
      })
      done()
    }}>
      <Field name="name" initial={doc?.name} required>资料名称</Field>
      <Field name="body" initial={request.data?.structured.ProjectDoc?.Body} multi>Markdown 正文</Field>
      <label>追加附件<input name="attachment" type="file" onChange={() => setPendingArtifact(undefined)} /></label>
    </Form>}
    {mode === 'archive' && doc && <Form submit="归档资料" danger action={async fields => {
      await api(`${path}/${segment(doc.id)}`, 'DELETE', {
        expected_revision: doc.current_revision, reason: value(fields, 'reason'),
      })
      done()
    }}><Field name="reason" required>归档原因</Field></Form>}
  </section>
}

type DocChoice = { doc: ProjectDoc | null }

export function ProjectSettings({ project, epoch, refresh, onClose }: {
  project: ProjectSummary; epoch: number; refresh: Refresh; onClose: () => void
}) {
  const path = `/projects/${segment(project.id)}`
  const [tab, setTab] = useState<'project' | 'binding' | 'docs'>('project')
  const [unbind, setUnbind] = useState<ProjectBinding>()
  const [docChoice, setDocChoice] = useState<DocChoice>()
  const [showArchived, setShowArchived] = useState(false)
  const [localEpoch, setLocalEpoch] = useState(0)
  const [baseline, setBaseline] = useState(project)
  const live = useGet<ProjectSummary>(path, epoch + localEpoch)
  const docs = useList<ProjectDoc>(tab === 'docs' ? `${path}/docs` : '', epoch + localEpoch)

  function updated() {
    refresh()
    setLocalEpoch(n => n + 1)
  }
  if (unbind) return <Unbind project={project} binding={unbind} close={() => setUnbind(undefined)} done={() => {
    setUnbind(undefined)
    updated()
  }} />
  const binding = live.data?.binding
  const archived = live.data?.archived ?? baseline.archived

  return <Dialog title={`项目设置 · ${project.name}`} onClose={onClose} drawer>
    <nav className="tabs" aria-label="项目设置">
      <button type="button" aria-pressed={tab === 'project'} onClick={() => { setBaseline(live.data ?? baseline); setTab('project') }}>基本信息</button>
      <button type="button" aria-pressed={tab === 'binding'} onClick={() => setTab('binding')}>工作目录</button>
      <button type="button" aria-pressed={tab === 'docs'} onClick={() => setTab('docs')}>共享资料</button>
    </nav>
    <ReadStatus {...live} />
    {tab === 'project' && live.data && <>
      <div className="drawer-sec">
        <Form key={baseline.current_revision} submit="保存项目" action={async fields => {
          await api(path, 'PATCH', { name: value(fields, 'name'), goal: value(fields, 'goal'), expected_revision: baseline.current_revision })
          refresh()
          onClose()
        }}>
          <Field name="name" initial={baseline.name} required>名称</Field>
          <Field name="goal" initial={baseline.goal} multi>目标</Field>
        </Form>
      </div>
      {!baseline.is_inbox && <details className="drawer-sec">
        <summary>{archived ? '恢复项目' : '归档项目'}</summary>
        <Form key={live.data.current_revision} submit={archived ? '恢复项目' : '归档项目'} danger={!archived}
          action={async fields => {
            await api(path, archived ? 'PATCH' : 'DELETE', {
              expected_revision: live.data!.current_revision,
              ...(archived ? { archived: false } : { reason: value(fields, 'reason') }),
            })
            refresh()
            onClose()
          }}>
          {!archived && <Field name="reason" required>归档原因</Field>}
        </Form>
      </details>}
    </>}
    {tab === 'binding' && live.data && <div className="drawer-sec">
      {binding && <dl className="facts">
        <dt>实际目录</dt><dd><code>{binding.canonical_workdir}</code></dd>
        <dt>版本</dt><dd className="mono">v{binding.version}</dd>
      </dl>}
      <Form key={binding?.version ?? 0} submit="保存绑定" action={async fields => {
        await api(`${path}/binding`, 'PUT', {
          expected_version: binding?.version ?? 0, local_workdir: value(fields, 'workdir'), exclude_rules: lines(value(fields, 'exclude')),
        })
        updated()
      }}>
        <Field name="workdir" initial={binding?.local_workdir} required>本机工作目录</Field>
        <Field name="exclude" initial={binding?.exclude_rules?.join('\n')} multi>排除规则（每行一条）</Field>
      </Form>
      {binding && <div className="actions">
        <button type="button" className="btn sm danger" onClick={() => setUnbind(binding)}>申请解绑</button>
      </div>}
    </div>}
    {tab === 'docs' && <>
      <div className="line">
        <button type="button" className="btn sm primary" disabled={archived} onClick={() => setDocChoice({ doc: null })}>＋ 添加资料</button>
        <button type="button" className={showArchived ? 'btn sm' : 'btn sm ghost'} aria-pressed={showArchived} onClick={() => setShowArchived(!showArchived)}>显示归档</button>
      </div>
      <ReadStatus {...docs} />
      <div className="stack">
        {docs.data?.filter(doc => showArchived || !doc.archived).map(doc => <button type="button"
          className="item" key={doc.id} aria-pressed={docChoice?.doc?.id === doc.id} onClick={() => setDocChoice({ doc })}>
          <strong>{doc.name}</strong>{doc.archived ? <Badge state="archived" /> : <small className="muted mono">v{doc.current_revision}</small>}
        </button>)}
      </div>
      {docChoice && <SharedDoc key={docChoice.doc?.id ?? 'new'} path={`${path}/docs`}
        doc={docChoice.doc ? { ...docChoice.doc, archived: docChoice.doc.archived || archived } : undefined} epoch={localEpoch}
        done={() => { setDocChoice(undefined); updated() }} />}
    </>}
  </Dialog>
}
