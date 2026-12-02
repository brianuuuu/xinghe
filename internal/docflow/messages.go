package docflow

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/star"
	"github.com/brianuuuu/xinghe/internal/store"
)

type InquireTaskRequest struct {
	TaskID                                 domain.TaskID
	Mode                                   string
	MemberID                               domain.MemberID
	TargetType                             domain.TargetType
	TargetID                               string
	SenderType                             domain.SenderType
	SenderTypeProvided                     bool
	Body                                   string
	Refs                                   []domain.FixedRef
	ExpectedRevision, ExpectedSpecRevision int64
	AppointmentRevisionID                  domain.RevisionID
	UnknownQuotaAck                        bool
	QuotaEstimate                          *float64
}

type InquireTaskResult struct{ domain.CommitResult }

type SendMessageRequest struct {
	TaskID                                 domain.TaskID
	Directive                              domain.DirectiveKind
	TargetType                             domain.TargetType
	TargetID                               string
	TargetMemberID                         domain.MemberID
	SenderType                             domain.SenderType
	SenderTypeProvided                     bool
	Body                                   string
	Refs                                   []domain.FixedRef
	ExpectedRevision, ExpectedSpecRevision int64
	AppointmentRevisionID                  domain.RevisionID
	UnknownQuotaAck                        bool
	QuotaEstimate                          *float64
	SpecPatch                              *TaskSpecPatch
	ResolveBlock                           bool
	EvidenceRefs                           []domain.FixedRef
	SubmissionID                           domain.SubmissionID
	Reason                                 string
	RequiredChanges                        string
	CancelChildren                         []CancelChildRequest
}

type SendMessageResult struct{ domain.CommitResult }

type directiveMessage struct {
	target domain.MemberID
	body   string
	refs   []domain.FixedRef
}

func directiveBody(body string, parts ...string) string {
	for _, part := range parts {
		if part != "" {
			body += "\n" + part
		}
	}
	return body
}

func joinRefs(first, second []domain.FixedRef) []domain.FixedRef {
	return append(append([]domain.FixedRef(nil), first...), second...)
}

func requireAdmin(cmd domain.CommandContext) error {
	if !cmd.Permissions.IsAdmin || cmd.PrincipalID == "" || cmd.Permissions.PrincipalID != cmd.PrincipalID {
		return deliveryError(domain.ErrForbidden, "administrator required")
	}
	return nil
}

func (s *Service) auditRouting(ctx context.Context, principal domain.PrincipalID, subject string, runID domain.RunID, cause error, impersonation bool) error {
	var app *domain.AppError
	if !errors.As(cause, &app) {
		return cause
	}
	action := ""
	switch {
	case app.Code == domain.ErrForbiddenCrossMember:
		action = "cross_member_blocked"
	case app.Code == domain.ErrForbidden && impersonation:
		action = "sender_impersonation_blocked"
	default:
		return cause
	}
	id, err := newID("AUD-")
	if err != nil {
		return err
	}
	_, err = s.transactions.Transact(context.WithoutCancel(ctx), domain.CommandContext{}, func(r store.TxRepository) error {
		audit := domain.RuntimeAudit{ID: domain.AuditID(id), RunID: runID, PrincipalID: principal, Action: action, SubjectID: subject, Details: domain.RuntimeAuditDetails{Code: app.Code, Message: app.Message}, CreatedAt: time.Now().UTC()}
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRuntimeAudit, RuntimeAudit: &audit})
	})
	if err != nil {
		return err
	}
	return cause
}

func (s *Service) ValidateTaskSender(ctx context.Context, cmd domain.CommandContext, task domain.TaskID, sender domain.SenderType, senderProvided bool) error {
	if err := requireAdmin(cmd); err != nil {
		return err
	}
	if (senderProvided || sender != "") && sender != domain.SenderTypeAdmin {
		err := deliveryError(domain.ErrForbidden, "administrator sender required")
		return s.auditRouting(ctx, cmd.PrincipalID, string(task), "", err, true)
	}
	return nil
}

