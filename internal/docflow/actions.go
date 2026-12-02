package docflow

import (
	"context"
	"reflect"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

type RunStopper interface {
	StopRun(context.Context, domain.RunID) error
}

func WithRunStopper(stopper RunStopper) Option { return func(s *Service) { s.stopper = stopper } }

type TaskSpecPatch struct {
	Title              *string
	Goal               *string
	AssignmentReason   *string
	AcceptanceCriteria *[]string
	FileScope          *[]string
	Inputs             *[]domain.FixedRef
	DependsOn          *[]domain.TaskID
	Presentation       *domain.TaskPresentation
}
type SupplementTaskRequest struct {
	TaskID                                 domain.TaskID
	ExpectedRevision, ExpectedSpecRevision int64
	SpecPatch                              *TaskSpecPatch
	Body                                   string
	ResolveBlock                           bool
	EvidenceRefs                           []domain.FixedRef
	message                                directiveMessage
}
type ReturnTaskRequest struct {
	TaskID                                 domain.TaskID
	ExpectedRevision, ExpectedSpecRevision int64
	SubmissionID                           domain.SubmissionID
	Reason                                 string
	RequiredChanges                        string
	message                                directiveMessage
}
type AcceptTaskRequest struct {
	TaskID                                 domain.TaskID
	ExpectedRevision, ExpectedSpecRevision int64
	SubmissionID                           domain.SubmissionID
	ReviewSubmissionID                     domain.SubmissionID
	AggregateRefs                          []domain.FixedRef
	Override                               bool
	Reason                                 string
}
type CancelChildRequest struct {
	TaskID                                 domain.TaskID
	ExpectedRevision, ExpectedSpecRevision int64
}
type CancelTaskRequest struct {
	TaskID                                 domain.TaskID
	ExpectedRevision, ExpectedSpecRevision int64
	Reason                                 string
	CancelChildren                         []CancelChildRequest
	message                                directiveMessage
}
type TaskActionResult struct {
	domain.CommitResult
}
type CancelTaskResult = TaskActionResult

func actionExpected(cmd domain.CommandContext, id domain.TaskID, rev, spec int64) (domain.CommandContext, error) {
	if spec < 1 {
		return cmd, deliveryError(domain.ErrPreconditionRequired, "expected specification required")
	}
	cmd, e := expected(cmd, domain.DocTypeTask, string(id), rev)
	if e == nil {
		cmd.ExpectedVersions[len(cmd.ExpectedVersions)-1].SpecRevision = spec
	}
	return cmd, e
}
func actionTask(r store.ReadRepository, cmd domain.CommandContext, id domain.TaskID) (domain.TaskDocument, error) {
	if e := requireAdmin(cmd); e != nil {
		return domain.TaskDocument{}, e
	}
	if e := authorize(r, cmd); e != nil {
		return domain.TaskDocument{}, e
	}
	t, e := r.Task(id)
	if e != nil {
		return domain.TaskDocument{}, e
	}
	if e = activeProject(r, t.ProjectID); e != nil {
		return domain.TaskDocument{}, e
	}
	if t.BusinessState.IsTerminal() {
		return domain.TaskDocument{}, deliveryError(domain.ErrInvalidTransition, "task is terminal")
	}
	return taskDocument(r, t)
}
func (s *Service) verifyActionRefs(ctx context.Context, refs []domain.FixedRef) error {
	c := store.NewReferenceClosure()
	if e := s.transactions.View(ctx, func(r store.ReadRepository) error { return c.Collect(r, refs) }); e != nil {
		return e
	}
	return c.Verify(ctx, s.objects)
}
func taskPages(r store.ReadRepository, q domain.ListQuery) ([]domain.Task, error) {
	var tasks []domain.Task
	q.Kind, q.Limit = domain.ListTasks, 1000
	for {
		p, e := r.List(q)
		if e != nil {
			return nil, e
		}
		tasks = append(tasks, p.Tasks...)
		if p.NextCursor == "" {
			return tasks, nil
		}
		q.Cursor = p.NextCursor
	}
}
func staleDrafts(r store.TxRepository, ids map[domain.TaskID]bool, submissions map[domain.SubmissionID]bool, now time.Time) error {
	q := domain.ListQuery{Kind: domain.ListDecisions, Limit: 1000}
	for {
		p, e := r.List(q)
		if e != nil {
			return e
		}
		for _, d := range p.Decisions {
			affected := ids[d.TaskID]
			for _, b := range d.BaseRefs {
				if ids[domain.TaskID(b.DocID)] || submissions[b.SubmissionID] {
					affected = true
				}
			}
			if affected && d.Status == domain.AssistantDraftStatusPendingConfirm {
				d.Status = domain.AssistantDraftStatusStale
				d.Version++
				d.ResolvedAt = &now
				if e = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAssistantDraft, AssistantDraft: &d}); e != nil {
					return e
				}
			}
		}
		if p.NextCursor == "" {
			return nil
		}
		q.Cursor = p.NextCursor
	}
}
func releaseTaskLease(r store.TxRepository, id domain.TaskID) error {
	a, e := r.Authority(domain.AuthorityQuery{TaskID: id})
	if e != nil {
		return e
	}
	if a.Lease != nil {
		l := *a.Lease
		l.Epoch++
		l.RunID = ""
		l.MemberID = ""
		l.ExpiresAt = nil
		if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateLease, Lease: &l}); e != nil {
			return e
		}
	}
	return nil
}
func stopTask(r store.TxRepository, id domain.TaskID, now time.Time) error {
	if e := releaseTaskLease(r, id); e != nil {
		return e
	}
	q := domain.ListQuery{Kind: domain.ListRuns, TaskID: id, Limit: 1000}
	for {
		p, e := r.List(q)
		if e != nil {
			return e
		}
		for _, run := range p.Runs {
			if run.State.IsTerminal() {
				continue
			}
			run.StopRequestedAt = &now
			switch run.State {
			case domain.RunQueued:
				run.State = domain.RunExited
				run.EndedAt = &now
			case domain.RunUnknown:
				// Unconfirmed processes keep their state and directory lock.
			default:
				run.State = domain.RunStopping
			}
			if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); e != nil {
				return e
			}
		}
		if p.NextCursor == "" {
			return nil
		}
		q.Cursor = p.NextCursor
	}
}
func persistAction(r store.TxRepository, cmd domain.CommandContext, d domain.TaskDocument, cid domain.ChangeID, action, body string, refs []domain.FixedRef, recipient domain.MemberID, now time.Time) error {
	old := d.Task.CurrentRevisionID
	rid, e := newID("REV-")
	if e != nil {
		return e
	}
	d.Task.CurrentRevision++
	d.Task.CurrentRevisionID = domain.RevisionID(rid)
	d.Task.UpdatedAt = now
	raw, e := renderTask(d)
	if e != nil {
		return e
	}
	kind := taskDocType(d.Task)
	v := domain.Revision{ID: d.Task.CurrentRevisionID, DocType: kind, DocID: string(d.Task.ID), RevNum: d.Task.CurrentRevision, SpecRevision: d.Task.SpecRevision, ParentRevisionID: old, Structured: domain.RevisionContent{Task: &d}, RawMarkdown: raw, ContentSHA256: hash(raw), ChangeID: cid, CreatedAt: now}
	if e = r.AppendRevision(v); e != nil {
		return e
	}
	if e = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &d.Task}); e != nil {
		return e
	}
	if action != "accept" && recipient != "" {
		msg := domain.Message{ID: domain.MessageID("MSG-" + rid), TaskID: d.Task.ID, SenderType: domain.SenderTypeAdmin, SenderID: string(cmd.PrincipalID), TargetType: domain.TargetTypeMember, TargetID: string(recipient), Directive: domain.DirectiveKind(action), Body: body, Refs: append([]domain.FixedRef{{RevisionID: v.ID}}, refs...), ChangeID: cid, CreatedAt: now}
		if e = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMessage, Message: &msg}); e != nil {
			return e
		}
	}
	return appendTaskOutbox(r, v)
}
func actionChange(r store.TxRepository, cmd domain.CommandContext, d domain.TaskDocument, action, reason string, now time.Time, refs ...domain.FixedRef) (domain.ChangeID, error) {
	id, e := newID("CH-")
	if e != nil {
		return "", e
	}
	cid := domain.ChangeID(id)
	e = r.AppendChange(domain.Change{ID: cid, PrincipalID: cmd.PrincipalID, Action: action, EntityType: taskDocType(d.Task), EntityID: string(d.Task.ID), BeforeRefs: append([]domain.FixedRef{{RevisionID: d.Task.CurrentRevisionID}}, refs...), Reason: reason, RequestSHA256: cmd.RequestSHA256, CreatedAt: now})
	return cid, e
}
func (s *Service) notifyStops(ctx context.Context, result TaskActionResult, err error) {
	if err == nil && s.stopper != nil {
		for _, id := range result.StopRunIDs {
			_ = s.stopper.StopRun(context.WithoutCancel(ctx), id)
		}
	}
}

