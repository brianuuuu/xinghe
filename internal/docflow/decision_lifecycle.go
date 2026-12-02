package docflow

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/assistant"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func (s *Service) UpdateDecision(ctx context.Context, cmd domain.CommandContext, id domain.DecisionID, req UpdateDecisionRequest) (domain.CommitResult, error) {
	return s.mutateDecision(ctx, cmd, id, req.ExpectedVersion, func(r store.TxRepository, a domain.AuthoritySnapshot, now time.Time) error {
		d := a.Decision
		if err := checkDecisionBase(r, a.AssistantPolicy.Version, d.BaseRefs); err != nil {
			return commitStaleDecision(r, cmd, *d, err, now)
		}
		if req.Payload != nil {
			d.Payload = req.Payload
		}
		if req.PartialFields != nil {
			d.PartialFields = req.PartialFields
		}
		if req.Questions != nil {
			d.Questions = *req.Questions
		}
		if req.Answers != nil {
			d.Answers = *req.Answers
		}
		taskID := d.TaskID
		if _, err := decisionOperation(d); err != nil {
			return err
		}
		if d.TaskID != taskID {
			return invalid("decision target is immutable")
		}
		d.Version++
		return recordDecisionResolution(r, cmd, *d, "update_decision", "", now)
	})
}

func (s *Service) RejectDecision(ctx context.Context, cmd domain.CommandContext, id domain.DecisionID, version int64, reason string) (domain.CommitResult, error) {
	if strings.TrimSpace(reason) == "" {
		return domain.CommitResult{}, invalid("rejection reason required")
	}
	return s.mutateDecision(ctx, cmd, id, version, func(r store.TxRepository, a domain.AuthoritySnapshot, now time.Time) error {
		d := a.Decision
		resolveDecision(d, domain.AssistantDraftStatusRejected, now)
		return recordDecisionResolution(r, cmd, *d, "reject_decision", reason, now)
	})
}

func (s *Service) ConfirmDecision(ctx context.Context, cmd domain.CommandContext, id domain.DecisionID, req ConfirmDecisionRequest) (domain.CommitResult, error) {
	if err := adminWrite(cmd); err != nil {
		return domain.CommitResult{}, err
	}
	if !req.Confirmed {
		return domain.CommitResult{}, deliveryError(domain.ErrAssistantConfirmationRequired, "explicit administrator confirmation required")
	}
	if req.ExpectedVersion < 1 || len(req.BaseRefs) == 0 {
		return domain.CommitResult{}, deliveryError(domain.ErrPreconditionRequired, "expected decision version and base_refs required")
	}
	// Verify immutable files outside the write transaction. Compare the decision
	// and every mutable baseline again before using the prepared mutation.
	preview, previewErr := s.GetDecision(ctx, id)
	var op decisionMutation
	if previewErr == nil {
		previewErr = assistant.ValidateDecisionConfirmation(preview, req.ExpectedVersion, preview.PolicyVersion, req.Confirmed, req.BaseRefs)
	}
	if previewErr == nil {
		op, previewErr = decisionOperation(&preview)
		if previewErr == nil && op.verify != nil {
			previewErr = op.verify(ctx, s)
		}
	}
	result, err := s.mutateDecision(ctx, cmd, id, req.ExpectedVersion, func(r store.TxRepository, a domain.AuthoritySnapshot, now time.Time) error {
		d := a.Decision
		if err := checkDecisionBase(r, a.AssistantPolicy.Version, d.BaseRefs); err != nil {
			return commitStaleDecision(r, cmd, *d, err, now)
		}
		if err := assistant.ValidateDecisionConfirmation(*d, req.ExpectedVersion, a.AssistantPolicy.Version, req.Confirmed, req.BaseRefs); err != nil {
			return err
		}
		if previewErr != nil {
			return previewErr
		}
		reason := ""
		if d.Kind == domain.AssistantDraftKindNeedClarification && len(d.Answers) != 0 {
			raw, err := json.Marshal(d.Answers)
			if err != nil {
				return err
			}
			reason = string(raw)
		}
		cid, err := controlChange(r, cmd, "decision", string(id), "confirm_decision", reason, now)
		if err != nil {
			return err
		}
		resolveDecision(d, domain.AssistantDraftStatusConfirmed, now)
		d.ConfirmedChangeID = cid
		if err = persistDecision(r, *d, cid, now); err != nil {
			return err
		}
		if op.apply != nil {
			if err = op.apply(r, cmd); err != nil {
				return err
			}
		}
		r.SetDecisionResult(*d, "")
		return nil
	})
	s.notifyStops(ctx, TaskActionResult{result}, err)
	return result, err
}

func (s *Service) mutateDecision(ctx context.Context, cmd domain.CommandContext, id domain.DecisionID, version int64, mutate func(store.TxRepository, domain.AuthoritySnapshot, time.Time) error) (domain.CommitResult, error) {
	if err := adminWrite(cmd); err != nil {
		return domain.CommitResult{}, err
	}
	if id == "" {
		return domain.CommitResult{}, invalid("decision ID required")
	}
	if version < 1 {
		return domain.CommitResult{}, deliveryError(domain.ErrPreconditionRequired, "expected decision version required")
	}
	result, err := s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		a, err := r.Authority(domain.AuthorityQuery{DecisionID: id})
		if err != nil {
			return err
		}
		if a.Decision.Version != version || a.Decision.Status == domain.AssistantDraftStatusStale {
			return deliveryError(domain.ErrVersionConflict, "decision version changed")
		}
		if a.Decision.Status != domain.AssistantDraftStatusPendingConfirm {
			return deliveryError(domain.ErrInvalidTransition, "decision is already resolved")
		}
		return mutate(r, a, time.Now().UTC())
	})
	if err == nil && result.DecisionConflict != "" {
		err = deliveryError(result.DecisionConflict, "decision baseline changed")
	}
	return result, err
}

func recordDecisionResolution(r store.TxRepository, cmd domain.CommandContext, d domain.AssistantDraft, action, reason string, now time.Time) error {
	cid, err := controlChange(r, cmd, "decision", string(d.ID), action, reason, now)
	if err != nil {
		return err
	}
	if err = persistDecision(r, d, cid, now); err != nil {
		return err
	}
	r.SetDecisionResult(d, "")
	return nil
}

func commitStaleDecision(r store.TxRepository, cmd domain.CommandContext, d domain.AssistantDraft, cause error, now time.Time) error {
	var code domain.ErrorCode
	switch {
	case hasCode(cause, domain.ErrVersionConflict):
		code = domain.ErrVersionConflict
	case hasCode(cause, domain.ErrInputChanged):
		code = domain.ErrInputChanged
	default:
		return cause
	}
	resolveDecision(&d, domain.AssistantDraftStatusStale, now)
	if err := recordDecisionResolution(r, cmd, d, "stale_decision", string(code), now); err != nil {
		return err
	}
	// Commit the stale state and cache the conflict for an idempotent replay.
	r.SetDecisionResult(d, code)
	return nil
}