func (s *Service) adminRoute(ctx context.Context, cmd domain.CommandContext, task domain.TaskID, sender domain.SenderType, senderProvided bool, directive domain.DirectiveKind, targetType domain.TargetType, targetID string, target domain.MemberID) error {
	if err := s.ValidateTaskSender(ctx, cmd, task, sender, senderProvided); err != nil {
		return err
	}
	if targetType == "" {
		targetType = domain.TargetTypeMember
	}
	if err := star.ValidateAdminDirective(domain.SenderTypeAdmin, directive, targetType, string(target), "", nil); err != nil {
		return s.auditRouting(ctx, cmd.PrincipalID, string(task), "", err, false)
	}
	if targetID != "" && targetID != string(target) {
		err := deliveryError(domain.ErrForbiddenCrossMember, "conflicting directive targets")
		return s.auditRouting(ctx, cmd.PrincipalID, string(task), "", err, false)
	}
	return nil
}

func validateDirectiveMessage(r store.ReadRepository, directive domain.DirectiveKind, recipient domain.MemberID, message directiveMessage, bodies ...string) error {
	if message.target != "" && message.target != recipient {
		return deliveryError(domain.ErrForbiddenCrossMember, "target differs from the action recipient")
	}
	for _, body := range bodies {
		if err := validateDirectiveBody(r, directive, recipient, body); err != nil {
			return err
		}
	}
	return nil
}

func validateDirectiveBody(r store.ReadRepository, directive domain.DirectiveKind, recipient domain.MemberID, body string) error {
	// A direct task action can still revise an unassigned task.
	if recipient == "" {
		return domain.ValidateDirectedMentions("", body, nil)
	}
	members, err := store.MemberHandles(r, body)
	if err != nil {
		return err
	}
	return star.ValidateAdminDirective(domain.SenderTypeAdmin, directive, domain.TargetTypeMember, string(recipient), body, members)
}

func (s *Service) InquireTask(ctx context.Context, cmd domain.CommandContext, req InquireTaskRequest) (result InquireTaskResult, err error) {
	directive := domain.DirectiveKind("inquire_" + req.Mode)
	if err = s.adminRoute(ctx, cmd, req.TaskID, req.SenderType, req.SenderTypeProvided, directive, req.TargetType, req.TargetID, req.MemberID); err != nil {
		return
	}
	if req.TaskID == "" {
		return result, invalid("task ID required")
	}
	wake := directive == domain.DirectiveInquireWake
	if wake {
		cmd, err = actionExpected(cmd, req.TaskID, req.ExpectedRevision, req.ExpectedSpecRevision)
		if err != nil {
			return
		}
	}
	if len(req.Refs) != 0 {
		if err = s.verifyActionRefs(ctx, req.Refs); err != nil {
			return
		}
	}
	result.CommitResult, err = s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		return inquireTask(r, cmd, req)
	})
	err = s.auditRouting(ctx, cmd.PrincipalID, string(req.TaskID), "", err, false)
	return
}

func inquireTask(r store.TxRepository, cmd domain.CommandContext, req InquireTaskRequest) error {
	directive := domain.DirectiveKind("inquire_" + req.Mode)
	wake := directive == domain.DirectiveInquireWake
	if e := authorize(r, cmd); e != nil {
		return e
	}
	if e := validateDirectiveMessage(r, directive, req.MemberID, directiveMessage{}, req.Body); e != nil {
		return e
	}
	a, e := r.Authority(domain.AuthorityQuery{TaskID: req.TaskID, MemberID: req.MemberID})
	if e != nil {
		return e
	}
	t := *a.Task
	v, e := r.Revision(t.CurrentRevisionID)
	if e != nil {
		return e
	}
	id, e := newID("CH-")
	if e != nil {
		return e
	}
	now := time.Now().UTC()
	cid := domain.ChangeID(id)
	refs := append([]domain.FixedRef{{RevisionID: t.CurrentRevisionID}}, req.Refs...)
	if e = r.AppendChange(domain.Change{ID: cid, PrincipalID: cmd.PrincipalID, Action: string(directive), EntityType: v.DocType, EntityID: string(t.ID), BeforeRefs: refs, RequestSHA256: cmd.RequestSHA256, CreatedAt: now}); e != nil {
		return e
	}
	var run domain.Run
	topics := []domain.OutboxTopic{domain.OutboxTopicSSEBroadcast, domain.OutboxTopicExportRevision}
	if wake {
		run, e = authorizeInquiryRun(r, a, req, cid, now)
		if e != nil {
			return e
		}
		refs = append(refs, domain.FixedRef{RevisionID: run.AppointmentRevisionID})
		topics = append(topics, domain.OutboxTopicRuntimeWakeup)
	}
	summary, e := inquirySummary(r, t, req.MemberID)
	if e != nil {
		return e
	}
	r.SetInquirySummary(summary)
	body := req.Body
	if !wake {
		body = strings.TrimSpace(body + "\n\n" + summary.Text)
	}
	msg := domain.Message{ID: domain.MessageID("MSG-" + id), TaskID: t.ID, SenderType: domain.SenderTypeAdmin, SenderID: string(cmd.PrincipalID), TargetType: domain.TargetTypeMember, TargetID: string(req.MemberID), Directive: directive, Body: body, Refs: refs, RunID: run.ID, ChangeID: cid, CreatedAt: now}
	if e = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMessage, Message: &msg}); e != nil {
		return e
	}
	for _, topic := range topics {
		if e = r.AppendOutbox(domain.OutboxEvent{CauseID: id + "/" + string(topic) + "/" + string(t.ID), Topic: topic, EventType: "task.updated", AggregateType: "task", AggregateID: string(t.ID), Payload: domain.OutboxPayload{ChangeID: cid, RevisionID: t.CurrentRevisionID, Revision: t.CurrentRevision, RunID: run.ID, ServiceGeneration: run.ServiceGeneration}, CreatedAt: now}); e != nil {
			return e
		}
	}
	return nil
}

