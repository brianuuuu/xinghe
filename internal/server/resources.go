package server

import (
	"github.com/brianuuuu/xinghe/internal/docflow"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"net/http"
	"strings"
	"time"
)

func (s *Server) resourceRoute(w http.ResponseWriter, r *http.Request, a store.AdminSession, p []string) bool {
	kind := p[0]
	if kind != "projects" && kind != "roles" && kind != "appointments" && kind != "members" {
		return false
	}
	if len(p) == 1 && r.Method == "GET" {
		return false
	}
	id := ""
	if len(p) > 1 {
		id = p[1]
	}
	done := func(data any, e error) {
		status := 200
		if r.Method == "POST" && len(p) == 1 {
			status = 201
		}
		s.respond(w, r, status, wire(data), e)
	}
	fail := func(e error) bool {
		if e != nil {
			done(nil, e)
			return true
		}
		return false
	}
	if len(p) > 2 && kind == "projects" {
		pid := domain.ProjectID(id)
		if p[2] == "binding" && len(p) == 3 {
			if r.Method == "GET" {
				v, e := s.cfg.Flow.GetProjectBinding(r.Context(), pid)
				done(v, e)
				return true
			}
			var b struct {
				ExpectedVersion *int64
				LocalWorkdir    string
				ExcludeRules    []string
				Reason          string
				Approval        domain.BindingDeleteApproval
			}
			if fail(decodeWire(w, r, &b)) {
				return true
			}
			if b.ExpectedVersion == nil {
				done(nil, failure(domain.ErrPreconditionRequired))
				return true
			}
			cmd := command(r, a, b)
			var result domain.CommitResult
			var e error
			switch r.Method {
			case "PUT":
				result, e = s.cfg.Flow.PutProjectBinding(r.Context(), cmd, docflow.PutProjectBindingRequest{ProjectID: pid, ExpectedVersion: *b.ExpectedVersion, LocalWorkdir: b.LocalWorkdir, ExcludeRules: b.ExcludeRules})
			case "DELETE":
				result, e = s.cfg.Flow.DeleteProjectBinding(r.Context(), cmd, domain.ProjectBindingDeletion{ProjectID: pid, ExpectedVersion: *b.ExpectedVersion, Reason: b.Reason, Approval: b.Approval})
			default:
				e = failure(domain.ErrNotFound)
			}
			done(result, e)
			return true
		}
		if p[2] == "docs" && (len(p) == 3 || len(p) == 4) {
			if r.Method == "GET" && len(p) == 3 {
				s.listRoute(w, r, domain.ListQuery{Kind: domain.ListProjectDocs, ProjectID: pid})
				return true
			}
			var b struct {
				Name             *string
				Body             *string
				Reason           string
				ArtifactRefs     *[]domain.ArtifactRef
				ExpectedRevision int64
			}
			if fail(decodeWire(w, r, &b)) {
				return true
			}
			d := domain.ProjectDoc{ProjectID: pid}
			if len(p) == 4 {
				v, e := s.cfg.Flow.GetProjectDoc(r.Context(), p[3])
				if fail(e) {
					return true
				}
				if v.ProjectID != pid {
					done(nil, failure(domain.ErrNotFound))
					return true
				}
				d = v
			}
			if b.Name != nil {
				d.Name = *b.Name
			}
			if b.Body != nil {
				d.Body = *b.Body
			}
			if b.ArtifactRefs != nil {
				d.ArtifactRefs = *b.ArtifactRefs
			}
			var v domain.CommitResult
			var e error
			cmd := command(r, a, b)
			switch {
			case r.Method == "POST" && len(p) == 3:
				v, e = s.cfg.Flow.AddProjectDoc(r.Context(), cmd, d)
			case r.Method == "PATCH" && len(p) == 4:
				v, e = s.cfg.Flow.UpdateProjectDoc(r.Context(), cmd, d, b.ExpectedRevision)
			case r.Method == "DELETE" && len(p) == 4:
				v, e = s.cfg.Flow.ArchiveProjectDoc(r.Context(), cmd, d.ID, b.ExpectedRevision)
			default:
				e = failure(domain.ErrNotFound)
			}
			status := 200
			if r.Method == "POST" {
				status = 201
			}
			s.commitResponse(w, r, status, v, e)
			return true
		}
		done(nil, failure(domain.ErrNotFound))
		return true
	}
	if len(p) > 2 {
		return false
	}
	if r.Method == "GET" {
		s.resourceDetail(w, r, kind, id)
		return true
	}

	if !(r.Method == "POST" && len(p) == 1 || r.Method == "PATCH" && len(p) == 2 || r.Method == "DELETE" && len(p) == 2 && kind == "projects") {
		done(nil, failure(domain.ErrNotFound))
		return true
	}
	var result domain.CommitResult
	var e error
	switch kind {
	case "projects":
		var b struct {
			Name             *string
			Goal             *string
			Background       *string
			SharedDocs       *[]domain.FixedRef
			Archived         *bool
			Reason           string
			ExpectedRevision int64
			Binding          *struct {
				LocalWorkdir string
				ExcludeRules []string
			}
		}
		if fail(decodeWire(w, r, &b)) {
			return true
		}
		d := domain.Project{}
		if id != "" {
			d, e = s.cfg.Flow.GetProject(r.Context(), domain.ProjectID(id))
			if fail(e) {
				return true
			}
		}
		if b.Name != nil {
			d.Name = *b.Name
		}
		if b.Goal != nil {
			d.Goal = *b.Goal
		}
		if b.Background != nil {
			d.Background = *b.Background
		}
		if b.Archived != nil {
			d.Archived = *b.Archived
		}
		if b.SharedDocs != nil {
			d.SharedDocs = *b.SharedDocs
		}
		d.ArchiveReason = b.Reason
		cmd := command(r, a, b)
		if id == "" {
			req := docflow.CreateProjectRequest{Document: d}
			if b.Binding != nil {
				req.LocalWorkdir = b.Binding.LocalWorkdir
				req.ExcludeRules = b.Binding.ExcludeRules
			}
			result, e = s.cfg.Flow.CreateProject(r.Context(), cmd, req)
		} else if r.Method == "DELETE" {
			result, e = s.cfg.Flow.ArchiveProject(r.Context(), cmd, d.ID, b.ExpectedRevision, b.Reason)
		} else {
			result, e = s.cfg.Flow.UpdateProject(r.Context(), cmd, d, b.ExpectedRevision)
		}
	case "roles":
		var b struct {
			Name             *string
			Responsibilities *string
			Principles       *string
			Boundaries       *string
			Archived         *bool
			ExpectedRevision int64
		}
		if fail(decodeWire(w, r, &b)) {
			return true
		}
		d := domain.Role{}
		if id != "" {
			d, e = s.cfg.Flow.GetRole(r.Context(), id)
			if fail(e) {
				return true
			}
		}
		if b.Name != nil {
			d.Name = *b.Name
		}
		if b.Responsibilities != nil {
			d.Responsibilities = *b.Responsibilities
		}
		if b.Principles != nil {
			d.Principles = *b.Principles
		}
		if b.Boundaries != nil {
			d.Boundaries = *b.Boundaries
		}
		if b.Archived != nil {
			d.Archived = *b.Archived
		}
		if id == "" {
			result, e = s.cfg.Flow.CreateRole(r.Context(), command(r, a, b), d)
		} else {
			result, e = s.cfg.Flow.UpdateRole(r.Context(), command(r, a, b), d, b.ExpectedRevision)
		}
	case "appointments":
		var b struct {
			MemberID         domain.MemberID
			RoleID           domain.RoleID
			RoleRevisionID   domain.RevisionID
			Responsibilities *string
			Methods          *string
			Boundaries       *string
			Revoked          *bool
			ExpectedRevision int64
		}
		if fail(decodeWire(w, r, &b)) {
			return true
		}
		d := domain.Appointment{MemberID: b.MemberID, RoleID: b.RoleID, RoleRevisionID: b.RoleRevisionID}
		if id != "" {
			d, _, e = s.cfg.Flow.GetAppointment(r.Context(), domain.AppointmentID(id))
			if fail(e) {
				return true
			}
			if b.MemberID != "" && b.MemberID != d.MemberID || b.RoleID != "" && b.RoleID != d.RoleID {
				done(nil, failure(domain.ErrInvalidRequest))
				return true
			}
			if b.RoleRevisionID != "" {
				d.RoleRevisionID = b.RoleRevisionID
			}
		}
		if b.Responsibilities != nil {
			d.Responsibilities = *b.Responsibilities
		}
		if b.Methods != nil {
			d.Methods = *b.Methods
		}
		if b.Boundaries != nil {
			d.Boundaries = *b.Boundaries
		}
		if b.Revoked != nil && *b.Revoked {
			now := time.Now().UTC()
			d.RevokedAt = &now
		}
		if id == "" {
			result, e = s.cfg.Flow.CreateAppointment(r.Context(), command(r, a, b), d)
		} else {
			result, e = s.cfg.Flow.UpdateAppointment(r.Context(), command(r, a, b), d, b.ExpectedRevision)
		}
	case "members":
		var b struct {
			Name            *string
			Harness         *domain.Harness
			Model           *string
			QuotaPoolID     *domain.QuotaPoolID
			DefaultRoleID   *domain.RoleID
			Capabilities    *[]string
			CLIConfig       *domain.CLIConfig
			CanBeAssistant  *bool
			Enabled         *bool
			ExpectedVersion int64
		}
		if fail(decodeWire(w, r, &b)) {
			return true
		}
		patch := docflow.MemberPatch{Name: b.Name, Harness: b.Harness, Model: b.Model, QuotaPoolID: b.QuotaPoolID, DefaultRoleID: b.DefaultRoleID, Capabilities: b.Capabilities, CLIConfig: b.CLIConfig, CanBeAssistant: b.CanBeAssistant, Enabled: b.Enabled}
		if id != "" {
			if b.Harness != nil || b.Model != nil {
				done(nil, failure(domain.ErrInvalidRequest))
				return true
			}
			result, e = s.cfg.Flow.UpdateMember(r.Context(), command(r, a, b), domain.MemberID(id), patch, b.ExpectedVersion)
		} else {
			m := domain.Member{Enabled: true}
			if b.Name != nil {
				m.Name = *b.Name
			}
			if b.Harness != nil {
				m.Harness = *b.Harness
			}
			if b.Model != nil {
				m.Model = *b.Model
			}
			if b.QuotaPoolID != nil {
				m.QuotaPoolID = *b.QuotaPoolID
			}
			if b.DefaultRoleID != nil {
				m.DefaultRoleID = *b.DefaultRoleID
			}
			if b.Capabilities != nil {
				m.Capabilities = *b.Capabilities
			}
			if b.CLIConfig != nil {
				m.CLIConfig = *b.CLIConfig
			}
			if b.CanBeAssistant != nil {
				m.CanBeAssistant = *b.CanBeAssistant
			}
			if b.Enabled != nil {
				m.Enabled = *b.Enabled
			}
			result, e = s.cfg.Flow.CreateMember(r.Context(), command(r, a, b), m)
		}
	}
	status := 200
	if r.Method == "POST" {
		status = 201
	}
	s.commitResponse(w, r, status, result, e)
	return true
}
func (s *Server) commitResponse(w http.ResponseWriter, r *http.Request, status int, result domain.CommitResult, e error) {
	s.commitResponseFor(w, r, status, result, e, "")
}

func (s *Server) commitResponseFor(w http.ResponseWriter, r *http.Request, status int, result domain.CommitResult, e error, entity string) {
	data := wire(result).(map[string]any)
	if strings.HasPrefix(r.URL.Path, "/api/v1/members") {
		data["member_id"] = result.EntityID
	}
	if result.Summary != nil {
		data["revision_id"] = result.Summary.RevisionID
		data["current_revision"] = result.Summary.CurrentRevision
		data["spec_revision"] = result.Summary.SpecRevision
	}
	if e == nil && len(result.RevisionIDs) > 0 {
		v, err := s.commitRevision(r, result, entity)
		if err != nil {
			e = err
		} else {
			data[string(v.DocType)+"_id"] = v.DocID
			data["revision_id"] = v.ID
			data["current_revision"] = v.RevNum
			data["spec_revision"] = v.SpecRevision
		}
	}
	s.respond(w, r, status, data, e)
}
