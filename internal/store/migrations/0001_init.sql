CREATE TABLE schema_migrations (
  version INTEGER PRIMARY KEY, checksum TEXT NOT NULL, applied_at TEXT NOT NULL
);
CREATE TABLE system_meta (
  key TEXT PRIMARY KEY CHECK(key IN ('service_generation','init_completed_at','data_format_version')),
  value TEXT NOT NULL
);
CREATE TABLE changes (
  id TEXT PRIMARY KEY, principal_id TEXT NOT NULL, action TEXT NOT NULL,
  entity_type TEXT NOT NULL, entity_id TEXT NOT NULL,
  before_refs_json TEXT NOT NULL CHECK(json_valid(before_refs_json)),
  after_refs_json TEXT NOT NULL CHECK(json_valid(after_refs_json)),
  reason TEXT NOT NULL, request_sha256 TEXT NOT NULL, created_at TEXT NOT NULL
);
CREATE TABLE revisions (
  id TEXT PRIMARY KEY,
  doc_type TEXT NOT NULL CHECK(doc_type IN ('project','project_doc','role','appointment','task','review_task','report')),
  doc_id TEXT NOT NULL, rev_num INTEGER NOT NULL CHECK(rev_num > 0),
  structured_json TEXT NOT NULL CHECK(json_valid(structured_json)), raw_markdown TEXT NOT NULL,
  content_sha256 TEXT NOT NULL CHECK(length(content_sha256)=64),
  parent_revision_id TEXT REFERENCES revisions(id), spec_revision INTEGER NOT NULL CHECK(spec_revision > 0),
  change_id TEXT NOT NULL REFERENCES changes(id) DEFERRABLE INITIALLY DEFERRED,
  created_at TEXT NOT NULL, UNIQUE(doc_type, doc_id, rev_num)
);
CREATE TABLE projects (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1)),
  is_inbox INTEGER NOT NULL DEFAULT 0 CHECK(is_inbox IN (0,1)),
  current_revision_id TEXT NOT NULL REFERENCES revisions(id) DEFERRABLE INITIALLY DEFERRED,
  current_revision INTEGER NOT NULL CHECK(current_revision > 0), created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX projects_one_inbox ON projects(is_inbox) WHERE is_inbox=1;
