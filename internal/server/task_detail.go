package server

import (
	"net/http"

	"github.com/brianuuuu/xinghe/internal/docflow"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func (s *Server) taskDetail(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	data := map[string]any{}
	var readiness docflow.TaskReadiness
	e := s.view(r, func(repo store.ReadRepository) error {
		t, e := repo.Task(id)
		if e != nil {
			return e
		}
		v, e := repo.Revision(t.CurrentRevisionID)
		if e != nil {
			return e
		}
		data = taskDTO(t).(map[string]any)
		data["task"] = wire(t)
		data["revision"] = wire(v)
		if wf, _ := repo.TaskWorkflow(id); wf != nil {
			data["workflow"] = wire(wf)
		}
		children, e := repo.List(domain.ListQuery{Kind: domain.ListTasks, ParentTaskID: id, Limit: 200})
		if e != nil {
			return e
		}
		data["children"] = pageItems(children)
		decisions, e := repo.List(domain.ListQuery{Kind: domain.ListDecisions, TaskID: id, Limit: 200})
		if e != nil {
			return e
		}
		data["decisions"] = pageItems(decisions)
		data["read_at_seq"] = children.ReadAtSeq
		runs := []domain.Run{}
		cursor := ""
		var latest, active *domain.Run
		for {
			p, e := repo.List(domain.ListQuery{Kind: domain.ListRuns, TaskID: id, Limit: 1000, Cursor: cursor})
			if e != nil {
				return e
			}
			runs = append(runs, p.Runs...)
			if p.NextCursor == "" {
				break
			}
			cursor = p.NextCursor
		}
		for i := range runs {
			v := &runs[i]
			if latest == nil || v.CreatedAt.After(latest.CreatedAt) {
				latest = v
			}
			if !v.State.IsTerminal() && (active == nil || v.CreatedAt.After(active.CreatedAt)) {
				active = v
			}
		}
		data["latest_run"] = wire(latest)
		data["active_run"] = wire(active)
		data["active_submission"] = nil
		if t.ActiveSubmissionID != "" {
			v, e := repo.Submission(t.ActiveSubmissionID)
			if e != nil {
				return e
			}
			data["active_submission"] = wire(v)
		}
		reviews, e := docflow.TaskReviews(repo, t, "")
		if e != nil {
			return e
		}
		data["reviews"] = wire(reviews)
		readiness, e = docflow.EvaluateTaskReadiness(repo, t)
		return e
	})
	if e == nil {
		data["readiness"] = taskReadinessDTO(s.cfg.Flow.VerifyReadinessInputs(r.Context(), readiness))
	}
	s.respond(w, r, 200, data, e)
}

func (s *Server) submissionDetail(w http.ResponseWriter, r *http.Request, id domain.SubmissionID) {
	var data map[string]any
	err := s.view(r, func(repo store.ReadRepository) error {
		sub, err := repo.Submission(id)
		if err != nil {
			return err
		}
		task, err := repo.Task(sub.TaskID)
		if err != nil {
			return err
		}
		reviews, err := docflow.TaskReviews(repo, task, id)
		if err != nil {
			return err
		}
		data = wire(sub).(map[string]any)
		data["reviews"] = wire(reviews)
		if task.Kind == domain.TaskKindReview {
			data["target_submission_id"] = task.TargetSubmissionID
		}
		return nil
	})
	s.respond(w, r, http.StatusOK, data, err)
}

func taskReadinessDTO(ready docflow.TaskReadiness) map[string]any {
	return map[string]any{
		"ready": ready.Assignable, "assignable": ready.Assignable, "summarizable": ready.Summarizable,
		"acceptable": ready.Acceptable, "reasons": ready.Reasons,
	}
}