func authorizeInquiryRun(r store.TxRepository, a domain.AuthoritySnapshot, req InquireTaskRequest, cid domain.ChangeID, now time.Time) (domain.Run, error) {
	t := *a.Task
	if t.BusinessState.IsTerminal() || (t.Kind != domain.TaskKindExecution && t.Kind != domain.TaskKindReview) {
		return domain.Run{}, deliveryError(domain.ErrInvalidTransition, "task cannot be woken")
	}
	if err := activeProject(r, t.ProjectID); err != nil {
		return domain.Run{}, err
	}
	appointment := req.AppointmentRevisionID
	if appointment == "" && t.OwnerMemberID == req.MemberID {
		appointment = t.AppointmentRevisionID
	}
	if appointment == "" {
		return domain.Run{}, invalid("fixed appointment revision required")
	}
	poolID, estimate, err := checkAssignEligibility(r, a, appointment, req.QuotaEstimate, req.UnknownQuotaAck)
	if err != nil {
		return domain.Run{}, err
	}
	if err := requireIdleTask(r, t.ID); err != nil {
		return domain.Run{}, err
	}
	gen, err := r.ServiceGeneration()
	if err != nil {
		return domain.Run{}, err
	}
	id, err := newID("RUN-")
	if err != nil {
		return domain.Run{}, err
	}
	refs := append([]domain.FixedRef{{RevisionID: t.CurrentRevisionID}, {RevisionID: appointment}}, t.Inputs...)
	refs = append(refs, req.Refs...)
	if t.TargetSubmissionID != "" {
		refs = append(refs, domain.FixedRef{SubmissionID: t.TargetSubmissionID})
	}
	run := domain.Run{ID: domain.RunID(id), TaskID: t.ID, MemberID: req.MemberID, Purpose: domain.RunPurposeInquire, State: domain.RunQueued, QuotaPoolID: poolID, QuotaEstimate: estimate, AuthorizationChangeID: cid, AuthorizationKey: string(cid) + "/inquire_wake/" + string(t.ID), TaskRevisionID: t.CurrentRevisionID, SpecRevision: t.SpecRevision, AppointmentRevisionID: appointment, LeaseEpoch: nextLeaseEpoch(a.Lease), ServiceGeneration: gen, ContextRefs: refs, FilterPolicy: domain.FilterPolicy{Mode: "none"}, CreatedAt: now}
	if err = persistRunLease(r, &run, now); err != nil {
		return domain.Run{}, err
	}
	return run, nil
}