func restoredStops(result TaskActionResult) TaskActionResult {
	if result.RunStopStatus == "" {
		result.RunStopStatus = "none"
	}
	return result
}
func applySpec(d *domain.TaskDocument, p *TaskSpecPatch) {
	if p.Title != nil {
		d.Task.Title = *p.Title
	}
	if p.Goal != nil {
		d.Goal = *p.Goal
	}
	if p.AssignmentReason != nil {
		d.AssignmentReason = *p.AssignmentReason
	}
	if p.AcceptanceCriteria != nil {
		d.AcceptanceCriteria = *p.AcceptanceCriteria
	}
	if p.FileScope != nil {
		d.Task.FileScope = *p.FileScope
	}
	if p.Inputs != nil {
		d.Task.Inputs = *p.Inputs
	}
	if p.DependsOn != nil {
		d.Task.DependsOn = *p.DependsOn
	}
	if p.Presentation != nil {
		d.Presentation = *p.Presentation
	}
}
func validateActionSpec(r store.ReadRepository, d domain.TaskDocument) error {
	check := d
	check.Task.OwnerMemberID = ""
	check.Task.AppointmentRevisionID = ""
	if e := validateDocument(check); e != nil {
		return e
	}
	if e := validateTaskSpec(r, d); e != nil {
		return e
	}
	return ValidateTaskDAG(r, d.Task.ProjectID, d.Task)
}
func (s *Service) SupplementTask(ctx context.Context, cmd domain.CommandContext, req SupplementTaskRequest) (result TaskActionResult, err error) {
	result.RunStopStatus = "none"
	cmd, err = actionExpected(cmd, req.TaskID, req.ExpectedRevision, req.ExpectedSpecRevision)
	if err != nil {
		return
	}
	if err = s.verifySupplement(ctx, req); err != nil {
		return
	}
	result.CommitResult, err = s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		return supplementTask(r, cmd, req)
	})
	err = s.auditRouting(ctx, cmd.PrincipalID, string(req.TaskID), "", err, false)
	result = restoredStops(result)
	s.notifyStops(ctx, result, err)
	return
}
func (s *Service) verifySupplement(ctx context.Context, req SupplementTaskRequest) error {
	if req.ResolveBlock && len(req.EvidenceRefs) == 0 {
		return invalid("block resolution requires evidence")
	}
	refs := append([]domain.FixedRef{}, req.EvidenceRefs...)
	if req.SpecPatch != nil {
		t, _, err := s.ReadTask(ctx, req.TaskID)
		if err != nil {
			return err
		}
		inputs := t.Inputs
		if req.SpecPatch.Inputs != nil {
			inputs = *req.SpecPatch.Inputs
		}
		refs = append(refs, inputs...)
	}
	return s.verifyActionRefs(ctx, refs)
}

