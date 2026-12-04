package docflow

import (
	"context"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

type CreateReviewTaskRequest struct {
	TaskID                                 domain.TaskID `json:"-"`
	ExpectedRevision, ExpectedSpecRevision int64
	SubmissionID                           domain.SubmissionID
	ReviewerID                             domain.MemberID
	AppointmentRevisionID                  domain.RevisionID
	Title, Goal                            string
	AcceptanceCriteria                     []string
	AssignReview, UnknownQuotaAck          bool
	QuotaEstimate                          *float64
}

type CreateReviewTaskResult struct {
	ReviewTaskID          domain.TaskID
	ChangeID              domain.ChangeID
	RevisionID            domain.RevisionID
	CurrentRevision       int64
	SpecRevision          int64
	ReviewRevisionID      domain.RevisionID
	ReviewCurrentRevision int64
	ReviewSpecRevision    int64
	RunID                 domain.RunID `json:",omitempty"`
}

func (s *Service) CreateReviewTask(ctx context.Context, cmd domain.CommandContext, req CreateReviewTaskRequest) (CreateReviewTaskResult, error) {
	var result CreateReviewTaskResult
	if err := requireAdmin(cmd); err != nil {
		return result, err
	}
	cmd, err := actionExpected(cmd, req.TaskID, req.ExpectedRevision, req.ExpectedSpecRevision)
	if err != nil {
		return result, err
	}
	if err = s.verifyReviewTarget(ctx, req); err != nil {
		return result, err
	}
	commit, err := s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		return createReviewTask(r, cmd, req)
	})
	if err != nil {
		return result, err
	}
	if len(commit.RevisionIDs) < 2 {
		return result, deliveryError(domain.ErrIntegrityError, "review command is missing its committed revisions")
	}
	err = s.transactions.View(ctx, func(r store.ReadRepository) error {
		source, err := r.Revision(commit.RevisionIDs[0])
		if err != nil {
			return err
		}
		review, err := r.Revision(commit.RevisionIDs[len(commit.RevisionIDs)-1])
		if err != nil {
			return err
		}
		result = CreateReviewTaskResult{ReviewTaskID: domain.TaskID(review.DocID), ChangeID: commit.ChangeID,
			RevisionID: source.ID, CurrentRevision: source.RevNum, SpecRevision: source.SpecRevision,
			ReviewRevisionID: review.ID, ReviewCurrentRevision: review.RevNum, ReviewSpecRevision: review.SpecRevision, RunID: commit.RunID}
		return nil
	})
	return result, err
}

func createReviewTask(r store.TxRepository, cmd domain.CommandContext, req CreateReviewTaskRequest) error {
	source, err := actionTask(r, cmd, req.TaskID)
	if err != nil {
		return err
	}
	if !submittedState(source.Task.BusinessState) {
		return deliveryError(domain.ErrInvalidTransition, "source task is not submitted")
	}
	if req.SubmissionID == "" {
		req.SubmissionID = source.Task.ActiveSubmissionID
	}
	sub, err := activeSubmission(r, source.Task, req.SubmissionID)
	if err != nil {
		return err
	}
	if req.ReviewerID == sub.MemberID {
		return invalid("reviewer cannot review own submission")
	}
	a, err := r.Authority(domain.AuthorityQuery{MemberID: req.ReviewerID})
	if err != nil {
		return err
	}
	if !a.Member.Enabled {
		return invalid("reviewer is disabled")
	}
	if req.AppointmentRevisionID == "" {
		revID, err := resolveMemberAppointment(r, cmd, req.ReviewerID)
		if err != nil {
			return err
		}
		req.AppointmentRevisionID = revID
	}
	appointment, err := fixedAppointment(r, req.ReviewerID, req.AppointmentRevisionID)
	if err != nil {
		return err
	}
	if appointment.CurrentRevisionID != req.AppointmentRevisionID || appointment.RevokedAt != nil || appointment.MemberID != req.ReviewerID {
		return deliveryError(domain.ErrInputChanged, "reviewer appointment revoked or changed")
	}
	id, err := newID("T-")
	if err != nil {
		return err
	}
	review := domain.TaskDocument{Task: domain.Task{
		ID: domain.TaskID(id), Kind: domain.TaskKindReview, ProjectID: source.Task.ProjectID,
		ParentTaskID: source.Task.ID, TargetSubmissionID: sub.ID, FileScope: []string{},
		Title: req.Title, Inputs: []domain.FixedRef{{SubmissionID: sub.ID}, {RevisionID: sub.ReportRevisionID}},
	}, Goal: req.Goal, AcceptanceCriteria: req.AcceptanceCriteria}
	if strings.TrimSpace(review.Task.Title) == "" {
		review.Task.Title = source.Task.Title + " · 评审"
	}
	if strings.TrimSpace(review.Goal) == "" {
		review.Goal = "独立核验固定交付是否满足源任务的验收标准。"
	}
	if len(review.AcceptanceCriteria) == 0 {
		review.AcceptanceCriteria = []string{"提交包含评审结论、问题及验证证据的报告。"}
	}
	if err = validateActionSpec(r, review); err != nil {
		return err
	}
	review.Task.OwnerMemberID, review.Task.AppointmentRevisionID = req.ReviewerID, req.AppointmentRevisionID
	now := time.Now().UTC()
	cid, err := actionChange(r, cmd, source, "create_review", "", now, domain.FixedRef{SubmissionID: sub.ID})
	if err != nil {
		return err
	}
	source.Task.BusinessState = domain.BusinessReviewing
	if err = persistAction(r, cmd, source, cid, "create_review", "", nil, "", now); err != nil {
		return err
	}
	reviewChange, err := publishTaskNode(r, cmd, review, now)
	if err != nil || !req.AssignReview {
		return err
	}
	return assignTask(r, cmd, AssignTaskRequest{TaskID: review.Task.ID, MemberID: req.ReviewerID,
		AppointmentRevisionID: req.AppointmentRevisionID, UnknownQuotaAck: req.UnknownQuotaAck, QuotaEstimate: req.QuotaEstimate}, reviewChange, false)
}

