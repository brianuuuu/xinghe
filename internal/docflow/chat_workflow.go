package docflow

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

type StartProjectChatRequest struct {
	ProjectID        domain.ProjectID
	Title            string
	Body             string
	TargetMemberID   domain.MemberID
	WorkerMemberID   domain.MemberID
	ReviewerMemberID domain.MemberID
	FlowMode         domain.FlowMode
	PlanSteps        bool
	FileScope        []string
	Refs             []domain.FixedRef
}

type ContinueTaskChatRequest struct {
	TaskID         domain.TaskID
	Body           string
	TargetMemberID domain.MemberID
	Refs           []domain.FixedRef
	FlowMode       domain.FlowMode
	PlanSteps      *bool
}

type ChatDispatchResult struct {
	TaskID          domain.TaskID        `json:"task_id"`
	RunID           domain.RunID         `json:"run_id"`
	MessageID       domain.MessageID     `json:"message_id"`
	ChangeID        domain.ChangeID      `json:"change_id"`
	RevisionID      domain.RevisionID    `json:"revision_id"`
	CurrentRevision int64                `json:"current_revision"`
	SpecRevision    int64                `json:"spec_revision"`
	TargetMemberID  domain.MemberID      `json:"target_member_id"`
	Workflow        *domain.TaskWorkflow `json:"workflow,omitempty"`
}

type UpdateTaskWorkflowRequest struct {
	TaskID               domain.TaskID
	FlowMode             domain.FlowMode
	OrchestratorMemberID *domain.MemberID
	WorkerMemberID       *domain.MemberID
	ReviewerMemberID     *domain.MemberID
	MaxRevisions         *int
	CurrentPhase         *string
	StatusNote           *string
}

type QuickApproveRequest struct {
	TaskID domain.TaskID
	Reason string
	Commit bool
}

type QuickApproveResult struct {
	TaskID          domain.TaskID     `json:"task_id"`
	ChangeID        domain.ChangeID   `json:"change_id"`
	RevisionID      domain.RevisionID `json:"revision_id"`
	CurrentRevision int64             `json:"current_revision"`
	SpecRevision    int64             `json:"spec_revision"`
	CommitSHA       string            `json:"commit_sha,omitempty"`
}

type QuickSendReviewRequest struct {
	TaskID     domain.TaskID
	ReviewerID domain.MemberID
	Goal       string
}

func deriveTaskTitle(title, body string) string {
	if s := strings.TrimSpace(title); s != "" {
		return s
	}
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(raw), "#-*>` "))
		if line == "" {
			continue
		}
		runes := []rune(line)
		if len(runes) > 48 {
			return string(runes[:48]) + "…"
		}
		return line
	}
	return "新协作任务"
}

func resolveWorkflowMembers(r store.ReadRepository, target, worker, reviewer domain.MemberID) (orchID, workerID, reviewerID, chosenTarget domain.MemberID, err error) {
	page, err := r.List(domain.ListQuery{Kind: domain.ListMembers, Limit: 200})
	if err != nil {
		return "", "", "", "", err
	}
	a, err := r.Authority(domain.AuthorityQuery{})
	if err != nil {
		return "", "", "", "", err
	}
	var enabled []domain.Member
	for _, m := range page.Members {
		if !m.Enabled {
			continue
		}
		enabled = append(enabled, m)
		if m.CLIConfig.IsOrchestrator {
			orchID = m.ID
		}
	}
	if orchID == "" && a.AssistantPolicy.MemberID != "" {
		for _, m := range enabled {
			if m.ID == a.AssistantPolicy.MemberID {
				orchID = m.ID
				break
			}
		}
	}
	if len(enabled) == 0 {
		return "", "", "", "", invalid("请先在「成员与额度」中添加并启用至少一位成员")
	}
	workerID = worker
	if workerID == "" {
		for _, m := range enabled {
			if m.ID != orchID {
				workerID = m.ID
				break
			}
		}
		if workerID == "" {
			workerID = enabled[0].ID
		}
	}
	reviewerID = reviewer
	if reviewerID == "" {
		if orchID != "" && orchID != workerID {
			reviewerID = orchID
		} else {
			for _, m := range enabled {
				if m.ID != workerID {
					reviewerID = m.ID
					break
				}
			}
		}
	}
	chosenTarget = target
	if chosenTarget == "" {
		if orchID != "" {
			chosenTarget = orchID
		} else {
			chosenTarget = workerID
		}
	}
	return orchID, workerID, reviewerID, chosenTarget, nil
}

