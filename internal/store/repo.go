package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

type readRepository struct {
	dataDir string
	ctx     context.Context
	q       queryer
	active  bool
}
type repository struct {
	readRepository
	c       *sql.Conn
	result  domain.CommitResult
	failure error
}

func (r *readRepository) SubmissionByRun(id domain.RunID) (*domain.Submission, error) {
	if !r.active {
		return nil, problem(domain.ErrInvalidRequest, "repository expired")
	}
	var sid domain.SubmissionID
	err := r.q.QueryRowContext(r.ctx, "SELECT id FROM submissions WHERE run_id=?", id).Scan(&sid)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, readError(err)
	}
	v, err := r.Submission(sid)
	return &v, err
}
func (r *readRepository) WorkdirLock(path string) (*domain.WorkdirLock, error) {
	var v domain.WorkdirLock
	err := r.load(workdirLockRecord(&v), path)
	if err != nil {
		return nil, optionalRecord(err)
	}
	return &v, nil
}
func (r *readRepository) RunEvent(id domain.RunID, seq int64) (*domain.RunEvent, error) {
	if !r.active {
		return nil, problem(domain.ErrInvalidRequest, "repository expired")
	}
	var raw string
	err := r.q.QueryRowContext(r.ctx, "SELECT payload_json FROM run_events WHERE run_id=? AND seq=?", id, seq).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, readError(err)
	}
	var v domain.RunEvent
	err = json.Unmarshal([]byte(raw), &v)
	return &v, err
}

