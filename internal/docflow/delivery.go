package docflow

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/star"
	"github.com/brianuuuu/xinghe/internal/store"
	"gopkg.in/yaml.v3"
)

func deliveryError(code domain.ErrorCode, msg string) error {
	return &domain.AppError{Code: code, Message: msg}
}
func candidateFence(c domain.Candidate) domain.Fence {
	return domain.Fence{RunID: c.RunID, TaskID: c.TaskID, MemberID: c.MemberID, TaskRevisionID: c.TaskRevisionID, SpecRevision: c.SpecRevision, AppointmentRevisionID: c.AppointmentRevisionID, LeaseEpoch: c.LeaseEpoch, ServiceGeneration: c.ServiceGeneration, InputRefs: c.InputRefs, TargetSubmissionID: c.TargetSubmissionID, BindingVersion: c.BindingVersion}
}
func equalRefs(a, b []domain.FixedRef) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
func (s *Service) verifiedBytes(ctx context.Context, ref domain.ObjectRef, exact bool) ([]byte, error) {
	f, e := s.objects.OpenVerified(ctx, ref)
	if e != nil {
		return nil, e
	}
	b, e := io.ReadAll(f)
	ce := f.Close()
	if e != nil {
		return nil, e
	}
	if ce != nil {
		return nil, ce
	}
	if hash(string(b)) != ref.SHA256 || exact && int64(len(b)) != ref.Size {
		return nil, deliveryError(domain.ErrInvalidSubmission, "object hash or size mismatch")
	}
	return b, nil
}
func (s *Service) SubmitCandidate(ctx context.Context, c domain.Candidate) (domain.CommitResult, error) {
	if c.SchemaVersion != 1 || c.RunID == "" || c.TaskID == "" || c.MemberID == "" || !c.Outcome.Valid() || !c.ProcessTreeStopped {
		return domain.CommitResult{}, deliveryError(domain.ErrInvalidSubmission, "candidate identity and stopped tree required")
	}
	if c.Outcome == domain.SubmissionOutcomeCompleted && (c.ExitCode == nil || *c.ExitCode != 0) {
		return domain.CommitResult{}, deliveryError(domain.ErrInvalidSubmission, "completed requires exit zero")
	}
	if c.Outcome == domain.SubmissionOutcomeBlocked && (strings.TrimSpace(c.BlockReason) == "" || len(c.BlockEvidenceRefs) == 0) {
		return domain.CommitResult{}, invalid("blocked requires reason and evidence")
	}
	if c.Outcome == domain.SubmissionOutcomeFailed && strings.TrimSpace(c.Summary) == "" {
		return domain.CommitResult{}, invalid("failed requires summary")
	}
	for _, ref := range append(append([]domain.FixedRef{}, c.InputRefs...), c.BlockEvidenceRefs...) {
		if e := validateRef(ref); e != nil {
			return domain.CommitResult{}, e
		}
	}
	var report []byte
	for i, a := range append([]domain.ArtifactRef{c.Report}, c.Artifacts...) {
		if e := domain.ValidateRelativeSafePath(a.Path); e != nil {
			return domain.CommitResult{}, e
		}
		if a.Object.Size < 0 || a.Object.MediaType == "" {
			return domain.CommitResult{}, invalid("artifact metadata required")
		}
		b, e := s.verifiedBytes(ctx, a.Object, true)
		if e != nil {
			return domain.CommitResult{}, e
		}
		if i == 0 {
			report = b
		}
	}
	if !utf8.Valid(report) || c.Report.Object.MediaType != "text/markdown" {
		return domain.CommitResult{}, deliveryError(domain.ErrInvalidSubmission, "report must be UTF-8 Markdown")
	}
	for _, h := range []string{c.BaseSnapshotHash, c.ResultSnapshotHash, c.PatchObjectHash} {
		if h != "" {
			if _, e := s.verifiedBytes(ctx, domain.ObjectRef{SHA256: h}, false); e != nil {
				return domain.CommitResult{}, e
			}
		}
	}
	raw, e := json.Marshal(c)
	if e != nil {
		return domain.CommitResult{}, e
	}
	cmd := domain.CommandContext{PrincipalID: "runtime", IdempotencyKey: "delivery/" + string(c.RunID), RequestSHA256: hash(string(raw))}
	result, e := s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		old, e := r.SubmissionByRun(c.RunID)
		if e != nil {
			return e
		}
		if old != nil {
			return deliveryError(domain.ErrIdempotencyConflict, "run already has a different delivery")
		}
		run, e := r.Run(c.RunID)
		if e != nil {
			return e
		}
		if run.Purpose != domain.RunPurposeExecute && run.Purpose != domain.RunPurposeReview {
			return deliveryError(domain.ErrInvalidTransition, "run purpose cannot submit")
		}
		if run.TaskID != c.TaskID || run.MemberID != c.MemberID || run.TaskRevisionID != c.TaskRevisionID || run.SpecRevision != c.SpecRevision || run.AppointmentRevisionID != c.AppointmentRevisionID || run.LeaseEpoch != c.LeaseEpoch || run.ServiceGeneration != c.ServiceGeneration || run.State == domain.RunUnknown || run.State.IsTerminal() {
			return deliveryError(domain.ErrLeaseLost, "run identity or state changed")
		}
		for _, body := range []string{c.Summary, string(report), c.BlockReason} {
			if e = validateMemberReport(r, c.MemberID, domain.ReportDeliver, domain.TargetTypeAdmin, "admin", body); e != nil {
				return e
			}
		}
		if e = r.CheckFence(candidateFence(c)); e != nil {
			return e
		}
		a, e := r.Authority(domain.AuthorityQuery{TaskID: c.TaskID, MemberID: c.MemberID})
		if e != nil {
			return e
		}
		t := *a.Task
		review := run.Purpose == domain.RunPurposeReview
		if review != (t.Kind == domain.TaskKindReview) || review && len(t.FileScope) != 0 {
			return deliveryError(domain.ErrInvalidSubmission, "review requires a review run and empty file scope")
		}
		if !a.Member.Enabled {
			return deliveryError(domain.ErrLeaseLost, "member appointment changed")
		}
		av, e := r.Revision(c.AppointmentRevisionID)
		if e != nil {
			return e
		}
		if av.Structured.Appointment == nil {
			return invalid("missing appointment")
		}
		ap, e := r.Authority(domain.AuthorityQuery{AppointmentID: av.Structured.Appointment.ID})
		if e != nil {
			return e
		}
		if ap.Appointment.MemberID != c.MemberID || ap.Appointment.RevokedAt != nil || ap.Appointment.CurrentRevisionID != c.AppointmentRevisionID {
			return deliveryError(domain.ErrLeaseLost, "appointment revoked or changed")
		}
		if t.BusinessState != domain.BusinessPublished && t.BusinessState != domain.BusinessNeedsRevision {
			return deliveryError(domain.ErrInvalidTransition, "task cannot receive delivery")
		}
		if t.ClarificationPending && c.Outcome == domain.SubmissionOutcomeCompleted {
			return deliveryError(domain.ErrInvalidTransition, "unresolved help block")
		}
		if !equalRefs(t.Inputs, c.InputRefs) || t.TargetSubmissionID != c.TargetSubmissionID || !reflect.DeepEqual(run.FilterPolicy, c.FilterPolicy) {
			return deliveryError(domain.ErrInputChanged, "fixed baseline changed")
		}
		if (!review && a.Binding != nil) != (c.FilterPolicy.Mode == "workdir") {
			return deliveryError(domain.ErrInputChanged, "directory mode changed")
		}
		if c.FilterPolicy.Mode == "workdir" {
			if a.Binding == nil || a.Binding.Version != c.BindingVersion || c.BindingVersion != c.FilterPolicy.BindingVersion || c.BaseSnapshotHash == "" || c.ResultSnapshotHash == "" || run.BaseSnapshotHash != c.BaseSnapshotHash {
				return deliveryError(domain.ErrInputChanged, "snapshot baseline changed")
			}
			lock, e := r.WorkdirLock(a.Binding.CanonicalWorkdir)
			if e != nil {
				return e
			}
			if lock == nil || lock.RunID != c.RunID || lock.Epoch != c.LeaseEpoch || lock.ServiceGeneration != c.ServiceGeneration || lock.ReleasedAt != nil {
				return deliveryError(domain.ErrWorkdirLocked, "directory lock not held")
			}
		} else if c.FilterPolicy.Mode != "none" || c.BaseSnapshotHash != "" || c.ResultSnapshotHash != "" || c.PatchObjectHash != "" || c.ObservedGitHead != "" || c.BindingVersion != 0 {
			return deliveryError(domain.ErrInvalidSubmission, "invalid directory-free delivery")
		}
		now := time.Now().UTC()
		cid, e := newID("CH-")
		if e != nil {
			return e
		}
		sid, e := newID("SUB-")
		if e != nil {
			return e
		}
		rid, e := newID("REV-")
		if e != nil {
			return e
		}
		change := domain.Change{ID: domain.ChangeID(cid), PrincipalID: "runtime", Action: "submit_candidate", EntityType: taskDocType(t), EntityID: string(c.TaskID), RequestSHA256: cmd.RequestSHA256, CreatedAt: now}
		if e = r.AppendChange(change); e != nil {
			return e
		}
		rev := domain.Revision{ID: domain.RevisionID(rid), DocType: domain.DocTypeReport, DocID: sid, RevNum: 1, SpecRevision: c.SpecRevision, RawMarkdown: string(report), ContentSHA256: hash(string(report)), Structured: domain.RevisionContent{Report: &domain.ReportDocument{TaskID: c.TaskID, RunID: c.RunID, Outcome: c.Outcome, Summary: c.Summary, Checks: c.Checks, Artifacts: c.Artifacts}}, ChangeID: change.ID, CreatedAt: now}
		if e = r.AppendRevision(rev); e != nil {
			return e
		}
		sub := domain.Submission{ID: domain.SubmissionID(sid), TaskID: c.TaskID, TaskRevisionID: c.TaskRevisionID, SpecRevision: c.SpecRevision, AppointmentRevisionID: c.AppointmentRevisionID, RunID: c.RunID, MemberID: c.MemberID, LeaseEpoch: c.LeaseEpoch, Outcome: c.Outcome, InputRefs: c.InputRefs, ReportRevisionID: rev.ID, ArtifactRefs: c.Artifacts, FilterPolicy: c.FilterPolicy, BaseSnapshotHash: c.BaseSnapshotHash, ResultSnapshotHash: c.ResultSnapshotHash, PatchObjectHash: c.PatchObjectHash, ObservedGitHead: c.ObservedGitHead, SubmittedBy: "runtime", ChangeID: change.ID, CreatedAt: now}
		if e = r.AppendSubmission(sub); e != nil {
			return e
		}
		if c.Outcome == domain.SubmissionOutcomeCompleted {
			if e = stopReviews(r, t.ID, "", now); e != nil {
				return e
			}
			t.ActiveSubmissionID = sub.ID
			t.BusinessState = domain.BusinessSubmitted
		}
		if c.Outcome == domain.SubmissionOutcomeBlocked {
			t.ClarificationPending = true
			t.BlockReason = c.BlockReason
			t.BlockEvidenceRefs = c.BlockEvidenceRefs
		}
		summary, e := yaml.Marshal(struct {
			SubmissionID domain.SubmissionID      `yaml:"submission_id"`
			Outcome      domain.SubmissionOutcome `yaml:"outcome"`
			Summary      string                   `yaml:"summary"`
		}{sub.ID, c.Outcome, c.Summary})
		if e != nil {
			return e
		}
		taskRev, e := updateDeliveryTask(r, t, string(summary), change.ID, now)
		if e != nil {
			return e
		}
		if review && c.Outcome == domain.SubmissionOutcomeCompleted {
			if e = advanceReviewSource(r, cmd, t, sub, now); e != nil {
				return e
			}
		}
		msg := domain.Message{ID: domain.MessageID("MSG-" + sid), TaskID: c.TaskID, SenderType: domain.SenderTypeMember, SenderID: string(c.MemberID), TargetType: domain.TargetTypeAdmin, TargetID: "admin", Report: domain.ReportDeliver, Body: c.Summary, Refs: []domain.FixedRef{{SubmissionID: sub.ID}}, RunID: c.RunID, ChangeID: change.ID, CreatedAt: now}
		if e = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMessage, Message: &msg}); e != nil {
			return e
		}
		run.State = domain.RunExited
		if c.Outcome == domain.SubmissionOutcomeFailed {
			run.State = domain.RunFailed
		}
		run.ExitCode = c.ExitCode
		run.EndedAt = &now
		run.ResultSnapshotHash = c.ResultSnapshotHash
		if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); e != nil {
			return e
		}
		if e = clearDeliveryLease(r, a.Lease, run.ID); e != nil {
			return e
		}
		if c.FilterPolicy.Mode == "workdir" {
			lock, e := r.WorkdirLock(a.Binding.CanonicalWorkdir)
			if e != nil {
				return e
			}
			lock.RunID = ""
			lock.ReleasedAt = &now
			if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateWorkdirLock, WorkdirLock: lock, ExpectedLockRunID: run.ID}); e != nil {
				return e
			}
		}
		for _, v := range []domain.Revision{rev, taskRev} {
			for _, topic := range []domain.OutboxTopic{domain.OutboxTopicExportRevision, domain.OutboxTopicSSEBroadcast} {
				if e = r.AppendOutbox(domain.OutboxEvent{CauseID: cid + "/" + string(topic) + "/" + string(v.ID), Topic: topic, EventType: "delivery.committed", AggregateType: string(v.DocType), AggregateID: v.DocID, Payload: domain.OutboxPayload{ChangeID: change.ID, RevisionID: v.ID, SubmissionID: sub.ID, RunID: run.ID}, CreatedAt: now}); e != nil {
					return e
				}
			}
		}
		return nil
	})
	e = s.auditRouting(ctx, "runtime", string(c.TaskID), c.RunID, e, false)
	s.notifyStops(ctx, TaskActionResult{CommitResult: result}, e)
	return result, e
}

