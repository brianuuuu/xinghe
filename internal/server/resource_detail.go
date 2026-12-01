package server

import (
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"net/http"
)

func (s *Server) resourceDetail(w http.ResponseWriter, r *http.Request, kind, id string) {
	var data map[string]any
	e := s.view(r, func(repo store.ReadRepository) error {
		kinds := map[string]domain.ListKind{"projects": domain.ListProjects, "roles": domain.ListRoles, "members": domain.ListMembers, "appointments": domain.ListAppointments}
		p, e := repo.List(domain.ListQuery{Kind: kinds[kind], EntityID: id, Limit: 1})
		if e != nil {
			return e
		}
		items := pageItems(p)
		if len(items) != 1 {
			return failure(domain.ErrNotFound)
		}
		data = items[0].(map[string]any)
		var revision domain.RevisionID
		switch kind {
		case "projects":
			revision = p.Projects[0].CurrentRevisionID
			binding, e := repo.ProjectBinding(domain.ProjectID(id))
			if e != nil {
				return e
			}
			data["binding"] = wire(binding)
			count := 0
			cursor := ""
			for {
				tasks, e := repo.List(domain.ListQuery{Kind: domain.ListTasks, ProjectID: domain.ProjectID(id), Limit: 1000, Cursor: cursor})
				if e != nil {
					return e
				}
				count += len(tasks.Tasks)
				if tasks.NextCursor == "" {
					break
				}
				cursor = tasks.NextCursor
			}
			data["task_count"] = count
		case "roles":
			revision = p.Roles[0].CurrentRevisionID
		case "appointments":
			revision = p.Appointments[0].CurrentRevisionID
			revs, e := repo.List(domain.ListQuery{Kind: domain.ListRevisions, DocType: domain.DocTypeAppointment, DocID: id, Limit: 200})
			if e != nil {
				return e
			}
			data["revisions"] = wire(revs.Revisions)
		}
		if revision != "" {
			v, e := repo.Revision(revision)
			if e != nil {
				return e
			}
			data["revision"] = wire(v)
			data["raw_markdown"] = v.RawMarkdown
			data["structured"] = wire(v.Structured)
			if kind == "projects" && v.Structured.Project != nil {
				data["goal"] = v.Structured.Project.Goal
				data["shared_docs"] = wire(v.Structured.Project.SharedDocs)
			}
		}
		return nil
	})
	s.respond(w, r, 200, data, e)
}
