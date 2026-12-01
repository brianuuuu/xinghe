package docflow

import (
	"context"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"reflect"
	"strings"
	"time"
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
	v, e := readContent(r, t.CurrentRevisionID)
	if e != nil {
		return domain.TaskDocument{}, e
	}
	if v.Structured.Task == nil {
		return domain.TaskDocument{}, invalid("missing task document")
	}
	d := *v.Structured.Task
	d.Task = t
	return d, nil
}
func (s *Service) verifyActionRefs(ctx context.Context, refs []domain.FixedRef) error {
	c := store.NewReferenceClosure()
	if e := s.transactions.View(ctx, func(r store.ReadRepository) error { return c.Collect(r, refs) }); e != nil {
		return e
	}
	return c.Verify(ctx, s.objects)
}
func taskPages(r store.ReadRepository) ([]domain.Task, error) {
	var tasks []domain.Task
	q := domain.ListQuery{Kind: domain.ListTasks, Limit: 1000}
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
func staleDrafts(r store.TxRepository, ids map[domain.TaskID]bool, sid domain.SubmissionID, now time.Time) error {
	q := domain.ListQuery{Kind: domain.ListDecisions, Limit: 1000}
	for {
		p, e := r.List(q)
		if e != nil {
			return e
		}
		for _, d := range p.Decisions {
			affected := ids[d.TaskID]
			for _, b := range d.BaseRefs {
				if ids[domain.TaskID(b.DocID)] || sid != "" && b.SubmissionID == sid {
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
func stopTask(r store.TxRepository, id domain.TaskID, now time.Time) error {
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
	kind := domain.DocTypeTask
	if d.Task.Kind == domain.TaskKindReview {
		kind = domain.DocTypeReviewTask
	}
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
	for _, topic := range []domain.OutboxTopic{domain.OutboxTopicExportRevision, domain.OutboxTopicSSEBroadcast} {
		if e = r.AppendOutbox(domain.OutboxEvent{CauseID: string(cid) + "/" + string(topic) + "/" + string(d.Task.ID), Topic: topic, EventType: "task.updated", AggregateType: "task", AggregateID: string(d.Task.ID), Payload: domain.OutboxPayload{ChangeID: cid, RevisionID: v.ID, Revision: v.RevNum}, CreatedAt: now}); e != nil {
			return e
		}
	}
	return nil
}
func actionChange(r store.TxRepository, cmd domain.CommandContext, d domain.TaskDocument, action, reason string, now time.Time) (domain.ChangeID, error) {
	id, e := newID("CH-")
	if e != nil {
		return "", e
	}
	cid := domain.ChangeID(id)
	e = r.AppendChange(domain.Change{ID: cid, PrincipalID: cmd.PrincipalID, Action: action, EntityType: domain.DocTypeTask, EntityID: string(d.Task.ID), BeforeRefs: []domain.FixedRef{{RevisionID: d.Task.CurrentRevisionID}}, Reason: reason, RequestSHA256: cmd.RequestSHA256, CreatedAt: now})
	return cid, e
}
func (s *Service) notifyStops(ctx context.Context, result TaskActionResult, err error) {
	if err == nil && s.stopper != nil {
		for _, id := range result.StopRunIDs {
			_ = s.stopper.StopRun(ctx, id)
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
}
func validateActionSpec(r store.ReadRepository, d domain.TaskDocument) error {
	check := d
	check.Task.OwnerMemberID = ""
	check.Task.AppointmentRevisionID = ""
	if e := validateDocument(check); e != nil {
		return e
	}
	b, e := r.ProjectBinding(d.Task.ProjectID)
	if e != nil {
		return e
	}
	if (b == nil || d.Task.Kind == domain.TaskKindReview) && len(d.Task.FileScope) != 0 {
		return invalid("file scope requires writable workdir")
	}
	ancestors := map[domain.TaskID]bool{}
	parent := d.Task.ParentTaskID
	for parent != "" {
		if ancestors[parent] {
			return invalid("parent cycle")
		}
		ancestors[parent] = true
		t, e := r.Task(parent)
		if e != nil {
			return e
		}
		parent = t.ParentTaskID
	}
	visiting := map[domain.TaskID]bool{d.Task.ID: true}
	done := map[domain.TaskID]bool{}
	var visit func(domain.TaskID) error
	visit = func(id domain.TaskID) error {
		if visiting[id] || ancestors[id] {
			return invalid("cyclic or ancestor dependency")
		}
		if done[id] {
			return nil
		}
		t, e := r.Task(id)
		if e != nil {
			return e
		}
		if t.ProjectID != d.Task.ProjectID {
			return invalid("dependency project mismatch")
		}
		visiting[id] = true
		for _, dep := range t.DependsOn {
			if e = visit(dep); e != nil {
				return e
			}
		}
		delete(visiting, id)
		done[id] = true
		return nil
	}
	for _, id := range d.Task.DependsOn {
		if e = visit(id); e != nil {
			return e
		}
	}
	return nil
}
func (s *Service) SupplementTask(ctx context.Context, cmd domain.CommandContext, req SupplementTaskRequest) (result TaskActionResult, err error) {
	result.RunStopStatus = "none"
	cmd, err = actionExpected(cmd, req.TaskID, req.ExpectedRevision, req.ExpectedSpecRevision)
	if err != nil {
		return
	}
	if req.ResolveBlock && len(req.EvidenceRefs) == 0 {
		return result, invalid("block resolution requires evidence")
	}
	refs := append([]domain.FixedRef{}, req.EvidenceRefs...)
	if req.SpecPatch != nil {
		t, _, e := s.ReadTask(ctx, req.TaskID)
		if e != nil {
			return result, e
		}
		inputs := t.Inputs
		if req.SpecPatch.Inputs != nil {
			inputs = *req.SpecPatch.Inputs
		}
		refs = append(refs, inputs...)
	}
	if err = s.verifyActionRefs(ctx, refs); err != nil {
		return
	}
	result.CommitResult, err = s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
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
		if e = staleDrafts(r, map[domain.TaskID]bool{d.Task.ID: true}, "", now); e != nil {
			return e
		}
		return persistAction(r, cmd, d, cid, "supplement", req.Body, joinRefs(req.EvidenceRefs, req.message.refs), d.Task.OwnerMemberID, now)
	})
	err = s.auditRouting(ctx, cmd.PrincipalID, string(req.TaskID), "", err, false)
	result = restoredStops(result)
	s.notifyStops(ctx, result, err)
	return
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
	if strings.TrimSpace(req.Reason) == "" {
		return result, invalid("return reason required")
	}
	result.CommitResult, err = s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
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
		tasks, e := taskPages(r)
		if e != nil {
			return e
		}
		ids := map[domain.TaskID]bool{d.Task.ID: true}
		for _, t := range tasks {
			if t.Kind == domain.TaskKindReview && t.TargetSubmissionID == sub.ID && !t.BusinessState.IsTerminal() {
				ids[t.ID] = true
				if e = stopTask(r, t.ID, now); e != nil {
					return e
				}
			}
		}
		if e = staleDrafts(r, ids, sub.ID, now); e != nil {
			return e
		}
		return persistAction(r, cmd, d, cid, "return", body, joinRefs([]domain.FixedRef{{SubmissionID: sub.ID}}, req.message.refs), sub.MemberID, now)
	})
	err = s.auditRouting(ctx, cmd.PrincipalID, string(req.TaskID), "", err, false)
	result = restoredStops(result)
	s.notifyStops(ctx, result, err)
	return
}
func (s *Service) AcceptTask(ctx context.Context, cmd domain.CommandContext, req AcceptTaskRequest) (result TaskActionResult, err error) {
	result.RunStopStatus = "none"
	cmd, err = actionExpected(cmd, req.TaskID, req.ExpectedRevision, req.ExpectedSpecRevision)
	if err != nil {
		return
	}
	refs := append([]domain.FixedRef{}, req.AggregateRefs...)
	if req.SubmissionID != "" {
		refs = append(refs, domain.FixedRef{SubmissionID: req.SubmissionID})
	}
	t, _, e := s.ReadTask(ctx, req.TaskID)
	if e != nil {
		return result, e
	}
	refs = append(refs, t.Inputs...)
	if err = s.verifyActionRefs(ctx, refs); err != nil {
		return
	}
	result.CommitResult, err = s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		d, e := actionTask(r, cmd, req.TaskID)
		if e != nil {
			return e
		}
		t := d.Task
		if t.ClarificationPending {
			return deliveryError(domain.ErrInvalidTransition, "unresolved block")
		}
		allowed := t.BusinessState == domain.BusinessSubmitted || t.BusinessState == domain.BusinessAwaitingAcceptance
		if t.Kind == domain.TaskKindAcceptance {
			allowed = allowed || t.BusinessState == domain.BusinessPublished
		} else if t.BusinessState == domain.BusinessReviewing {
			allowed = req.Override && strings.TrimSpace(req.Reason) != ""
		}
		if !allowed {
			return deliveryError(domain.ErrInvalidTransition, "acceptance state or override invalid")
		}
		switch t.Kind {
		case domain.TaskKindExecution, domain.TaskKindReview:
			if _, e = activeSubmission(r, t, req.SubmissionID); e != nil {
				return e
			}
		case domain.TaskKindAcceptance:
			if len(t.Inputs) == 0 || req.AggregateRefs != nil && !equalRefSet(t.Inputs, req.AggregateRefs) {
				return invalid("acceptance requires exact fixed inputs")
			}
		}
		if t.Kind == domain.TaskKindExecution || t.Kind == domain.TaskKindGroup {
			tasks, e := taskPages(r)
			if e != nil {
				return e
			}
			var aggregate []domain.FixedRef
			for _, child := range tasks {
				if child.ParentTaskID != t.ID || child.BusinessState == domain.BusinessCancelled {
					continue
				}
				if child.BusinessState != domain.BusinessAccepted {
					return deliveryError(domain.ErrInvalidTransition, "child not accepted")
				}
				aggregate = append(aggregate, domain.FixedRef{RevisionID: child.CurrentRevisionID})
				if child.ActiveSubmissionID != "" {
					aggregate = append(aggregate, domain.FixedRef{SubmissionID: child.ActiveSubmissionID})
				}
			}
			if t.Kind == domain.TaskKindGroup && (!equalRefSet(aggregate, req.AggregateRefs) || !equalRefSet(t.Inputs, req.AggregateRefs)) {
				return invalid("aggregate fixed references mismatch")
			}
		}
		now := time.Now().UTC()
		reason := req.Reason
		if req.Override {
			reason = "override=true\n" + reason
		}
		cid, e := actionChange(r, cmd, d, "accept", reason, now)
		if e != nil {
			return e
		}
		d.Task.BusinessState = domain.BusinessAccepted
		return persistAction(r, cmd, d, cid, "accept", reason, nil, "", now)
	})
	result = restoredStops(result)
	return
}
func (s *Service) CancelTask(ctx context.Context, cmd domain.CommandContext, req CancelTaskRequest) (result CancelTaskResult, err error) {
	result.RunStopStatus = "none"
	cmd, err = actionExpected(cmd, req.TaskID, req.ExpectedRevision, req.ExpectedSpecRevision)
	if err != nil {
		return
	}
	if strings.TrimSpace(req.Reason) == "" {
		return result, invalid("cancel reason required")
	}
	ids := map[domain.TaskID]bool{req.TaskID: true}
	for _, child := range req.CancelChildren {
		if ids[child.TaskID] {
			return result, invalid("duplicate cancelled task")
		}
		ids[child.TaskID] = true
		cmd, err = actionExpected(cmd, child.TaskID, child.ExpectedRevision, child.ExpectedSpecRevision)
		if err != nil {
			return
		}
	}
	result.CommitResult, err = s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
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
			d.Task.ActiveSubmissionID = ""
			if e = persistAction(r, cmd, d, cid, "cancel", body, message.refs, d.Task.OwnerMemberID, now); e != nil {
				return e
			}
			if e = stopTask(r, d.Task.ID, now); e != nil {
				return e
			}
		}
		return staleDrafts(r, ids, "", now)
	})
	err = s.auditRouting(ctx, cmd.PrincipalID, string(req.TaskID), "", err, false)
	result = restoredStops(result)
	s.notifyStops(ctx, result, err)
	return
}