func advanceReviewSource(r store.TxRepository, cmd domain.CommandContext, review domain.Task, sub domain.Submission, now time.Time) error {
	target, err := r.Submission(review.TargetSubmissionID)
	if err != nil {
		return err
	}
	if target.MemberID == sub.MemberID {
		return deliveryError(domain.ErrInvalidSubmission, "reviewer cannot review own submission")
	}
	source, err := r.Task(target.TaskID)
	if err != nil {
		return err
	}
	if source.BusinessState != domain.BusinessReviewing {
		return nil
	}
	valid, err := reviewEvidence(r, source, target, review, sub)
	if err != nil || !valid {
		return err
	}
	d, err := taskDocument(r, source)
	if err != nil {
		return err
	}
	cid, err := actionChange(r, cmd, d, "complete_review", "", now, domain.FixedRef{SubmissionID: target.ID}, domain.FixedRef{SubmissionID: sub.ID})
	if err != nil {
		return err
	}
	d.Task.BusinessState = domain.BusinessAwaitingAcceptance
	d.Summary = strings.TrimSpace(d.Summary + "\n\nreview_submission_id: " + string(sub.ID))
	return persistAction(r, cmd, d, cid, "complete_review", "", nil, "", now)
}
func updateDeliveryTask(r store.TxRepository, t domain.Task, summary string, cid domain.ChangeID, now time.Time) (domain.Revision, error) {
	old, e := r.Revision(t.CurrentRevisionID)
	if e != nil {
		return domain.Revision{}, e
	}
	if old.Structured.Task == nil {
		return domain.Revision{}, invalid("task content missing")
	}
	id, e := newID("REV-")
	if e != nil {
		return domain.Revision{}, e
	}
	t.CurrentRevision++
	t.CurrentRevisionID = domain.RevisionID(id)
	t.UpdatedAt = now
	d := *old.Structured.Task
	d.Task = t
	d.Summary = summary
	raw, e := renderTask(d)
	if e != nil {
		return domain.Revision{}, e
	}
	v := domain.Revision{ID: t.CurrentRevisionID, DocType: old.DocType, DocID: string(t.ID), RevNum: t.CurrentRevision, SpecRevision: t.SpecRevision, ParentRevisionID: old.ID, Structured: domain.RevisionContent{Task: &d}, RawMarkdown: raw, ContentSHA256: hash(raw), ChangeID: cid, CreatedAt: now}
	if e = r.AppendRevision(v); e != nil {
		return v, e
	}
	e = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &t})
	return v, e
}
func clearDeliveryLease(r store.TxRepository, l *domain.Lease, id domain.RunID) error {
	if l == nil || l.RunID != id {
		return nil
	}
	v := *l
	v.RunID = ""
	v.MemberID = ""
	v.ExpiresAt = nil
	return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateLease, Lease: &v})
}
func (s *Service) RecordHelpBlock(ctx context.Context, ev domain.RunEvent) error {
	if ev.Kind != domain.ReportHelpBlock || strings.TrimSpace(ev.Body) == "" || len(ev.Refs) == 0 {
		return invalid("help_block requires reason and evidence")
	}
	// ReceivedAt is collector-local; identity of a replay is the immutable raw event hash.
	cmd := domain.CommandContext{PrincipalID: "runtime", IdempotencyKey: fmt.Sprintf("help/%s/%d", ev.RunID, ev.Seq), RequestSHA256: ev.ContentSHA256}
	_, e := s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if e := validateMemberReport(r, ev.MemberID, ev.Kind, ev.TargetType, ev.TargetID, ev.Body); e != nil {
			return e
		}
		run, e := r.Run(ev.RunID)
		if e != nil {
			return e
		}
		if run.TaskID != ev.TaskID || run.MemberID != ev.MemberID || run.LeaseEpoch != ev.LeaseEpoch || run.ServiceGeneration != ev.ServiceGeneration {
			return deliveryError(domain.ErrLeaseLost, "help event identity mismatch")
		}
		a, e := r.Authority(domain.AuthorityQuery{TaskID: ev.TaskID})
		if e != nil {
			return e
		}
		f := domain.Fence{RunID: run.ID, TaskID: run.TaskID, MemberID: run.MemberID, TaskRevisionID: run.TaskRevisionID, SpecRevision: run.SpecRevision, AppointmentRevisionID: run.AppointmentRevisionID, LeaseEpoch: ev.LeaseEpoch, ServiceGeneration: ev.ServiceGeneration}
		if e = r.CheckFence(f); e != nil {
			return e
		}
		t := *a.Task
		t.ClarificationPending = true
		t.BlockReason = ev.Body
		t.BlockEvidenceRefs = ev.Refs
		now := time.Now().UTC()
		cid, e := newID("CH-")
		if e != nil {
			return e
		}
		if e = r.AppendChange(domain.Change{ID: domain.ChangeID(cid), PrincipalID: "runtime", Action: "help_block", EntityType: domain.DocTypeTask, EntityID: string(t.ID), CreatedAt: now}); e != nil {
			return e
		}
		old, e := r.Revision(t.CurrentRevisionID)
		if e != nil {
			return e
		}
		v, e := updateDeliveryTask(r, t, old.Structured.Task.Summary, domain.ChangeID(cid), now)
		if e != nil {
			return e
		}
		msg := domain.Message{ID: domain.MessageID(fmt.Sprintf("HELP-%s-%d", ev.RunID, ev.Seq)), TaskID: ev.TaskID, SenderType: domain.SenderTypeMember, SenderID: string(ev.MemberID), TargetType: domain.TargetTypeAdmin, TargetID: "admin", Report: domain.ReportHelpBlock, Body: ev.Body, Refs: ev.Refs, RunID: ev.RunID, ChangeID: domain.ChangeID(cid), CreatedAt: now}
		if e = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMessage, Message: &msg}); e != nil {
			return e
		}
		if !run.State.IsTerminal() {
			run.State = domain.RunBlocked
			if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); e != nil {
				return e
			}
		}
		for _, topic := range []domain.OutboxTopic{domain.OutboxTopicExportRevision, domain.OutboxTopicSSEBroadcast} {
			if e = r.AppendOutbox(domain.OutboxEvent{CauseID: cid + "/" + string(topic), Topic: topic, EventType: "run.blocked", AggregateType: "task", AggregateID: string(t.ID), Payload: domain.OutboxPayload{ChangeID: domain.ChangeID(cid), RevisionID: v.ID, RunID: run.ID}, CreatedAt: now}); e != nil {
				return e
			}
		}
		return nil
	})
	return s.auditRouting(ctx, "runtime", string(ev.TaskID), ev.RunID, e, false)
}