func supplementTask(r store.TxRepository, cmd domain.CommandContext, req SupplementTaskRequest) error {
	d, e := actionTask(r, cmd, req.TaskID)
	if e != nil {
		return e
	}
	if e = validateDirectiveMessage(r, domain.DirectiveSupplement, d.Task.OwnerMemberID, req.message, req.Body); e != nil {
		return e
	}
	now := time.Now().UTC()
	if req.SpecPatch != nil {
		prior := d
		applySpec(&d, req.SpecPatch)
		if e = validateActionSpec(r, d); e != nil {
			return e
		}
		if !reflect.DeepEqual(prior, d) {
			if e = stopTargetReviews(r, d.Task.ID, d.Task.ActiveSubmissionID, now); e != nil {
				return e
			}
			d.Task.SpecRevision++
			d.Task.ActiveSubmissionID = ""
			if d.Task.BusinessState != domain.BusinessNeedsRevision {
				d.Task.BusinessState = domain.BusinessPublished
			}
			if e = stopTask(r, d.Task.ID, now); e != nil {
				return e
			}
		}
	}
	if req.ResolveBlock {
		d.Task.ClarificationPending = false
		d.Task.BlockReason = ""
		d.Task.BlockEvidenceRefs = nil
	}
	cid, e := actionChange(r, cmd, d, "supplement", req.Body, now)
	if e != nil {
		return e
	}
	if e = staleDrafts(r, map[domain.TaskID]bool{d.Task.ID: true}, nil, now); e != nil {
		return e
	}
	return persistAction(r, cmd, d, cid, "supplement", req.Body, joinRefs(req.EvidenceRefs, req.message.refs), d.Task.OwnerMemberID, now)
}

