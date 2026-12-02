package docflow

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/assistant"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

type UpdateAssistantPolicyRequest struct {
	ExpectedVersion       int64
	Level                 domain.AssistantLevel
	MemberID              domain.MemberID
	AppointmentRevisionID domain.RevisionID
}

type CreateDecisionRequest struct {
	Mode            string
	TaskID          domain.TaskID
	Intent          string
	Kind            domain.AssistantDraftKind
	Action          domain.DirectiveKind
	Payload         json.RawMessage
	Questions       []string
	PartialFields   json.RawMessage
	Answers         map[string]string
	BaseRefs        []domain.VersionExpectation
	Refs            []domain.FixedRef
	UnknownQuotaAck bool
	QuotaEstimate   *float64
}

type UpdateDecisionRequest struct {
	ExpectedVersion int64
	Payload         json.RawMessage
	PartialFields   json.RawMessage
	Questions       *[]string
	Answers         *map[string]string
}

type ConfirmDecisionRequest struct {
	ExpectedVersion int64
	BaseRefs        []domain.VersionExpectation
	Confirmed       bool
}

func adminWrite(cmd domain.CommandContext) error {
	if err := requireAdmin(cmd); err != nil {
		return err
	}
	if strings.TrimSpace(cmd.IdempotencyKey) == "" {
		return deliveryError(domain.ErrPreconditionRequired, "idempotency key required")
	}
	return nil
}

func controlChange(r store.TxRepository, cmd domain.CommandContext, entityType domain.DocType, id, action, reason string, now time.Time) (domain.ChangeID, error) {
	cid, err := newID("CH-")
	if err != nil {
		return "", err
	}
	err = r.AppendChange(domain.Change{
		ID: domain.ChangeID(cid), PrincipalID: cmd.PrincipalID, EntityType: entityType, EntityID: id,
		Action: action, Reason: reason, RequestSHA256: cmd.RequestSHA256, CreatedAt: now,
	})
	return domain.ChangeID(cid), err
}

func controlEvent(r store.TxRepository, cid domain.ChangeID, topic domain.OutboxTopic, event, kind, id string, payload domain.OutboxPayload, now time.Time) error {
	payload.ChangeID = cid
	return r.AppendOutbox(domain.OutboxEvent{
		CauseID: string(cid) + "/" + string(topic) + "/" + id, Topic: topic, EventType: event,
		AggregateType: kind, AggregateID: id, Payload: payload, CreatedAt: now,
	})
}

func (s *Service) GetAssistantPolicy(ctx context.Context) (p domain.AssistantPolicy, err error) {
	err = s.transactions.View(ctx, func(r store.ReadRepository) error {
		a, err := r.Authority(domain.AuthorityQuery{})
		p = a.AssistantPolicy
		return err
	})
	return
}

func assistantBinding(r store.ReadRepository, p domain.AssistantPolicy) (domain.AuthoritySnapshot, assistant.PolicyUpdateInput, error) {
	input := assistant.PolicyUpdateInput{Level: p.Level, MemberID: p.MemberID, AppointmentRevisionID: p.AppointmentRevisionID}
	var a domain.AuthoritySnapshot
	if p.Level != domain.AssistantL1DraftOnly || p.MemberID == "" || p.AppointmentRevisionID == "" {
		return a, input, nil
	}
	a, err := r.Authority(domain.AuthorityQuery{MemberID: p.MemberID})
	if err != nil {
		return a, input, err
	}
	appointment, err := fixedAppointment(r, p.MemberID, p.AppointmentRevisionID)
	if err != nil {
		return a, input, err
	}
	input.Member, input.Appointment = a.Member, &appointment
	return a, input, nil
}

