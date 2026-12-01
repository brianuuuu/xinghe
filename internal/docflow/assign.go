package docflow

import (
	"context"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/member"
	"github.com/brianuuuu/xinghe/internal/store"
)

type AssignTaskRequest struct {
	TaskID                domain.TaskID
	MemberID              domain.MemberID
	AppointmentRevisionID domain.RevisionID
	ExpectedRevision      int64
	ExpectedSpecRevision  int64
	UnknownQuotaAck       bool
	message               directiveMessage
}

func (s *Service) AssignTask(ctx context.Context, cmd domain.CommandContext, req AssignTaskRequest) (domain.CommitResult, error) {
	if err := requireAdmin(cmd); err != nil {
		return domain.CommitResult{}, err
	}
	cmd, e := actionExpected(cmd, req.TaskID, req.ExpectedRevision, req.ExpectedSpecRevision)
	if e != nil {
		return domain.CommitResult{}, e
	}
	result, e := s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if e := authorize(r, cmd); e != nil {
			return e
		}
		cid, e := newID("CH-")
		if e != nil {
			return e
		}
		return assignTask(r, cmd, req, domain.ChangeID(cid), true)
	})
	return result, s.auditRouting(ctx, cmd.PrincipalID, string(req.TaskID), "", e, false)
}
func assignTask(r store.TxRepository, cmd domain.CommandContext, req AssignTaskRequest, cid domain.ChangeID, appendChange bool) error {
	if req.TaskID == "" || req.MemberID == "" || req.AppointmentRevisionID == "" {
		return invalid("task, member and fixed appointment revision required")
	}
	a, e := r.Authority(domain.AuthorityQuery{TaskID: req.TaskID})
	if e != nil {
		return e
	}
	t := *a.Task
	if e = validateDirectiveMessage(r, domain.DirectiveAssign, req.MemberID, req.message, req.message.body); e != nil {
		return e
	}
	if e = activeProject(r, t.ProjectID); e != nil {
		return e
	}
	if (t.BusinessState != domain.BusinessPublished && t.BusinessState != domain.BusinessNeedsRevision) || (t.Kind != domain.TaskKindExecution && t.Kind != domain.TaskKindReview) || t.BlockReason != "" || t.ClarificationPending {
		return &domain.AppError{Code: domain.ErrInvalidTransition, Message: "task cannot be assigned"}
	}
	depError := func() error {
		return &domain.AppError{Code: domain.ErrDependencyUnmet, Message: "task dependencies unmet"}
	}
	if t.Kind == domain.TaskKindReview && len(t.DependsOn) == 0 {
		return depError()
	}
	for _, id := range t.DependsOn {
		upstream, err := r.Task(id)
		if err != nil {
			return depError()
		}
		if t.Kind == domain.TaskKindExecution {
			if upstream.BusinessState != domain.BusinessAccepted {
				return depError()
			}
		} else {
			if upstream.ActiveSubmissionID == "" || upstream.ActiveSubmissionID != t.TargetSubmissionID || (upstream.BusinessState != domain.BusinessSubmitted && upstream.BusinessState != domain.BusinessReviewing && upstream.BusinessState != domain.BusinessAwaitingAcceptance) {
				return depError()
			}
			sub, err := r.Submission(t.TargetSubmissionID)
			if err != nil || sub.TaskID != id || sub.SpecRevision != upstream.SpecRevision || sub.Outcome != domain.SubmissionOutcomeCompleted {
				return depError()
			}
			if sub.MemberID == req.MemberID {
				return invalid("reviewer cannot review own submission")
			}
		}
	}
	ma, e := r.Authority(domain.AuthorityQuery{MemberID: req.MemberID})
	if e != nil {
		return e
	}
	if e = checkAssignEligibility(r, ma, req.AppointmentRevisionID, req.UnknownQuotaAck); e != nil {
		return e
	}
	if e = requireIdleTask(r, t.ID); e != nil {
		return e
	}
	gen, e := r.ServiceGeneration()
	if e != nil {
		return e
	}
	rid, e := newID("REV-")
	if e != nil {
		return e
	}
	runID, e := newID("RUN-")
	if e != nil {
		return e
	}
	mid, e := newID("MSG-")
	if e != nil {
		return e
	}
	old, e := readContent(r, t.CurrentRevisionID)
	if e != nil {
		return e
	}
	if old.Structured.Task == nil {
		return invalid("task content missing")
	}
	now := time.Now().UTC()
	epoch := nextLeaseEpoch(a.Lease)
	if t.OwnerMemberID != req.MemberID || t.AppointmentRevisionID != req.AppointmentRevisionID {
		t.SpecRevision++
	}
	t.OwnerMemberID = req.MemberID
	t.AppointmentRevisionID = req.AppointmentRevisionID
	t.BusinessState = domain.BusinessPublished
	t.CurrentRevision++
	t.CurrentRevisionID = domain.RevisionID(rid)
	t.UpdatedAt = now
	d := *old.Structured.Task
	d.Task = t
	raw, e := renderTask(d)
	if e != nil {
		return e
	}
	rev := domain.Revision{ID: t.CurrentRevisionID, DocType: old.DocType, DocID: string(t.ID), RevNum: t.CurrentRevision, SpecRevision: t.SpecRevision, ParentRevisionID: old.ID, Structured: domain.RevisionContent{Task: &d}, RawMarkdown: raw, ContentSHA256: hash(raw), ChangeID: cid, CreatedAt: now}
	if appendChange {
		if e = r.AppendChange(domain.Change{ID: cid, PrincipalID: cmd.PrincipalID, Action: "assign", EntityType: old.DocType, EntityID: string(t.ID), BeforeRefs: []domain.FixedRef{{RevisionID: old.ID}}, AfterRefs: []domain.FixedRef{{RevisionID: rev.ID}}, RequestSHA256: cmd.RequestSHA256, CreatedAt: now}); e != nil {
			return e
		}
	}
	if e = r.AppendRevision(rev); e != nil {
		return e
	}
	if e = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &t}); e != nil {
		return e
	}
	purpose := domain.RunPurposeExecute
	if t.Kind == domain.TaskKindReview {
		purpose = domain.RunPurposeReview
	}
	refs := append([]domain.FixedRef{{RevisionID: rev.ID}, {RevisionID: req.AppointmentRevisionID}}, t.Inputs...)
	if t.TargetSubmissionID != "" {
		refs = append(refs, domain.FixedRef{SubmissionID: t.TargetSubmissionID})
	}
	run := domain.Run{ID: domain.RunID(runID), TaskID: t.ID, MemberID: req.MemberID, Purpose: purpose, State: domain.RunQueued, AuthorizationChangeID: cid, AuthorizationKey: string(cid) + "/assign/" + string(t.ID), TaskRevisionID: rev.ID, SpecRevision: t.SpecRevision, AppointmentRevisionID: req.AppointmentRevisionID, LeaseEpoch: epoch, ServiceGeneration: gen, ContextRefs: refs, CreatedAt: now}
	if e = persistRunLease(r, &run, now); e != nil {
		return e
	}
	body := "assign"
	if req.message.body != "" {
		body += "\n" + req.message.body
	}
	msg := domain.Message{ID: domain.MessageID(mid), TaskID: t.ID, SenderType: domain.SenderTypeAdmin, SenderID: string(cmd.PrincipalID), TargetType: domain.TargetTypeMember, TargetID: string(req.MemberID), Directive: domain.DirectiveAssign, Body: body, Refs: append(refs, req.message.refs...), RunID: run.ID, ChangeID: cid, CreatedAt: now}
	if e = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMessage, Message: &msg}); e != nil {
		return e
	}
	for _, topic := range []domain.OutboxTopic{domain.OutboxTopicExportRevision, domain.OutboxTopicSSEBroadcast, domain.OutboxTopicRuntimeWakeup} {
		if e = r.AppendOutbox(domain.OutboxEvent{CauseID: string(cid) + "/assign/" + string(topic) + "/" + string(t.ID), Topic: topic, EventType: "task.updated", AggregateType: "task", AggregateID: string(t.ID), Payload: domain.OutboxPayload{ChangeID: cid, RevisionID: rev.ID, Revision: t.CurrentRevision, RunID: run.ID, ServiceGeneration: gen}, CreatedAt: now}); e != nil {
			return e
		}
	}
	return nil
}