func activeSubmission(r store.ReadRepository, t domain.Task, id domain.SubmissionID) (domain.Submission, error) {
	if id == "" || id != t.ActiveSubmissionID {
		return domain.Submission{}, invalid("active submission required")
	}
	sub, e := r.Submission(id)
	if e != nil {
		return sub, e
	}
	if sub.TaskID != t.ID || sub.SpecRevision != t.SpecRevision || sub.Outcome != domain.SubmissionOutcomeCompleted {
		return sub, invalid("submission does not match task specification")
	}
	return sub, nil
}
func submittedState(state domain.BusinessState) bool {
	return state == domain.BusinessSubmitted || state == domain.BusinessReviewing || state == domain.BusinessAwaitingAcceptance
}

func equalRefSet(a, b []domain.FixedRef) bool {
	if len(a) != len(b) {
		return false
	}
	set := make(map[domain.FixedRef]bool, len(a))
	for _, ref := range a {
		if set[ref] {
			return false
		}
		set[ref] = true
	}
	for _, ref := range b {
		if !set[ref] {
			return false
		}
		delete(set, ref)
	}
	return len(set) == 0
}
func (s *Service) ReturnTask(ctx context.Context, cmd domain.CommandContext, req ReturnTaskRequest) (result TaskActionResult, err error) {
	result.RunStopStatus = "none"
	cmd, err = actionExpected(cmd, req.TaskID, req.ExpectedRevision, req.ExpectedSpecRevision)
	if err != nil {
		return
	}
	result.CommitResult, err = s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		return returnTask(r, cmd, req)
	})
	err = s.auditRouting(ctx, cmd.PrincipalID, string(req.TaskID), "", err, false)
	result = restoredStops(result)
	s.notifyStops(ctx, result, err)
	return
}
func returnTask(r store.TxRepository, cmd domain.CommandContext, req ReturnTaskRequest) error {
	if strings.TrimSpace(req.Reason) == "" {
		return invalid("return reason required")
	}
	d, e := actionTask(r, cmd, req.TaskID)
	if e != nil {
		return e
	}
	if !submittedState(d.Task.BusinessState) {
		return deliveryError(domain.ErrInvalidTransition, "task is not submitted")
	}
	sub, e := activeSubmission(r, d.Task, req.SubmissionID)
	if e != nil {
		return e
	}
	if e = validateDirectiveMessage(r, domain.DirectiveReturn, sub.MemberID, req.message, req.Reason, req.RequiredChanges, req.message.body); e != nil {
		return e
	}
	body := directiveBody(req.Reason, req.RequiredChanges, req.message.body)
	now := time.Now().UTC()
	cid, e := actionChange(r, cmd, d, "return", req.Reason, now)
	if e != nil {
		return e
	}
	d.Task.BusinessState = domain.BusinessNeedsRevision
	d.Task.ActiveSubmissionID = ""
	if e = stopTask(r, d.Task.ID, now); e != nil {
		return e
	}
	if e = stopTargetReviews(r, d.Task.ID, sub.ID, now); e != nil {
		return e
	}
	return persistAction(r, cmd, d, cid, "return", body, joinRefs([]domain.FixedRef{{SubmissionID: sub.ID}}, req.message.refs), sub.MemberID, now)
}

