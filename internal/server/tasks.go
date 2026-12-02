package server

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/brianuuuu/xinghe/internal/docflow"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

type fixedRefFields struct {
	RevisionID   domain.RevisionID   `json:"revision_id,omitempty"`
	SubmissionID domain.SubmissionID `json:"submission_id,omitempty"`
	ObjectHash   string              `json:"object_hash,omitempty"`
}
type assignmentFields struct {
	MemberID              domain.MemberID   `json:"member_id"`
	AppointmentRevisionID domain.RevisionID `json:"appointment_revision_id"`
	UnknownQuotaAck       bool              `json:"unknown_quota_ack"`
	QuotaEstimate         *float64          `json:"quota_estimate"`
}

func (b assignmentFields) domain() docflow.AssignTaskRequest {
	return docflow.AssignTaskRequest{MemberID: b.MemberID, AppointmentRevisionID: b.AppointmentRevisionID, UnknownQuotaAck: b.UnknownQuotaAck, QuotaEstimate: b.QuotaEstimate}
}
func (s *Server) extraRoute(w http.ResponseWriter, r *http.Request, a store.AdminSession, p []string) bool {
	if p[0] == "artifacts" {
		s.artifacts(w, r, a, p)
		return true
	}
	if p[0] == "runs" && len(p) > 1 {
		s.runs(w, r, a, p)
		return true
	}
	if p[0] == "exports" {
		s.exports(w, r, a, p)
		return true
	}
	if p[0] == "state" && len(p) == 1 && r.Method == "GET" {
		s.state(w, r)
		return true
	}
	if p[0] == "members" && len(p) == 3 && p[2] == "probe" {
		s.probeMember(w, r, a, p[1])
		return true
	}
	if p[0] == "diff" && len(p) == 1 && r.Method == "GET" {
		v := r.URL.Query()
		from, to := v.Get("from_revision_id"), v.Get("to_revision_id")
		if from != "" && to != "" && v.Get("from_submission_id") == "" && v.Get("to_submission_id") == "" {
			a, e := s.cfg.Flow.ReadRevision(r.Context(), domain.RevisionID(from))
			if e != nil {
				s.respond(w, r, 0, nil, e)
				return true
			}
			b, e := s.cfg.Flow.ReadRevision(r.Context(), domain.RevisionID(to))
			s.respond(w, r, 200, wire(docflow.ComputeRevisionDiff(a, b)), e)
			return true
		}
		var data any
		e := s.view(r, func(repo store.ReadRepository) error {
			if from != "" || to != "" || v.Get("from_submission_id") == "" || v.Get("to_submission_id") == "" {
				return failure(domain.ErrInvalidRequest)
			}
			a, e := repo.Submission(domain.SubmissionID(v.Get("from_submission_id")))
			if e != nil {
				return e
			}
			b, e := repo.Submission(domain.SubmissionID(v.Get("to_submission_id")))
			if e != nil {
				return e
			}
			if a.TaskID != b.TaskID {
				return failure(domain.ErrInvalidRequest)
			}
			data = map[string]any{"from_submission_id": a.ID, "to_submission_id": b.ID, "from_snapshot_hash": a.ResultSnapshotHash, "to_snapshot_hash": b.ResultSnapshotHash, "patch_object_hash": b.PatchObjectHash}
			return nil
		})
		s.respond(w, r, 200, data, e)
		return true
	}
	if p[0] == "submissions" && len(p) == 2 && r.Method == "GET" {
		s.submissionDetail(w, r, domain.SubmissionID(p[1]))
		return true
	}
	if p[0] != "tasks" || len(p) < 2 {
		return false
	}
	id := domain.TaskID(p[1])
	if len(p) == 3 && (p[2] == "children" || p[2] == "decompose") {
		s.orchestration(w, r, a, id, p[2])
		return true
	}
	if len(p) == 2 && r.Method == "GET" {
		s.taskDetail(w, r, id)
		return true
	}
	if len(p) == 3 && p[2] == "review" && r.Method == http.MethodPost {
		var b docflow.CreateReviewTaskRequest
		if err := decodeWire(w, r, &b); err != nil {
			s.respond(w, r, 0, nil, err)
			return true
		}
		b.TaskID = id
		result, err := s.cfg.Flow.CreateReviewTask(r.Context(), command(r, a, b), b)
		s.respond(w, r, http.StatusCreated, wire(result), err)
		return true
	}
	if len(p) == 3 && r.Method == "GET" {
		kinds := map[string]domain.ListKind{"revisions": domain.ListRevisions, "submissions": domain.ListSubmissions, "messages": domain.ListMessages}
		if k, ok := kinds[p[2]]; ok {
			s.listRoute(w, r, domain.ListQuery{Kind: k, TaskID: id})
			return true
		}
	}
	if !(r.Method == "POST" && len(p) == 3 || r.Method == "PATCH" && len(p) == 2) {
		return false
	}
	action := "supplement"
	if len(p) == 3 {
		action = p[2]
	}
	var b struct {
		DraftVersion          int64
		ExpectedRevision      int64
		ExpectedSpecRevision  int64
		MemberID              domain.MemberID
		AppointmentRevisionID domain.RevisionID
		UnknownQuotaAck       bool
		QuotaEstimate         *float64
		SpecPatch             *docflow.TaskSpecPatch
		Spec                  *docflow.TaskSpecPatch
		ProjectID             *domain.ProjectID
		Summarize             bool
		Summary               string
		Body                  string
		ResolveBlock          bool
		EvidenceRefs          []domain.FixedRef
		SubmissionID          domain.SubmissionID
		ReviewSubmissionID    domain.SubmissionID `json:",omitempty"`
		Reason                string
		RequiredChanges       string
		AggregateRefs         []domain.FixedRef
		Override              bool
		CancelChildren        []docflow.CancelChildRequest
		DraftID               domain.TaskDraftID
		ExpectedVersion       int64
		Assign                bool
		Assignment            assignmentFields
		Mode                  string
		Directive             domain.DirectiveKind
		TargetType            json.RawMessage
		TargetID              string
		TargetMemberID        domain.MemberID
		SenderType            json.RawMessage
		Refs                  []domain.FixedRef
	}
	if e := decodeWire(w, r, &b); e != nil {
		s.respond(w, r, 0, nil, e)
		return true
	}
	cmd := command(r, a, b)
	base := docflow.TaskBaseline{TaskID: id, ExpectedRevision: b.ExpectedRevision, ExpectedSpecRevision: b.ExpectedSpecRevision}
	if b.ProjectID != nil {
		if r.Method != http.MethodPatch || b.SpecPatch != nil || b.Spec != nil || b.Summarize || b.ResolveBlock || b.AggregateRefs != nil || b.Summary != "" || b.Body != "" || b.Assign {
			s.respond(w, r, 0, nil, failure(domain.ErrInvalidRequest))
			return true
		}
	}
	if (b.Summarize || b.Summary != "") && action != "supplement" && action != "summarize" {
		s.respond(w, r, 0, nil, failure(domain.ErrInvalidRequest))
		return true
	}
	if b.ReviewSubmissionID != "" && action != "accept" {
		s.respond(w, r, 0, nil, failure(domain.ErrInvalidRequest))
		return true
	}
	var result domain.CommitResult
	var e error
	var sender domain.SenderType
	var targetType domain.TargetType
	if len(b.TargetType) != 0 {
		if err := json.Unmarshal(b.TargetType, &targetType); err != nil || targetType == "" {
			targetType = "invalid"
		}
	}
	if len(b.SenderType) != 0 {
		// Any explicit value other than "admin" reaches the impersonation gate.
		_ = json.Unmarshal(b.SenderType, &sender)
		if action != "inquire" && action != "messages" {
			if err := s.cfg.Flow.ValidateTaskSender(r.Context(), cmd, id, sender, true); err != nil {
				s.respond(w, r, 0, nil, err)
				return true
			}
		}
	}
	if action != "inquire" && action != "messages" && (targetType != "" || b.TargetID != "" || b.TargetMemberID != "" || b.Directive != "" || b.Mode != "" || b.Refs != nil) {
		s.respond(w, r, 0, nil, failure(domain.ErrInvalidRequest))
		return true
	}
	switch action {
	case "inquire":
		v, err := s.cfg.Flow.InquireTask(r.Context(), cmd, docflow.InquireTaskRequest{TaskID: id, Mode: b.Mode, MemberID: b.MemberID, TargetType: targetType, TargetID: b.TargetID, SenderType: sender, SenderTypeProvided: len(b.SenderType) != 0, Body: b.Body, Refs: b.Refs, ExpectedRevision: b.ExpectedRevision, ExpectedSpecRevision: b.ExpectedSpecRevision, AppointmentRevisionID: b.AppointmentRevisionID, UnknownQuotaAck: b.UnknownQuotaAck, QuotaEstimate: b.QuotaEstimate})
		s.commitResponse(w, r, 200, v.CommitResult, err)
		return true
	case "messages":
		v, err := s.cfg.Flow.SendMessage(r.Context(), cmd, docflow.SendMessageRequest{TaskID: id, Directive: b.Directive, TargetType: targetType, TargetID: b.TargetID, TargetMemberID: b.TargetMemberID, SenderType: sender, SenderTypeProvided: len(b.SenderType) != 0, Body: b.Body, Refs: b.Refs, ExpectedRevision: b.ExpectedRevision, ExpectedSpecRevision: b.ExpectedSpecRevision, AppointmentRevisionID: b.AppointmentRevisionID, UnknownQuotaAck: b.UnknownQuotaAck, QuotaEstimate: b.QuotaEstimate, SpecPatch: b.SpecPatch, ResolveBlock: b.ResolveBlock, EvidenceRefs: b.EvidenceRefs, SubmissionID: b.SubmissionID, Reason: b.Reason, RequiredChanges: b.RequiredChanges, CancelChildren: b.CancelChildren})
		result, e = v.CommitResult, err
	case "publish":
		version := b.DraftVersion
		if version == 0 {
			version = b.ExpectedVersion
		}
		result, e = s.cfg.Flow.PublishTaskDraft(r.Context(), cmd, docflow.PublishTaskDraftRequest{TaskID: id, DraftID: b.DraftID, DraftVersion: version, ExpectedRevision: b.ExpectedRevision, ExpectedSpecRevision: b.ExpectedSpecRevision, Assign: b.Assign, Assignment: b.Assignment.domain()})
	case "assign":
		result, e = s.cfg.Flow.AssignTask(r.Context(), cmd, docflow.AssignTaskRequest{TaskID: id, ExpectedRevision: b.ExpectedRevision, ExpectedSpecRevision: b.ExpectedSpecRevision, MemberID: b.MemberID, AppointmentRevisionID: b.AppointmentRevisionID, UnknownQuotaAck: b.UnknownQuotaAck, QuotaEstimate: b.QuotaEstimate})
	case "supplement", "summarize":
		if b.ProjectID != nil {
			result, e = s.cfg.Flow.MoveTaskSubtree(r.Context(), cmd, docflow.MoveTaskSubtreeRequest{TaskBaseline: base, ProjectID: *b.ProjectID})
			s.commitResponseFor(w, r, 200, result, e, string(id))
			return true
		}
		if b.Summarize || action == "summarize" {
			if b.SpecPatch != nil || b.Spec != nil || b.ResolveBlock || b.Assign || b.EvidenceRefs != nil || b.Summary != "" && b.Body != "" {
				e = failure(domain.ErrInvalidRequest)
				break
			}
			summary := b.Summary
			if summary == "" {
				summary = b.Body
			}
			result, e = s.cfg.Flow.SummarizeGroupTask(r.Context(), cmd, docflow.SummarizeGroupTaskRequest{TaskBaseline: base, Summary: summary, AggregateRefs: b.AggregateRefs})
			break
		}
		if b.AggregateRefs != nil || b.Summary != "" {
			e = failure(domain.ErrInvalidRequest)
			break
		}
		patch := b.SpecPatch
		if patch == nil {
			patch = b.Spec
		}
		v, err := s.cfg.Flow.SupplementTask(r.Context(), cmd, docflow.SupplementTaskRequest{TaskID: id, ExpectedRevision: b.ExpectedRevision, ExpectedSpecRevision: b.ExpectedSpecRevision, SpecPatch: patch, Body: b.Body, ResolveBlock: b.ResolveBlock, EvidenceRefs: b.EvidenceRefs})
		result, e = v.CommitResult, err
	case "return":
		v, err := s.cfg.Flow.ReturnTask(r.Context(), cmd, docflow.ReturnTaskRequest{TaskID: id, ExpectedRevision: b.ExpectedRevision, ExpectedSpecRevision: b.ExpectedSpecRevision, SubmissionID: b.SubmissionID, Reason: b.Reason, RequiredChanges: b.RequiredChanges})
		result, e = v.CommitResult, err
	case "accept":
		v, err := s.cfg.Flow.AcceptTask(r.Context(), cmd, docflow.AcceptTaskRequest{TaskID: id, ExpectedRevision: b.ExpectedRevision, ExpectedSpecRevision: b.ExpectedSpecRevision, SubmissionID: b.SubmissionID, ReviewSubmissionID: b.ReviewSubmissionID, Reason: b.Reason, Override: b.Override, AggregateRefs: b.AggregateRefs})
		result, e = v.CommitResult, err
	case "cancel":
		v, err := s.cfg.Flow.CancelTask(r.Context(), cmd, docflow.CancelTaskRequest{TaskID: id, ExpectedRevision: b.ExpectedRevision, ExpectedSpecRevision: b.ExpectedSpecRevision, Reason: b.Reason, CancelChildren: b.CancelChildren})
		result, e = v.CommitResult, err
	default:
		e = failure(domain.ErrNotFound)
	}
	s.commitResponse(w, r, 200, result, e)
	return true
}

