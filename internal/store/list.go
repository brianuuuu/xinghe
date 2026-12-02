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
	var pool domain.QuotaPool
	var usage domain.UsageRecord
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
		appendRow = func() { p.Decisions = append(p.Decisions, decision); decision = domain.AssistantDraft{} }
	case domain.ListQuotaPools:
		m = quotaPoolRecord(&pool)
		appendRow = func() {
			p.QuotaPools = append(p.QuotaPools, pool)
			pool = domain.QuotaPool{}
		}
	case domain.ListUsageRecords:
		m = usageRecordRecord(&usage)
		appendRow = func() {
			p.UsageRecords = append(p.UsageRecords, usage)
			usage = domain.UsageRecord{}
		}
	}
	where := "id > ?"
	args := []any{q.Cursor}
	if q.DecisionStatus != "" {
		if q.Kind != domain.ListDecisions || !q.DecisionStatus.Valid() {
			return p, problem(domain.ErrInvalidRequest, "invalid decision status")
		}
		where += " AND status=?"
		args = append(args, q.DecisionStatus)
	}
	if q.PoolID != "" {
		if q.Kind != domain.ListUsageRecords {
			return p, problem(domain.ErrInvalidRequest, "pool filter unsupported")
		}
		where += " AND pool_id=?"
		args = append(args, q.PoolID)
	}
	if q.RunPurpose != "" {
		if q.Kind != domain.ListRuns || !q.RunPurpose.Valid() {
			return p, problem(domain.ErrInvalidRequest, "run purpose invalid")
		}
		where += " AND purpose=?"
		args = append(args, q.RunPurpose)
	}
	if q.Search != "" {
		column := "name"
		switch q.Kind {
		case domain.ListTasks:
			column = "title"
		case domain.ListTaskDrafts:
			column = "coalesce(json_extract(draft_json,'$.Task.Title'),'')"
		case domain.ListMessages:
			column = "body"
		case domain.ListProjects, domain.ListMembers:
		default:
			return p, problem(domain.ErrInvalidRequest, "search unsupported")
		}
		where += " AND instr(lower(" + column + "),lower(?))>0"
		args = append(args, q.Search)
	}
	if q.DraftStatus != "" {
		if q.Kind != domain.ListTaskDrafts || !q.DraftStatus.Valid() {
			return p, problem(domain.ErrInvalidRequest, "invalid draft status")
		}
		where += " AND status=?"
		args = append(args, q.DraftStatus)
	}
	if q.Enabled != nil {
		if q.Kind != domain.ListMembers {
			return p, problem(domain.ErrInvalidRequest, "enabled filter unsupported")
		}
		where += " AND enabled=?"
		args = append(args, *q.Enabled)
	}
	if q.Revoked != nil {
		if q.Kind != domain.ListAppointments {
			return p, problem(domain.ErrInvalidRequest, "revoked filter unsupported")
		}
		if *q.Revoked {
			where += " AND revoked_at IS NOT NULL"
		} else {
			where += " AND revoked_at IS NULL"
		}
	}
	if q.RoleID != "" {
		if q.Kind != domain.ListAppointments {
			return p, problem(domain.ErrInvalidRequest, "role filter unsupported")
		}
		where += " AND role_id=?"
		args = append(args, q.RoleID)
	}
	if q.RunState != "" {
		if q.Kind != domain.ListRuns || !q.RunState.Valid() {
			return p, problem(domain.ErrInvalidRequest, "run state invalid")
		}
		where += " AND state=?"
		args = append(args, q.RunState)
	}
	if q.ParentTaskID != "" {
		if q.Kind != domain.ListTasks {
			return p, problem(domain.ErrInvalidRequest, "parent filter unsupported")
		}
		where += " AND parent_task_id=?"
		args = append(args, q.ParentTaskID)
	}
	if q.ReviewSourceTaskID != "" {
		if q.Kind != domain.ListTasks {
			return p, problem(domain.ErrInvalidRequest, "review source filter unsupported")
		}
		where += " AND kind='review' AND target_submission_id IN (SELECT id FROM submissions WHERE task_id=?)"
		args = append(args, q.ReviewSourceTaskID)
	}
	if q.MessageKind != "" {
		if q.Kind != domain.ListMessages {
			return p, problem(domain.ErrInvalidRequest, "message filter unsupported")
		}
		where += " AND kind=?"
		args = append(args, q.MessageKind)
	}
	if q.MessageRunID != "" {
		if q.Kind != domain.ListMessages {
			return p, problem(domain.ErrInvalidRequest, "message run filter unsupported")
		}
		where += " AND run_id=?"
		args = append(args, q.MessageRunID)
	}
	if q.View != "" && q.View != "all" {
		if q.Kind != domain.ListTasks {
			return p, problem(domain.ErrInvalidRequest, "view unsupported")
		}
		switch q.View {
		case "done":
			where += " AND business_state='accepted'"
		case "cancelled":
			where += " AND business_state='cancelled'"
		case "active":
			where += " AND EXISTS(SELECT 1 FROM runs WHERE runs.task_id=tasks.id AND runs.state NOT IN ('exited','failed'))"
		case "pending":
			where += " AND business_state NOT IN ('accepted','cancelled') AND NOT EXISTS(SELECT 1 FROM runs WHERE runs.task_id=tasks.id AND runs.state NOT IN ('exited','failed'))"
		case "draft":
			where += " AND EXISTS(SELECT 1 FROM task_drafts WHERE task_drafts.task_id=tasks.id AND task_drafts.status='editing')"
		default:
			return p, problem(domain.ErrInvalidRequest, "invalid view")
		}
	}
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
		case domain.ListRuns:
			where += " AND task_id IN (SELECT id FROM tasks WHERE project_id=?)"
		case domain.ListDecisions:
			where += " AND " + decisionProjectCondition()
			args = append(args, q.ProjectID)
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
		case domain.ListTaskDrafts, domain.ListSubmissions, domain.ListRuns, domain.ListMessages, domain.ListDecisions:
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
		case domain.ListMessages:
			where += " AND ((sender_type='member' AND sender_id=?) OR (target_type='member' AND target_id=?))"
			args = append(args, q.MemberID)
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
		case domain.ListProjects, domain.ListProjectDocs, domain.ListRoles, domain.ListQuotaPools:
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
	order, limit := "id ASC", q.Limit+1
	if q.Latest {
		if (q.Kind != domain.ListRuns && q.Kind != domain.ListMessages && q.Kind != domain.ListUsageRecords) || q.Cursor != "" || q.Limit != 1 {
			return p, problem(domain.ErrInvalidRequest, "latest requires a single run, message or usage record")
		}
		order, limit = "rtrim(created_at,'Z') DESC,id DESC", 1
	}
	args = append(args, limit)
	rows, e := r.q.QueryContext(r.ctx, "SELECT "+m.names()+" FROM "+m.table+" WHERE "+where+" ORDER BY "+order+" LIMIT ?", args...)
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