// StartProjectChat creates a task from a single natural-language message (or pasted plan),
// saves its workflow config, and immediately dispatches it to the chosen member or orchestrator.
func (s *Service) StartProjectChat(ctx context.Context, cmd domain.CommandContext, req StartProjectChatRequest) (ChatDispatchResult, error) {
	var out ChatDispatchResult
	if err := requireAdmin(cmd); err != nil {
		return out, err
	}
	body := strings.TrimSpace(req.Body)
	if body == "" {
		return out, invalid("消息内容不能为空")
	}
	projectID := req.ProjectID
	if projectID == "" {
		projectID = "P-inbox"
	}
	mode := req.FlowMode
	if mode == "" {
		mode = domain.FlowModeStep
	}
	if !mode.Valid() {
		return out, invalid("invalid flow_mode")
	}
	if len(req.Refs) > 0 {
		if err := s.verifyActionRefs(ctx, req.Refs); err != nil {
			return out, err
		}
	}

	var wf domain.TaskWorkflow
	var targetID domain.MemberID
	var taskID domain.TaskID
	commit, err := s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		if err := activeProject(r, projectID); err != nil {
			return err
		}
		orchID, workerID, reviewerID, chosenTarget, err := resolveWorkflowMembers(r, req.TargetMemberID, req.WorkerMemberID, req.ReviewerMemberID)
		if err != nil {
			return err
		}
		targetID = chosenTarget
		tid, err := newID("T-")
		if err != nil {
			return err
		}
		taskID = domain.TaskID(tid)
		doc := domain.TaskDocument{
			Task: domain.Task{
				ID:        taskID,
				ProjectID: projectID,
				Kind:      domain.TaskKindExecution,
				Title:     deriveTaskTitle(req.Title, body),
				FileScope: req.FileScope,
				Inputs:    req.Refs,
			},
			Goal:               body,
			AcceptanceCriteria: []string{"产出完整交付说明文件（report.md）并完成必要验证。"},
		}
		if err := validateTaskSpec(r, doc); err != nil {
			return err
		}
		now := time.Now().UTC()
		cid, err := publishTaskNode(r, cmd, doc, now)
		if err != nil {
			return err
		}
		phase := "executing"
		note := "执行中"
		if req.PlanSteps || (mode != domain.FlowModeStep && orchID != "" && chosenTarget == orchID && workerID != "" && workerID != orchID) {
			phase = "planning"
			note = "总控拆解步骤中"
		}
		wf = domain.TaskWorkflow{
			TaskID:               taskID,
			FlowMode:             mode,
			OrchestratorMemberID: orchID,
			WorkerMemberID:       workerID,
			ReviewerMemberID:     reviewerID,
			MaxRevisions:         3,
			RevisionCount:        0,
			CurrentPhase:         phase,
			StatusNote:           note,
			UpdatedAt:            now,
		}
		if err := r.SaveTaskWorkflow(wf); err != nil {
			return err
		}
		return assignTask(r, cmd, AssignTaskRequest{
			TaskID:          taskID,
			MemberID:        chosenTarget,
			UnknownQuotaAck: true,
			message:         directiveMessage{target: chosenTarget, body: body, refs: req.Refs},
		}, cid, false)
	})
	if err != nil {
		return out, err
	}
	var task domain.Task
	_ = s.transactions.View(ctx, func(r store.ReadRepository) error {
		var e error
		task, e = r.Task(taskID)
		return e
	})
	out = ChatDispatchResult{
		TaskID:          taskID,
		RunID:           commit.RunID,
		MessageID:       commit.MessageID,
		ChangeID:        commit.ChangeID,
		RevisionID:      task.CurrentRevisionID,
		CurrentRevision: task.CurrentRevision,
		SpecRevision:    task.SpecRevision,
		TargetMemberID:  targetID,
		Workflow:        &wf,
	}
	return out, nil
}