func (r *readRepository) Task(id domain.TaskID) (v domain.Task, err error) {
	err = r.load(taskRecord(&v), id)
	return
}
func (r *readRepository) Revision(id domain.RevisionID) (v domain.Revision, err error) {
	err = r.load(revisionRecord(&v), id)
	// P0 seeds used a flat JSON header. Decode that historical representation
	// without rewriting immutable bytes or replacing any stored revision.
	if err == nil && id == "REV-SEED-PROJECT-INBOX-1" && v.Structured.Project == nil {
		var p domain.Project
		err = r.load(projectRecord(&p), "P-inbox")
		if err == nil {
			p.Name = "收件箱"
			p.CreatedAt = v.CreatedAt
			p.UpdatedAt = v.CreatedAt
			p.CurrentRevisionID = v.ID
			p.CurrentRevision = v.RevNum
			p.Archived = false
			p.Goal = "接收尚未归属具体项目的任务，由管理员整理与分配。"
			v.Structured.Project = &p
		}
	}
	if err == nil && v.DocType == domain.DocTypeRole && string(id) == "REV-SEED-ROLE-"+v.DocID+"-1" && v.Structured.Role == nil {
		var role domain.Role
		err = r.load(roleRecord(&role), v.DocID)
		if err == nil {
			for _, seed := range seedRoles {
				if seed.id == v.DocID {
					role.Name = seed.name
				}
			}
			role.CurrentRevisionID = v.ID
			role.CurrentRevision = v.RevNum
			role.Archived = false
			role.Responsibilities = seedSection(v.RawMarkdown, "职责")
			role.Principles = seedSection(v.RawMarkdown, "工作原则")
			role.Boundaries = seedSection(v.RawMarkdown, "权限边界")
			v.Structured.Role = &role
		}
	}
	return
}
func (r *readRepository) Submission(id domain.SubmissionID) (v domain.Submission, err error) {
	err = r.load(submissionRecord(&v), id)
	return
}
func (r *readRepository) Run(id domain.RunID) (v domain.Run, err error) {
	err = r.load(runRecord(&v), id)
	return
}
func optionalRecord(err error) error {
	var e *domain.AppError
	if errors.As(err, &e) && e.Code == domain.ErrNotFound {
		return nil
	}
	return err
}
func (r *readRepository) Authority(q domain.AuthorityQuery) (a domain.AuthoritySnapshot, err error) {
	if !r.active {
		return a, problem(domain.ErrInvalidRequest, "repository expired")
	}
	if err = r.load(assistantPolicyRecord(&a.AssistantPolicy), 1); err != nil {
		return
	}
	if q.TaskDraftID != "" {
		v := domain.TaskDraft{}
		if e := r.load(taskDraftRecord(&v), q.TaskDraftID); e != nil {
			return a, e
		}
		a.TaskDraft = &v
	}
	if err = r.q.QueryRowContext(r.ctx, "SELECT coalesce(max(seq),0) FROM outbox_events").Scan(&a.ReadAtSeq); err != nil {
		return a, readError(err)
	}
	if q.TaskID != "" {
		v, e := r.Task(q.TaskID)
		if e != nil {
			return a, e
		}
		a.Task = &v
		l := domain.Lease{}
		if e = r.load(leaseRecord(&l), q.TaskID); e == nil {
			a.Lease = &l
		} else if optionalRecord(e) != nil {
			return a, e
		}
		b := domain.ProjectBinding{}
		if e = r.load(projectBindingRecord(&b), v.ProjectID); e == nil {
			a.Binding = &b
		} else if optionalRecord(e) != nil {
			return a, e
		}
	}
	if q.RunID != "" {
		v, e := r.Run(q.RunID)
		if e != nil {
			return a, e
		}
		a.Run = &v
	}
	if q.MemberID != "" {
		v := domain.Member{}
		if e := r.load(memberRecord(&v), q.MemberID); e != nil {
			return a, e
		}
		a.Member = &v
		if v.QuotaPoolID != "" {
			p := domain.QuotaPool{}
			if e := r.load(quotaPoolRecord(&p), v.QuotaPoolID); e != nil {
				return a, e
			}
			a.QuotaPool = &p
		}
	}
	if q.AppointmentID != "" {
		v := domain.Appointment{}
		if e := r.load(appointmentRecord(&v), q.AppointmentID); e != nil {
			return a, e
		}
		a.Appointment = &v
	}
	if q.DecisionID != "" {
		v := domain.AssistantDraft{}
		if e := r.load(assistantDraftRecord(&v), q.DecisionID); e != nil {
			return a, e
		}
		a.Decision = &v
	}
	if q.SessionID != "" {
		var principal domain.PrincipalID
		var expires string
		var generation, current int64
		var revoked sql.NullString
		e := r.q.QueryRowContext(r.ctx, "SELECT principal_id,expires_at,service_generation,revoked_at,(SELECT value FROM system_meta WHERE key='service_generation') FROM admin_sessions WHERE id=?", q.SessionID).Scan(&principal, &expires, &generation, &revoked, &current)
		if e != nil {
			return a, readError(e)
		}
		until, e := time.Parse(time.RFC3339Nano, expires)
		if e != nil {
			return a, integrity("session expiry", e)
		}
		if principal != q.PrincipalID || revoked.Valid || !until.After(time.Now()) || generation != current {
			return a, problem(domain.ErrUnauthorized, "session is not active")
		}
		a.Permissions = domain.PermissionSnapshot{PrincipalID: principal, SessionID: q.SessionID, IsAdmin: true, ServiceGeneration: generation, ExpiresAt: until}
	}
	return
}