func (s *Server) orchestration(w http.ResponseWriter, r *http.Request, a store.AdminSession, id domain.TaskID, action string) {
	if r.Method == http.MethodGet && action == "children" {
		var graph docflow.ChildrenGraph
		err := s.view(r, func(repo store.ReadRepository) error {
			var err error
			graph, err = docflow.BuildChildrenGraph(repo, id)
			return err
		})
		tasks := make([]map[string]any, 0, len(graph.Tasks))
		for _, node := range graph.Tasks {
			t := node.Task
			v := taskDTO(t).(map[string]any)
			v["parent_task_id"], v["kind"], v["depends_on"], v["presentation"] = t.ParentTaskID, t.Kind, t.DependsOn, node.Presentation
			v["active_submission_id"] = t.ActiveSubmissionID
			tasks = append(tasks, v)
			graph.Readiness[t.ID] = s.cfg.Flow.VerifyReadinessInputs(r.Context(), graph.Readiness[t.ID])
		}
		s.respond(w, r, 200, map[string]any{"tasks": tasks, "edges": graph.Edges, "readiness": graph.Readiness}, err)
		return
	}
	if r.Method != http.MethodPost {
		s.respond(w, r, 0, nil, failure(domain.ErrNotFound))
		return
	}
	type baseline struct {
		ExpectedRevision     int64  `json:"expected_revision"`
		ExpectedSpecRevision int64  `json:"expected_spec_revision"`
		Mode                 string `json:"mode"`
	}
	if action == "children" {
		var b struct {
			baseline
			Spec       fields           `json:"spec"`
			Assign     bool             `json:"assign"`
			Assignment assignmentFields `json:"assignment"`
		}
		if err := decode(w, r, &b); err != nil {
			s.respond(w, r, 0, nil, err)
			return
		}
		var d domain.TaskDocument
		apply(&d, b.Spec)
		req := docflow.CreateChildTaskRequest{
			TaskBaseline: docflow.TaskBaseline{TaskID: id, ExpectedRevision: b.ExpectedRevision, ExpectedSpecRevision: b.ExpectedSpecRevision},
			Document:     d, Mode: b.Mode, Assign: b.Assign, Assignment: b.Assignment.domain(),
		}
		v, err := s.cfg.Flow.CreateChildTask(r.Context(), command(r, a, b), req)
		if b.Mode == "draft" {
			s.respond(w, r, 201, docflow.NewTaskDraft{DraftID: domain.TaskDraftID(v.EntityID), Version: 1}, err)
		} else {
			s.published(w, r, v, err)
		}
		return
	}
	var b struct {
		baseline
		Intent   string `json:"intent"`
		Children []struct {
			LocalKey      string          `json:"local_key"`
			Spec          fields          `json:"spec"`
			DependsOn     []domain.TaskID `json:"depends_on"`
			DependsOnKeys []string        `json:"depends_on_keys"`
		} `json:"children"`
	}
	if err := decode(w, r, &b); err != nil {
		s.respond(w, r, 0, nil, err)
		return
	}
	req := docflow.DecomposeTaskRequest{
		TaskBaseline: docflow.TaskBaseline{TaskID: id, ExpectedRevision: b.ExpectedRevision, ExpectedSpecRevision: b.ExpectedSpecRevision},
		Mode:         b.Mode, Intent: b.Intent,
	}
	for _, item := range b.Children {
		var d domain.TaskDocument
		apply(&d, item.Spec)
		req.Children = append(req.Children, docflow.DecomposeChild{LocalKey: item.LocalKey, Document: d, DependsOn: item.DependsOn, DependsOnKeys: item.DependsOnKeys})
	}
	v, err := s.cfg.Flow.DecomposeTask(r.Context(), command(r, a, b), req)
	s.respond(w, r, 201, v, err)
}

func (s *Server) view(r *http.Request, fn func(store.ReadRepository) error) error {
	if s.cfg.Transactions == nil {
		return failure(domain.ErrNotReady)
	}
	return s.cfg.Transactions.View(r.Context(), func(repo store.ReadRepository) error {
		p, e := repo.List(domain.ListQuery{Kind: domain.ListProjects, Limit: 1})
		if e != nil {
			return e
		}
		gen, e := repo.ServiceGeneration()
		if e != nil {
			return e
		}
		*r = *r.WithContext(context.WithValue(r.Context(), snapshotKey{}, readSnapshot{seq: p.ReadAtSeq, generation: gen}))
		return fn(repo)
	})
}

type snapshotKey struct{}
type readSnapshot struct{ seq, generation int64 }
