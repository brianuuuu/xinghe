package docflow

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

type PlannedStep struct {
	Title              string   `json:"title"`
	Goal               string   `json:"goal"`
	AcceptanceCriteria []string `json:"acceptance_criteria"`
	FileScope          []string `json:"file_scope"`
}

var (
	jsonFenceRe    = regexp.MustCompile("(?s)```(?:json)?\\s*(\\{.*?\\}|\\[.*?\\])\\s*```")
	numberedStepRe = regexp.MustCompile(`(?m)^\s*(?:\d+[\.\)）、]|步骤\s*\d+[：:])\s*(.+)$`)
)

// ParsePlanSteps extracts an ordered step list from an orchestrator's report.md.
// Prefers structured JSON blocks (`{"steps": [...]}` or `[...]`) and falls back to
// numbered Markdown lists when the CLI responds in plain prose.
func ParsePlanSteps(markdown string) []PlannedStep {
	// 1. Try fenced JSON blocks first.
	for _, match := range jsonFenceRe.FindAllStringSubmatch(markdown, -1) {
		raw := strings.TrimSpace(match[1])
		var wrapped struct {
			Steps []PlannedStep `json:"steps"`
		}
		if json.Unmarshal([]byte(raw), &wrapped) == nil && len(wrapped.Steps) > 0 {
			return normalizePlannedSteps(wrapped.Steps)
		}
		var direct []PlannedStep
		if json.Unmarshal([]byte(raw), &direct) == nil && len(direct) > 0 {
			return normalizePlannedSteps(direct)
		}
	}
	// 2. Fallback: numbered Markdown list items.
	matches := numberedStepRe.FindAllStringSubmatch(markdown, -1)
	if len(matches) >= 2 {
		steps := make([]PlannedStep, 0, len(matches))
		for _, m := range matches {
			line := strings.TrimSpace(strings.Trim(m[1], "*` "))
			if line == "" {
				continue
			}
			title := line
			goal := line
			if idx := strings.IndexAny(line, "：:"); idx > 0 && idx < 60 {
				_, sepSize := utf8.DecodeRuneInString(line[idx:])
				title = strings.TrimSpace(line[:idx])
				goal = strings.TrimSpace(line[idx+sepSize:])
				if goal == "" {
					goal = title
				}
			}
			steps = append(steps, PlannedStep{Title: title, Goal: goal})
			if len(steps) >= 20 {
				break
			}
		}
		return normalizePlannedSteps(steps)
	}
	return nil
}

func normalizePlannedSteps(in []PlannedStep) []PlannedStep {
	out := make([]PlannedStep, 0, len(in))
	for _, s := range in {
		s.Title = strings.TrimSpace(s.Title)
		s.Goal = strings.TrimSpace(s.Goal)
		if s.Title == "" && s.Goal == "" {
			continue
		}
		if s.Title == "" {
			s.Title = deriveTaskTitle("", s.Goal)
		}
		if s.Goal == "" {
			s.Goal = s.Title
		}
		var criteria []string
		for _, c := range s.AcceptanceCriteria {
			if strings.TrimSpace(c) != "" {
				criteria = append(criteria, strings.TrimSpace(c))
			}
		}
		if len(criteria) == 0 {
			criteria = []string{"完成本步骤改动、运行验证并产出正式 report.md 说明文件。"}
		}
		s.AcceptanceCriteria = criteria
		out = append(out, s)
	}
	return out
}

// ParseReviewVerdict determines whether a reviewer's report approves or rejects a delivery.
func ParseReviewVerdict(markdown string) (approved bool, reason string) {
	upper := strings.ToUpper(markdown)
	if strings.Contains(upper, "VERDICT: REJECT") || strings.Contains(upper, "VERDICT:REJECT") {
		return false, extractReviewReason(markdown)
	}
	if strings.Contains(upper, "VERDICT: APPROVE") || strings.Contains(upper, "VERDICT:APPROVE") {
		return true, "独立评审通过"
	}
	for _, line := range strings.Split(markdown, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "---") {
			continue
		}
		if strings.Contains(trimmed, "不通过") || strings.Contains(trimmed, "退回") || strings.Contains(trimmed, "拒绝") {
			return false, trimmed
		}
		if strings.Contains(trimmed, "审核通过") || strings.Contains(trimmed, "评审通过") || strings.Contains(trimmed, "同意通过") {
			return true, trimmed
		}
	}
	// Default conservative behavior: require explicit approval before auto-committing.
	return false, extractReviewReason(markdown)
}