CREATE TABLE project_bindings (
  project_id TEXT PRIMARY KEY REFERENCES projects(id), local_workdir TEXT NOT NULL,
  canonical_workdir TEXT NOT NULL, exclude_rules_json TEXT NOT NULL CHECK(json_valid(exclude_rules_json)),
  version INTEGER NOT NULL CHECK(version > 0), updated_at TEXT NOT NULL
);
CREATE TABLE project_shared_docs (
  id TEXT PRIMARY KEY, project_id TEXT NOT NULL REFERENCES projects(id), name TEXT NOT NULL,
  current_revision_id TEXT NOT NULL REFERENCES revisions(id) DEFERRABLE INITIALLY DEFERRED,
  current_revision INTEGER NOT NULL CHECK(current_revision > 0), archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1))
);
CREATE INDEX project_docs_by_project ON project_shared_docs(project_id, archived);
CREATE TABLE roles (
  id TEXT PRIMARY KEY, name TEXT NOT NULL,
  current_revision_id TEXT NOT NULL REFERENCES revisions(id) DEFERRABLE INITIALLY DEFERRED,
  current_revision INTEGER NOT NULL CHECK(current_revision > 0), archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1))
);
CREATE TABLE quota_pools (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, provider TEXT NOT NULL,
  kind TEXT NOT NULL CHECK(kind IN ('window','budget')), unit TEXT NOT NULL,
  limit_value REAL CHECK(limit_value >= 0), used_value REAL CHECK(used_value >= 0),
  measurement TEXT NOT NULL CHECK(measurement IN ('unknown','estimated','calibrated','reported')),
  window_start TEXT, reset_at TEXT, calibrated_at TEXT,
  version INTEGER NOT NULL CHECK(version > 0), archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1))
);
CREATE TABLE members (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, harness TEXT NOT NULL CHECK(harness IN ('codex','antigravity')),
  model TEXT NOT NULL, quota_pool_id TEXT REFERENCES quota_pools(id), default_role_id TEXT REFERENCES roles(id),
  capabilities_json TEXT NOT NULL CHECK(json_valid(capabilities_json)),
  cli_config_json TEXT NOT NULL CHECK(json_valid(cli_config_json)),
  can_be_assistant INTEGER NOT NULL CHECK(can_be_assistant IN (0,1)),
  enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)), version INTEGER NOT NULL CHECK(version > 0)
);
CREATE TABLE appointments (
  id TEXT PRIMARY KEY, member_id TEXT NOT NULL REFERENCES members(id), role_id TEXT NOT NULL REFERENCES roles(id),
  current_revision_id TEXT NOT NULL REFERENCES revisions(id) DEFERRABLE INITIALLY DEFERRED,
  current_revision INTEGER NOT NULL CHECK(current_revision > 0), revoked_at TEXT
);
CREATE INDEX appointments_by_member ON appointments(member_id, role_id);
CREATE TABLE tasks (
  id TEXT PRIMARY KEY, project_id TEXT NOT NULL REFERENCES projects(id), parent_task_id TEXT REFERENCES tasks(id),
  kind TEXT NOT NULL CHECK(kind IN ('execution','review','group','acceptance')), title TEXT NOT NULL,
  owner_member_id TEXT REFERENCES members(id), appointment_revision_id TEXT REFERENCES revisions(id),
  business_state TEXT NOT NULL CHECK(business_state IN ('published','submitted','reviewing','needs_revision','awaiting_acceptance','accepted','cancelled')),
  current_revision_id TEXT NOT NULL REFERENCES revisions(id) DEFERRABLE INITIALLY DEFERRED,
  current_revision INTEGER NOT NULL CHECK(current_revision > 0), spec_revision INTEGER NOT NULL CHECK(spec_revision > 0),
  depends_on_json TEXT NOT NULL CHECK(json_valid(depends_on_json)), file_scope_json TEXT NOT NULL CHECK(json_valid(file_scope_json)),
  inputs_json TEXT NOT NULL CHECK(json_valid(inputs_json)),
  target_submission_id TEXT REFERENCES submissions(id) DEFERRABLE INITIALLY DEFERRED,
  active_submission_id TEXT REFERENCES submissions(id) DEFERRABLE INITIALLY DEFERRED,
  clarification_pending INTEGER NOT NULL DEFAULT 0 CHECK(clarification_pending IN (0,1)),
  block_reason TEXT, block_evidence_refs_json TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(block_evidence_refs_json)),
  created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
  CHECK(parent_task_id IS NULL OR parent_task_id != id),
  CHECK(kind != 'review' OR (target_submission_id IS NOT NULL AND file_scope_json='[]')),
  CHECK((owner_member_id IS NULL) = (appointment_revision_id IS NULL))
);
CREATE INDEX tasks_by_project_state ON tasks(project_id, business_state, updated_at, id);
CREATE INDEX tasks_by_parent ON tasks(parent_task_id);
CREATE TABLE task_drafts (
  id TEXT PRIMARY KEY, project_id TEXT NOT NULL REFERENCES projects(id), parent_task_id TEXT REFERENCES tasks(id),
  task_id TEXT REFERENCES tasks(id), base_revision_id TEXT REFERENCES revisions(id),
  draft_json TEXT NOT NULL CHECK(json_valid(draft_json)), raw_markdown TEXT NOT NULL DEFAULT '',
  version INTEGER NOT NULL CHECK(version > 0), status TEXT NOT NULL CHECK(status IN ('editing','published','discarded')),
  created_by TEXT NOT NULL, updated_at TEXT NOT NULL
);
CREATE TABLE assistant_policies (
  id INTEGER PRIMARY KEY CHECK(id=1), member_id TEXT REFERENCES members(id),
  appointment_revision_id TEXT REFERENCES revisions(id), level TEXT NOT NULL CHECK(level='L1'),
  version INTEGER NOT NULL CHECK(version > 0), updated_at TEXT NOT NULL,
  CHECK((member_id IS NULL) = (appointment_revision_id IS NULL))
);
CREATE TABLE assistant_action_drafts (
  id TEXT PRIMARY KEY, task_id TEXT REFERENCES tasks(id), run_id TEXT REFERENCES runs(id),
  member_id TEXT REFERENCES members(id), policy_version INTEGER NOT NULL,
  kind TEXT NOT NULL CHECK(kind IN ('need_clarification','action_proposal')),
  status TEXT NOT NULL CHECK(status IN ('pending_confirm','confirmed','rejected','stale')),
  action TEXT NOT NULL, payload_json TEXT NOT NULL CHECK(json_valid(payload_json)),
  base_refs_json TEXT NOT NULL CHECK(json_valid(base_refs_json)),
  version INTEGER NOT NULL CHECK(version > 0), confirmed_change_id TEXT REFERENCES changes(id),
  created_at TEXT NOT NULL, resolved_at TEXT
);
CREATE INDEX decisions_pending ON assistant_action_drafts(status, task_id, created_at);
CREATE TABLE runs (
  id TEXT PRIMARY KEY, task_id TEXT REFERENCES tasks(id), member_id TEXT NOT NULL REFERENCES members(id),
  purpose TEXT NOT NULL CHECK(purpose IN ('execute','review','inquire','draft')),
  state TEXT NOT NULL CHECK(state IN ('queued','starting','running','blocked','stopping','exited','failed','unknown')),
  authorization_change_id TEXT NOT NULL REFERENCES changes(id), authorization_key TEXT NOT NULL UNIQUE,
  task_revision_id TEXT REFERENCES revisions(id), spec_revision INTEGER CHECK(spec_revision > 0),
  appointment_revision_id TEXT NOT NULL REFERENCES revisions(id), lease_epoch INTEGER CHECK(lease_epoch > 0),
  service_generation INTEGER NOT NULL CHECK(service_generation > 0),
  context_refs_json TEXT NOT NULL CHECK(json_valid(context_refs_json)),
  filter_policy_json TEXT CHECK(filter_policy_json IS NULL OR json_valid(filter_policy_json)),
  base_snapshot_hash TEXT, result_snapshot_hash TEXT,
  process_identity_json TEXT CHECK(process_identity_json IS NULL OR json_valid(process_identity_json)),
  stop_requested_at TEXT, exit_code INTEGER, last_error_code TEXT,
  created_at TEXT NOT NULL, started_at TEXT, ended_at TEXT
);
CREATE INDEX runs_by_task ON runs(task_id, created_at, id);
CREATE TABLE submissions (
  id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES tasks(id),
  task_revision_id TEXT NOT NULL REFERENCES revisions(id), spec_revision INTEGER NOT NULL CHECK(spec_revision > 0),
  appointment_revision_id TEXT NOT NULL REFERENCES revisions(id), run_id TEXT NOT NULL UNIQUE REFERENCES runs(id),
  member_id TEXT NOT NULL REFERENCES members(id), lease_epoch INTEGER NOT NULL CHECK(lease_epoch > 0),
  outcome TEXT NOT NULL CHECK(outcome IN ('completed','blocked','failed')),
  input_refs_json TEXT NOT NULL CHECK(json_valid(input_refs_json)), report_revision_id TEXT NOT NULL REFERENCES revisions(id),
  artifact_refs_json TEXT NOT NULL CHECK(json_valid(artifact_refs_json)),
  filter_policy_json TEXT NOT NULL CHECK(json_valid(filter_policy_json)),
  base_snapshot_hash TEXT, result_snapshot_hash TEXT, patch_object_hash TEXT, observed_git_head TEXT,
  submitted_by TEXT NOT NULL, change_id TEXT NOT NULL REFERENCES changes(id), created_at TEXT NOT NULL,
  CHECK((base_snapshot_hash IS NULL) = (result_snapshot_hash IS NULL))
);
CREATE INDEX submissions_by_task ON submissions(task_id, created_at, id);
CREATE TABLE usage_records (
  id TEXT PRIMARY KEY, pool_id TEXT NOT NULL REFERENCES quota_pools(id), member_id TEXT REFERENCES members(id),
  run_id TEXT REFERENCES runs(id), cause_id TEXT NOT NULL UNIQUE,
  kind TEXT NOT NULL CHECK(kind IN ('estimate','report','calibration')), amount REAL, unit TEXT NOT NULL,
  evidence_json TEXT NOT NULL CHECK(json_valid(evidence_json)), created_at TEXT NOT NULL
);
CREATE TABLE messages (
  id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES tasks(id),
  sender_type TEXT NOT NULL CHECK(sender_type IN ('admin','member','system')), sender_id TEXT NOT NULL,
  target_type TEXT NOT NULL CHECK(target_type IN ('admin','member')), target_id TEXT NOT NULL,
  kind TEXT NOT NULL CHECK(kind IN ('assign','inquire_static','inquire_wake','supplement','return','cancel','deliver','report','help_block')),
  body TEXT NOT NULL, refs_json TEXT NOT NULL CHECK(json_valid(refs_json)),
  run_id TEXT REFERENCES runs(id), change_id TEXT REFERENCES changes(id), created_at TEXT NOT NULL,
  CHECK(NOT (sender_type = 'member' AND target_type != 'admin'))
);
CREATE INDEX messages_by_task ON messages(task_id, created_at, id);
CREATE INDEX messages_by_target ON messages(target_type, target_id, created_at, id);
CREATE TABLE run_events (
  run_id TEXT NOT NULL REFERENCES runs(id), seq INTEGER NOT NULL CHECK(seq > 0),
  kind TEXT NOT NULL CHECK(kind IN ('deliver','report','help_block')),
  payload_json TEXT NOT NULL CHECK(json_valid(payload_json)), content_sha256 TEXT NOT NULL CHECK(length(content_sha256)=64),
  received_at TEXT NOT NULL, PRIMARY KEY(run_id, seq)
);
CREATE TABLE task_leases (
  task_id TEXT PRIMARY KEY REFERENCES tasks(id), run_id TEXT REFERENCES runs(id), member_id TEXT REFERENCES members(id),
  epoch INTEGER NOT NULL CHECK(epoch > 0), service_generation INTEGER NOT NULL CHECK(service_generation > 0),
  expires_at TEXT, CHECK((run_id IS NULL) = (member_id IS NULL))
);
CREATE TABLE workdir_locks (
  canonical_workdir TEXT PRIMARY KEY, run_id TEXT REFERENCES runs(id),
  epoch INTEGER NOT NULL CHECK(epoch > 0), service_generation INTEGER NOT NULL CHECK(service_generation > 0),
  acquired_at TEXT, released_at TEXT
);
CREATE TABLE idempotency_records (
  principal_id TEXT NOT NULL, idempotency_key TEXT NOT NULL, request_sha256 TEXT NOT NULL,
  status TEXT NOT NULL CHECK(status IN ('pending','completed')),
  response_status INTEGER, response_json TEXT CHECK(response_json IS NULL OR json_valid(response_json)),
  change_id TEXT REFERENCES changes(id), created_at TEXT NOT NULL, completed_at TEXT,
  PRIMARY KEY(principal_id, idempotency_key)
);
CREATE TABLE outbox_events (
  seq INTEGER PRIMARY KEY AUTOINCREMENT, cause_id TEXT NOT NULL UNIQUE,
  topic TEXT NOT NULL CHECK(topic IN ('export_revision','sse_broadcast','runtime_wakeup')),
  event_type TEXT NOT NULL, aggregate_type TEXT NOT NULL, aggregate_id TEXT NOT NULL,
  payload_json TEXT NOT NULL CHECK(json_valid(payload_json)), created_at TEXT NOT NULL
);
CREATE INDEX outbox_by_topic ON outbox_events(topic, seq);
CREATE TABLE outbox_cursors (
  consumer TEXT PRIMARY KEY CHECK(consumer IN ('exporter','sse','runtime_wakeup')),
  last_seq INTEGER NOT NULL DEFAULT 0 CHECK(last_seq >= 0), updated_at TEXT NOT NULL
);
CREATE TABLE admin_sessions (
  id TEXT PRIMARY KEY, principal_id TEXT NOT NULL, token_hash TEXT NOT NULL UNIQUE,
  csrf_hash TEXT, created_at TEXT NOT NULL, expires_at TEXT NOT NULL, revoked_at TEXT,
  service_generation INTEGER NOT NULL CHECK(service_generation > 0)
);
CREATE TABLE runtime_audit (
  id TEXT PRIMARY KEY, run_id TEXT REFERENCES runs(id), principal_id TEXT NOT NULL,
  action TEXT NOT NULL, subject_id TEXT NOT NULL,
  details_json TEXT NOT NULL CHECK(json_valid(details_json)), created_at TEXT NOT NULL
);
CREATE INDEX runtime_audit_by_subject ON runtime_audit(subject_id, created_at, id);

