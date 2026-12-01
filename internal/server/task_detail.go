package server

import (
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"net/http"
)

func (s *Server) taskDetail(w http.ResponseWriter, r *http.Request, id domain.TaskID) {
	data := map[string]any{}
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
		children, e := repo.List(domain.ListQuery{Kind: domain.ListTasks, ParentTaskID: id, Limit: 200})
		if e != nil {
			return e
		}
		data["children"] = pageItems(children)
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
		reasons := []string{}
		if t.BusinessState.IsTerminal() {
			reasons = append(reasons, "terminal")
		}
		if t.ClarificationPending || t.BlockReason != "" {
			reasons = append(reasons, "blocked")
		}
		if active != nil {
			reasons = append(reasons, "active_run")
		}
		for _, dep := range t.DependsOn {
			d, e := repo.Task(dep)
			if e != nil {
				return e
			}
			ready := d.BusinessState == domain.BusinessAccepted
			if t.Kind == domain.TaskKindReview {
				ready = ready || d.BusinessState == domain.BusinessSubmitted || d.BusinessState == domain.BusinessReviewing || d.BusinessState == domain.BusinessAwaitingAcceptance
			}
			if !ready {
				reasons = append(reasons, "dependency_pending")
				break
			}
		}
		data["readiness"] = map[string]any{"ready": len(reasons) == 0, "reasons": reasons}
		return nil
	})
	s.respond(w, r, 200, data, e)
}