func (s *Service) UpdateAssistantPolicy(ctx context.Context, cmd domain.CommandContext, req UpdateAssistantPolicyRequest) (domain.CommitResult, error) {
	if err := adminWrite(cmd); err != nil {
		return domain.CommitResult{}, err
	}
	if req.ExpectedVersion < 1 {
		return domain.CommitResult{}, deliveryError(domain.ErrPreconditionRequired, "expected policy version required")
	}
	result, err := s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		a, err := r.Authority(domain.AuthorityQuery{})
		if err != nil {
			return err
		}
		if req.Level != domain.AssistantL1DraftOnly {
			_, err := assistant.ValidatePolicyUpdate(a.AssistantPolicy, assistant.PolicyUpdateInput{Level: req.Level})
			return err
		}
		if a.AssistantPolicy.Version != req.ExpectedVersion {
			return deliveryError(domain.ErrVersionConflict, "assistant policy version changed")
		}
		_, input, err := assistantBinding(r, domain.AssistantPolicy{Level: req.Level, MemberID: req.MemberID, AppointmentRevisionID: req.AppointmentRevisionID})
		if err != nil {
			return err
		}
		updated, err := assistant.ValidatePolicyUpdate(a.AssistantPolicy, input)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		updated.UpdatedAt = now
		cid, err := controlChange(r, cmd, "assistant_policy", "1", "update_assistant_policy", fmt.Sprintf("policy version %d → %d", a.AssistantPolicy.Version, updated.Version), now)
		if err != nil {
			return err
		}
		if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAssistantPolicy, AssistantPolicy: &updated}); err != nil {
			return err
		}
		stale, err := stalePolicyDecisions(r, cid, now)
		if err != nil {
			return err
		}
		if err = stopAssistantRuns(r, now); err != nil {
			return err
		}
		r.SetAssistantPolicyResult(updated, stale)
		return controlEvent(r, cid, domain.OutboxTopicSSEBroadcast, "assistant.policy.updated", "assistant_policy", "1", domain.OutboxPayload{Revision: updated.Version}, now)
	})
	s.notifyStops(ctx, TaskActionResult{result}, err)
	return result, err
}

func stalePolicyDecisions(r store.TxRepository, cid domain.ChangeID, now time.Time) (int, error) {
	q := domain.ListQuery{Kind: domain.ListDecisions, DecisionStatus: domain.AssistantDraftStatusPendingConfirm, Limit: 200}
	count := 0
	for {
		page, err := r.List(q)
		if err != nil {
			return count, err
		}
		for _, d := range page.Decisions {
			resolveDecision(&d, domain.AssistantDraftStatusStale, now)
			if err = persistDecision(r, d, cid, now); err != nil {
				return count, err
			}
			count++
		}
		if page.NextCursor == "" {
			return count, nil
		}
		q.Cursor = page.NextCursor
	}
}

func stopAssistantRuns(r store.TxRepository, now time.Time) error {
	q := domain.ListQuery{Kind: domain.ListRuns, RunPurpose: domain.RunPurposeDraft, Limit: 200}
	for {
		page, err := r.List(q)
		if err != nil {
			return err
		}
		for _, run := range page.Runs {
			if run.State.IsTerminal() || run.State == domain.RunUnknown {
				continue
			}
			run.StopRequestedAt = &now
			if run.State == domain.RunQueued {
				run.State, run.EndedAt = domain.RunExited, &now
			} else {
				run.State = domain.RunStopping
			}
			if err = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); err != nil {
				return err
			}
		}
		if page.NextCursor == "" {
			return nil
		}
		q.Cursor = page.NextCursor
	}
}

func (s *Service) ListDecisions(ctx context.Context, q domain.ListQuery) (p domain.Page, err error) {
	q.Kind = domain.ListDecisions
	err = s.transactions.View(ctx, func(r store.ReadRepository) error { p, err = r.List(q); return err })
	return
}

func (s *Service) GetDecision(ctx context.Context, id domain.DecisionID) (d domain.AssistantDraft, err error) {
	if id == "" {
		return d, invalid("decision ID required")
	}
	err = s.transactions.View(ctx, func(r store.ReadRepository) error {
		a, err := r.Authority(domain.AuthorityQuery{DecisionID: id})
		if err == nil {
			d = *a.Decision
		}
		return err
	})
	return
}

