package server

import (
	"encoding/base64"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

func listQuery(r *http.Request, q domain.ListQuery) (domain.ListQuery, string, error) {
	v := r.URL.Query()
	q.Limit = 50
	if raw := v.Get("limit"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 1 || n > 200 {
			return q, "", failure(domain.ErrInvalidRequest)
		}
		q.Limit = n
	}
	if q.ProjectID == "" {
		q.ProjectID = domain.ProjectID(v.Get("project_id"))
	}
	if q.TaskID == "" {
		q.TaskID = domain.TaskID(v.Get("task_id"))
	}
	q.MemberID = domain.MemberID(v.Get("member_id"))
	if v.Get("owner") != "" {
		q.MemberID = domain.MemberID(v.Get("owner"))
	}
	q.RoleID = domain.RoleID(v.Get("role_id"))
	q.Search = v.Get("q")
	if q.Kind == domain.ListDecisions {
		q.DecisionStatus = domain.AssistantDraftStatus(v.Get("status"))
	} else {
		q.DraftStatus = domain.TaskDraftStatus(v.Get("status"))
	}
	q.View = v.Get("view")
	q.RunState = domain.RunState(v.Get("state"))
	q.MessageKind = v.Get("kind")
	for key, dst := range map[string]**bool{"archived": &q.Archived, "enabled": &q.Enabled, "revoked": &q.Revoked} {
		if raw, ok := v[key]; ok {
			if len(raw) != 1 || raw[0] != "true" && raw[0] != "false" {
				return q, "", failure(domain.ErrInvalidRequest)
			}
			b := raw[0] == "true"
			*dst = &b
		}
	}
	v.Del("cursor")
	scope := digest(r.URL.Path + "?" + v.Encode())
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		b, e := base64.RawURLEncoding.DecodeString(raw)
		parts := strings.SplitN(string(b), "\n", 2)
		if e != nil || len(parts) != 2 || parts[0] != scope {
			return q, "", failure(domain.ErrInvalidRequest)
		}
		q.Cursor = parts[1]
	}
	return q, scope, nil
}
func pageItems(p domain.Page) []any {
	items := []any{}
	for _, v := range p.Projects {
		m := wire(v).(map[string]any)
		m["project_id"] = v.ID
		items = append(items, m)
	}
	for _, v := range p.Tasks {
		m := wire(v).(map[string]any)
		m["task_id"] = v.ID
		items = append(items, m)
	}
	for _, v := range p.TaskDrafts {
		items = append(items, draftDTO(v))
	}
	for _, v := range p.Roles {
		items = append(items, wire(v))
	}
	for _, v := range p.Appointments {
		items = append(items, wire(v))
	}
	for _, v := range p.Members {
		items = append(items, wire(v))
	}
	for _, v := range p.ProjectDocs {
		items = append(items, wire(v))
	}
	for _, v := range p.Runs {
		items = append(items, wire(v))
	}
	for _, v := range p.Revisions {
		items = append(items, wire(v))
	}
	for _, v := range p.Submissions {
		items = append(items, wire(v))
	}
	for _, v := range p.Messages {
		items = append(items, wire(v))
	}
	for _, v := range p.Decisions {
		items = append(items, decisionDTO(v))
	}
	for _, v := range p.QuotaPools {
		items = append(items, quotaPoolDTO(v))
	}
	return items
}
func (s *Server) listRoute(w http.ResponseWriter, r *http.Request, q domain.ListQuery) {
	q, scope, e := listQuery(r, q)
	if e != nil {
		s.respond(w, r, 0, nil, e)
		return
	}

	var p domain.Page
	items := []any{}
	var count *int
	e = s.view(r, func(repo store.ReadRepository) error {
		if q.Kind == domain.ListTasks && (q.View == "all" || q.View == "" || q.View == "draft") && q.MemberID == "" {
			d := q
			d.Kind = domain.ListTaskDrafts
			d.View = ""
			d.DraftStatus = domain.TaskDraftStatusEditing
			d.Limit = q.Limit + 1
			drafts, err := repo.List(d)
			if err != nil {
				return err
			}
			p = drafts
			if q.View != "draft" {
				query := q
				query.Limit++
				tasks, err := repo.List(query)
				if err != nil {
					return err
				}
				p.Tasks = tasks.Tasks
			}
			type item struct {
				id    string
				value any
			}
			rows := []item{}
			for _, v := range p.Tasks {
				m := wire(v).(map[string]any)
				m["task_id"] = v.ID
				m["entity_type"] = "task"
				rows = append(rows, item{string(v.ID), m})
			}
			for _, v := range p.TaskDrafts {
				m := draftDTO(v).(map[string]any)
				m["entity_type"] = "draft"
				rows = append(rows, item{string(v.ID), m})
			}
			sort.Slice(rows, func(i, j int) bool { return rows[i].id < rows[j].id })
			p.NextCursor = ""
			if len(rows) > q.Limit {
				rows = rows[:q.Limit]
				p.NextCursor = rows[len(rows)-1].id
			}
			for _, row := range rows {
				items = append(items, row.value)
			}
			return nil
		}
		var err error
		p, err = repo.List(q)
		if err != nil {
			return err
		}
		items = pageItems(p)
		if q.Kind == domain.ListDecisions {
			n, err := repo.CountDecisions(q.ProjectID, q.TaskID, q.DecisionStatus)
			if err != nil {
				return err
			}
			count = &n
		}
		if q.Kind == domain.ListQuotaPools {
			for i, pool := range p.QuotaPools {
				reserved, err := repo.ReservedQuota(pool.ID)
				if err != nil {
					return err
				}
				items[i].(map[string]any)["reserved_estimate"] = reserved
			}
		}
		if q.Kind == domain.ListProjects {
			for i, project := range p.Projects {
				m := items[i].(map[string]any)
				binding, err := repo.ProjectBinding(project.ID)
				if err != nil {
					return err
				}
				m["binding"] = wire(binding)
				count := 0
				cursor := ""
				for {
					tasks, err := repo.List(domain.ListQuery{Kind: domain.ListTasks, ProjectID: project.ID, Limit: 1000, Cursor: cursor})
					if err != nil {
						return err
					}
					count += len(tasks.Tasks)
					if tasks.NextCursor == "" {
						break
					}
					cursor = tasks.NextCursor
				}
				m["task_count"] = count
			}
		}
		return nil
	})
	data := map[string]any{"items": items, "next_cursor": encodedCursor(scope, p.NextCursor), "read_at_seq": p.ReadAtSeq}
	if count != nil {
		data["count"] = *count
	}
	s.respond(w, r, 200, data, e)
}

