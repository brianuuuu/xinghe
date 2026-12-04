export type List<T> = { items: T[]; next_cursor: string; read_at_seq: number }
export type ErrorInfo = { code: string; message: string; details: unknown; retryable: boolean }
export type Envelope<T> = {
  ok: boolean
  data: T | null
  error: ErrorInfo | null
  meta: { request_id: string; service_generation: number; read_at_seq?: number }
}
export type Session = { principal_id: string; expires_at: string; service_generation: number }
export type SessionExchange = Session & { csrf_token: string; token: string }

export type BusinessState = 'published' | 'submitted' | 'reviewing' | 'needs_revision'
  | 'awaiting_acceptance' | 'accepted' | 'cancelled'
export type RunState = 'queued' | 'starting' | 'running' | 'blocked' | 'stopping' | 'exited' | 'failed' | 'unknown'
export type Harness = 'codex' | 'antigravity'
export type TaskKind = 'execution' | 'review' | 'group' | 'acceptance'
export type Outcome = 'completed' | 'blocked' | 'failed'
export type TaskView = 'all' | 'pending' | 'active' | 'draft' | 'done' | 'cancelled'
export type FixedRef = { revision_id?: string; submission_id?: string; object_hash?: string }
export type ObjectRef = { sha256: string; size: number; media_type: string }
export type ArtifactRef = { path: string; object: ObjectRef }

export type ProjectBinding = {
  project_id: string; local_workdir: string; canonical_workdir: string
  exclude_rules: string[] | null; version: number; updated_at: string
}
type DocumentHead = { id: string; current_revision_id: string; current_revision: number }
export type Project = DocumentHead & {
  project_id: string; name: string; goal: string; background: string; archive_reason: string
  shared_docs: FixedRef[] | null; archived: boolean; is_inbox: boolean; created_at: string; updated_at: string
}
export type ProjectSummary = Project & { binding: ProjectBinding | null; task_count: number }
export type ProjectDoc = DocumentHead & {
  project_id: string; name: string; body: string; archived: boolean; artifact_refs: ArtifactRef[] | null
}
export type Role = DocumentHead & {
  name: string; responsibilities: string; principles: string; boundaries: string; archived: boolean
}
export type Appointment = DocumentHead & {
  member_id: string; role_id: string; role_revision_id: string; responsibilities: string
  methods: string; boundaries: string; issued_by: string; revoked_at: string | null
}
export type Member = {
  id: string; name: string; harness: Harness; model: string; quota_pool_id: string
  default_role_id: string; capabilities: string[] | null; can_be_assistant: boolean; enabled: boolean; version: number
  cli_config: {
    harness: Harness; model: string; reasoning_effort?: string; executable: string
    args: string[] | null; credential_ref: string
    role_title?: string; role_prompt?: string; is_orchestrator?: boolean
  }
}
export type FlowMode = 'step' | 'auto' | 'auto_commit'
export type RunTrace = {
  run_id: string; task_id: string; trigger_message_id?: string; member_id: string
  harness: Harness; model: string; reasoning_effort?: string
  role_title?: string; role_prompt?: string
  command_argv: string[] | null; prompt_text: string; workdir?: string
  git_diff_stat?: string; git_diff_patch?: string; git_commit_sha?: string
  report_revision_id?: string; created_at: string; updated_at: string
}
export type TaskWorkflow = {
  task_id: string; flow_mode: FlowMode
  orchestrator_member_id?: string; worker_member_id?: string; reviewer_member_id?: string
  max_revisions: number; revision_count: number
  current_phase: string; status_note?: string; updated_at: string
}
export type StreamEntry = {
  seq: number; stream: 'stdout' | 'stderr'; kind: 'thinking' | 'command' | 'file' | 'tool' | 'message' | 'result' | 'error' | 'log'
  title: string; detail?: string
}
export type TracedRun = Run & {
  member_name?: string; harness?: Harness; model?: string; reasoning_effort?: string
  trace?: RunTrace | null; stream_entries?: StreamEntry[] | null
}
export type TracedSubmission = Submission & {
  member_name?: string; report_markdown?: string
  git_diff_stat?: string; git_diff_patch?: string; git_commit_sha?: string
}
export type TracedReview = TaskReviewSummary & {
  reviewer_name?: string; report_revision_id?: string; report_markdown?: string; created_at?: string
}
export type TaskTraces = {
  task: Task; revision: Revision; workflow?: TaskWorkflow | null
  children: (TaskRow & { workflow?: TaskWorkflow | null })[]
  messages: Message[]; runs: TracedRun[]; submissions: TracedSubmission[]; reviews: TracedReview[]
  read_at_seq: number
}
export type ChatDispatchResult = {
  task_id: string; run_id: string; message_id: string; change_id: string; revision_id: string
  current_revision: number; spec_revision: number; target_member_id: string; workflow?: TaskWorkflow | null
}
export type ReasoningEffortOption = { effort: string; description?: string }
export type HarnessModel = {
  id: string; display_name: string; description?: string
  default_reasoning_effort?: string; reasoning_efforts: ReasoningEffortOption[] | null
}
export type QuotaWindow = {
  name: string; used_percent: number; remaining_percent: number
  window_seconds: number; reset_at: string | null
}
export type HarnessQuota = {
  source: 'online' | 'local' | 'api_key' | 'missing' | 'invalid' | 'unsupported' | 'error'
  account_label: string; plan_type: string; has_credits: boolean; unlimited: boolean
  credit_balance: string; limit_reached: boolean; windows: QuotaWindow[] | null
  observed_at: string | null; error: string
}
export type HarnessSnapshot = {
  harness: Harness; cli_version: string; available: boolean
  models: HarnessModel[] | null; models_source: string; models_error: string
  quota: HarnessQuota; synced_at: string | null
}
export type CLICapabilities = {
  harness: Harness; version: string; native_executable: string; native_args: string[] | null
  models: string[] | null; supports_schema: boolean; supports_stdin: boolean
}
export type Probe = { probe_id: string; capabilities: CLICapabilities | null }

