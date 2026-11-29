package store

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func (r *repository) AppendRevision(v domain.Revision) (err error) {
	defer func() { r.remember(err) }()
	if !utf8.ValidString(v.RawMarkdown) || domain.ValidateSHA256Hex(v.ContentSHA256) != nil || fmt.Sprintf("%x", sha256.Sum256([]byte(v.RawMarkdown))) != v.ContentSHA256 {
		return integrity("revision raw bytes do not match SHA-256", nil)
	}
	if v.ID == "" || v.DocID == "" || !v.DocType.Valid() || v.ChangeID == "" || v.CreatedAt.IsZero() {
		return problem(domain.ErrInvalidRequest, "revision identity, change and time required")
	}
	var parent string
	var number int64
	err = r.q.QueryRowContext(r.ctx, "SELECT id,rev_num FROM revisions WHERE doc_type=? AND doc_id=? ORDER BY rev_num DESC LIMIT 1", v.DocType, v.DocID).Scan(&parent, &number)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return readError(err)
	}
	if v.RevNum != number+1 || string(v.ParentRevisionID) != parent {
		return problem(domain.ErrVersionConflict, "revision must follow its direct parent")
	}
	if err = r.save(revisionRecord(&v), false); err != nil {
		return err
	}
	r.result.RevisionIDs = append(r.result.RevisionIDs, v.ID)
	return nil
}
func (r *repository) AppendSubmission(v domain.Submission) (err error) {
	defer func() { r.remember(err) }()
	if (v.BaseSnapshotHash == "") != (v.ResultSnapshotHash == "") {
		return problem(domain.ErrInvalidSubmission, "snapshot hashes must be paired")
	}
	for _, h := range []string{v.BaseSnapshotHash, v.ResultSnapshotHash, v.PatchObjectHash} {
		if h != "" {
			if err = domain.ValidateSHA256Hex(h); err != nil {
				return err
			}
		}
	}
	if r.result.SubmissionID != "" {
		return problem(domain.ErrInvalidRequest, "one submission per command")
	}
	if err = r.save(submissionRecord(&v), false); err != nil {
		return err
	}
	r.result.SubmissionID = v.ID
	return nil
}
func (r *repository) AppendChange(v domain.Change) (err error) {
	defer func() { r.remember(err) }()
	if r.result.ChangeID != "" {
		return problem(domain.ErrInvalidRequest, "one change per command")
	}
	if v.ID == "" || v.PrincipalID == "" || v.Action == "" || v.CreatedAt.IsZero() {
		return problem(domain.ErrInvalidRequest, "change identity, principal, action and time required")
	}
	if err = r.save(changeRecord(&v), false); err != nil {
		return err
	}
	r.result.ChangeID = v.ID
	return nil
}
func (r *repository) AppendOutbox(v domain.OutboxEvent) (err error) {
	defer func() { r.remember(err) }()
	if !v.Topic.Valid() || v.CauseID == "" || v.EventType == "" || v.AggregateID == "" || v.CreatedAt.IsZero() {
		return problem(domain.ErrInvalidRequest, "invalid outbox event")
	}
	m := outboxEventRecord(&v)
	m.columns = m.columns[1:] // seq belongs exclusively to SQLite.
	if err = r.save(m, false); err != nil {
		return err
	}
	return r.c.QueryRowContext(r.ctx, "SELECT last_insert_rowid()").Scan(&r.result.OutboxSeq)
}
func (r *repository) ApplyBusiness(m domain.BusinessMutation) (err error) {
	defer func() { r.remember(err) }()
	if err = m.Validate(); err != nil {
		return err
	}
	switch m.Kind {
	case domain.BusinessMutateProject:
		if m.Project.ID == "P-inbox" && (!m.Project.IsInbox || m.Project.Archived) {
			return problem(domain.ErrInvalidTransition, "inbox cannot be archived")
		}
		return r.save(projectRecord(m.Project), true)
	case domain.BusinessMutateProjectBinding:
		return r.save(projectBindingRecord(m.ProjectBinding), true)
	case domain.BusinessMutateProjectDoc:
		return r.save(projectDocRecord(m.ProjectDoc), true)
	case domain.BusinessMutateRole:
		return r.save(roleRecord(m.Role), true)
	case domain.BusinessMutateAppointment:
		return r.save(appointmentRecord(m.Appointment), true)
	case domain.BusinessMutateTask:
		t := m.Task
		v, e := r.Revision(t.CurrentRevisionID)
		if e != nil {
			return e
		}
		if v.DocID != string(t.ID) || (v.DocType != domain.DocTypeTask && v.DocType != domain.DocTypeReviewTask) || v.RevNum != t.CurrentRevision || v.SpecRevision != t.SpecRevision {
			return problem(domain.ErrVersionConflict, "task head must match revision")
		}
		return r.save(taskRecord(t), true)
	case domain.BusinessMutateTaskDraft:
		d := m.TaskDraft
		var version int64
		var status domain.TaskDraftStatus
		e := r.q.QueryRowContext(r.ctx, "SELECT version,status FROM task_drafts WHERE id=?", d.ID).Scan(&version, &status)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return readError(e)
		}
		if status.IsTerminal() {
			return problem(domain.ErrInvalidTransition, "draft is terminal")
		}
		if d.Version != version+1 {
			return problem(domain.ErrVersionConflict, "draft version must advance by one")
		}
		return r.save(taskDraftRecord(d), true)
	case domain.BusinessMutateMember:
		var old domain.Member
		e := r.load(memberRecord(&old), m.Member.ID)
		if e == nil && (old.Harness != m.Member.Harness || old.Model != m.Member.Model) {
			return problem(domain.ErrInvalidTransition, "member harness and model are immutable")
		}
		if optionalRecord(e) != nil {
			return e
		}
		return r.save(memberRecord(m.Member), true)
	case domain.BusinessMutateQuotaPool:
		return r.save(quotaPoolRecord(m.QuotaPool), true)
	case domain.BusinessMutateUsageRecord:
		return r.save(usageRecordRecord(m.UsageRecord), false)
	case domain.BusinessMutateAssistantPolicy:
		return r.save(assistantPolicyRecord(m.AssistantPolicy), true)
	case domain.BusinessMutateAssistantDraft:
		return r.save(assistantDraftRecord(m.AssistantDraft), true)
	case domain.BusinessMutateMessage:
		v := m.Message
		if !v.SenderType.Valid() || !v.TargetType.Valid() || (v.SenderType == domain.SenderTypeMember && (v.TargetType != domain.TargetTypeAdmin || !v.Report.Valid() || v.Directive != "")) || (v.SenderType != domain.SenderTypeMember && (!v.Directive.Valid() || v.Report != "")) {
			return problem(domain.ErrInvalidRequest, "invalid message direction")
		}
		return r.save(messageRecord(v), false)
	}
	return problem(domain.ErrInvalidRequest, "unknown business mutation")
}
func (r *repository) ApplyRuntime(m domain.RuntimeMutation) (err error) {
	defer func() { r.remember(err) }()
	if err = m.Validate(); err != nil {
		return err
	}
	switch m.Kind {
	case domain.RuntimeMutateRun:
		return r.save(runRecord(m.Run), true)
	case domain.RuntimeMutateLease:
		return r.save(leaseRecord(m.Lease), true)
	case domain.RuntimeMutateWorkdirLock:
		return r.save(workdirLockRecord(m.WorkdirLock), true)
	case domain.RuntimeMutateRuntimeAudit:
		return r.save(runtimeAuditRecord(m.RuntimeAudit), false)
	case domain.RuntimeMutateRunEvent:
		v := m.RunEvent
		if err = domain.ValidateSHA256Hex(v.ContentSHA256); err != nil {
			return err
		}
		var hash string
		err = r.q.QueryRowContext(r.ctx, "SELECT content_sha256 FROM run_events WHERE run_id=? AND seq=?", v.RunID, v.Seq).Scan(&hash)
		if err == nil {
			if hash == v.ContentSHA256 {
				return nil
			}
			return problem(domain.ErrIdempotencyConflict, "run event sequence has different content")
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return readError(err)
		}
		if v.Seq <= 0 || !v.Kind.Valid() || v.TargetType != domain.TargetTypeAdmin {
			return problem(domain.ErrInvalidRequest, "invalid run event")
		}
		return r.save(record{table: "run_events", key: "run_id", columns: []column{col("run_id", &v.RunID), col("seq", &v.Seq), col("kind", &v.Kind), js("payload_json", v), col("content_sha256", &v.ContentSHA256), col("received_at", &v.ReceivedAt)}}, false)
	}
	return problem(domain.ErrInvalidRequest, "unknown runtime mutation")
}
func messageRecord(v *domain.Message) record {
	kind := col("kind", &v.Directive)
	if v.SenderType == domain.SenderTypeMember {
		kind = col("kind", &v.Report)
	}
	return record{table: "messages", key: "id", columns: []column{col("id", &v.ID), col("task_id", &v.TaskID), col("sender_type", &v.SenderType), col("sender_id", &v.SenderID), col("target_type", &v.TargetType), col("target_id", &v.TargetID), kind, col("body", &v.Body), js("refs_json", &v.Refs), opt("run_id", &v.RunID), opt("change_id", &v.ChangeID), col("created_at", &v.CreatedAt)}}
}