func (s *Service) AcceptTask(ctx context.Context, cmd domain.CommandContext, req AcceptTaskRequest) (result TaskActionResult, err error) {
	result.RunStopStatus = "none"
	cmd, err = actionExpected(cmd, req.TaskID, req.ExpectedRevision, req.ExpectedSpecRevision)
	if err != nil {
		return
	}
	if err = s.verifyAccept(ctx, req); err != nil {
		return
	}
	result.CommitResult, err = s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		return acceptTask(r, cmd, req)
	})
	result = restoredStops(result)
	s.notifyStops(ctx, result, err)
	return
}
func (s *Service) verifyAccept(ctx context.Context, req AcceptTaskRequest) error {
	if req.Override && strings.TrimSpace(req.Reason) == "" {
		return invalid("override reason required")
	}
	refs := append([]domain.FixedRef{}, req.AggregateRefs...)
	if req.SubmissionID != "" {
		refs = append(refs, domain.FixedRef{SubmissionID: req.SubmissionID})
	}
	t, _, err := s.ReadTask(ctx, req.TaskID)
	if err != nil {
		return err
	}
	return s.verifyActionRefs(ctx, append(refs, t.Inputs...))
}

func acceptTask(r store.TxRepository, cmd domain.CommandContext, req AcceptTaskRequest) error {
	d, e := actionTask(r, cmd, req.TaskID)
	if e != nil {
		return e
	}
	t := d.Task
	if t.ClarificationPending || t.BlockReason != "" {
		return deliveryError(domain.ErrInvalidTransition, "unresolved block")
	}
	allowed := t.BusinessState == domain.BusinessSubmitted || t.BusinessState == domain.BusinessAwaitingAcceptance
	switch t.Kind {
	case domain.TaskKindGroup:
		allowed = t.BusinessState == domain.BusinessSubmitted
	case domain.TaskKindAcceptance:
		allowed = allowed || t.BusinessState == domain.BusinessPublished
	default:
		if t.BusinessState == domain.BusinessReviewing {
			allowed = req.Override
		}
	}
	// An explicitly supplied stale review is an input conflict even if
	// the source currently requires a different acceptance action.
	if !allowed && req.ReviewSubmissionID == "" {
		return deliveryError(domain.ErrInvalidTransition, "acceptance state or override invalid")
	}
	var evidence []domain.FixedRef
	switch t.Kind {
	case domain.TaskKindExecution, domain.TaskKindReview:
		var target domain.Submission
		if req.ReviewSubmissionID != "" {
			target, e = activeSubmission(r, t, t.ActiveSubmissionID)
			if hasCode(e, domain.ErrInvalidRequest) {
				return deliveryError(domain.ErrInputChanged, "review source has no matching active submission")
			}
		} else {
			target, e = activeSubmission(r, t, req.SubmissionID)
		}
		if e != nil {
			return e
		}
		reviewID, e := acceptanceReview(r, t, target, req.ReviewSubmissionID)
		if e != nil {
			return e
		}
		if target.ID != req.SubmissionID {
			return deliveryError(domain.ErrInputChanged, "acceptance submission changed")
		}
		if t.BusinessState == domain.BusinessAwaitingAcceptance && reviewID == "" && !req.Override {
			return deliveryError(domain.ErrInvalidTransition, "current review evidence or explicit override required")
		}
		evidence = append(evidence, domain.FixedRef{SubmissionID: target.ID})
		if reviewID != "" {
			evidence = append(evidence, domain.FixedRef{SubmissionID: reviewID})
		}
	case domain.TaskKindAcceptance:
		if req.ReviewSubmissionID != "" || req.SubmissionID != "" || req.AggregateRefs != nil && !equalRefSet(t.Inputs, req.AggregateRefs) {
			return invalid("acceptance requires exact fixed inputs")
		}
		if _, e = checkAcceptanceInputs(r, t); e != nil {
			return e
		}
	case domain.TaskKindGroup:
		if req.ReviewSubmissionID != "" || req.SubmissionID != "" || !equalRefSet(t.Inputs, req.AggregateRefs) {
			return invalid("group requires the recorded aggregate references")
		}
	}
	if !allowed {
		return deliveryError(domain.ErrInvalidTransition, "acceptance state or override invalid")
	}
	if t.Kind == domain.TaskKindExecution || t.Kind == domain.TaskKindGroup {
		aggregate, e := childAggregate(r, t)
		if e != nil {
			return e
		}
		if t.Kind == domain.TaskKindGroup && !equalRefSet(aggregate, req.AggregateRefs) {
			return deliveryError(domain.ErrInputChanged, "aggregate references no longer match required children")
		}
	}
	now := time.Now().UTC()
	reason := req.Reason
	if req.Override {
		reason = "override=true\n" + reason
		if e = stopTargetReviews(r, t.ID, t.ActiveSubmissionID, now); e != nil {
			return e
		}
	}
	cid, e := actionChange(r, cmd, d, "accept", reason, now, evidence...)
	if e != nil {
		return e
	}
	d.Task.BusinessState = domain.BusinessAccepted
	return persistAction(r, cmd, d, cid, "accept", reason, nil, "", now)
}