// ContinueTaskChat sends a follow-up instruction to an existing task and launches a Run.
// It smoothly transitions completed/submitted/blocked tasks back into active execution
// so users can iterate conversationally without friction.
func (s *Service) ContinueTaskChat(ctx context.Context, cmd domain.CommandContext, req ContinueTaskChatRequest) (ChatDispatchResult, error) {
	var out ChatDispatchResult
	if err := requireAdmin(cmd); err != nil {
		return out, err
	}
	body := strings.TrimSpace(req.Body)
	if req.TaskID == "" || body == "" {
		return out, invalid("任务 ID 与消息内容不能为空")
	}
	if req.FlowMode != "" && !req.FlowMode.Valid() {
		return out, invalid("invalid flow_mode")
	}
	if len(req.Refs) > 0 {
		if err := s.verifyActionRefs(ctx, req.Refs); err != nil {
			return out, err
		}
	}

	var wf domain.TaskWorkflow
	var targetID domain.MemberID
	commit, err := s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		t, err := r.Task(req.TaskID)
		if err != nil {
			return err
		}
		if err := activeProject(r, t.ProjectID); err != nil {
			return err
		}
		if t.BusinessState == domain.BusinessCancelled {
			return deliveryError(domain.ErrInvalidTransition, "任务已取消，无法继续对话")
		}
		if err := requireIdleTask(r, t.ID); err != nil {
			return err
		}
		existingWf, err := r.TaskWorkflow(t.ID)
		if err != nil {
			return err
		}
		prefTarget := req.TargetMemberID
		if prefTarget == "" {
			prefTarget = t.OwnerMemberID
		}
		var prefWorker, prefReviewer domain.MemberID
		if existingWf != nil {
			prefWorker = existingWf.WorkerMemberID
			prefReviewer = existingWf.ReviewerMemberID
		}
		orchID, workerID, reviewerID, chosenTarget, err := resolveWorkflowMembers(r, prefTarget, prefWorker, prefReviewer)
		if err != nil {
			return err
		}
		targetID = chosenTarget
		now := time.Now().UTC()

		// Smoothly reopen submitted / reviewing / accepted / blocked tasks for follow-up instructions.
		needPrepare := t.BusinessState != domain.BusinessPublished && t.BusinessState != domain.BusinessNeedsRevision ||
			t.ClarificationPending || t.BlockReason != "" || len(req.Refs) > 0
		if needPrepare {
			doc, err := taskDocument(r, t)
			if err != nil {
				return err
			}
			if t.BusinessState == domain.BusinessSubmitted || t.BusinessState == domain.BusinessReviewing ||
				t.BusinessState == domain.BusinessAwaitingAcceptance || t.BusinessState == domain.BusinessAccepted {
				if err := stopTargetReviews(r, t.ID, t.ActiveSubmissionID, now); err != nil {
					return err
				}
				doc.Task.BusinessState = domain.BusinessNeedsRevision
				doc.Task.ActiveSubmissionID = ""
			}
			doc.Task.ClarificationPending = false
			doc.Task.BlockReason = ""
			doc.Task.BlockEvidenceRefs = nil
			if len(req.Refs) > 0 {
				seen := map[domain.FixedRef]bool{}
				for _, ref := range doc.Task.Inputs {
					seen[ref] = true
				}
				for _, ref := range req.Refs {
					if !seen[ref] {
						doc.Task.Inputs = append(doc.Task.Inputs, ref)
						seen[ref] = true
					}
				}
			}
			cidPrep, err := actionChange(r, cmd, doc, "supplement", body, now)
			if err != nil {
				return err
			}
			if err := persistAction(r, cmd, doc, cidPrep, "supplement", "", nil, "", now); err != nil {
				return err
			}
		}

		mode := req.FlowMode
		if mode == "" && existingWf != nil {
			mode = existingWf.FlowMode
		}
		if mode == "" {
			mode = domain.FlowModeStep
		}
		phase := "executing"
		note := "执行中"
		if req.PlanSteps != nil && *req.PlanSteps {
			phase = "planning"
			note = "总控拆解步骤中"
		}
		maxRev := 3
		if existingWf != nil && existingWf.MaxRevisions > 0 {
			maxRev = existingWf.MaxRevisions
		}
		wf = domain.TaskWorkflow{
			TaskID:               t.ID,
			FlowMode:             mode,
			OrchestratorMemberID: orchID,
			WorkerMemberID:       workerID,
			ReviewerMemberID:     reviewerID,
			MaxRevisions:         maxRev,
			RevisionCount:        0,
			CurrentPhase:         phase,
			StatusNote:           note,
			UpdatedAt:            now,
		}
		if err := r.SaveTaskWorkflow(wf); err != nil {
			return err
		}
		cid, err := newID("CH-")
		if err != nil {
			return err
		}
		return assignTask(r, cmd, AssignTaskRequest{
			TaskID:          t.ID,
			MemberID:        chosenTarget,
			UnknownQuotaAck: true,
			message:         directiveMessage{target: chosenTarget, body: body, refs: req.Refs},
		}, domain.ChangeID(cid), true)
	})
	if err != nil {
		return out, err
	}
	var task domain.Task
	_ = s.transactions.View(ctx, func(r store.ReadRepository) error {
		var e error
		task, e = r.Task(req.TaskID)
		return e
	})
	out = ChatDispatchResult{
		TaskID:          req.TaskID,
		RunID:           commit.RunID,
		MessageID:       commit.MessageID,
		ChangeID:        commit.ChangeID,
		RevisionID:      task.CurrentRevisionID,
		CurrentRevision: task.CurrentRevision,
		SpecRevision:    task.SpecRevision,
		TargetMemberID:  targetID,
		Workflow:        &wf,
	}
	return out, nil
}