func (s *Service) verifyReviewTarget(ctx context.Context, req CreateReviewTaskRequest) error {
	if req.ReviewerID == "" {
		return invalid("reviewer is required")
	}
	closure := store.NewReferenceClosure()
	err := s.transactions.View(ctx, func(r store.ReadRepository) error {
		subID := req.SubmissionID
		if subID == "" && req.TaskID != "" {
			if task, err := r.Task(req.TaskID); err == nil {
				subID = task.ActiveSubmissionID
			}
		}
		if subID == "" {
			return invalid("submission is required")
		}
		refs := []domain.FixedRef{{SubmissionID: subID}}
		if req.AppointmentRevisionID != "" {
			refs = append(refs, domain.FixedRef{RevisionID: req.AppointmentRevisionID})
		}
		if err := closure.Collect(r, refs); err != nil {
			return err
		}
		sub, err := r.Submission(subID)
		if err != nil {
			return err
		}
		report, err := r.Revision(sub.ReportRevisionID)
		if err != nil {
			return err
		}
		if report.DocID != string(sub.ID) {
			return deliveryError(domain.ErrIntegrityError, "review target report does not match submission")
		}
		if sub.ResultSnapshotHash != "" && domain.ValidateSHA256Hex(sub.FilterPolicy.PolicyHash) != nil {
			return deliveryError(domain.ErrIntegrityError, "review target has an invalid snapshot policy")
		}
		return closure.AddObject(domain.ObjectRef{SHA256: report.ContentSHA256, Size: int64(len(report.RawMarkdown))})
	})
	if err != nil {
		return err
	}
	return closure.Verify(ctx, s.objects)
}

func reviewTasks(r store.ReadRepository, source domain.TaskID) ([]domain.Task, error) {
	return taskPages(r, domain.ListQuery{ReviewSourceTaskID: source})
}

func stopTargetReviews(r store.TxRepository, source domain.TaskID, target domain.SubmissionID, now time.Time) error {
	if target == "" {
		return nil
	}
	return stopReviews(r, source, target, now)
}

// An empty target means all existing reviews, used before replacing a delivery.
func stopReviews(r store.TxRepository, source domain.TaskID, target domain.SubmissionID, now time.Time) error {
	tasks, err := reviewTasks(r, source)
	if err != nil {
		return err
	}
	ids := map[domain.TaskID]bool{source: true}
	targets := map[domain.SubmissionID]bool{}
	if target != "" {
		targets[target] = true
	}
	for _, review := range tasks {
		if target == "" || review.TargetSubmissionID == target {
			ids[review.ID] = true
			targets[review.TargetSubmissionID] = true
			state, err := r.TaskOpenRunState(review.ID)
			if err != nil {
				return err
			}
			if state == "" {
				continue
			}
			if err = stopTask(r, review.ID, now); err != nil {
				return err
			}
		}
	}
	if len(targets) == 0 {
		return nil
	}
	return staleDrafts(r, ids, targets, now)
}

