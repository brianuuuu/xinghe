package docflow

import (
	"context"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

type PublishTaskDraftRequest struct {
	TaskID                                               domain.TaskID
	DraftID                                              domain.TaskDraftID
	DraftVersion, ExpectedRevision, ExpectedSpecRevision int64
	Assign                                               bool
	Assignment                                           AssignTaskRequest
}

func (s *Service) PublishTaskDraft(ctx context.Context, cmd domain.CommandContext, req PublishTaskDraftRequest) (result domain.CommitResult, err error) {
	cmd, err = actionExpected(cmd, req.TaskID, req.ExpectedRevision, req.ExpectedSpecRevision)
	if err != nil {
		return
	}
	if req.DraftVersion < 1 {
		return result, &domain.AppError{Code: domain.ErrPreconditionRequired}
	}
	draft, err := s.GetTaskDraft(ctx, req.DraftID)
	if err != nil {
		return
	}
	if err = s.verifyActionRefs(ctx, draft.Draft.Task.Inputs); err != nil {
		return
	}
	cmd.ExpectedVersions = append(cmd.ExpectedVersions, domain.VersionExpectation{Target: domain.VersionTaskDraft, DocID: string(req.DraftID), Version: req.DraftVersion})
	result, err = s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		d, e := actionTask(r, cmd, req.TaskID)
		if e != nil {
			return e
		}
		a, e := r.Authority(domain.AuthorityQuery{TaskDraftID: req.DraftID})
		if e != nil {
			return e
		}
		draft := *a.TaskDraft
		if draft.Status != domain.TaskDraftStatusEditing || draft.TaskID != req.TaskID || draft.BaseRevisionID != d.Task.CurrentRevisionID {
			return &domain.AppError{Code: domain.ErrVersionConflict}
		}
		applySpec(&d, &TaskSpecPatch{Title: &draft.Draft.Task.Title, Goal: &draft.Draft.Goal, AssignmentReason: &draft.Draft.AssignmentReason, AcceptanceCriteria: &draft.Draft.AcceptanceCriteria, FileScope: &draft.Draft.Task.FileScope, Inputs: &draft.Draft.Task.Inputs, DependsOn: &draft.Draft.Task.DependsOn, Presentation: &draft.Draft.Presentation})
		if e = validateActionSpec(r, d); e != nil {
			return e
		}
		now := time.Now().UTC()
		if e = staleDrafts(r, map[domain.TaskID]bool{d.Task.ID: true}, nil, now); e != nil {
			return e
		}
		d.Task.SpecRevision++
		if e = stopTargetReviews(r, d.Task.ID, d.Task.ActiveSubmissionID, now); e != nil {
			return e
		}
		d.Task.ActiveSubmissionID = ""
		d.Task.BusinessState = domain.BusinessPublished
		if e = stopTask(r, d.Task.ID, now); e != nil {
			return e
		}
		cid, e := actionChange(r, cmd, d, "publish_draft", "", now)
		if e != nil {
			return e
		}
		if e = persistAction(r, cmd, d, cid, "supplement", "publish draft", nil, d.Task.OwnerMemberID, now); e != nil {
			return e
		}
		draft.Status = domain.TaskDraftStatusPublished
		draft.Version++
		draft.UpdatedAt = now
		if e = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTaskDraft, TaskDraft: &draft}); e != nil {
			return e
		}
		if req.Assign {
			assignment := req.Assignment
			assignment.TaskID = req.TaskID
			newChange, e := newID("CH-")
			if e != nil {
				return e
			}
			return assignTask(r, cmd, assignment, domain.ChangeID(newChange), true)
		}
		return nil
	})
	s.notifyStops(ctx, TaskActionResult{CommitResult: result}, err)
	return result, err
}