func (r *repository) checkVersions(expectations []domain.VersionExpectation) error {
	for _, e := range expectations {
		if e.CurrentRevision < 0 || e.SpecRevision < 0 || (e.Target == "" && e.Version != 0) || (e.Target != "" && e.DocType != "") {
			return problem(domain.ErrInvalidRequest, "invalid version expectation")
		}
		var table, version string
		key := "id"
		id := any(e.DocID)
		if e.Target != "" {
			switch e.Target {
			case domain.VersionTaskDraft:
				table = "task_drafts"
			case domain.VersionProjectBinding:
				table = "project_bindings"
				key = "project_id"
			case domain.VersionMember:
				table = "members"
			case domain.VersionQuotaPool:
				table = "quota_pools"
			case domain.VersionAssistantPolicy:
				table = "assistant_policies"
				id = 1
			case domain.VersionAssistantDraft:
				table = "assistant_action_drafts"
			default:
				return problem(domain.ErrInvalidRequest, "unknown version target")
			}
			if e.Version < 0 || e.RevisionID != "" || e.CurrentRevision != 0 || e.SpecRevision != 0 || e.SubmissionID != "" {
				return problem(domain.ErrInvalidRequest, "invalid version expectation")
			}
			var actual int64
			err := r.q.QueryRowContext(r.ctx, "SELECT version FROM "+table+" WHERE "+key+"=?", id).Scan(&actual)
			if errors.Is(err, sql.ErrNoRows) && e.Version == 0 {
				continue
			}
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return readError(err)
			}
			if err != nil || actual != e.Version {
				return problem(domain.ErrVersionConflict, "entity version changed")
			}
			continue
		}
		if e.DocType == domain.DocTypeTask || e.DocType == domain.DocTypeReviewTask {
			v, err := r.Task(domain.TaskID(e.DocID))
			if err != nil {
				if optionalRecord(err) == nil {
					return problem(domain.ErrVersionConflict, "task no longer exists")
				}
				return err
			}
			if (e.RevisionID != "" && v.CurrentRevisionID != e.RevisionID) || (e.CurrentRevision > 0 && v.CurrentRevision != e.CurrentRevision) || (e.SpecRevision > 0 && v.SpecRevision != e.SpecRevision) || (e.SubmissionID != "" && v.ActiveSubmissionID != e.SubmissionID) {
				return problem(domain.ErrVersionConflict, "task version changed")
			}
			continue
		}
		switch e.DocType {
		case domain.DocTypeProject:
			table = "projects"
		case domain.DocTypeProjectDoc:
			table = "project_shared_docs"
		case domain.DocTypeRole:
			table = "roles"
		case domain.DocTypeAppointment:
			table = "appointments"
		default:
			return problem(domain.ErrInvalidRequest, "unsupported document version target")
		}
		if e.SubmissionID != "" {
			return problem(domain.ErrInvalidRequest, "submission expectation requires a task")
		}
		var n int64
		err := r.q.QueryRowContext(r.ctx, "SELECT current_revision_id,current_revision FROM "+table+" WHERE id=?", e.DocID).Scan(&version, &n)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return problem(domain.ErrVersionConflict, "document no longer exists")
			}
			return readError(err)
		}
		if (e.RevisionID != "" && string(e.RevisionID) != version) || (e.CurrentRevision > 0 && e.CurrentRevision != n) {
			return problem(domain.ErrVersionConflict, "document version changed")
		}
		if e.SpecRevision > 0 {
			v, err := r.Revision(domain.RevisionID(version))
			if err != nil {
				return err
			}
			if v.SpecRevision != e.SpecRevision {
				return problem(domain.ErrVersionConflict, "spec version changed")
			}
		}
	}
	return nil
}
func (r *repository) CheckFence(f domain.Fence) (err error) {
	defer func() { r.remember(err) }()
	if !r.active {
		return problem(domain.ErrInvalidRequest, "repository expired")
	}
	var gen int64
	if err = r.q.QueryRowContext(r.ctx, "SELECT value FROM system_meta WHERE key='service_generation'").Scan(&gen); err != nil {
		return readError(err)
	}
	if f.ServiceGeneration != gen {
		return problem(domain.ErrLeaseLost, "service generation changed")
	}
	if f.TaskID == "" {
		if f.PolicyVersion <= 0 {
			return problem(domain.ErrInvalidRequest, "taskless fence requires policy")
		}
		a, e := r.Authority(domain.AuthorityQuery{RunID: f.RunID})
		if e != nil {
			return e
		}
		if a.AssistantPolicy.Version != f.PolicyVersion {
			return problem(domain.ErrVersionConflict, "assistant policy changed")
		}
		if a.Run == nil || a.Run.TaskID != "" || a.Run.Purpose != domain.RunPurposeDraft || a.Run.AuthorizationChangeID != f.AuthorizationChangeID || a.Run.ServiceGeneration != gen || a.Run.MemberID != f.MemberID || a.Run.State.IsTerminal() || a.Run.State == domain.RunUnknown {
			return problem(domain.ErrLeaseLost, "assistant authorization changed")
		}
		if a.AssistantPolicy.MemberID != f.MemberID || a.AssistantPolicy.AppointmentRevisionID != a.Run.AppointmentRevisionID {
			return problem(domain.ErrVersionConflict, "assistant assignment changed")
		}
		return nil
	}
	a, e := r.Authority(domain.AuthorityQuery{TaskID: f.TaskID})
	if e != nil {
		if optionalRecord(e) == nil {
			return problem(domain.ErrLeaseLost, "task missing")
		}
		return e
	}
	t := a.Task
	if t.BusinessState.IsTerminal() {
		return problem(domain.ErrInvalidTransition, "task is terminal")
	}
	l := a.Lease
	if l == nil || f.RunID == "" || f.MemberID == "" || l.RunID != f.RunID || l.MemberID != f.MemberID || l.Epoch != f.LeaseEpoch || l.ServiceGeneration != gen || l.ExpiresAt == nil || !l.ExpiresAt.After(time.Now()) {
		return problem(domain.ErrLeaseLost, "task lease no longer owned")
	}
	run, e := r.Run(f.RunID)
	if e != nil {
		return e
	}
	if t.SpecRevision != f.SpecRevision {
		return problem(domain.ErrVersionConflict, "task specification changed")
	}
	if run.Purpose == domain.RunPurposeInquire {
		if e = r.checkInquiryFence(run, f); e != nil {
			return e
		}
	} else if t.AppointmentRevisionID != f.AppointmentRevisionID {
		return problem(domain.ErrVersionConflict, "task specification or appointment changed")
	} else if t.OwnerMemberID != f.MemberID {
		return problem(domain.ErrLeaseLost, "task lease no longer owned")
	}
	if f.TaskRevisionID != "" {
		v, e := r.Revision(f.TaskRevisionID)
		if e != nil {
			return e
		}
		if v.DocID != string(f.TaskID) || v.SpecRevision != f.SpecRevision {
			return problem(domain.ErrVersionConflict, "authorized revision changed")
		}
	}
	if f.TargetSubmissionID != "" && t.TargetSubmissionID != f.TargetSubmissionID {
		return problem(domain.ErrInputChanged, "review target changed")
	}
	if f.BindingVersion > 0 && (a.Binding == nil || a.Binding.Version != f.BindingVersion) {
		return problem(domain.ErrInputChanged, "directory binding changed")
	}
	if f.InputRefs != nil && !reflect.DeepEqual(t.Inputs, f.InputRefs) {
		return problem(domain.ErrInputChanged, "fixed inputs changed")
	}
	return nil
}

