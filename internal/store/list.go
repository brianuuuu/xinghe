package store

import (
	"github.com/brianuuuu/xinghe/internal/domain"
)

// List uses stable ID keyset pagination inside the caller's snapshot.
func (r *readRepository) List(q domain.ListQuery) (p domain.Page, err error) {
	if !r.active || !q.Kind.Valid() || q.Limit < 1 || q.Limit > 1000 {
		return p, problem(domain.ErrInvalidRequest, "invalid list query")
	}
	var m record
	var appendRow func()
	var doc domain.ProjectDoc
	var role domain.Role
	var appointment domain.Appointment
	var draft domain.TaskDraft
	var task domain.Task
	var project domain.Project
	var revision domain.Revision
	var submission domain.Submission
	var run domain.Run
	var member domain.Member
	var message domain.Message
	var decision domain.AssistantDraft
	switch q.Kind {
	case domain.ListProjectDocs:
		m = projectDocRecord(&doc)
		appendRow = func() { p.ProjectDocs = append(p.ProjectDocs, doc) }
	case domain.ListRoles:
		m = roleRecord(&role)
		appendRow = func() { p.Roles = append(p.Roles, role) }
	case domain.ListAppointments:
		m = appointmentRecord(&appointment)
		appendRow = func() { p.Appointments = append(p.Appointments, appointment) }
	case domain.ListTaskDrafts:
		m = taskDraftRecord(&draft)
		appendRow = func() { p.TaskDrafts = append(p.TaskDrafts, draft) }
	case domain.ListProjects:
		m = projectRecord(&project)
		appendRow = func() { p.Projects = append(p.Projects, project) }
	case domain.ListTasks:
		m = taskRecord(&task)
		appendRow = func() { p.Tasks = append(p.Tasks, task) }
	case domain.ListRevisions:
		m = revisionRecord(&revision)
		appendRow = func() { p.Revisions = append(p.Revisions, revision) }
	case domain.ListSubmissions:
		m = submissionRecord(&submission)
		appendRow = func() { p.Submissions = append(p.Submissions, submission) }
	case domain.ListRuns:
		m = runRecord(&run)
		appendRow = func() { p.Runs = append(p.Runs, run) }
	case domain.ListMembers:
		m = memberRecord(&member)
		appendRow = func() { p.Members = append(p.Members, member) }
	case domain.ListMessages:
		m = messageRecord(&message)
		appendRow = func() {
			if message.SenderType == domain.SenderTypeMember {
				message.Report = domain.ReportKind(message.Directive)
				message.Directive = ""
			}
			p.Messages = append(p.Messages, message)
			message = domain.Message{}
		}
	case domain.ListDecisions:
		m = assistantDraftRecord(&decision)
		appendRow = func() { p.Decisions = append(p.Decisions, decision) }
	}
	where := "id > ?"
	args := []any{q.Cursor}
	if q.EntityID != "" {
		where += " AND id=?"
		args = append(args, q.EntityID)
	}
	if q.ProjectID != "" {
		switch q.Kind {
		case domain.ListProjects:
			where += " AND id=?"
		case domain.ListTasks, domain.ListTaskDrafts, domain.ListProjectDocs:
			where += " AND project_id=?"
		default:
			return p, problem(domain.ErrInvalidRequest, "project filter unsupported")
		}
		args = append(args, q.ProjectID)
	}
	if q.TaskID != "" {
		switch q.Kind {
		case domain.ListTasks:
			where += " AND id=?"
		case domain.ListRevisions:
			where += " AND doc_type IN ('task','review_task') AND doc_id=?"
		case domain.ListSubmissions, domain.ListRuns, domain.ListMessages, domain.ListDecisions:
			where += " AND task_id=?"
		default:
			return p, problem(domain.ErrInvalidRequest, "task filter unsupported")
		}
		args = append(args, q.TaskID)
	}
	if q.MemberID != "" {
		switch q.Kind {
		case domain.ListTasks:
			where += " AND owner_member_id=?"
		case domain.ListMembers:
			where += " AND id=?"
		case domain.ListRuns, domain.ListSubmissions, domain.ListDecisions, domain.ListAppointments:
			where += " AND member_id=?"
		default:
			return p, problem(domain.ErrInvalidRequest, "member filter unsupported")
		}
		args = append(args, q.MemberID)
	}
	if q.BusinessState != "" {
		if q.Kind != domain.ListTasks || !q.BusinessState.Valid() {
			return p, problem(domain.ErrInvalidRequest, "state filter unsupported")
		}
		where += " AND business_state=?"
		args = append(args, q.BusinessState)
	}
	if q.Archived != nil {
		switch q.Kind {
		case domain.ListProjects, domain.ListProjectDocs, domain.ListRoles:
		default:
			return p, problem(domain.ErrInvalidRequest, "archive filter unsupported")
		}
		where += " AND archived=?"
		args = append(args, *q.Archived)
	}
	if q.DocType != "" || q.DocID != "" {
		if q.Kind != domain.ListRevisions || !q.DocType.Valid() || q.DocID == "" {
			return p, problem(domain.ErrInvalidRequest, "document filter requires type and identity")
		}
		where += " AND doc_type=? AND doc_id=?"
		args = append(args, q.DocType, q.DocID)
	}
	args = append(args, q.Limit+1)
	rows, e := r.q.QueryContext(r.ctx, "SELECT "+m.names()+" FROM "+m.table+" WHERE "+where+" ORDER BY id ASC LIMIT ?", args...)
	if e != nil {
		return p, readError(e)
	}
	defer rows.Close()
	var last string
	count := 0
	for rows.Next() {
		if count == q.Limit {
			p.NextCursor = last
			break
		}
		if e = rows.Scan(m.destinations()...); e != nil {
			return p, integrity("decode list row", e)
		}
		v, e := m.columns[0].value()
		if e != nil {
			return p, e
		}
		last = stringValue(v)
		appendRow()
		count++
	}
	if e = rows.Err(); e != nil {
		return p, readError(e)
	}
	err = r.q.QueryRowContext(r.ctx, "SELECT coalesce(max(seq),0) FROM outbox_events").Scan(&p.ReadAtSeq)
	return p, readError(err)
}
