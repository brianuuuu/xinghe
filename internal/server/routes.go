package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/docflow"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func decode(w http.ResponseWriter, r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		return failure(domain.ErrInvalidRequest)
	}
	if e := d.Decode(new(any)); e != io.EOF {
		return failure(domain.ErrInvalidRequest)
	}
	return nil
}

type fields struct {
	Title              *string                  `json:"title,omitempty"`
	Goal               *string                  `json:"goal,omitempty"`
	AcceptanceCriteria *[]string                `json:"acceptance_criteria,omitempty"`
	Kind               *domain.TaskKind         `json:"kind,omitempty"`
	ParentTaskID       *domain.TaskID           `json:"parent_task_id,omitempty"`
	AssignmentReason   *string                  `json:"assignment_reason,omitempty"`
	FileScope          *[]string                `json:"file_scope,omitempty"`
	DependsOn          *[]domain.TaskID         `json:"depends_on,omitempty"`
	Inputs             *[]fixedRefFields        `json:"inputs,omitempty"`
	TargetSubmissionID *domain.SubmissionID     `json:"target_submission_id,omitempty"`
	Presentation       *domain.TaskPresentation `json:"presentation,omitempty"`
}
type writeRequest struct {
	TaskID          domain.TaskID     `json:"task_id,omitempty"`
	ParentTaskID    domain.TaskID     `json:"parent_task_id,omitempty"`
	BaseRevisionID  domain.RevisionID `json:"base_revision_id,omitempty"`
	ProjectID       *domain.ProjectID `json:"project_id,omitempty"`
	ExpectedVersion *int64            `json:"expected_version,omitempty"`
	Partial         fields            `json:"partial_fields,omitempty"`
	Patch           fields            `json:"patch,omitempty"`
	Spec            fields            `json:"spec,omitempty"`
	RawMarkdown     *string           `json:"raw_markdown,omitempty"`
	Assign          bool              `json:"assign,omitempty"`
	AcceptanceNode  bool              `json:"acceptance_node,omitempty"`
	Assignment      assignmentFields  `json:"assignment,omitempty"`
}