func (r *repository) checkInquiryFence(run domain.Run, f domain.Fence) error {
	if run.TaskID != f.TaskID || run.MemberID != f.MemberID || run.LeaseEpoch != f.LeaseEpoch || run.ServiceGeneration != f.ServiceGeneration || run.State.IsTerminal() || run.State == domain.RunUnknown || run.State == domain.RunStopping {
		return problem(domain.ErrLeaseLost, "inquiry authorization changed")
	}
	if run.TaskRevisionID != f.TaskRevisionID || run.SpecRevision != f.SpecRevision || run.AppointmentRevisionID != f.AppointmentRevisionID {
		return problem(domain.ErrVersionConflict, "inquiry baseline changed")
	}
	v, err := r.Revision(run.AppointmentRevisionID)
	if err != nil {
		return err
	}
	if v.DocType != domain.DocTypeAppointment || v.Structured.Appointment == nil || v.Structured.Appointment.MemberID != run.MemberID || v.Structured.Appointment.RevokedAt != nil {
		return problem(domain.ErrLeaseLost, "inquiry appointment invalid")
	}
	a, err := r.Authority(domain.AuthorityQuery{AppointmentID: domain.AppointmentID(v.DocID), MemberID: run.MemberID})
	if err != nil {
		return err
	}
	if !a.Member.Enabled || a.Appointment.MemberID != run.MemberID || a.Appointment.RevokedAt != nil {
		return problem(domain.ErrLeaseLost, "inquiry member or appointment revoked")
	}
	return nil
}

func (r *readRepository) ServiceGeneration() (n int64, err error) {
	if !r.active {
		return 0, problem(domain.ErrInvalidRequest, "repository expired")
	}
	err = r.q.QueryRowContext(r.ctx, "SELECT value FROM system_meta WHERE key='service_generation'").Scan(&n)
	return n, readError(err)
}

// Unknown takes priority; this query cannot miss open runs through pagination.
func (r *readRepository) TaskOpenRunState(id domain.TaskID) (state domain.RunState, err error) {
	if !r.active {
		return "", problem(domain.ErrInvalidRequest, "repository expired")
	}
	err = r.q.QueryRowContext(r.ctx, "SELECT state FROM runs WHERE task_id=? AND state NOT IN ('exited','failed') ORDER BY CASE WHEN state='unknown' THEN 0 ELSE 1 END LIMIT 1", id).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return state, readError(err)
}