func checkAssignEligibility(r store.ReadRepository, a domain.AuthoritySnapshot, appointment domain.RevisionID, ack bool) error {
	ap, err := fixedAppointment(r, a.Member.ID, appointment)
	if err != nil {
		return err
	}
	return member.CheckAssignEligibility(*a.Member, a.QuotaPool, ap, ack)
}

func fixedAppointment(r store.ReadRepository, memberID domain.MemberID, appointment domain.RevisionID) (domain.Appointment, error) {
	ar, err := readContent(r, appointment)
	if err != nil {
		return domain.Appointment{}, err
	}
	if ar.DocType != domain.DocTypeAppointment || ar.Structured.Appointment == nil || ar.Structured.Appointment.MemberID != memberID || ar.Structured.Appointment.RevokedAt != nil {
		return domain.Appointment{}, invalid("appointment revision does not belong to member")
	}
	ap, err := r.Authority(domain.AuthorityQuery{AppointmentID: domain.AppointmentID(ar.DocID)})
	if err != nil {
		return domain.Appointment{}, err
	}
	return *ap.Appointment, nil
}

func requireIdleTask(r store.ReadRepository, taskID domain.TaskID) error {
	state, err := r.TaskOpenRunState(taskID)
	if err != nil {
		return err
	}
	if state == domain.RunUnknown {
		return deliveryError(domain.ErrRunUnknown, "task has unknown run")
	}
	if state != "" {
		return deliveryError(domain.ErrInvalidTransition, "task has active run")
	}
	return nil
}

func nextLeaseEpoch(lease *domain.Lease) int64 {
	if lease == nil {
		return 1
	}
	return lease.Epoch + 1
}

func persistRunLease(r store.TxRepository, run *domain.Run, now time.Time) error {
	if err := r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: run}); err != nil {
		return err
	}
	expires := now.Add(time.Hour)
	lease := domain.Lease{TaskID: run.TaskID, RunID: run.ID, MemberID: run.MemberID, Epoch: run.LeaseEpoch, ServiceGeneration: run.ServiceGeneration, ExpiresAt: &expires}
	return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateLease, Lease: &lease})
}
