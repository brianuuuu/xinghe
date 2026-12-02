package docflow

import (
	"context"
	"encoding/json"
	"time"

	"github.com/brianuuuu/xinghe/internal/assistant"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

type decisionMutation struct {
	verify func(context.Context, *Service) error
	apply  func(store.TxRepository, domain.CommandContext) error
}

type decisionSpec struct {
	TaskSpecPatch
	ProjectID          domain.ProjectID
	ParentTaskID       domain.TaskID
	Kind               domain.TaskKind
	TargetSubmissionID domain.SubmissionID
}

func (spec decisionSpec) applyTo(d *domain.TaskDocument) {
	applySpec(d, &spec.TaskSpecPatch)
	if spec.ProjectID != "" {
		d.Task.ProjectID = spec.ProjectID
	}
	if spec.ParentTaskID != "" {
		d.Task.ParentTaskID = spec.ParentTaskID
	}
	if spec.Kind != "" {
		d.Task.Kind = spec.Kind
	}
	if spec.TargetSubmissionID != "" {
		d.Task.TargetSubmissionID = spec.TargetSubmissionID
	}
}

type decisionAssignment struct {
	MemberID              domain.MemberID
	AppointmentRevisionID domain.RevisionID
	UnknownQuotaAck       bool
	QuotaEstimate         *float64
}

type decisionCreatePayload struct {
	Spec           decisionSpec
	Assign         bool
	Assignment     decisionAssignment
	AcceptanceNode bool
}

type decisionDecomposePayload struct {
	TaskID   domain.TaskID
	Children []struct {
		LocalKey      string
		Spec          decisionSpec
		DependsOn     []domain.TaskID
		DependsOnKeys []string
	}
}

func decisionPayload[T any](raw json.RawMessage) (payload T, err error) {
	if e := domain.DecodeStrictJSON(raw, &payload); e != nil {
		err = invalid("invalid decision payload: " + e.Error())
	}
	return
}

func decisionTaskRef(refs []domain.VersionExpectation, id domain.TaskID) (domain.VersionExpectation, bool) {
	for _, ref := range refs {
		if ref.DocID == string(id) && (ref.DocType == domain.DocTypeTask || ref.DocType == domain.DocTypeReviewTask) {
			return ref, true
		}
	}
	return domain.VersionExpectation{}, false
}

func hasTaskRef(refs []domain.VersionExpectation, id domain.TaskID) bool {
	_, ok := decisionTaskRef(refs, id)
	return ok
}

func decisionOperation(d *domain.AssistantDraft) (decisionMutation, error) {
	candidate := assistant.DraftCandidate{Kind: d.Kind, Action: d.Action, Payload: d.Payload, Questions: d.Questions, PartialFields: d.PartialFields, Answers: d.Answers, BaseRefs: d.BaseRefs}
	if err := assistant.ValidateDraftCandidate(candidate); err != nil {
		return decisionMutation{}, err
	}
	if d.Kind == domain.AssistantDraftKindNeedClarification {
		if d.TaskID != "" && !hasTaskRef(d.BaseRefs, d.TaskID) {
			return decisionMutation{}, invalid("clarification task requires a fixed baseline")
		}
		return clarificationOperation(*d)
	}
	if d.Action == "create_task" {
		return createDecisionTaskOperation(*d)
	}
	var target struct {
		TaskID domain.TaskID `json:"task_id"`
	}
	if err := json.Unmarshal(d.Payload, &target); err != nil {
		return decisionMutation{}, invalid("invalid decision task")
	}
	if target.TaskID == "" {
		target.TaskID = d.TaskID
	}
	if d.TaskID != "" && target.TaskID != d.TaskID {
		return decisionMutation{}, invalid("proposal targets another task")
	}
	base, ok := decisionTaskRef(d.BaseRefs, target.TaskID)
	if !ok {
		return decisionMutation{}, invalid("proposal task requires a fixed baseline")
	}
	d.TaskID = target.TaskID
	switch d.Action {
	case "assign":
		req, err := decisionPayload[AssignTaskRequest](d.Payload)
		req.TaskID = target.TaskID
		return decisionMutation{apply: func(r store.TxRepository, cmd domain.CommandContext) error {
			cid, err := newID("CH-")
			if err != nil {
				return err
			}
			return assignTask(r, cmd, req, domain.ChangeID(cid), true)
		}}, err
	case "supplement":
		req, err := decisionPayload[SupplementTaskRequest](d.Payload)
		req.TaskID = target.TaskID
		return decisionMutation{verify: func(ctx context.Context, s *Service) error { return s.verifySupplement(ctx, req) },
			apply: func(r store.TxRepository, cmd domain.CommandContext) error { return supplementTask(r, cmd, req) }}, err
	case "return":
		req, err := decisionPayload[ReturnTaskRequest](d.Payload)
		req.TaskID = target.TaskID
		if err == nil && req.SubmissionID != base.SubmissionID {
			err = invalid("return submission must match base_refs")
		}
		return decisionMutation{apply: func(r store.TxRepository, cmd domain.CommandContext) error { return returnTask(r, cmd, req) }}, err
	case "accept":
		req, err := decisionPayload[AcceptTaskRequest](d.Payload)
		req.TaskID = target.TaskID
		if err == nil && req.SubmissionID != base.SubmissionID {
			err = invalid("acceptance submission must match base_refs")
		}
		return decisionMutation{verify: func(ctx context.Context, s *Service) error { return s.verifyAccept(ctx, req) },
			apply: func(r store.TxRepository, cmd domain.CommandContext) error { return acceptTask(r, cmd, req) }}, err
	case "cancel":
		req, err := decisionPayload[CancelTaskRequest](d.Payload)
		req.TaskID = target.TaskID
		for _, child := range req.CancelChildren {
			childBase, ok := decisionTaskRef(d.BaseRefs, child.TaskID)
			if !ok || childBase.CurrentRevision != child.ExpectedRevision || childBase.SpecRevision != child.ExpectedSpecRevision {
				return decisionMutation{}, invalid("cancelled child requires matching base_refs")
			}
		}
		return decisionMutation{apply: func(r store.TxRepository, cmd domain.CommandContext) error { return cancelTask(r, cmd, req) }}, err
	case "decompose":
		req, err := decisionPayload[decisionDecomposePayload](d.Payload)
		return decisionMutation{apply: func(r store.TxRepository, cmd domain.CommandContext) error {
			parent, err := actionTask(r, cmd, target.TaskID)
			if err != nil {
				return err
			}
			if len(req.Children) == 0 {
				return invalid("decomposition requires children")
			}
			children := make([]DecomposeChild, 0, len(req.Children))
			for _, child := range req.Children {
				var d domain.TaskDocument
				child.Spec.applyTo(&d)
				children = append(children, DecomposeChild{LocalKey: child.LocalKey, Document: d, DependsOn: child.DependsOn, DependsOnKeys: child.DependsOnKeys})
			}
			return saveDecomposition(r, cmd, parent.Task, children, time.Now().UTC())
		}}, err
	case "review":
		req, err := decisionPayload[struct {
			TaskID domain.TaskID
			CreateReviewTaskRequest
		}](d.Payload)
		req.CreateReviewTaskRequest.TaskID = target.TaskID
		if err == nil && req.SubmissionID != base.SubmissionID {
			err = invalid("review submission must match base_refs")
		}
		return decisionMutation{verify: func(ctx context.Context, s *Service) error {
			return s.verifyReviewTarget(ctx, req.CreateReviewTaskRequest)
		},
			apply: func(r store.TxRepository, cmd domain.CommandContext) error {
				return createReviewTask(r, cmd, req.CreateReviewTaskRequest)
			}}, err
	case "inquire_wake":
		req, err := decisionPayload[InquireTaskRequest](d.Payload)
		req.TaskID, req.Mode = target.TaskID, "wake"
		return decisionMutation{verify: func(ctx context.Context, s *Service) error { return s.verifyActionRefs(ctx, req.Refs) },
			apply: func(r store.TxRepository, cmd domain.CommandContext) error { return inquireTask(r, cmd, req) }}, err
	}
	return decisionMutation{}, invalid("unsupported decision action")
}

func createDecisionTaskOperation(d domain.AssistantDraft) (decisionMutation, error) {
	payload, err := decisionPayload[decisionCreatePayload](d.Payload)
	if err != nil {
		return decisionMutation{}, err
	}
	doc := domain.TaskDocument{Task: domain.Task{Kind: domain.TaskKindExecution, ProjectID: "P-inbox"}}
	payload.Spec.applyTo(&doc)
	parent := doc.Task.ParentTaskID
	if parent == "" {
		parent = d.TaskID
	}
	if parent != "" && (!hasTaskRef(d.BaseRefs, parent) || (d.TaskID != "" && d.TaskID != parent)) {
		return decisionMutation{}, invalid("new task parent requires a matching fixed baseline")
	}
	req := PublishManualTaskRequest{Assign: payload.Assign, AcceptanceNode: payload.AcceptanceNode,
		Assignment: AssignTaskRequest{MemberID: payload.Assignment.MemberID, AppointmentRevisionID: payload.Assignment.AppointmentRevisionID,
			UnknownQuotaAck: payload.Assignment.UnknownQuotaAck, QuotaEstimate: payload.Assignment.QuotaEstimate}}
	return decisionMutation{
		verify: func(ctx context.Context, s *Service) error {
			if err := validateDocument(doc); err != nil {
				return err
			}
			return s.verifyObjects(ctx, doc.Task.Inputs, nil)
		},
		apply: func(r store.TxRepository, cmd domain.CommandContext) error {
			return publishManualTask(r, cmd, req, doc, parent)
		},
	}, nil
}

func clarificationOperation(d domain.AssistantDraft) (decisionMutation, error) {
	// Answers remain on the confirmed decision. Structured task fields can also
	// be picked up in a separate editing draft.
	if d.PartialFields == nil {
		return decisionMutation{}, nil
	}
	spec, err := decisionPayload[decisionSpec](d.PartialFields)
	if err != nil {
		return decisionMutation{}, err
	}
	return decisionMutation{apply: func(r store.TxRepository, cmd domain.CommandContext) error {
		doc := domain.TaskDocument{Task: domain.Task{ProjectID: "P-inbox"}}
		var baseline domain.RevisionID
		var project domain.ProjectID
		var parent domain.TaskID
		if d.TaskID != "" {
			task, err := r.Task(d.TaskID)
			if err != nil {
				return err
			}
			doc, err = taskDocument(r, task)
			if err != nil {
				return err
			}
			baseline, project, parent = task.CurrentRevisionID, task.ProjectID, task.ParentTaskID
		}
		spec.applyTo(&doc)
		if err := activeProject(r, doc.Task.ProjectID); err != nil {
			return err
		}
		if d.TaskID != "" && (doc.Task.ProjectID != project || doc.Task.ParentTaskID != parent) {
			return invalid("clarification cannot move an existing task draft")
		}
		if doc.Task.ParentTaskID != "" && !hasTaskRef(d.BaseRefs, doc.Task.ParentTaskID) && d.TaskID == "" {
			return invalid("clarification parent requires a fixed baseline")
		}
		id, err := newID("D-")
		if err != nil {
			return err
		}
		draft := domain.TaskDraft{ID: domain.TaskDraftID(id), TaskID: d.TaskID, BaseRevisionID: baseline, ProjectID: doc.Task.ProjectID,
			ParentTaskID: doc.Task.ParentTaskID, Draft: doc, Version: 1, Status: domain.TaskDraftStatusEditing, CreatedBy: cmd.PrincipalID, UpdatedAt: time.Now().UTC()}
		return saveDraftChange(r, cmd, draft, "confirm_clarification")
	}}, nil
}