type ReviewSummary struct {
	ReviewTaskID       domain.TaskID
	TargetSubmissionID domain.SubmissionID
	ReviewerID         domain.MemberID
	BusinessState      domain.BusinessState
	ReviewSubmissionID domain.SubmissionID      `json:",omitempty"`
	Outcome            domain.SubmissionOutcome `json:",omitempty"`
	CurrentTarget      bool
	Valid              bool
}

func matchesReviewTarget(source domain.Task, target domain.Submission, review domain.Task) bool {
	return target.ID != "" && target.ID == source.ActiveSubmissionID && target.TaskID == source.ID &&
		target.SpecRevision == source.SpecRevision && target.Outcome == domain.SubmissionOutcomeCompleted &&
		review.Kind == domain.TaskKindReview && review.ProjectID == source.ProjectID && review.TargetSubmissionID == target.ID
}

func reviewEvidence(r store.ReadRepository, source domain.Task, target domain.Submission, review domain.Task, sub domain.Submission) (bool, error) {
	if !matchesReviewTarget(source, target, review) ||
		sub.TaskID != review.ID || sub.Outcome != domain.SubmissionOutcomeCompleted || sub.MemberID == target.MemberID {
		return false, nil
	}
	// Use the task revision authorized for this particular delivery.
	v, err := r.Revision(sub.TaskRevisionID)
	if err != nil {
		return false, err
	}
	d := v.Structured.Task
	return v.DocType == domain.DocTypeReviewTask && v.DocID == string(review.ID) && v.SpecRevision == sub.SpecRevision &&
		d != nil && d.Task.TargetSubmissionID == target.ID, nil
}

// TaskReviews reports fixed review history, including deliveries that are stale
// with respect to the source task's current active submission.
func TaskReviews(r store.ReadRepository, source domain.Task, only domain.SubmissionID) ([]ReviewSummary, error) {
	tasks, err := reviewTasks(r, source.ID)
	if err != nil {
		return nil, err
	}
	var target domain.Submission
	if source.ActiveSubmissionID != "" && (only == "" || only == source.ActiveSubmissionID) {
		target, err = r.Submission(source.ActiveSubmissionID)
		if err != nil {
			return nil, err
		}
	}
	result := []ReviewSummary{}
	for _, review := range tasks {
		if only != "" && review.TargetSubmissionID != only {
			continue
		}
		summary := ReviewSummary{ReviewTaskID: review.ID, TargetSubmissionID: review.TargetSubmissionID,
			ReviewerID: review.OwnerMemberID, BusinessState: review.BusinessState, CurrentTarget: matchesReviewTarget(source, target, review)}
		q := domain.ListQuery{Kind: domain.ListSubmissions, TaskID: review.ID, Limit: 1000}
		for {
			page, err := r.List(q)
			if err != nil {
				return nil, err
			}
			if q.Cursor == "" && len(page.Submissions) == 0 {
				result = append(result, summary)
			}
			for _, sub := range page.Submissions {
				item := summary
				item.ReviewSubmissionID, item.ReviewerID, item.Outcome = sub.ID, sub.MemberID, sub.Outcome
				item.Valid, err = reviewEvidence(r, source, target, review, sub)
				if err != nil {
					return nil, err
				}
				result = append(result, item)
			}
			if page.NextCursor == "" {
				break
			}
			q.Cursor = page.NextCursor
		}
	}
	return result, nil
}

func acceptanceReview(r store.ReadRepository, source domain.Task, target domain.Submission, requested domain.SubmissionID) (domain.SubmissionID, error) {
	if requested != "" {
		sub, err := r.Submission(requested)
		if err != nil {
			return "", err
		}
		review, err := r.Task(sub.TaskID)
		if err != nil {
			return "", err
		}
		valid, err := reviewEvidence(r, source, target, review, sub)
		if err != nil {
			return "", err
		}
		if !valid {
			return "", deliveryError(domain.ErrInputChanged, "review does not match the current completed submission")
		}
		return requested, nil
	}
	if source.BusinessState == domain.BusinessAwaitingAcceptance {
		reviews, err := TaskReviews(r, source, target.ID)
		if err != nil {
			return "", err
		}
		for _, review := range reviews {
			if review.Valid {
				return review.ReviewSubmissionID, nil
			}
		}
	}
	return "", nil
}