func extractReviewReason(markdown string) string {
	for _, line := range strings.Split(markdown, "\n") {
		s := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#-*>` "))
		if s == "" || strings.HasPrefix(s, "---") || strings.HasPrefix(strings.ToUpper(s), "VERDICT:") || strings.HasPrefix(s, "run_id:") || strings.HasPrefix(s, "task_id:") || strings.HasPrefix(s, "member_id:") || strings.HasPrefix(s, "harness:") || strings.HasPrefix(s, "model:") || strings.HasPrefix(s, "reasoning_effort:") || strings.HasPrefix(s, "outcome:") || strings.HasPrefix(s, "exit_code:") || strings.HasPrefix(s, "generated_at:") {
			continue
		}
		runes := []rune(s)
		if len(runes) > 180 {
			return string(runes[:180]) + "…"
		}
		return s
	}
	return "审核未通过，请依据评审报告修改"
}

func systemWorkflowCmd(key string) domain.CommandContext {
	return domain.CommandContext{
		PrincipalID:    "admin",
		Permissions:    domain.PermissionSnapshot{PrincipalID: "admin", IsAdmin: true},
		IdempotencyKey: key,
		RequestSHA256:  hash(key),
	}
}

// AdvanceWorkflowOnRunFinished drives the automatic collaboration loop after a Run completes:
//   - Planning completed -> materialize ordered child steps (+ start step 1 in auto mode)
//   - Execution completed -> in auto mode dispatch to reviewer (or approve & advance if no reviewer)
//   - Review completed -> APPROVE commits (if auto_commit, NEVER push) & starts next step;
//     REJECT returns & re-dispatches to worker up to max_revisions.
func (s *Service) AdvanceWorkflowOnRunFinished(ctx context.Context, runID domain.RunID) {
	if runID == "" {
		return
	}
	var run domain.Run
	var task domain.Task
	var sub *domain.Submission
	var reportMD string
	var wf *domain.TaskWorkflow
	if err := s.transactions.View(ctx, func(r store.ReadRepository) error {
		var err error
		run, err = r.Run(runID)
		if err != nil {
			return err
		}
		if run.TaskID == "" {
			return nil
		}
		task, err = r.Task(run.TaskID)
		if err != nil {
			return err
		}
		sub, _ = r.SubmissionByRun(runID)
		if sub != nil && sub.ReportRevisionID != "" {
			if rev, err := r.Revision(sub.ReportRevisionID); err == nil {
				reportMD = rev.RawMarkdown
			}
		}
		wf, _ = r.TaskWorkflow(task.ID)
		if wf == nil && task.ParentTaskID != "" {
			wf, _ = r.TaskWorkflow(task.ParentTaskID)
		}
		return nil
	}); err != nil || task.ID == "" {
		return
	}

	// Case 1: Review Run finished -> check source task's workflow.
	if run.Purpose == domain.RunPurposeReview && task.TargetSubmissionID != "" {
		s.handleReviewCompleted(ctx, run, task, sub, reportMD)
		return
	}

	if wf == nil {
		return
	}

	// Failed or blocked execution pauses auto flow and flags needs_attention.
	if sub == nil || sub.Outcome != domain.SubmissionOutcomeCompleted {
		s.setWorkflowPhase(ctx, task.ID, "needs_attention", "执行未成功，请查看 report.md 后介入")
		return
	}

	// Case 2: Orchestrator planning run finished -> create child steps!
	if wf.CurrentPhase == "planning" {
		s.handlePlanningCompleted(ctx, run, task, wf, reportMD)
		return
	}

	// Case 3: Execution run finished.
	if wf.FlowMode == domain.FlowModeStep {
		s.setWorkflowPhase(ctx, task.ID, "idle", "本步执行完成，待确认或送审")
		return
	}

	// Auto / AutoCommit mode: send to reviewer if a distinct reviewer is configured.
	reviewerID := wf.ReviewerMemberID
	if reviewerID == "" && wf.OrchestratorMemberID != "" && wf.OrchestratorMemberID != run.MemberID {
		reviewerID = wf.OrchestratorMemberID
	}
	if reviewerID != "" && reviewerID != run.MemberID {
		s.setWorkflowPhase(ctx, task.ID, "reviewing", "自动送审中")
		_, err := s.CreateReviewTask(ctx, systemWorkflowCmd("wf-review/"+string(run.ID)), CreateReviewTaskRequest{
			TaskID:               task.ID,
			ExpectedRevision:     task.CurrentRevision,
			ExpectedSpecRevision: task.SpecRevision,
			SubmissionID:         sub.ID,
			ReviewerID:           reviewerID,
			Goal:                 "请独立核验本次交付的 report.md 与代码改动，首行输出 VERDICT: APPROVE 或 VERDICT: REJECT。",
			AssignReview:         true,
			UnknownQuotaAck:      true,
		})
		if err != nil {
			s.setWorkflowPhase(ctx, task.ID, "needs_attention", "自动送审失败："+err.Error())
		}
		return
	}

	// No distinct reviewer -> auto-approve and continue to next step.
	_, err := s.QuickApproveTask(ctx, systemWorkflowCmd("wf-auto-approve/"+string(run.ID)), QuickApproveRequest{
		TaskID: task.ID,
		Reason: "自动流转通过",
		Commit: wf.FlowMode == domain.FlowModeAutoCommit,
	})
	if err != nil {
		s.setWorkflowPhase(ctx, task.ID, "needs_attention", "自动通过失败："+err.Error())
	}
}