func encodedCursor(scope, cursor string) string {
	if cursor == "" {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString([]byte(scope + "\n" + cursor))
}
func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	q, _, e := listQuery(r, domain.ListQuery{})
	if e != nil {
		s.respond(w, r, 0, nil, e)
		return
	}
	if s.cfg.Transactions == nil {
		s.respond(w, r, 0, nil, failure(domain.ErrNotReady))
		return
	}
	data := map[string]any{}
	counts := map[string]int{}
	e = s.cfg.Transactions.View(r.Context(), func(repo store.ReadRepository) error {
		gen, e := repo.ServiceGeneration()
		if e != nil {
			return e
		}
		data["service_generation"] = gen
		authority, e := repo.Authority(domain.AuthorityQuery{})
		if e != nil {
			return e
		}
		data["assistant_policy"] = policyDTO(authority.AssistantPolicy)
		counts["pending_decisions"], e = repo.CountDecisions(q.ProjectID, q.TaskID, domain.AssistantDraftStatusPendingConfirm)
		if e != nil {
			return e
		}
		for _, entry := range []struct {
			name string
			kind domain.ListKind
		}{{"projects", domain.ListProjects}, {"tasks", domain.ListTasks}, {"drafts", domain.ListTaskDrafts}, {"members", domain.ListMembers}, {"roles", domain.ListRoles}, {"appointments", domain.ListAppointments}, {"runs", domain.ListRuns}, {"decisions", domain.ListDecisions}, {"quota_pools", domain.ListQuotaPools}} {
			query := domain.ListQuery{Kind: entry.kind, Limit: q.Limit}
			switch entry.kind {
			case domain.ListProjects, domain.ListTasks, domain.ListTaskDrafts, domain.ListRuns, domain.ListDecisions:
				query.ProjectID = q.ProjectID
			}
			if entry.kind == domain.ListTasks || entry.kind == domain.ListRuns || entry.kind == domain.ListDecisions {
				query.TaskID = q.TaskID
			}
			p, e := repo.List(query)
			if e != nil {
				return e
			}
			data[entry.name] = pageItems(p)
			data["read_at_seq"] = p.ReadAtSeq
		}
		cursor := ""
		for {
			p, e := repo.List(domain.ListQuery{Kind: domain.ListTasks, ProjectID: q.ProjectID, TaskID: q.TaskID, Limit: 1000, Cursor: cursor})
			if e != nil {
				return e
			}
			for _, t := range p.Tasks {
				counts[string(t.BusinessState)]++
				if !t.BusinessState.IsTerminal() {
					counts["pending"]++
				}
			}
			if p.NextCursor == "" {
				break
			}
			cursor = p.NextCursor
		}
		data["counts"] = counts
		data["harnesses"] = s.harnessSnapshots()
		return nil
	})
	s.respond(w, r, 200, data, e)
}