func (s *Service) CreateDecision(ctx context.Context, cmd domain.CommandContext, req CreateDecisionRequest) (domain.CommitResult, error) {
	if err := adminWrite(cmd); err != nil {
		return domain.CommitResult{}, err
	}
	if req.Mode != "manual" && req.Mode != "assistant" {
		return domain.CommitResult{}, invalid("decision mode must be manual or assistant")
	}
	if req.Mode == "assistant" && (strings.TrimSpace(req.Intent) == "" || req.Action != "" || req.Kind != "" || req.Payload != nil || req.Questions != nil || req.PartialFields != nil || req.Answers != nil) {
		return domain.CommitResult{}, invalid("assistant draft request requires an intent without candidate fields")
	}
	if len(req.Refs) != 0 {
		if req.Mode != "assistant" {
			return domain.CommitResult{}, invalid("fixed context references require assistant mode")
		}
		if err := s.verifyActionRefs(ctx, req.Refs); err != nil {
			return domain.CommitResult{}, err
		}
	}
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		a, err := r.Authority(domain.AuthorityQuery{})
		if err != nil {
			return err
		}
		p := a.AssistantPolicy
		refs := append([]domain.VersionExpectation(nil), req.BaseRefs...)
		if len(refs) == 0 || refs[0].Target != domain.VersionAssistantPolicy {
			refs = append([]domain.VersionExpectation{policyRef(p.Version)}, refs...)
		}
		if req.Mode == "assistant" && req.TaskID != "" && !hasTaskRef(refs, req.TaskID) {
			t, err := r.Task(req.TaskID)
			if err != nil {
				return err
			}
			refs = append(refs, taskBaseRef(t))
		}
		if err = assistant.ValidateBaseRefs(refs); err != nil {
			return err
		}
		if err = checkDecisionBase(r, p.Version, refs); err != nil {
			return err
		}
		now := time.Now().UTC()
		if req.Mode == "assistant" {
			return enqueueAssistantDraft(r, cmd, p, req, refs, now)
		}
		kind := req.Kind
		if kind == "" && req.Action != "" {
			kind = domain.AssistantDraftKindActionProposal
		}
		if kind == "" && len(req.Questions) > 0 {
			kind = domain.AssistantDraftKindNeedClarification
		}
		d := domain.AssistantDraft{
			TaskID: req.TaskID, PolicyVersion: p.Version, Kind: kind, Action: req.Action, Intent: req.Intent,
			Payload: req.Payload, Questions: req.Questions, PartialFields: req.PartialFields, Answers: req.Answers, BaseRefs: refs,
		}
		if _, err = decisionOperation(&d); err != nil {
			return err
		}
		return createPendingDecision(r, cmd, d, now)
	})
}

func taskBaseRef(t domain.Task) domain.VersionExpectation {
	return domain.VersionExpectation{DocType: taskDocType(t), DocID: string(t.ID), RevisionID: t.CurrentRevisionID, CurrentRevision: t.CurrentRevision, SpecRevision: t.SpecRevision, SubmissionID: t.ActiveSubmissionID}
}

func policyRef(version int64) domain.VersionExpectation {
	return domain.VersionExpectation{Target: domain.VersionAssistantPolicy, Version: version}
}

func enqueueAssistantDraft(r store.TxRepository, cmd domain.CommandContext, p domain.AssistantPolicy, req CreateDecisionRequest, refs []domain.VersionExpectation, now time.Time) error {
	if p.MemberID == "" {
		return deliveryError(domain.ErrInvalidTransition, "assistant policy has no enabled member")
	}
	a, input, err := assistantBinding(r, p)
	if err != nil {
		return err
	}
	if _, err = assistant.ValidatePolicyUpdate(p, input); err != nil {
		return err
	}
	poolID, estimate, err := reserveQuota(r, a.QuotaPool, req.QuotaEstimate, req.UnknownQuotaAck)
	if err != nil {
		return err
	}
	id, err := newID("RUN-")
	if err != nil {
		return err
	}
	cid, err := controlChange(r, cmd, "run", id, "request_assistant_draft", "", now)
	if err != nil {
		return err
	}
	generation, err := r.ServiceGeneration()
	if err != nil {
		return err
	}
	run := domain.Run{
		ID: domain.RunID(id), TaskID: req.TaskID, MemberID: p.MemberID, Purpose: domain.RunPurposeDraft, State: domain.RunQueued,
		PolicyVersion: p.Version, AppointmentRevisionID: p.AppointmentRevisionID, AuthorizationChangeID: cid,
		AuthorizationKey: string(cid) + "/draft/" + id, ServiceGeneration: generation, FilterPolicy: domain.FilterPolicy{Mode: "none"},
		DraftRequest: &domain.AssistantDraftRequest{Intent: req.Intent, BaseRefs: refs}, QuotaPoolID: poolID, QuotaEstimate: estimate, CreatedAt: now,
	}
	for _, ref := range refs[1:] {
		run.ContextRefs = append(run.ContextRefs, domain.FixedRef{RevisionID: ref.RevisionID})
		if ref.SubmissionID != "" {
			run.ContextRefs = append(run.ContextRefs, domain.FixedRef{SubmissionID: ref.SubmissionID})
		}
		if ref.DocID == string(run.TaskID) {
			run.TaskRevisionID, run.SpecRevision = ref.RevisionID, ref.SpecRevision
		}
	}
	for _, ref := range req.Refs {
		if !slices.Contains(run.ContextRefs, ref) {
			run.ContextRefs = append(run.ContextRefs, ref)
		}
	}
	if err = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); err != nil {
		return err
	}
	for _, topic := range []domain.OutboxTopic{domain.OutboxTopicRuntimeWakeup, domain.OutboxTopicSSEBroadcast} {
		if err = controlEvent(r, cid, topic, "run.updated", "run", id, domain.OutboxPayload{RunID: run.ID, ServiceGeneration: generation}, now); err != nil {
			return err
		}
	}
	return nil
}