func inquirySummary(r store.ReadRepository, t domain.Task, memberID domain.MemberID) (domain.InquirySummary, error) {
	summary := domain.InquirySummary{BusinessState: t.BusinessState, RevisionID: t.CurrentRevisionID, CurrentRevision: t.CurrentRevision, SpecRevision: t.SpecRevision, ActiveSubmissionID: t.ActiveSubmissionID, ClarificationPending: t.ClarificationPending, BlockReason: t.BlockReason}
	runs, err := r.List(domain.ListQuery{Kind: domain.ListRuns, TaskID: t.ID, Latest: true, Limit: 1})
	if err != nil {
		return summary, err
	}
	if len(runs.Runs) != 0 {
		summary.LatestRunID, summary.LatestRunState = runs.Runs[0].ID, runs.Runs[0].State
	}
	progress, err := r.List(domain.ListQuery{Kind: domain.ListMessages, TaskID: t.ID, MemberID: memberID, MessageKind: string(domain.ReportProgress), Latest: true, Limit: 1})
	if err != nil {
		return summary, err
	}
	summary.Text = fmt.Sprintf("business_state=%s\ncurrent_revision=%d\nspec_revision=%d\nactive_submission_id=%s\nclarification_pending=%t\nblock_reason=%s\nlatest_run_id=%s\nlatest_run_state=%s", summary.BusinessState, summary.CurrentRevision, summary.SpecRevision, summary.ActiveSubmissionID, summary.ClarificationPending, summary.BlockReason, summary.LatestRunID, summary.LatestRunState)
	if len(progress.Messages) != 0 {
		summary.LatestProgress = &progress.Messages[0]
		summary.Text += "\nlatest_progress=" + summary.LatestProgress.Body
	}
	return summary, nil
}

func (s *Service) SendMessage(ctx context.Context, cmd domain.CommandContext, req SendMessageRequest) (result SendMessageResult, err error) {
	switch req.Directive {
	case domain.DirectiveInquireStatic, domain.DirectiveInquireWake:
		mode := strings.TrimPrefix(string(req.Directive), "inquire_")
		v, e := s.InquireTask(ctx, cmd, InquireTaskRequest{TaskID: req.TaskID, Mode: mode, MemberID: req.TargetMemberID, TargetType: req.TargetType, TargetID: req.TargetID, SenderType: req.SenderType, SenderTypeProvided: req.SenderTypeProvided, Body: req.Body, Refs: req.Refs, ExpectedRevision: req.ExpectedRevision, ExpectedSpecRevision: req.ExpectedSpecRevision, AppointmentRevisionID: req.AppointmentRevisionID, UnknownQuotaAck: req.UnknownQuotaAck, QuotaEstimate: req.QuotaEstimate})
		return SendMessageResult{v.CommitResult}, e
	}
	if err = s.adminRoute(ctx, cmd, req.TaskID, req.SenderType, req.SenderTypeProvided, req.Directive, req.TargetType, req.TargetID, req.TargetMemberID); err != nil {
		return
	}
	if len(req.Refs) != 0 {
		if err = s.verifyActionRefs(ctx, req.Refs); err != nil {
			return
		}
	}
	msg := directiveMessage{target: req.TargetMemberID, body: req.Body, refs: req.Refs}
	switch req.Directive {
	case domain.DirectiveAssign:
		result.CommitResult, err = s.AssignTask(ctx, cmd, AssignTaskRequest{TaskID: req.TaskID, MemberID: req.TargetMemberID, ExpectedRevision: req.ExpectedRevision, ExpectedSpecRevision: req.ExpectedSpecRevision, AppointmentRevisionID: req.AppointmentRevisionID, UnknownQuotaAck: req.UnknownQuotaAck, QuotaEstimate: req.QuotaEstimate, message: msg})
	case domain.DirectiveSupplement:
		v, e := s.SupplementTask(ctx, cmd, SupplementTaskRequest{TaskID: req.TaskID, ExpectedRevision: req.ExpectedRevision, ExpectedSpecRevision: req.ExpectedSpecRevision, Body: req.Body, SpecPatch: req.SpecPatch, ResolveBlock: req.ResolveBlock, EvidenceRefs: req.EvidenceRefs, message: msg})
		result.CommitResult, err = v.CommitResult, e
	case domain.DirectiveReturn:
		v, e := s.ReturnTask(ctx, cmd, ReturnTaskRequest{TaskID: req.TaskID, ExpectedRevision: req.ExpectedRevision, ExpectedSpecRevision: req.ExpectedSpecRevision, SubmissionID: req.SubmissionID, Reason: req.Reason, RequiredChanges: req.RequiredChanges, message: msg})
		result.CommitResult, err = v.CommitResult, e
	case domain.DirectiveCancel:
		v, e := s.CancelTask(ctx, cmd, CancelTaskRequest{TaskID: req.TaskID, ExpectedRevision: req.ExpectedRevision, ExpectedSpecRevision: req.ExpectedSpecRevision, Reason: req.Reason, CancelChildren: req.CancelChildren, message: msg})
		result.CommitResult, err = v.CommitResult, e
	}
	return
}
