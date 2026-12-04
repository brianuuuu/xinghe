package server

import (
	"net/http"
	"os"
	"sort"

	"github.com/brianuuuu/xinghe/internal/docflow"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/runtime"
	"github.com/brianuuuu/xinghe/internal/store"
)

func (s *Server) chatWorkflowRoute(w http.ResponseWriter, r *http.Request, a store.AdminSession, p []string) bool {
	// POST /api/v1/projects/{id}/chat
	if len(p) == 3 && p[0] == "projects" && p[2] == "chat" && r.Method == http.MethodPost {
		var b struct {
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
		if err := decodeWire(w, r, &b); err != nil {
			s.respond(w, r, 0, nil, err)
			return true
		}
		res, err := s.cfg.Flow.StartProjectChat(r.Context(), command(r, a, b), docflow.StartProjectChatRequest{
			ProjectID:        domain.ProjectID(p[1]),
			Title:            b.Title,
			Body:             b.Body,
			TargetMemberID:   b.TargetMemberID,
			WorkerMemberID:   b.WorkerMemberID,
			ReviewerMemberID: b.ReviewerMemberID,
			FlowMode:         b.FlowMode,
			PlanSteps:        b.PlanSteps,
			FileScope:        b.FileScope,
			Refs:             b.Refs,
		})
		s.respond(w, r, http.StatusCreated, wire(res), err)
		return true
	}

	if len(p) != 3 || p[0] != "tasks" {
		return false
	}
	taskID := domain.TaskID(p[1])

	switch {
	case p[2] == "chat" && r.Method == http.MethodPost:
		var b struct {
			Body           string
			TargetMemberID domain.MemberID
			Refs           []domain.FixedRef
			FlowMode       domain.FlowMode
			PlanSteps      *bool
		}
		if err := decodeWire(w, r, &b); err != nil {
			s.respond(w, r, 0, nil, err)
			return true
		}
		res, err := s.cfg.Flow.ContinueTaskChat(r.Context(), command(r, a, b), docflow.ContinueTaskChatRequest{
			TaskID:         taskID,
			Body:           b.Body,
			TargetMemberID: b.TargetMemberID,
			Refs:           b.Refs,
			FlowMode:       b.FlowMode,
			PlanSteps:      b.PlanSteps,
		})
		s.respond(w, r, http.StatusOK, wire(res), err)
		return true

	case p[2] == "workflow" && r.Method == http.MethodPatch:
		var b struct {
			FlowMode             domain.FlowMode
			OrchestratorMemberID *domain.MemberID
			WorkerMemberID       *domain.MemberID
			ReviewerMemberID     *domain.MemberID
			MaxRevisions         *int
			CurrentPhase         *string
			StatusNote           *string
		}
		if err := decodeWire(w, r, &b); err != nil {
			s.respond(w, r, 0, nil, err)
			return true
		}
		wf, err := s.cfg.Flow.UpdateTaskWorkflow(r.Context(), command(r, a, b), docflow.UpdateTaskWorkflowRequest{
			TaskID:               taskID,
			FlowMode:             b.FlowMode,
			OrchestratorMemberID: b.OrchestratorMemberID,
			WorkerMemberID:       b.WorkerMemberID,
			ReviewerMemberID:     b.ReviewerMemberID,
			MaxRevisions:         b.MaxRevisions,
			CurrentPhase:         b.CurrentPhase,
			StatusNote:           b.StatusNote,
		})
		s.respond(w, r, http.StatusOK, wire(wf), err)
		return true

	case p[2] == "approve" && r.Method == http.MethodPost:
		var b struct {
			Reason string
			Commit bool
		}
		if err := decodeWire(w, r, &b); err != nil {
			s.respond(w, r, 0, nil, err)
			return true
		}
		res, err := s.cfg.Flow.QuickApproveTask(r.Context(), command(r, a, b), docflow.QuickApproveRequest{
			TaskID: taskID,
			Reason: b.Reason,
			Commit: b.Commit,
		})
		s.respond(w, r, http.StatusOK, wire(res), err)
		return true

	case p[2] == "send-review" && r.Method == http.MethodPost:
		var b struct {
			ReviewerID domain.MemberID
			Goal       string
		}
		if err := decodeWire(w, r, &b); err != nil {
			s.respond(w, r, 0, nil, err)
			return true
		}
		res, err := s.cfg.Flow.QuickSendReview(r.Context(), command(r, a, b), docflow.QuickSendReviewRequest{
			TaskID:     taskID,
			ReviewerID: b.ReviewerID,
			Goal:       b.Goal,
		})
		s.respond(w, r, http.StatusCreated, wire(res), err)
		return true

	case p[2] == "traces" && r.Method == http.MethodGet:
		s.taskTraces(w, r, taskID)
		return true
	}

	return false
}

// taskTraces returns the unified Three-Part Audit Chain (三要素留痕) for a task:
// ① messages, ② runs + run_traces + live stream entries, ③ submissions + report.md + git diff, plus workflow & child steps.
func (s *Server) taskTraces(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	var data map[string]any
	err := s.view(r, func(repo store.ReadRepository) error {
		task, err := repo.Task(id)
		if err != nil {
			return err
		}
		rev, err := repo.Revision(task.CurrentRevisionID)
		if err != nil {
			return err
		}
		wf, _ := repo.TaskWorkflow(id)
		childrenPage, err := repo.List(domain.ListQuery{Kind: domain.ListTasks, ParentTaskID: id, Limit: 200})
		if err != nil {
			return err
		}
		msgsPage, err := repo.List(domain.ListQuery{Kind: domain.ListMessages, TaskID: id, Limit: 200})
		if err != nil {
			return err
		}
		runsPage, err := repo.List(domain.ListQuery{Kind: domain.ListRuns, TaskID: id, Limit: 200})
		if err != nil {
			return err
		}
		subsPage, err := repo.List(domain.ListQuery{Kind: domain.ListSubmissions, TaskID: id, Limit: 200})
		if err != nil {
			return err
		}
		traces, _ := repo.ListRunTracesByTask(id)
		traceByRun := map[domain.RunID]domain.RunTrace{}
		for _, tr := range traces {
			traceByRun[tr.RunID] = tr
		}
		hashes, _ := repo.AdminCredentialHashes()
		memberCache := map[domain.MemberID]domain.Member{}
		loadMember := func(mid domain.MemberID) domain.Member {
			if m, ok := memberCache[mid]; ok {
				return m
			}
			if a, err := repo.Authority(domain.AuthorityQuery{MemberID: mid}); err == nil && a.Member != nil {
				memberCache[mid] = *a.Member
				return *a.Member
			}
			return domain.Member{ID: mid}
		}

		// Sort messages & runs chronologically.
		sort.Slice(msgsPage.Messages, func(i, j int) bool {
			return msgsPage.Messages[i].CreatedAt.Before(msgsPage.Messages[j].CreatedAt)
		})
		sort.Slice(runsPage.Runs, func(i, j int) bool {
			return runsPage.Runs[i].CreatedAt.Before(runsPage.Runs[j].CreatedAt)
		})
		sort.Slice(subsPage.Submissions, func(i, j int) bool {
			return subsPage.Submissions[i].CreatedAt.Before(subsPage.Submissions[j].CreatedAt)
		})

		runItems := make([]map[string]any, 0, len(runsPage.Runs))
		for _, run := range runsPage.Runs {
			item := wire(run).(map[string]any)
			delete(item, "authorization_key")
			m := loadMember(run.MemberID)
			item["member_name"] = m.Name
			item["harness"] = m.Harness
			item["model"] = m.Model
			item["reasoning_effort"] = m.CLIConfig.ReasoningEffort
			if tr, ok := traceByRun[run.ID]; ok {
				item["trace"] = wire(tr)
			}
			// Include parsed live stream entries for active runs or recent completed runs.
			scrub := domain.KnownCredentialScrubber([]string{runtime.EnvCredentialValue(m.CLIConfig.CredentialRef)}, hashes)
			stdout, errOut := runtime.ReadRunLog(r.Context(), s.cfg.DataDir, run.ID, "stdout")
			if errOut != nil && !os.IsNotExist(errOut) {
				stdout = nil
			}
			stderr, errErr := runtime.ReadRunLog(r.Context(), s.cfg.DataDir, run.ID, "stderr")
			if errErr != nil && !os.IsNotExist(errErr) {
				stderr = nil
			}
			item["stream_entries"] = runtime.ParseStreamLogs(m.Harness, stdout, stderr, scrub)
			runItems = append(runItems, item)
		}

		subItems := make([]map[string]any, 0, len(subsPage.Submissions))
		for _, sub := range subsPage.Submissions {
			item := wire(sub).(map[string]any)
			m := loadMember(sub.MemberID)
			item["member_name"] = m.Name
			if repRev, err := repo.Revision(sub.ReportRevisionID); err == nil {
				item["report_markdown"] = repRev.RawMarkdown
			}
			if tr, ok := traceByRun[sub.RunID]; ok {
				item["git_diff_stat"] = tr.GitDiffStat
				item["git_diff_patch"] = tr.GitDiffPatch
				item["git_commit_sha"] = tr.GitCommitSHA
			}
			subItems = append(subItems, item)
		}

		// Attach child steps & their workflows.
		childItems := make([]map[string]any, 0, len(childrenPage.Tasks))
		for _, ch := range childrenPage.Tasks {
			ci := wire(ch).(map[string]any)
			ci["task_id"] = ch.ID
			if cwf, _ := repo.TaskWorkflow(ch.ID); cwf != nil {
				ci["workflow"] = wire(cwf)
			}
			childItems = append(childItems, ci)
		}

		// Include review reports linked to this task so reviewers' report.md appears in the audit chain.
		reviews, _ := docflow.TaskReviews(repo, task, "")
		reviewItems := make([]map[string]any, 0, len(reviews))
		for _, rv := range reviews {
			ri := wire(rv).(map[string]any)
			m := loadMember(rv.ReviewerID)
			ri["reviewer_name"] = m.Name
			if rv.ReviewSubmissionID != "" {
				if rsub, err := repo.Submission(rv.ReviewSubmissionID); err == nil {
					ri["report_revision_id"] = rsub.ReportRevisionID
					ri["created_at"] = rsub.CreatedAt
					if rrev, err := repo.Revision(rsub.ReportRevisionID); err == nil {
						ri["report_markdown"] = rrev.RawMarkdown
					}
				}
			}
			reviewItems = append(reviewItems, ri)
		}

		data = map[string]any{
			"task":        wire(task),
			"revision":    wire(rev),
			"workflow":    wire(wf),
			"children":    childItems,
			"messages":    pageItems(msgsPage),
			"runs":        runItems,
			"submissions": subItems,
			"reviews":     reviewItems,
			"read_at_seq": msgsPage.ReadAtSeq,
		}
		return nil
	})
	s.respond(w, r, http.StatusOK, data, err)
}