func (s *Service) UpdateTaskWorkflow(ctx context.Context, cmd domain.CommandContext, req UpdateTaskWorkflowRequest) (domain.TaskWorkflow, error) {
	var out domain.TaskWorkflow
	if err := requireAdmin(cmd); err != nil {
		return out, err
	}
	if req.TaskID == "" {
		return out, invalid("task_id required")
	}
	if req.FlowMode != "" && !req.FlowMode.Valid() {
		return out, invalid("invalid flow_mode")
	}
	_, err := s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		if _, err := r.Task(req.TaskID); err != nil {
			return err
		}
		existing, err := r.TaskWorkflow(req.TaskID)
		if err != nil {
			return err
		}
		if existing == nil {
			orch, worker, reviewer, _, _ := resolveWorkflowMembers(r, "", "", "")
			existing = &domain.TaskWorkflow{
				TaskID:               req.TaskID,
				FlowMode:             domain.FlowModeStep,
				OrchestratorMemberID: orch,
				WorkerMemberID:       worker,
				ReviewerMemberID:     reviewer,
				MaxRevisions:         3,
				CurrentPhase:         "idle",
			}
		}
		if req.FlowMode != "" {
			existing.FlowMode = req.FlowMode
		}
		if req.OrchestratorMemberID != nil {
			existing.OrchestratorMemberID = *req.OrchestratorMemberID
		}
		if req.WorkerMemberID != nil {
			existing.WorkerMemberID = *req.WorkerMemberID
		}
		if req.ReviewerMemberID != nil {
			existing.ReviewerMemberID = *req.ReviewerMemberID
		}
		if req.MaxRevisions != nil && *req.MaxRevisions >= 0 && *req.MaxRevisions <= 20 {
			existing.MaxRevisions = *req.MaxRevisions
		}
		if req.CurrentPhase != nil {
			existing.CurrentPhase = *req.CurrentPhase
		}
		if req.StatusNote != nil {
			existing.StatusNote = *req.StatusNote
		}
		existing.UpdatedAt = time.Now().UTC()
		if err := r.SaveTaskWorkflow(*existing); err != nil {
			return err
		}
		out = *existing
		return r.AppendOutbox(domain.OutboxEvent{
			CauseID:       fmt.Sprintf("wf/%s/%d", req.TaskID, existing.UpdatedAt.UnixNano()),
			Topic:         domain.OutboxTopicSSEBroadcast,
			EventType:     "task.workflow.updated",
			AggregateType: "task",
			AggregateID:   string(req.TaskID),
			Payload:       domain.OutboxPayload{},
			CreatedAt:     existing.UpdatedAt,
		})
	})
	return out, err
}