func (s *Service) CancelTask(ctx context.Context, cmd domain.CommandContext, req CancelTaskRequest) (result CancelTaskResult, err error) {
	result.RunStopStatus = "none"
	cmd, err = actionExpected(cmd, req.TaskID, req.ExpectedRevision, req.ExpectedSpecRevision)
	if err != nil {
		return
	}
	for _, child := range req.CancelChildren {
		cmd, err = actionExpected(cmd, child.TaskID, child.ExpectedRevision, child.ExpectedSpecRevision)
		if err != nil {
			return
		}
	}
	result.CommitResult, err = s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		return cancelTask(r, cmd, req)
	})
	err = s.auditRouting(ctx, cmd.PrincipalID, string(req.TaskID), "", err, false)
	result = restoredStops(result)
	s.notifyStops(ctx, result, err)
	return
}

func cancelTask(r store.TxRepository, cmd domain.CommandContext, req CancelTaskRequest) error {
	if strings.TrimSpace(req.Reason) == "" {
		return invalid("cancel reason required")
	}
	ids := map[domain.TaskID]bool{req.TaskID: true}
	for _, child := range req.CancelChildren {
		if ids[child.TaskID] {
			return invalid("duplicate cancelled task")
		}
		ids[child.TaskID] = true
	}
	root, e := actionTask(r, cmd, req.TaskID)
	if e != nil {
		return e
	}
	docs := []domain.TaskDocument{root}
	for _, child := range req.CancelChildren {
		d, e := actionTask(r, cmd, child.TaskID)
		if e != nil {
			return e
		}
		parent := d.Task.ParentTaskID
		visited := map[domain.TaskID]bool{}
		for parent != "" && parent != req.TaskID {
			if visited[parent] {
				return invalid("parent cycle")
			}
			visited[parent] = true
			t, e := r.Task(parent)
			if e != nil {
				return e
			}
			parent = t.ParentTaskID
		}
		if parent != req.TaskID {
			return invalid("cancel child must be a descendant")
		}
		docs = append(docs, d)
	}
	now := time.Now().UTC()
	for i, d := range docs {
		message := directiveMessage{}
		if i == 0 {
			message = req.message
		}
		if e = validateDirectiveMessage(r, domain.DirectiveCancel, d.Task.OwnerMemberID, message, req.Reason, message.body); e != nil {
			return e
		}
		body := directiveBody(req.Reason, message.body)
		cid, e := actionChange(r, cmd, d, "cancel", req.Reason, now)
		if e != nil {
			return e
		}
		d.Task.BusinessState = domain.BusinessCancelled
		if e = stopTargetReviews(r, d.Task.ID, d.Task.ActiveSubmissionID, now); e != nil {
			return e
		}
		d.Task.ActiveSubmissionID = ""
		if e = persistAction(r, cmd, d, cid, "cancel", body, message.refs, d.Task.OwnerMemberID, now); e != nil {
			return e
		}
		if e = stopTask(r, d.Task.ID, now); e != nil {
			return e
		}
	}
	return staleDrafts(r, ids, nil, now)
}