func (s *Service) handlePlanningCompleted(ctx context.Context, run domain.Run, parent domain.Task, wf *domain.TaskWorkflow, reportMD string) {
	steps := ParsePlanSteps(reportMD)
	if len(steps) == 0 {
		s.setWorkflowPhase(ctx, parent.ID, "idle", "规划报告已生成（未解析到子步骤列表）")
		return
	}
	var firstStepID domain.TaskID
	var prevID domain.TaskID
	for i, step := range steps {
		doc := domain.TaskDocument{
			Task: domain.Task{
				ProjectID:    parent.ProjectID,
				ParentTaskID: parent.ID,
				Kind:         domain.TaskKindExecution,
				Title:        fmt.Sprintf("%d/%d %s", i+1, len(steps), step.Title),
				FileScope:    step.FileScope,
			},
			Goal:               step.Goal,
			AcceptanceCriteria: step.AcceptanceCriteria,
		}
		if prevID != "" {
			doc.Task.DependsOn = []domain.TaskID{prevID}
		}
		var latestParent domain.Task
		_ = s.transactions.View(ctx, func(r store.ReadRepository) error {
			var e error
			latestParent, e = r.Task(parent.ID)
			return e
		})
		res, err := s.CreateChildTask(ctx, systemWorkflowCmd(fmt.Sprintf("wf-step/%s/%d", run.ID, i+1)), CreateChildTaskRequest{
			TaskBaseline: TaskBaseline{
				TaskID:               parent.ID,
				ExpectedRevision:     latestParent.CurrentRevision,
				ExpectedSpecRevision: latestParent.SpecRevision,
			},
			Mode:     "publish",
			Document: doc,
		})
		if err != nil {
			s.setWorkflowPhase(ctx, parent.ID, "needs_attention", "自动拆步创建失败："+err.Error())
			return
		}
		stepID := domain.TaskID(res.EntityID)
		if i == 0 {
			firstStepID = stepID
		}
		prevID = stepID
		// Inherit workflow config on each child step.
		childWf := *wf
		childWf.TaskID = stepID
		childWf.CurrentPhase = "idle"
		childWf.RevisionCount = 0
		childWf.StatusNote = "待执行"
		childWf.UpdatedAt = time.Now().UTC()
		_, _ = s.transactions.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
			return r.SaveTaskWorkflow(childWf)
		})
	}

	if wf.FlowMode == domain.FlowModeStep {
		s.setWorkflowPhase(ctx, parent.ID, "idle", fmt.Sprintf("已拆解 %d 个步骤，等待确认执行", len(steps)))
		return
	}

	s.setWorkflowPhase(ctx, parent.ID, "executing", fmt.Sprintf("已拆解 %d 个步骤，自动推进中", len(steps)))
	if firstStepID != "" && wf.WorkerMemberID != "" {
		s.dispatchStepToWorker(ctx, firstStepID, wf.WorkerMemberID, "自动流转：启动第 1 步")
	}
}