func (s *Service) QuickApproveTask(ctx context.Context, cmd domain.CommandContext, req QuickApproveRequest) (QuickApproveResult, error) {
	var out QuickApproveResult
	if err := requireAdmin(cmd); err != nil {
		return out, err
	}
	var task domain.Task
	var binding *domain.ProjectBinding
	var latestRunID domain.RunID
	if err := s.transactions.View(ctx, func(r store.ReadRepository) error {
		var err error
		task, err = r.Task(req.TaskID)
		if err != nil {
			return err
		}
		binding, _ = r.ProjectBinding(task.ProjectID)
		if task.ActiveSubmissionID != "" {
			if sub, err := r.Submission(task.ActiveSubmissionID); err == nil {
				latestRunID = sub.RunID
			}
		}
		return nil
	}); err != nil {
		return out, err
	}
	if task.ActiveSubmissionID == "" && (task.Kind == domain.TaskKindExecution || task.Kind == domain.TaskKindReview) {
		return out, deliveryError(domain.ErrInvalidTransition, "当前任务尚无已完成的交付结果")
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "管理员通过交付"
	}
	override := task.BusinessState == domain.BusinessReviewing || task.BusinessState == domain.BusinessAwaitingAcceptance
	res, err := s.AcceptTask(ctx, cmd, AcceptTaskRequest{
		TaskID:               task.ID,
		ExpectedRevision:     task.CurrentRevision,
		ExpectedSpecRevision: task.SpecRevision,
		SubmissionID:         task.ActiveSubmissionID,
		Override:             override,
		Reason:               reason,
	})
	if err != nil {
		return out, err
	}
	var commitSHA string
	if req.Commit && s.committer != nil && binding != nil && binding.CanonicalWorkdir != "" {
		msg := fmt.Sprintf("feat(xinghe): 完成任务 %s", task.Title)
		if sha, cerr := s.committer(ctx, binding.CanonicalWorkdir, msg); cerr == nil && sha != "" {
			commitSHA = sha
		}
	}
	// Persist workflow completion & optional Commit SHA on the run trace.
	_, _ = s.transactions.Transact(context.WithoutCancel(ctx), domain.CommandContext{}, func(r store.TxRepository) error {
		now := time.Now().UTC()
		if commitSHA != "" && latestRunID != "" {
			if tr, err := r.RunTrace(latestRunID); err == nil && tr != nil {
				tr.GitCommitSHA = commitSHA
				tr.UpdatedAt = now
				_ = r.SaveRunTrace(*tr)
			}
		}
		if wf, err := r.TaskWorkflow(task.ID); err == nil && wf != nil {
			wf.CurrentPhase = "completed"
			if commitSHA != "" {
				wf.StatusNote = "已通过并提交 " + commitSHA
			} else {
				wf.StatusNote = "已通过"
			}
			wf.UpdatedAt = now
			_ = r.SaveTaskWorkflow(*wf)
		}
		return nil
	})
	var updated domain.Task
	_ = s.transactions.View(ctx, func(r store.ReadRepository) error {
		var e error
		updated, e = r.Task(task.ID)
		return e
	})
	out = QuickApproveResult{
		TaskID:          task.ID,
		ChangeID:        res.ChangeID,
		RevisionID:      updated.CurrentRevisionID,
		CurrentRevision: updated.CurrentRevision,
		SpecRevision:    updated.SpecRevision,
		CommitSHA:       commitSHA,
	}
	// If this step belongs to a parent auto-workflow, advance to the next step!
	if updated.ParentTaskID != "" {
		go s.dispatchNextReadyChildStep(context.WithoutCancel(ctx), updated.ParentTaskID)
	}
	return out, nil
}

func (s *Service) QuickSendReview(ctx context.Context, cmd domain.CommandContext, req QuickSendReviewRequest) (CreateReviewTaskResult, error) {
	var task domain.Task
	var reviewerID domain.MemberID
	if err := s.transactions.View(ctx, func(r store.ReadRepository) error {
		var err error
		task, err = r.Task(req.TaskID)
		if err != nil {
			return err
		}
		if task.ActiveSubmissionID == "" {
			return deliveryError(domain.ErrInvalidTransition, "当前任务尚无可送审的交付")
		}
		sub, err := r.Submission(task.ActiveSubmissionID)
		if err != nil {
			return err
		}
		reviewerID = req.ReviewerID
		if reviewerID == "" {
			if wf, _ := r.TaskWorkflow(task.ID); wf != nil && wf.ReviewerMemberID != "" && wf.ReviewerMemberID != sub.MemberID {
				reviewerID = wf.ReviewerMemberID
			}
		}
		if reviewerID == "" {
			orch, _, rev, _, err := resolveWorkflowMembers(r, "", sub.MemberID, "")
			if err != nil {
				return err
			}
			if rev != "" && rev != sub.MemberID {
				reviewerID = rev
			} else if orch != "" && orch != sub.MemberID {
				reviewerID = orch
			}
		}
		if reviewerID == "" || reviewerID == sub.MemberID {
			return invalid("请先添加另一位独立审核成员（不能自审）")
		}
		return nil
	}); err != nil {
		return CreateReviewTaskResult{}, err
	}
	return s.CreateReviewTask(ctx, cmd, CreateReviewTaskRequest{
		TaskID:               task.ID,
		ExpectedRevision:     task.CurrentRevision,
		ExpectedSpecRevision: task.SpecRevision,
		SubmissionID:         task.ActiveSubmissionID,
		ReviewerID:           reviewerID,
		Goal:                 req.Goal,
		AssignReview:         true,
		UnknownQuotaAck:      true,
	})
}