func validateMemberReport(r store.ReadRepository, sender domain.MemberID, report domain.ReportKind, target domain.TargetType, targetID, body string) error {
	members, err := store.MemberHandles(r, body)
	if err != nil {
		return err
	}
	return star.ValidateMemberReport(sender, report, target, targetID, body, members)
}

type ResolveUnknownRunRequest struct {
	RunID         domain.RunID      `json:"-"`
	ExpectedState domain.RunState   `json:"expected_state"`
	Evidence      []domain.FixedRef `json:"evidence"`
	Resolution    domain.RunState   `json:"resolution"`
}

func (s *Service) ResolveUnknownRun(ctx context.Context, cmd domain.CommandContext, req ResolveUnknownRunRequest) (domain.CommitResult, error) {
	if req.RunID == "" || req.ExpectedState != domain.RunUnknown || len(req.Evidence) == 0 || (req.Resolution != domain.RunExited && req.Resolution != domain.RunFailed) {
		return domain.CommitResult{}, invalid("unknown resolution requires process verification evidence and terminal state")
	}
	for _, ref := range req.Evidence {
		if e := validateRef(ref); e != nil {
			return domain.CommitResult{}, e
		}
		if ref.ObjectHash != "" {
			if _, e := s.verifiedBytes(ctx, domain.ObjectRef{SHA256: ref.ObjectHash}, false); e != nil {
				return domain.CommitResult{}, e
			}
		}
	}
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if !cmd.Permissions.IsAdmin || cmd.PrincipalID == "" || cmd.Permissions.PrincipalID != cmd.PrincipalID {
			return deliveryError(domain.ErrForbidden, "administrator required")
		}
		if cmd.Permissions.SessionID != "" {
			if _, e := r.Authority(domain.AuthorityQuery{PrincipalID: cmd.PrincipalID, SessionID: cmd.Permissions.SessionID}); e != nil {
				return e
			}
		}
		for _, ref := range req.Evidence {
			if ref.RevisionID != "" {
				if _, e := r.Revision(ref.RevisionID); e != nil {
					return e
				}
			}
			if ref.SubmissionID != "" {
				if _, e := r.Submission(ref.SubmissionID); e != nil {
					return e
				}
			}
		}
		run, e := r.Run(req.RunID)
		if e != nil {
			return e
		}
		if run.State != domain.RunUnknown {
			return deliveryError(domain.ErrInvalidTransition, "run is not unknown")
		}
		now := time.Now().UTC()
		run.State = req.Resolution
		run.EndedAt = &now
		if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run, ExpectedRunState: domain.RunUnknown}); e != nil {
			return e
		}
		a, e := r.Authority(domain.AuthorityQuery{TaskID: run.TaskID})
		if e != nil {
			return e
		}
		if e = clearDeliveryLease(r, a.Lease, run.ID); e != nil {
			return e
		}
		if a.Binding != nil {
			lock, e := r.WorkdirLock(a.Binding.CanonicalWorkdir)
			if e != nil {
				return e
			}
			if lock != nil && lock.RunID == run.ID && lock.ReleasedAt == nil {
				if lock.Epoch != run.LeaseEpoch || lock.ServiceGeneration != run.ServiceGeneration {
					return deliveryError(domain.ErrWorkdirLocked, "lock fence changed")
				}
				lock.RunID = ""
				lock.ReleasedAt = &now
				if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateWorkdirLock, WorkdirLock: lock, ExpectedLockRunID: run.ID}); e != nil {
					return e
				}
			}
		}
		aid, e := newID("AUD-")
		if e != nil {
			return e
		}
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRuntimeAudit, RuntimeAudit: &domain.RuntimeAudit{ID: domain.AuditID(aid), RunID: run.ID, PrincipalID: cmd.PrincipalID, Action: "resolve_unknown", SubjectID: string(run.ID), Details: domain.RuntimeAuditDetails{Message: string(req.Resolution), Evidence: req.Evidence, Process: run.ProcessIdentity}, CreatedAt: now}})
	})
}