func (s *Service) handleReviewCompleted(ctx context.Context, reviewRun domain.Run, reviewTask domain.Task, reviewSub *domain.Submission, reportMD string) {
	var targetSub domain.Submission
	var source domain.Task
	var wf *domain.TaskWorkflow
	var binding *domain.ProjectBinding
	if err := s.transactions.View(ctx, func(r store.ReadRepository) error {
		var err error
		targetSub, err = r.Submission(reviewTask.TargetSubmissionID)
		if err != nil {
			return err
		}
		source, err = r.Task(targetSub.TaskID)
		if err != nil {
			return err
		}
		wf, _ = r.TaskWorkflow(source.ID)
		if wf == nil && source.ParentTaskID != "" {
			wf, _ = r.TaskWorkflow(source.ParentTaskID)
		}
		binding, _ = r.ProjectBinding(source.ProjectID)
		return nil
	}); err != nil || source.ID == "" {
		return
	}

	if wf == nil || wf.FlowMode == domain.FlowModeStep {
		s.setWorkflowPhase(ctx, source.ID, "idle", "评审已完成，请查看报告并确认")
		return
	}
	if reviewSub == nil || reviewSub.Outcome != domain.SubmissionOutcomeCompleted {
		s.setWorkflowPhase(ctx, source.ID, "needs_attention", "评审执行异常，请人工介入")
		return
	}

	approved, reason := ParseReviewVerdict(reportMD)
	if approved {
		_, err := s.AcceptTask(ctx, systemWorkflowCmd("wf-accept/"+string(reviewRun.ID)), AcceptTaskRequest{
			TaskID:               source.ID,
			ExpectedRevision:     source.CurrentRevision,
			ExpectedSpecRevision: source.SpecRevision,
			SubmissionID:         targetSub.ID,
			ReviewSubmissionID:   reviewSub.ID,
			Reason:               "自动流转：评审通过",
		})
		if err != nil {
			s.setWorkflowPhase(ctx, source.ID, "needs_attention", "自动验收失败："+err.Error())
			return
		}
		var commitSHA string
		if wf.FlowMode == domain.FlowModeAutoCommit && s.committer != nil && binding != nil && binding.CanonicalWorkdir != "" {
			msg := fmt.Sprintf("feat(xinghe): %s", source.Title)
			if sha, cerr := s.committer(ctx, binding.CanonicalWorkdir, msg); cerr == nil && sha != "" {
				commitSHA = sha
				_, _ = s.transactions.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
					if tr, err := r.RunTrace(targetSub.RunID); err == nil && tr != nil {
						tr.GitCommitSHA = sha
						tr.UpdatedAt = time.Now().UTC()
						return r.SaveRunTrace(*tr)
					}
					return nil
				})
			}
		}
		note := "评审通过，已完成"
		if commitSHA != "" {
			note = "评审通过并已本地提交 " + commitSHA
		}
		s.setWorkflowPhase(ctx, source.ID, "completed", note)
		if source.ParentTaskID != "" {
			s.dispatchNextReadyChildStep(ctx, source.ParentTaskID)
		}
		return
	}

	// REJECT -> increment revision count and auto-rework up to max_revisions!
	nextCount := wf.RevisionCount + 1
	maxRev := wf.MaxRevisions
	if maxRev <= 0 {
		maxRev = 3
	}
	_, _ = s.transactions.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		cur, _ := r.TaskWorkflow(source.ID)
		if cur == nil {
			cp := *wf
			cp.TaskID = source.ID
			cur = &cp
		}
		cur.RevisionCount = nextCount
		cur.UpdatedAt = time.Now().UTC()
		if nextCount > maxRev {
			cur.CurrentPhase = "needs_attention"
			cur.StatusNote = fmt.Sprintf("审核连续退回 %d 次（达上限 %d），请人工介入", nextCount, maxRev)
		} else {
			cur.CurrentPhase = "executing"
			cur.StatusNote = fmt.Sprintf("审核退回（第 %d/%d 次返工中）", nextCount, maxRev)
		}
		return r.SaveTaskWorkflow(*cur)
	})
	if nextCount > maxRev {
		return
	}
	_, err := s.ReturnTask(ctx, systemWorkflowCmd("wf-return/"+string(reviewRun.ID)), ReturnTaskRequest{
		TaskID:               source.ID,
		ExpectedRevision:     source.CurrentRevision,
		ExpectedSpecRevision: source.SpecRevision,
		SubmissionID:         targetSub.ID,
		Reason:               reason,
		RequiredChanges:      fmt.Sprintf("请根据审核报告（%s）修复问题并重新交付 report.md。", reviewSub.ReportRevisionID),
	})
	if err != nil {
		s.setWorkflowPhase(ctx, source.ID, "needs_attention", "自动退回失败："+err.Error())
		return
	}
	workerID := targetSub.MemberID
	if workerID == "" {
		workerID = wf.WorkerMemberID
	}
	if workerID != "" {
		s.dispatchStepToWorker(ctx, source.ID, workerID, fmt.Sprintf("审核意见（第 %d 次返工）：%s", nextCount, reason))
	}
}