export type Task = DocumentHead & {
  project_id: string; parent_task_id: string; title: string; kind: TaskKind; owner_member_id: string
  appointment_revision_id: string; business_state: BusinessState; spec_revision: number
  depends_on: string[] | null; file_scope: string[] | null; inputs: FixedRef[] | null
  target_submission_id: string; active_submission_id: string; clarification_pending: boolean
  block_reason: string; block_evidence_refs: FixedRef[] | null; created_at: string; updated_at: string
}
export type TaskRow = Task & { task_id: string; entity_type?: 'task' }
export type TaskSpec = {
  title: string; goal: string; acceptance_criteria: string[] | null; assignment_reason: string
  file_scope: string[] | null; inputs: FixedRef[] | null; depends_on: string[] | null
  presentation?: TaskPresentation
}
export type TaskPresentation = Record<string, unknown>
export type Draft = {
  draft_id: string; task_id: string; project_id: string; base_revision_id: string; version: number
  status: 'editing' | 'published' | 'discarded'; raw_markdown: string
  draft_json: Task & Pick<TaskSpec, 'goal' | 'acceptance_criteria' | 'assignment_reason' | 'presentation'>
  entity_type?: 'draft'; read_at_seq?: number
}
export type TaskDocument = Pick<TaskSpec, 'goal' | 'acceptance_criteria' | 'assignment_reason' | 'presentation'> & { task: Task; summary: string }
export type AssistantPolicy = {
  member_id: string | null; appointment_revision_id: string | null; level: 'L1'; version: number; updated_at: string
}
export type VersionExpectation = {
  target?: string; version?: number; doc_type?: string; doc_id?: string; revision_id?: string
  current_revision?: number; spec_revision?: number; submission_id?: string
}
export type Decision = {
  id: string; decision_id: string; task_id: string; run_id: string; member_id: string; policy_version: number
  kind: 'need_clarification' | 'action_proposal'; status: 'pending_confirm' | 'confirmed' | 'rejected' | 'stale'
  action: string; intent?: string; questions: string[] | null; payload?: unknown; partial_fields?: unknown
  answers?: Record<string, string>; base_refs: VersionExpectation[]; version: number
  confirmed_change_id: string; created_at: string; resolved_at: string | null
}
export type QuotaPool = {
  id: string; quota_pool_id: string; name: string; provider: string; kind: 'window' | 'budget'; unit: string
  limit_value: number | null; used_value: number | null; measurement: 'unknown' | 'estimated' | 'calibrated' | 'reported'
  reserved_estimate?: number
  window_start: string | null; reset_at: string | null; calibrated_at: string | null; version: number; archived: boolean
}
export type UsageRecord = {
  id: string; pool_id: string; member_id: string; run_id: string; cause_id: string
  kind: 'estimate' | 'report' | 'calibration'; amount: number | null; unit: string
  evidence: FixedRef[] | null; created_at: string
}
export type QuotaPoolDetail = {
  pool: QuotaPool; usage_records: UsageRecord[] | null; reserved_estimate: number; observed_at: string | null
  next_cursor: string; read_at_seq: number
}
export type Readiness = { assignable: boolean; summarizable: boolean; acceptable: boolean; reasons: string[] }
export type TaskChild = Pick<TaskDetail, 'task_id' | 'project_id' | 'title' | 'business_state' | 'revision_id'
  | 'current_revision' | 'spec_revision'> & {
  parent_task_id: string; kind: TaskKind; depends_on: string[] | null; active_submission_id: string
  presentation: TaskPresentation | null
}
export type TaskChildrenGraph = { tasks: TaskChild[]; edges: { from: string; to: string }[] | null; readiness: Record<string, Readiness> }
export type TaskReviewSummary = {
  review_task_id: string; target_submission_id: string; reviewer_id: string; business_state: BusinessState
  review_submission_id?: string; outcome?: Outcome; current_target: boolean; valid: boolean
}
type Report = {
  task_id: string; run_id: string; outcome: Outcome; summary: string; artifacts: ArtifactRef[] | null
  checks: { name: string; status: string; evidence: string }[] | null
}
export type Revision = {
  id: string; doc_type: 'project' | 'project_doc' | 'role' | 'appointment' | 'task' | 'review_task' | 'report'
  doc_id: string; rev_num: number; raw_markdown: string; content_sha256: string
  parent_revision_id: string; spec_revision: number; change_id: string; created_at: string
  structured: {
    project: Project | null; project_doc: ProjectDoc | null; role: Role | null
    appointment: Appointment | null; task: TaskDocument | null; report: Report | null
  }
}
export type TaskDetail = {
  task_id: string; project_id: string; title: string; business_state: BusinessState; revision_id: string
  current_revision: number; spec_revision: number; task: Task; revision: Revision; workflow?: TaskWorkflow | null; children: TaskRow[]
  read_at_seq: number; latest_run: Run | null; active_run: Run | null; active_submission: Submission | null
  decisions: Decision[]; reviews: TaskReviewSummary[] | null; readiness: Readiness & { ready: boolean }
}
export type Message = {
  id: string; task_id: string; sender_type: string; sender_id: string; target_type: string; target_id: string
  directive: string; report: string; body: string; refs: FixedRef[] | null; run_id: string; change_id: string; created_at: string
}
export type InquirySummary = {
  business_state: BusinessState; revision_id: string; current_revision: number; spec_revision: number
  active_submission_id: string; clarification_pending: boolean; block_reason: string
  latest_run_id: string; latest_run_state: RunState | ''; latest_progress: Message | null; text: string
}
type FilterPolicy = {
  engine_version: string; case_insensitive: boolean; root_identity: { path: string; device: string; file_id: string }
  policy_hash: string; hard_excludes: string[] | null; sensitive_rules: string[] | null; mode: string
  binding_version: number; exclude_rules: string[] | null; gitignore_refs: ArtifactRef[] | null
  max_files: number; max_file_bytes: number; max_total_bytes: number; max_duration: number
}
export type Submission = {
  id: string; task_id: string; task_revision_id: string; spec_revision: number; appointment_revision_id: string
  run_id: string; member_id: string; lease_epoch: number; outcome: Outcome; input_refs: FixedRef[] | null
  report_revision_id: string; artifact_refs: ArtifactRef[] | null; filter_policy: FilterPolicy
  base_snapshot_hash: string; result_snapshot_hash: string; patch_object_hash: string; observed_git_head: string
  submitted_by: string; change_id: string; created_at: string
}
type ProcessIdentity = { pid: number; creation_time: string; job_id: string; native_executable: string; service_generation: number }
export type Run = {
  id: string; task_id: string; member_id: string; purpose: 'execute' | 'review' | 'inquire' | 'draft'; state: RunState
  authorization_change_id: string; authorization_key?: string; task_revision_id: string; spec_revision: number
  appointment_revision_id: string; lease_epoch: number; service_generation: number; context_refs: FixedRef[] | null
  filter_policy: FilterPolicy; base_snapshot_hash: string; result_snapshot_hash: string; process_identity: ProcessIdentity | null
  stop_requested_at: string | null; exit_code: number | null; last_error_code: string
  created_at: string; started_at: string | null; ended_at: string | null
}
export type RunDetail = Run & {
  lease: { task_id: string; run_id: string; member_id: string; epoch: number; service_generation: number; expires_at: string | null } | null
  trace?: RunTrace | null
  errors: string[]
}
export type LogStream = 'all' | 'stdout' | 'stderr'
export type Logs = { lines: { text: string; line: number; stream: Exclude<LogStream, 'all'> }[]; next_cursor: string }
export type RevisionDiff = {
  from_revision_id: string; to_revision_id: string; unified_diff: string
  fields: { field: string; from: unknown; to: unknown }[] | null
  sections: { section: string; from: string; to: string }[] | null
}
export type StateCursor = { service_generation: number; read_at_seq: number }
export type State = StateCursor & {
  projects: Project[]; tasks: TaskRow[]; drafts: Draft[]; members: Member[]
  roles: Role[]; appointments: Appointment[]; runs: Run[]; assistant_policy: AssistantPolicy
  decisions: Decision[]; quota_pools: QuotaPool[]; harnesses?: HarnessSnapshot[]
  counts: Partial<Record<BusinessState | 'pending', number>> & { pending_decisions: number }
}
export type Event = {
  schema_version: 1; event_id: string; seq: number; service_generation: number; type: string
  cause_id: string; occurred_at: string; aggregate: { type: string; id: string; revision: number }
  data: { change_id: string; revision_id: string; submission_id: string; run_id: string; audit_id: string; service_generation: number; revision: number }
}
export type Published = { task_id: string; revision_id: string; change_id: string; current_revision: number; spec_revision: number; run_id: string }
export type Commit = {
  entity_id: string; change_id: string; revision_ids: string[] | null; run_id: string; submission_id: string
  outbox_seq: number; stop_run_ids: string[] | null; run_stop_status: string; probe_id: string; probe: CLICapabilities | null
  revision_id?: string; current_revision?: number; spec_revision?: number
}
type ManifestFile = { path?: string; sha256: string; size: number }
type Manifest = {
  schema_version: number; status: string; reason: string; created_at: string; verified_at: string
  data_format_version: string; service_generation: number; objects: ManifestFile[] | null; manifest_hash: string
}
export type BackupJob = {
  job_id: string; status: string; manifest_hash?: string; verified_at?: string; errors: string[] | null
  manifest?: Manifest & { backup_id: string; sqlite_version: string; sqlite_source_id: string; database: ManifestFile }
}
export type ExportJob = {
  job_id: string; status: string; verified_count?: number; download_ref?: string; errors: string[] | null
  manifest?: (Manifest & {
    export_id: string; project_id: string; read_at_seq: number; verified_count: number
    files: { path: string; sha256: string; revision_id: string }[] | null
  }) | null
}
