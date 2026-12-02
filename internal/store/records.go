package store

import "github.com/brianuuuu/xinghe/internal/domain"

func taskRecord(v *domain.Task) record {
	return record{table: "tasks", key: "id", columns: []column{
		col("id", &v.ID),
		col("project_id", &v.ProjectID),
		opt("parent_task_id", &v.ParentTaskID),
		col("kind", &v.Kind),
		col("title", &v.Title),
		opt("owner_member_id", &v.OwnerMemberID),
		opt("appointment_revision_id", &v.AppointmentRevisionID),
		col("business_state", &v.BusinessState),
		col("current_revision_id", &v.CurrentRevisionID),
		col("current_revision", &v.CurrentRevision),
		col("spec_revision", &v.SpecRevision),
		js("depends_on_json", &v.DependsOn),
		js("file_scope_json", &v.FileScope),
		js("inputs_json", &v.Inputs),
		opt("target_submission_id", &v.TargetSubmissionID),
		opt("active_submission_id", &v.ActiveSubmissionID),
		col("clarification_pending", &v.ClarificationPending),
		opt("block_reason", &v.BlockReason),
		js("block_evidence_refs_json", &v.BlockEvidenceRefs),
		col("created_at", &v.CreatedAt),
		col("updated_at", &v.UpdatedAt),
	}}
}
func revisionRecord(v *domain.Revision) record {
	return record{table: "revisions", key: "id", columns: []column{
		col("id", &v.ID),
		col("doc_type", &v.DocType),
		col("doc_id", &v.DocID),
		col("rev_num", &v.RevNum),
		js("structured_json", &v.Structured),
		col("raw_markdown", &v.RawMarkdown),
		col("content_sha256", &v.ContentSHA256),
		opt("parent_revision_id", &v.ParentRevisionID),
		col("spec_revision", &v.SpecRevision),
		col("change_id", &v.ChangeID),
		col("created_at", &v.CreatedAt),
	}}
}
func submissionRecord(v *domain.Submission) record {
	return record{table: "submissions", key: "id", columns: []column{
		col("id", &v.ID),
		col("task_id", &v.TaskID),
		col("task_revision_id", &v.TaskRevisionID),
		col("spec_revision", &v.SpecRevision),
		col("appointment_revision_id", &v.AppointmentRevisionID),
		col("run_id", &v.RunID),
		col("member_id", &v.MemberID),
		col("lease_epoch", &v.LeaseEpoch),
		col("outcome", &v.Outcome),
		js("input_refs_json", &v.InputRefs),
		col("report_revision_id", &v.ReportRevisionID),
		js("artifact_refs_json", &v.ArtifactRefs),
		js("filter_policy_json", &v.FilterPolicy),
		opt("base_snapshot_hash", &v.BaseSnapshotHash),
		opt("result_snapshot_hash", &v.ResultSnapshotHash),
		opt("patch_object_hash", &v.PatchObjectHash),
		opt("observed_git_head", &v.ObservedGitHead),
		col("submitted_by", &v.SubmittedBy),
		col("change_id", &v.ChangeID),
		col("created_at", &v.CreatedAt),
	}}
}
func runRecord(v *domain.Run) record {
	return record{table: "runs", key: "id", columns: []column{
		col("id", &v.ID),
		opt("task_id", &v.TaskID),
		col("member_id", &v.MemberID),
		col("purpose", &v.Purpose),
		col("state", &v.State),
		col("authorization_change_id", &v.AuthorizationChangeID),
		col("authorization_key", &v.AuthorizationKey),
		opt("policy_version", &v.PolicyVersion),
		js("draft_request_json", &v.DraftRequest),
		opt("quota_pool_id", &v.QuotaPoolID),
		opt("quota_estimate", &v.QuotaEstimate),
		opt("task_revision_id", &v.TaskRevisionID),
		opt("spec_revision", &v.SpecRevision),
		col("appointment_revision_id", &v.AppointmentRevisionID),
		opt("lease_epoch", &v.LeaseEpoch),
		col("service_generation", &v.ServiceGeneration),
		js("context_refs_json", &v.ContextRefs),
		js("filter_policy_json", &v.FilterPolicy),
		opt("base_snapshot_hash", &v.BaseSnapshotHash),
		opt("result_snapshot_hash", &v.ResultSnapshotHash),
		js("process_identity_json", &v.ProcessIdentity),
		opt("stop_requested_at", &v.StopRequestedAt),
		opt("exit_code", &v.ExitCode),
		opt("last_error_code", &v.LastErrorCode),
		col("created_at", &v.CreatedAt),
		opt("started_at", &v.StartedAt),
		opt("ended_at", &v.EndedAt),
	}}
}
func changeRecord(v *domain.Change) record {
	return record{table: "changes", key: "id", columns: []column{
		col("id", &v.ID),
		col("principal_id", &v.PrincipalID),
		col("action", &v.Action),
		col("entity_type", &v.EntityType),
		col("entity_id", &v.EntityID),
		js("before_refs_json", &v.BeforeRefs),
		js("after_refs_json", &v.AfterRefs),
		col("reason", &v.Reason),
		col("request_sha256", &v.RequestSHA256),
		col("created_at", &v.CreatedAt),
	}}
}
func outboxEventRecord(v *domain.OutboxEvent) record {
	return record{table: "outbox_events", key: "seq", columns: []column{
		col("seq", &v.Seq),
		col("cause_id", &v.CauseID),
		col("topic", &v.Topic),
		col("event_type", &v.EventType),
		col("aggregate_type", &v.AggregateType),
		col("aggregate_id", &v.AggregateID),
		js("payload_json", &v.Payload),
		col("created_at", &v.CreatedAt),
	}}
}
func projectRecord(v *domain.Project) record {
	return record{table: "projects", key: "id", columns: []column{
		col("id", &v.ID),
		col("name", &v.Name),
		col("archived", &v.Archived),
		col("is_inbox", &v.IsInbox),
		col("current_revision_id", &v.CurrentRevisionID),
		col("current_revision", &v.CurrentRevision),
		col("created_at", &v.CreatedAt),
		col("updated_at", &v.UpdatedAt),
	}}
}
func projectBindingRecord(v *domain.ProjectBinding) record {
	return record{table: "project_bindings", key: "project_id", columns: []column{
		col("project_id", &v.ProjectID),
		col("local_workdir", &v.LocalWorkdir),
		col("canonical_workdir", &v.CanonicalWorkdir),
		js("exclude_rules_json", &v.ExcludeRules),
		col("version", &v.Version),
		col("updated_at", &v.UpdatedAt),
	}}
}
func projectDocRecord(v *domain.ProjectDoc) record {
	return record{table: "project_shared_docs", key: "id", columns: []column{
		col("id", &v.ID),
		col("project_id", &v.ProjectID),
		col("name", &v.Name),
		col("current_revision_id", &v.CurrentRevisionID),
		col("current_revision", &v.CurrentRevision),
		col("archived", &v.Archived),
	}}
}
func roleRecord(v *domain.Role) record {
	return record{table: "roles", key: "id", columns: []column{
		col("id", &v.ID),
		col("name", &v.Name),
		col("current_revision_id", &v.CurrentRevisionID),
		col("current_revision", &v.CurrentRevision),
		col("archived", &v.Archived),
	}}
}
func appointmentRecord(v *domain.Appointment) record {
	return record{table: "appointments", key: "id", columns: []column{
		col("id", &v.ID),
		col("member_id", &v.MemberID),
		col("role_id", &v.RoleID),
		col("current_revision_id", &v.CurrentRevisionID),
		col("current_revision", &v.CurrentRevision),
		opt("revoked_at", &v.RevokedAt),
	}}
}
func memberRecord(v *domain.Member) record {
	return record{table: "members", key: "id", columns: []column{
		col("id", &v.ID),
		col("name", &v.Name),
		col("harness", &v.Harness),
		col("model", &v.Model),
		opt("quota_pool_id", &v.QuotaPoolID),
		opt("default_role_id", &v.DefaultRoleID),
		js("capabilities_json", &v.Capabilities),
		js("cli_config_json", &v.CLIConfig),
		col("can_be_assistant", &v.CanBeAssistant),
		col("enabled", &v.Enabled),
		col("version", &v.Version),
	}}
}
func quotaPoolRecord(v *domain.QuotaPool) record {
	return record{table: "quota_pools", key: "id", columns: []column{
		col("id", &v.ID),
		col("name", &v.Name),
		col("provider", &v.Provider),
		col("kind", &v.Kind),
		col("unit", &v.Unit),
		opt("limit_value", &v.LimitValue),
		opt("used_value", &v.UsedValue),
		col("measurement", &v.Measurement),
		opt("window_start", &v.WindowStart),
		opt("reset_at", &v.ResetAt),
		opt("calibrated_at", &v.CalibratedAt),
		col("version", &v.Version),
		col("archived", &v.Archived),
	}}
}
func usageRecordRecord(v *domain.UsageRecord) record {
	return record{table: "usage_records", key: "id", columns: []column{
		col("id", &v.ID),
		col("pool_id", &v.PoolID),
		opt("member_id", &v.MemberID),
		opt("run_id", &v.RunID),
		col("cause_id", &v.CauseID),
		col("kind", &v.Kind),
		opt("amount", &v.Amount),
		col("unit", &v.Unit),
		js("evidence_json", &v.Evidence),
		col("created_at", &v.CreatedAt),
	}}
}
func taskDraftRecord(v *domain.TaskDraft) record {
	return record{table: "task_drafts", key: "id", columns: []column{
		col("id", &v.ID),
		col("project_id", &v.ProjectID),
		opt("parent_task_id", &v.ParentTaskID),
		opt("task_id", &v.TaskID),
		opt("base_revision_id", &v.BaseRevisionID),
		js("draft_json", &v.Draft),
		col("raw_markdown", &v.RawMarkdown),
		col("version", &v.Version),
		col("status", &v.Status),
		col("created_by", &v.CreatedBy),
		col("updated_at", &v.UpdatedAt),
	}}
}
func assistantPolicyRecord(v *domain.AssistantPolicy) record {
	singleton := int64(1)
	return record{table: "assistant_policies", key: "id", columns: []column{
		col("id", &singleton),
		opt("member_id", &v.MemberID),
		opt("appointment_revision_id", &v.AppointmentRevisionID),
		col("level", &v.Level),
		col("version", &v.Version),
		col("updated_at", &v.UpdatedAt),
	}}
}
func assistantDraftRecord(v *domain.AssistantDraft) record {
	return record{table: "assistant_action_drafts", key: "id", columns: []column{
		col("id", &v.ID),
		opt("task_id", &v.TaskID),
		opt("run_id", &v.RunID),
		opt("member_id", &v.MemberID),
		col("policy_version", &v.PolicyVersion),
		col("kind", &v.Kind),
		col("status", &v.Status),
		col("action", &v.Action),
		js("payload_json", v),
		js("base_refs_json", &v.BaseRefs),
		col("version", &v.Version),
		opt("confirmed_change_id", &v.ConfirmedChangeID),
		col("created_at", &v.CreatedAt),
		opt("resolved_at", &v.ResolvedAt),
	}}
}
func leaseRecord(v *domain.Lease) record {
	return record{table: "task_leases", key: "task_id", columns: []column{
		col("task_id", &v.TaskID),
		opt("run_id", &v.RunID),
		opt("member_id", &v.MemberID),
		col("epoch", &v.Epoch),
		col("service_generation", &v.ServiceGeneration),
		opt("expires_at", &v.ExpiresAt),
	}}
}
func workdirLockRecord(v *domain.WorkdirLock) record {
	return record{table: "workdir_locks", key: "canonical_workdir", columns: []column{
		col("canonical_workdir", &v.CanonicalWorkdir),
		opt("run_id", &v.RunID),
		col("epoch", &v.Epoch),
		col("service_generation", &v.ServiceGeneration),
		opt("acquired_at", &v.AcquiredAt),
		opt("released_at", &v.ReleasedAt),
	}}
}
func runtimeAuditRecord(v *domain.RuntimeAudit) record {
	return record{table: "runtime_audit", key: "id", columns: []column{
		col("id", &v.ID),
		opt("run_id", &v.RunID),
		col("principal_id", &v.PrincipalID),
		col("action", &v.Action),
		col("subject_id", &v.SubjectID),
		js("details_json", &v.Details),
		col("created_at", &v.CreatedAt),
	}}
}
