package assistant

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/brianuuuu/xinghe/internal/domain"
)

type DraftCandidate struct {
	Kind          domain.AssistantDraftKind
	Action        domain.DirectiveKind
	Payload       json.RawMessage
	Questions     []string
	PartialFields json.RawMessage
	Answers       map[string]string
	BaseRefs      []domain.VersionExpectation
}

var actionFields = map[domain.DirectiveKind]string{
	"create_task":  "spec assign assignment acceptance_node",
	"assign":       "task_id member_id appointment_revision_id unknown_quota_ack quota_estimate",
	"supplement":   "task_id spec_patch body resolve_block evidence_refs",
	"return":       "task_id submission_id reason required_changes",
	"accept":       "task_id submission_id review_submission_id aggregate_refs override reason",
	"cancel":       "task_id reason cancel_children",
	"decompose":    "task_id children",
	"review":       "task_id submission_id reviewer_id appointment_revision_id title goal acceptance_criteria assign_review unknown_quota_ack quota_estimate",
	"inquire_wake": "task_id member_id appointment_revision_id body refs unknown_quota_ack quota_estimate",
}

func ParseAssistantDraftCandidate(raw []byte) (DraftCandidate, error) {
	var c DraftCandidate
	if len(raw) > domain.MaxAssistantDraftBytes {
		return c, problem(domain.ErrInvalidSubmission, "assistant draft exceeds size limit")
	}
	if err := domain.DecodeStrictJSON(raw, &c); err != nil {
		return c, problem(domain.ErrInvalidSubmission, "invalid assistant draft JSON: "+err.Error())
	}
	if err := ValidateDraftCandidate(c); err != nil {
		return c, problem(domain.ErrInvalidSubmission, err.Error())
	}
	return c, nil
}

func ValidateDraftCandidate(c DraftCandidate) error {
	if err := ValidateBaseRefs(c.BaseRefs); err != nil {
		return err
	}
	switch c.Kind {
	case domain.AssistantDraftKindNeedClarification:
		if c.Action != "" || len(c.Payload) != 0 || len(c.Questions) == 0 {
			return problem(domain.ErrInvalidRequest, "clarification requires questions and cannot contain an action")
		}
		for _, question := range c.Questions {
			if strings.TrimSpace(question) == "" {
				return problem(domain.ErrInvalidRequest, "clarification question is empty")
			}
		}
		if c.PartialFields != nil && !objectJSON(c.PartialFields) {
			return problem(domain.ErrInvalidRequest, "partial_fields must be an object")
		}
	case domain.AssistantDraftKindActionProposal:
		allowed, ok := actionFields[c.Action]
		if !ok || !objectJSON(c.Payload) || c.Questions != nil || c.PartialFields != nil || c.Answers != nil {
			return problem(domain.ErrInvalidRequest, "proposal requires a supported action and structured payload")
		}
		var fields map[string]json.RawMessage
		if err := domain.DecodeStrictJSON(c.Payload, &fields); err != nil {
			return problem(domain.ErrInvalidRequest, "invalid proposal payload")
		}
		for field := range fields {
			if !strings.Contains(" "+allowed+" ", " "+field+" ") || strings.Contains(field, " ") || field == "" {
				return problem(domain.ErrInvalidRequest, "unsupported proposal payload field")
			}
		}
	default:
		return problem(domain.ErrInvalidRequest, "unsupported candidate kind")
	}
	return nil
}

func objectJSON(raw []byte) bool {
	return bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) && json.Valid(raw)
}

func ValidateBaseRefs(refs []domain.VersionExpectation) error {
	if len(refs) == 0 || refs[0].Target != domain.VersionAssistantPolicy {
		return problem(domain.ErrInvalidRequest, "base_refs must start with the assistant policy version")
	}
	policy := domain.VersionExpectation{Target: domain.VersionAssistantPolicy, Version: refs[0].Version}
	if refs[0] != policy || policy.Version < 1 {
		return problem(domain.ErrInvalidRequest, "invalid assistant policy baseline")
	}
	seen := map[string]bool{}
	for _, ref := range refs[1:] {
		if ref.Target != "" || ref.Version != 0 || !ref.DocType.Valid() || ref.DocID == "" || ref.RevisionID == "" || ref.CurrentRevision < 1 || seen[ref.DocID] {
			return problem(domain.ErrInvalidRequest, "incomplete or duplicate target baseline")
		}
		switch ref.DocType {
		case domain.DocTypeTask, domain.DocTypeReviewTask:
			if ref.SpecRevision < 1 {
				return problem(domain.ErrInvalidRequest, "task baseline requires a specification version")
			}
		case domain.DocTypeProject, domain.DocTypeProjectDoc, domain.DocTypeRole, domain.DocTypeAppointment:
			if ref.SpecRevision != 0 || ref.SubmissionID != "" {
				return problem(domain.ErrInvalidRequest, "invalid document baseline")
			}
		default:
			return problem(domain.ErrInvalidRequest, "unsupported baseline document type")
		}
		seen[ref.DocID] = true
	}
	return nil
}

func ValidateDecisionConfirmation(d domain.AssistantDraft, expectedVersion, policyVersion int64, confirmed bool, refs []domain.VersionExpectation) error {
	if !confirmed {
		return problem(domain.ErrAssistantConfirmationRequired, "explicit administrator confirmation required")
	}
	if expectedVersion < 1 || len(refs) == 0 {
		return problem(domain.ErrPreconditionRequired, "decision version and base_refs are required")
	}
	if d.Version != expectedVersion || d.PolicyVersion != policyVersion || d.Status == domain.AssistantDraftStatusStale {
		return problem(domain.ErrVersionConflict, "decision version or policy changed")
	}
	if d.Status != domain.AssistantDraftStatusPendingConfirm {
		return problem(domain.ErrInvalidTransition, "decision is already resolved")
	}
	if !slices.Equal(d.BaseRefs, refs) {
		return problem(domain.ErrVersionConflict, "confirmation base_refs do not match the decision")
	}
	return nil
}
