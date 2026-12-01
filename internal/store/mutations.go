package store

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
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
	if v.ID == "" || v.PrincipalID == "" || v.Action == "" || v.CreatedAt.IsZero() {
		return problem(domain.ErrInvalidRequest, "change identity, principal, action and time required")
	}
	if err = r.save(changeRecord(&v), false); err != nil {
		return err
	}
	// A batch may append one change per entity; its first change identifies
	// the command for idempotent replay.
	if r.result.ChangeID == "" {
		r.result.ChangeID = v.ID
		r.result.EntityID = v.EntityID
	}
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

func (r *repository) SetInquirySummary(summary domain.InquirySummary) {
	r.result.Summary = &summary
}
func (r *repository) ApplyBusiness(m domain.BusinessMutation) (err error) {
	defer func() { r.remember(err) }()
	if m.Kind == domain.BusinessDeleteProjectBinding {
		if m.ProjectBindingDeletion == nil {
			return problem(domain.ErrDeletionApprovalRequired, "binding approval required")
		}
		if e := m.ProjectBindingDeletion.ValidateApproval(); e != nil {
			return e
		}
	}
	if err = m.Validate(); err != nil {
		return err
	}
	switch m.Kind {
	case domain.BusinessMutateProject:
		if m.Project.ID == "P-inbox" && (!m.Project.IsInbox || m.Project.Archived) {
			return problem(domain.ErrForbidden, "inbox cannot be archived")
		}
		if m.Project.Archived {
			if e := r.requireIdleProject(m.Project.ID); e != nil {
				return e
			}
		}
		if e := r.checkDocumentHead(domain.DocTypeProject, string(m.Project.ID), m.Project.CurrentRevisionID, m.Project.CurrentRevision); e != nil {
			return e
		}
		return r.save(projectRecord(m.Project), true)
	case domain.BusinessDeleteProjectBinding:
		d := m.ProjectBindingDeletion
		if e := r.requireIdleProject(d.ProjectID); e != nil {
			return e
		}
		result, e := r.c.ExecContext(r.ctx, "DELETE FROM project_bindings WHERE project_id=? AND version=?", d.ProjectID, d.ExpectedVersion)
		if e != nil {
			return readError(e)
		}
		n, e := result.RowsAffected()
		if e != nil {
			return e
		}
		if n != 1 {
			return problem(domain.ErrVersionConflict, "binding version changed")
		}
		return nil
	case domain.BusinessMutateProjectBinding:
		b := m.ProjectBinding
		if e := r.requireIdleProject(b.ProjectID); e != nil {
			return e
		}
		var p domain.Project
		if e := r.load(projectRecord(&p), b.ProjectID); e != nil {
			return e
		}
		if p.Archived {
			return problem(domain.ErrInvalidTransition, "project archived")
		}
		old, e := r.ProjectBinding(b.ProjectID)
		if e != nil {
			return e
		}
		var version int64
		if old != nil {
			version = old.Version
		}
		if b.Version != version+1 {
			return problem(domain.ErrVersionConflict, "binding version changed")
		}
		if b.LocalWorkdir == "" || !filepath.IsAbs(b.CanonicalWorkdir) || backupPathsOverlap(b.CanonicalWorkdir, r.dataDir) {
			return problem(domain.ErrInvalidRequest, "binding directory required")
		}
		return r.save(projectBindingRecord(m.ProjectBinding), true)
	case domain.BusinessMutateProjectDoc:
		if e := r.checkDocumentHead(domain.DocTypeProjectDoc, string(m.ProjectDoc.ID), m.ProjectDoc.CurrentRevisionID, m.ProjectDoc.CurrentRevision); e != nil {
			return e
		}
		return r.save(projectDocRecord(m.ProjectDoc), true)
	case domain.BusinessMutateRole:
		if e := r.checkDocumentHead(domain.DocTypeRole, string(m.Role.ID), m.Role.CurrentRevisionID, m.Role.CurrentRevision); e != nil {
			return e
		}
		return r.save(roleRecord(m.Role), true)
	case domain.BusinessMutateAppointment:
		if e := r.checkDocumentHead(domain.DocTypeAppointment, string(m.Appointment.ID), m.Appointment.CurrentRevisionID, m.Appointment.CurrentRevision); e != nil {
			return e
		}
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
		if err = r.save(taskDraftRecord(d), true); err != nil {
			return err
		}
		if version == 0 {
			r.result.DraftIDs = append(r.result.DraftIDs, d.ID)
		}
		return nil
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
		adminDirective := v.SenderType == domain.SenderTypeAdmin && v.TargetType == domain.TargetTypeMember && v.TargetID != "" && v.TargetID != "admin" && v.Directive.Valid() && v.Report == ""
		memberReport := v.SenderType == domain.SenderTypeMember && v.TargetType == domain.TargetTypeAdmin && v.TargetID == "admin" && v.Report.Valid() && v.Directive == ""
		if !adminDirective && !memberReport {
			return problem(domain.ErrInvalidRequest, "invalid message direction")
		}
		if err = r.save(messageRecord(v), false); err != nil {
			return err
		}
		if r.result.MessageID == "" {
			r.result.MessageID = v.ID
		}
		return nil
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
		if m.Run != nil && m.Run.State == domain.RunQueued {
			r.result.RunID = m.Run.ID
		}
		old, e := r.Run(m.Run.ID)
		if e != nil && optionalRecord(e) != nil {
			return e
		}
		if m.ExpectedRunState != "" && (e != nil || old.State != m.ExpectedRunState) {
			return problem(domain.ErrVersionConflict, "run state changed")
		}
		if m.Run.State == domain.RunStarting {
			initial := e == nil && old.State == domain.RunQueued && m.ExpectedRunState == domain.RunQueued
			baseline := false
			if e == nil && old.State == domain.RunStarting && m.ExpectedRunState == domain.RunStarting && old.ProcessIdentity == nil && m.Run.ProcessIdentity == nil {
				prior := old
				prior.FilterPolicy = m.Run.FilterPolicy
				prior.BaseSnapshotHash = m.Run.BaseSnapshotHash
				baseline = reflect.DeepEqual(prior, *m.Run)
			}
			if !initial && !baseline {
				return problem(domain.ErrInvalidTransition, "starting requires queued CAS or baseline-only update")
			}
		}
		if e = r.save(runRecord(m.Run), true); e != nil {
			return e
		}
		if m.Run.StopRequestedAt != nil && (old.StopRequestedAt == nil || !old.StopRequestedAt.Equal(*m.Run.StopRequestedAt)) {
			r.result.StopRunIDs = append(r.result.StopRunIDs, m.Run.ID)
			switch m.Run.State {
			case domain.RunUnknown:
				r.result.RunStopStatus = "unknown"
			case domain.RunExited, domain.RunFailed:
				if r.result.RunStopStatus == "" {
					r.result.RunStopStatus = "stopped"
				}
			default:
				if r.result.RunStopStatus != "unknown" {
					r.result.RunStopStatus = "stopping"
				}
			}
		}
		return nil
	case domain.RuntimeMutateLease:
		return r.save(leaseRecord(m.Lease), true)
	case domain.RuntimeMutateWorkdirLock:
		return r.mutateWorkdirLock(m)
	case domain.RuntimeMutateRuntimeAudit:
		if m.RuntimeAudit.Action == "member_probe" {
			r.result.ProbeID = string(m.RuntimeAudit.ID)
			r.result.Probe = m.RuntimeAudit.Details.Probe
		}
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
		if v.Seq <= 0 || !v.Kind.Valid() || v.TargetType != domain.TargetTypeAdmin || v.TargetID != "admin" {
			return problem(domain.ErrInvalidRequest, "invalid run event")
		}
		if err = r.save(record{table: "run_events", key: "run_id", columns: []column{col("run_id", &v.RunID), col("seq", &v.Seq), col("kind", &v.Kind), js("payload_json", v), col("content_sha256", &v.ContentSHA256), col("received_at", &v.ReceivedAt)}}, false); err != nil {
			return err
		}
		// Deliver is only a hint; help_block is recorded by the business callback.
		if v.Kind != domain.ReportProgress || v.TaskID == "" {
			return nil
		}
		run, e := r.Run(v.RunID)
		if e != nil {
			return e
		}
		if run.TaskID != v.TaskID || run.MemberID != v.MemberID || v.TargetID != "admin" {
			return problem(domain.ErrInvalidRequest, "event message must match its run and admin target")
		}
		msg := domain.Message{ID: domain.MessageID(fmt.Sprintf("EVENT-%s-%d", v.RunID, v.Seq)), TaskID: v.TaskID, SenderType: domain.SenderTypeMember, SenderID: string(v.MemberID), TargetType: domain.TargetTypeAdmin, TargetID: "admin", Report: domain.ReportProgress, Body: v.Body, Refs: v.Refs, RunID: v.RunID, CreatedAt: v.ReceivedAt}
		return r.save(messageRecord(&msg), false)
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

func (r *repository) checkDocumentHead(kind domain.DocType, id string, rid domain.RevisionID, number int64) error {
	v, err := r.Revision(rid)
	if err != nil {
		return err
	}
	if v.DocType != kind || v.DocID != id || v.RevNum != number {
		return problem(domain.ErrVersionConflict, "document head must match revision")
	}
	return nil
}