func createPendingDecision(r store.TxRepository, cmd domain.CommandContext, d domain.AssistantDraft, now time.Time) error {
	id, err := newID("DEC-")
	if err != nil {
		return err
	}
	d.ID, d.Version, d.Status, d.CreatedAt = domain.DecisionID(id), 1, domain.AssistantDraftStatusPendingConfirm, now
	cid, err := controlChange(r, cmd, "decision", id, "create_decision", "", now)
	if err != nil {
		return err
	}
	if err = persistDecision(r, d, cid, now); err != nil {
		return err
	}
	r.SetDecisionResult(d, "")
	return nil
}

func persistDecision(r store.TxRepository, d domain.AssistantDraft, cid domain.ChangeID, now time.Time) error {
	if err := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAssistantDraft, AssistantDraft: &d}); err != nil {
		return err
	}
	return controlEvent(r, cid, domain.OutboxTopicSSEBroadcast, "decision.updated", "decision", string(d.ID), domain.OutboxPayload{Revision: d.Version, RunID: d.RunID}, now)
}

func resolveDecision(d *domain.AssistantDraft, status domain.AssistantDraftStatus, now time.Time) {
	d.Status, d.ResolvedAt = status, &now
	d.Version++
}

func checkDecisionBase(r store.TxRepository, policyVersion int64, refs []domain.VersionExpectation) error {
	if len(refs) == 0 || refs[0] != policyRef(policyVersion) {
		return deliveryError(domain.ErrVersionConflict, "assistant policy baseline changed")
	}
	for _, ref := range refs[1:] {
		if ref.DocType != domain.DocTypeTask && ref.DocType != domain.DocTypeReviewTask {
			if err := r.CheckVersions([]domain.VersionExpectation{ref}); err != nil {
				return err
			}
			continue
		}
		t, err := r.Task(domain.TaskID(ref.DocID))
		if hasCode(err, domain.ErrNotFound) {
			return deliveryError(domain.ErrInputChanged, "decision target is unavailable")
		}
		if err != nil {
			return err
		}
		if t.CurrentRevisionID != ref.RevisionID || t.CurrentRevision != ref.CurrentRevision || t.SpecRevision != ref.SpecRevision || taskDocType(t) != ref.DocType {
			return deliveryError(domain.ErrVersionConflict, "decision task baseline changed")
		}
		if t.ActiveSubmissionID != ref.SubmissionID {
			return deliveryError(domain.ErrInputChanged, "decision submission baseline changed")
		}
	}
	return nil
}

func (s *Service) SubmitAssistantDraftCandidate(ctx context.Context, fence domain.Fence, raw []byte, exitCode *int) error {
	_, err := s.transactions.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		if err := r.CheckFence(fence); err != nil {
			return err
		}
		run, err := r.Run(fence.RunID)
		if err != nil {
			return err
		}
		if run.Purpose != domain.RunPurposeDraft || run.DraftRequest == nil {
			return deliveryError(domain.ErrLeaseLost, "draft authorization unavailable")
		}
		c, err := assistant.ParseAssistantDraftCandidate(raw)
		if err != nil {
			return err
		}
		if !slices.Equal(c.BaseRefs, run.DraftRequest.BaseRefs) {
			return deliveryError(domain.ErrInvalidSubmission, "draft must retain authorized base_refs")
		}
		if err = checkDecisionBase(r, run.PolicyVersion, c.BaseRefs); err != nil {
			return err
		}
		d := domain.AssistantDraft{TaskID: run.TaskID, RunID: run.ID, MemberID: run.MemberID, PolicyVersion: run.PolicyVersion,
			Kind: c.Kind, Action: c.Action, Payload: c.Payload, Questions: c.Questions, PartialFields: c.PartialFields, Answers: c.Answers, BaseRefs: c.BaseRefs, Intent: run.DraftRequest.Intent}
		if _, err = decisionOperation(&d); err != nil {
			return deliveryError(domain.ErrInvalidSubmission, err.Error())
		}
		now := time.Now().UTC()
		if err = createPendingDecision(r, domain.CommandContext{PrincipalID: "runtime"}, d, now); err != nil {
			return err
		}
		prior := run.State
		run.State, run.EndedAt, run.ExitCode = domain.RunExited, &now, exitCode
		if err = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run, ExpectedRunState: prior}); err != nil {
			return err
		}
		// The decision event carries the Run identity for refreshing both projections.
		return nil
	})
	return err
}