func (s *Service) dispatchNextReadyChildStep(ctx context.Context, parentID domain.TaskID) {
	var parentWf *domain.TaskWorkflow
	var children []domain.Task
	var allAccepted = true
	var nextReady *domain.Task
	if err := s.transactions.View(ctx, func(r store.ReadRepository) error {
		var err error
		parentWf, err = r.TaskWorkflow(parentID)
		if err != nil || parentWf == nil || parentWf.FlowMode == domain.FlowModeStep {
			return err
		}
		page, err := r.List(domain.ListQuery{Kind: domain.ListTasks, ParentTaskID: parentID, Limit: 200})
		if err != nil {
			return err
		}
		children = page.Tasks
		byID := map[domain.TaskID]domain.Task{}
		for _, c := range children {
			byID[c.ID] = c
			if c.Kind == domain.TaskKindExecution && c.BusinessState != domain.BusinessAccepted {
				allAccepted = false
			}
		}
		for i := range children {
			c := children[i]
			if c.Kind != domain.TaskKindExecution || c.BusinessState != domain.BusinessPublished {
				continue
			}
			openState, _ := r.TaskOpenRunState(c.ID)
			if openState != "" {
				continue
			}
			depsOK := true
			for _, dep := range c.DependsOn {
				if d, ok := byID[dep]; !ok || d.BusinessState != domain.BusinessAccepted {
					depsOK = false
					break
				}
			}
			if depsOK {
				cp := c
				nextReady = &cp
				break
			}
		}
		return nil
	}); err != nil || parentWf == nil || parentWf.FlowMode == domain.FlowModeStep {
		return
	}
	if nextReady != nil && parentWf.WorkerMemberID != "" {
		s.dispatchStepToWorker(ctx, nextReady.ID, parentWf.WorkerMemberID, "自动流转：推进下一步骤")
		return
	}
	if allAccepted && len(children) > 0 {
		s.setWorkflowPhase(ctx, parentID, "completed", fmt.Sprintf("全部 %d 个步骤已自动完成", len(children)))
	}
}

func (s *Service) dispatchStepToWorker(ctx context.Context, stepID domain.TaskID, workerID domain.MemberID, note string) {
	var step domain.Task
	if err := s.transactions.View(ctx, func(r store.ReadRepository) error {
		var err error
		step, err = r.Task(stepID)
		return err
	}); err != nil {
		return
	}
	s.setWorkflowPhase(ctx, stepID, "executing", note)
	_, err := s.AssignTask(ctx, systemWorkflowCmd(fmt.Sprintf("wf-assign/%s/%d", stepID, step.CurrentRevision)), AssignTaskRequest{
		TaskID:               step.ID,
		ExpectedRevision:     step.CurrentRevision,
		ExpectedSpecRevision: step.SpecRevision,
		MemberID:             workerID,
		UnknownQuotaAck:      true,
		message:              directiveMessage{target: workerID, body: note},
	})
	if err != nil {
		s.setWorkflowPhase(ctx, stepID, "needs_attention", "自动派工失败："+err.Error())
	}
}

func (s *Service) setWorkflowPhase(ctx context.Context, taskID domain.TaskID, phase, note string) {
	_, _ = s.transactions.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		wf, err := r.TaskWorkflow(taskID)
		if err != nil || wf == nil {
			return err
		}
		wf.CurrentPhase = phase
		wf.StatusNote = note
		wf.UpdatedAt = time.Now().UTC()
		if err := r.SaveTaskWorkflow(*wf); err != nil {
			return err
		}
		return r.AppendOutbox(domain.OutboxEvent{
			CauseID:       fmt.Sprintf("wf-phase/%s/%s/%d", taskID, phase, wf.UpdatedAt.UnixNano()),
			Topic:         domain.OutboxTopicSSEBroadcast,
			EventType:     "task.workflow.updated",
			AggregateType: "task",
			AggregateID:   string(taskID),
			Payload:       domain.OutboxPayload{},
			CreatedAt:     wf.UpdatedAt,
		})
	})
}