func apply(d *domain.TaskDocument, f fields) {
	if f.ParentTaskID != nil {
		d.Task.ParentTaskID = *f.ParentTaskID
	}
	if f.AssignmentReason != nil {
		d.AssignmentReason = *f.AssignmentReason
	}
	if f.FileScope != nil {
		d.Task.FileScope = *f.FileScope
	}
	if f.DependsOn != nil {
		d.Task.DependsOn = *f.DependsOn
	}
	if f.TargetSubmissionID != nil {
		d.Task.TargetSubmissionID = *f.TargetSubmissionID
	}
	if f.Inputs != nil {
		d.Task.Inputs = nil
		for _, v := range *f.Inputs {
			d.Task.Inputs = append(d.Task.Inputs, domain.FixedRef{RevisionID: v.RevisionID, SubmissionID: v.SubmissionID, ObjectHash: v.ObjectHash})
		}
	}

	if f.Title != nil {
		d.Task.Title = *f.Title
	}
	if f.Goal != nil {
		d.Goal = *f.Goal
	}
	if f.AcceptanceCriteria != nil {
		d.AcceptanceCriteria = *f.AcceptanceCriteria
	}
	if f.Kind != nil {
		d.Task.Kind = *f.Kind
	}
	if f.Presentation != nil {
		d.Presentation = *f.Presentation
	}
}
func draftDTO(d domain.TaskDraft) any {
	spec := wire(d.Draft.Task).(map[string]any)
	spec["goal"] = d.Draft.Goal
	spec["acceptance_criteria"] = d.Draft.AcceptanceCriteria
	spec["assignment_reason"] = d.Draft.AssignmentReason
	spec["presentation"] = d.Draft.Presentation
	return map[string]any{"draft_id": d.ID, "task_id": d.TaskID, "base_revision_id": d.BaseRevisionID, "project_id": d.ProjectID, "version": d.Version, "status": d.Status, "raw_markdown": d.RawMarkdown, "draft_json": spec}
}
func taskDTO(t domain.Task) any {
	return map[string]any{"task_id": t.ID, "project_id": t.ProjectID, "title": t.Title, "business_state": t.BusinessState, "revision_id": t.CurrentRevisionID, "current_revision": t.CurrentRevision, "spec_revision": t.SpecRevision}
}
func (s *Server) route(w http.ResponseWriter, r *http.Request, a store.AdminSession) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	parts := strings.Split(path, "/")
	if path == "events" && r.Method == "GET" {
		s.events(w, r, a)
		return
	}
	if parts[0] == "backups" {
		s.backupRoute(w, r, a, parts)
		return
	}
	if s.harnessRoute(w, r, parts) {
		return
	}
	if s.chatWorkflowRoute(w, r, a, parts) {
		return
	}
	if s.assistantQuotaRoute(w, r, a, parts) {
		return
	}
	if s.resourceRoute(w, r, a, parts) {
		return
	}
	if s.extraRoute(w, r, a, parts) {
		return
	}
	if r.Method == "GET" && len(parts) == 1 {
		kinds := map[string]domain.ListKind{"projects": domain.ListProjects, "tasks": domain.ListTasks, "drafts": domain.ListTaskDrafts, "roles": domain.ListRoles, "appointments": domain.ListAppointments, "members": domain.ListMembers, "runs": domain.ListRuns}
		if kind, ok := kinds[path]; ok {
			s.listRoute(w, r, domain.ListQuery{Kind: kind})
			return
		}
	}
	id := ""
	if len(parts) > 1 {
		id = parts[1]
	}
	done := func(status int, data any, e error) { s.respond(w, r, status, data, e) }
	if path == "auth/session" {
		switch r.Method {
		case "GET":
			done(200, map[string]any{"principal_id": a.PrincipalID, "expires_at": a.ExpiresAt, "service_generation": a.ServiceGeneration}, nil)
		case "DELETE":
			at, e := s.cfg.Sessions.RevokeAdminSessionCommand(r.Context(), a.ID, time.Now(), domain.CommandContext{PrincipalID: a.PrincipalID, IdempotencyKey: r.Header.Get("Idempotency-Key"), RequestSHA256: digest("DELETE\n/api/v1/auth/session\n" + string(a.ID))})
			if e == nil {
				http.SetCookie(w, &http.Cookie{Name: "xinghe_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil})
			}
			done(200, map[string]any{"revoked_at": at}, e)
		default:
			done(0, nil, failure(domain.ErrNotFound))
		}
		return
	}
	if r.Method == "GET" {
		switch {
		case path == "health":
			at, e := s.cfg.Sessions.InitCompletedAt(r.Context())
			if e != nil {
				done(0, nil, e)
				return
			}
			version, e := s.cfg.Sessions.DataFormatVersion(r.Context())
			probes, reasons := s.cliHealth(r.Context())
			readiness := "ready"
			if len(reasons) > 0 {
				readiness = "degraded"
			}
			done(200, map[string]any{"readiness": readiness, "cli_probes": probes, "init_completed_at": at, "data_format_version": version, "service_generation": a.ServiceGeneration, "sqlite_probe": s.cfg.Probe, "degraded_reasons": reasons}, e)
		case len(parts) == 2 && id != "" && parts[0] == "drafts":
			d, seq, e := s.cfg.Flow.GetTaskDraftAtSeq(r.Context(), domain.TaskDraftID(id))
			data := draftDTO(d).(map[string]any)
			data["read_at_seq"] = seq
			done(200, data, e)
		case len(parts) == 2 && id != "" && parts[0] == "tasks":
			t, _, seq, e := s.cfg.Flow.ReadTaskAtSeq(r.Context(), domain.TaskID(id))
			data := taskDTO(t).(map[string]any)
			data["read_at_seq"] = seq
			done(200, data, e)
		case len(parts) == 2 && id != "" && parts[0] == "revisions":
			format := r.URL.Query().Get("format")
			if format != "" && format != "json" && format != "markdown" {
				done(0, nil, failure(domain.ErrInvalidRequest))
				return
			}
			v, seq, e := s.cfg.Flow.ReadRevisionAtSeq(r.Context(), domain.RevisionID(id))
			if e != nil {
				done(0, nil, e)
				return
			}
			if format == "markdown" {
				w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
				w.Header().Set("Content-Disposition", "attachment; filename=revision.md")
				_, _ = io.WriteString(w, v.RawMarkdown)
				return
			}
			done(200, map[string]any{"revision_id": v.ID, "raw_markdown": v.RawMarkdown, "structured": v.Structured, "content_sha256": v.ContentSHA256, "read_at_seq": seq}, nil)
		default:
			done(0, nil, failure(domain.ErrNotFound))
		}
		return
	}
	var b writeRequest
	if e := decode(w, r, &b); e != nil {
		done(0, nil, e)
		return
	}
	cmd := command(r, a, b)
	var project domain.ProjectID
	if b.ProjectID != nil {
		project = *b.ProjectID
	}
	if path == "drafts" && r.Method == "POST" {
		did := domain.TaskDraftID("D-" + digest(string(a.PrincipalID)+"\n"+cmd.IdempotencyKey))
		d := domain.TaskDraft{ID: did, ProjectID: project, TaskID: b.TaskID, ParentTaskID: b.ParentTaskID, BaseRevisionID: b.BaseRevisionID, Version: 1}
		if d.ProjectID == "" {
			d.ProjectID = "P-inbox"
		}
		apply(&d.Draft, b.Partial)
		d.Draft.Task.ProjectID = d.ProjectID
		if b.RawMarkdown != nil {
			d.RawMarkdown = *b.RawMarkdown
		}
		_, e := s.cfg.Flow.SaveTaskDraft(r.Context(), cmd, d)
		done(201, map[string]any{"draft_id": did, "version": 1}, e)
		return
	}
	if parts[0] == "drafts" && id != "" && (len(parts) == 2 || len(parts) == 3 && parts[2] == "publish") {
		if b.ExpectedVersion == nil || *b.ExpectedVersion < 1 {
			done(0, nil, failure(domain.ErrPreconditionRequired))
			return
		}
		v := *b.ExpectedVersion
		if r.Method == "DELETE" && len(parts) == 2 {
			_, e := s.cfg.Flow.DiscardTaskDraft(r.Context(), cmd, domain.TaskDraftID(id), v)
			done(200, map[string]any{"draft_id": id, "version": v + 1, "status": "discarded"}, e)
			return
		}
		d, e := s.cfg.Flow.GetTaskDraft(r.Context(), domain.TaskDraftID(id))
		if e != nil {
			done(0, nil, e)
			return
		}
		if r.Method == "PATCH" && len(parts) == 2 {
			if b.Patch.ParentTaskID != nil && *b.Patch.ParentTaskID != d.ParentTaskID {
				done(0, nil, failure(domain.ErrInvalidRequest))
				return
			}
			d.Version = v + 1
			apply(&d.Draft, b.Patch)
			if b.RawMarkdown != nil {
				d.RawMarkdown = *b.RawMarkdown
			}
			if b.ProjectID != nil {
				d.ProjectID = project
				_, e = s.cfg.Flow.MoveTaskDraft(r.Context(), cmd, d)
			} else {
				_, e = s.cfg.Flow.SaveTaskDraft(r.Context(), cmd, d)
			}
			done(200, map[string]any{"draft_id": id, "version": v + 1}, e)
			return
		}
		if r.Method == "POST" && len(parts) == 3 {
			d.Draft.Task.ProjectID = d.ProjectID
			d.Draft.Task.ParentTaskID = d.ParentTaskID
			apply(&d.Draft, b.Spec)
			result, e := s.cfg.Flow.PublishManualTask(r.Context(), cmd, docflow.PublishManualTaskRequest{Assign: b.Assign, AcceptanceNode: b.AcceptanceNode, Assignment: b.Assignment.domain(), Document: d.Draft, RawMarkdown: d.RawMarkdown, DraftID: d.ID, DraftVersion: v})
			s.published(w, r, result, e)
			return
		}
	}
	if path == "tasks" && r.Method == "POST" {
		d := domain.TaskDocument{}
		apply(&d, b.Spec)
		d.Task.ProjectID = project
		if d.Task.ProjectID == "" {
			d.Task.ProjectID = "P-inbox"
		}
		raw := ""
		if b.RawMarkdown != nil {
			raw = *b.RawMarkdown
		}
		result, e := s.cfg.Flow.PublishManualTask(r.Context(), cmd, docflow.PublishManualTaskRequest{Assign: b.Assign, AcceptanceNode: b.AcceptanceNode, Assignment: b.Assignment.domain(), Document: d, RawMarkdown: raw})
		s.published(w, r, result, e)
		return
	}
	done(0, nil, failure(domain.ErrNotFound))
}
func (s *Server) published(w http.ResponseWriter, r *http.Request, result domain.CommitResult, e error) {
	if e != nil {
		s.respond(w, r, 0, nil, e)
		return
	}
	v, e := s.commitRevision(r, result, result.EntityID)
	s.respond(w, r, 201, map[string]any{"run_id": result.RunID, "task_id": v.DocID, "revision_id": v.ID, "change_id": result.ChangeID, "current_revision": v.RevNum, "spec_revision": v.SpecRevision}, e)
}

// Select the command's root revision even when it also wrote child revisions.
func (s *Server) commitRevision(r *http.Request, result domain.CommitResult, entity string) (domain.Revision, error) {
	for i := len(result.RevisionIDs) - 1; i >= 0; i-- {
		v, err := s.cfg.Flow.ReadRevision(r.Context(), result.RevisionIDs[i])
		if err != nil || entity == "" || v.DocID == entity {
			return v, err
		}
	}
	return domain.Revision{}, failure(domain.ErrIntegrityError)
}