CREATE TRIGGER revisions_no_update BEFORE UPDATE ON revisions
BEGIN SELECT RAISE(ABORT, 'immutable_revision'); END;
CREATE TRIGGER revisions_no_delete BEFORE DELETE ON revisions
BEGIN SELECT RAISE(ABORT, 'immutable_revision'); END;
CREATE TRIGGER submissions_no_update BEFORE UPDATE ON submissions
BEGIN SELECT RAISE(ABORT, 'immutable_submission'); END;
CREATE TRIGGER submissions_no_delete BEFORE DELETE ON submissions
BEGIN SELECT RAISE(ABORT, 'immutable_submission'); END;
CREATE TRIGGER changes_no_update BEFORE UPDATE ON changes
BEGIN SELECT RAISE(ABORT, 'immutable_change'); END;
CREATE TRIGGER changes_no_delete BEFORE DELETE ON changes
BEGIN SELECT RAISE(ABORT, 'immutable_change'); END;
CREATE TRIGGER usage_records_no_update BEFORE UPDATE ON usage_records
BEGIN SELECT RAISE(ABORT, 'immutable_usage'); END;
CREATE TRIGGER usage_records_no_delete BEFORE DELETE ON usage_records
BEGIN SELECT RAISE(ABORT, 'immutable_usage'); END;
CREATE TRIGGER run_events_no_update BEFORE UPDATE ON run_events
BEGIN SELECT RAISE(ABORT, 'immutable_event'); END;
CREATE TRIGGER run_events_no_delete BEFORE DELETE ON run_events
BEGIN SELECT RAISE(ABORT, 'immutable_event'); END;
CREATE TRIGGER runtime_audit_no_update BEFORE UPDATE ON runtime_audit
BEGIN SELECT RAISE(ABORT, 'immutable_audit'); END;
CREATE TRIGGER runtime_audit_no_delete BEFORE DELETE ON runtime_audit
BEGIN SELECT RAISE(ABORT, 'immutable_audit'); END;
CREATE TRIGGER outbox_events_no_update BEFORE UPDATE ON outbox_events
BEGIN SELECT RAISE(ABORT, 'immutable_outbox'); END;
CREATE TRIGGER outbox_events_no_delete BEFORE DELETE ON outbox_events
BEGIN SELECT RAISE(ABORT, 'immutable_outbox'); END;
