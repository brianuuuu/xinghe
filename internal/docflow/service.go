package docflow

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

// Service orchestrates formal changes. No filesystem or object I/O occurs in a
// transaction callback; the caller supplies the authenticated command context.
type Service struct {
	transactions store.TxStore
	objects      store.ObjectStore
}

func NewService(tx store.TxStore, objects store.ObjectStore) *Service {
	return &Service{transactions: tx, objects: objects}
}

type Attachment struct {
	Reader      io.Reader
	Expectation domain.ObjectExpectation
}
type PublishManualTaskRequest struct {
	Document     domain.TaskDocument
	RawMarkdown  string
	DraftID      domain.TaskDraftID
	DraftVersion int64
	Attachments  []Attachment
}

func invalid(message string) error {
	return &domain.AppError{Code: domain.ErrInvalidRequest, Message: message}
}
func newID(prefix string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b[:]), nil
}
func hash(raw string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(raw))) }

// Version is the next draft version (1 for creation). Partial content is valid.
func (s *Service) SaveTaskDraft(ctx context.Context, cmd domain.CommandContext, d domain.TaskDraft) (domain.CommitResult, error) {
	if d.ID == "" || d.Version < 1 || cmd.PrincipalID == "" {
		return domain.CommitResult{}, invalid("draft ID, next version and principal are required")
	}
	if d.ProjectID == "" {
		d.ProjectID = "P-inbox"
	}
	d.Status = domain.TaskDraftStatusEditing
	d.TaskID = ""
	d.CreatedBy = cmd.PrincipalID
	d.UpdatedAt = time.Now().UTC()
	cmd.ExpectedVersions = append(append([]domain.VersionExpectation(nil), cmd.ExpectedVersions...), domain.VersionExpectation{Target: domain.VersionTaskDraft, DocID: string(d.ID), Version: d.Version - 1})
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if cmd.Permissions.SessionID != "" {
			if _, e := r.Authority(domain.AuthorityQuery{PrincipalID: cmd.PrincipalID, SessionID: cmd.Permissions.SessionID}); e != nil {
				return e
			}
		}

		if d.Version > 1 {
			a, err := r.Authority(domain.AuthorityQuery{TaskDraftID: d.ID})
			if err != nil {
				return err
			}
			if a.TaskDraft.Status != domain.TaskDraftStatusEditing {
				return &domain.AppError{Code: domain.ErrInvalidTransition, Message: "draft is not editable"}
			}
			d.CreatedBy = a.TaskDraft.CreatedBy
		}
		id, err := newID("CH-")
		if err != nil {
			return err
		}
		change := domain.Change{ID: domain.ChangeID(id), PrincipalID: cmd.PrincipalID, Action: "save_task_draft", EntityType: domain.DocTypeTask, EntityID: string(d.ID), RequestSHA256: cmd.RequestSHA256, CreatedAt: d.UpdatedAt}
		if err = r.AppendChange(change); err != nil {
			return err
		}
		if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTaskDraft, TaskDraft: &d}); err != nil {
			return err
		}
		return r.AppendOutbox(domain.OutboxEvent{CauseID: id + "/sse_broadcast/" + string(d.ID), Topic: domain.OutboxTopicSSEBroadcast, EventType: "draft.updated", AggregateType: "task_draft", AggregateID: string(d.ID), Payload: domain.OutboxPayload{ChangeID: change.ID, Revision: d.Version}, CreatedAt: d.UpdatedAt})
	})
}
func validateDocument(d domain.TaskDocument) error {
	if strings.TrimSpace(d.Task.Title) == "" || d.Task.ProjectID == "" || strings.TrimSpace(d.Goal) == "" || len(d.AcceptanceCriteria) == 0 {
		return invalid("title, project, goal and acceptance criteria are required")
	}
	for _, v := range d.AcceptanceCriteria {
		if strings.TrimSpace(v) == "" {
			return invalid("empty acceptance criterion")
		}
	}
	if !d.Task.Kind.Valid() {
		return invalid("invalid task kind")
	}
	if d.Task.OwnerMemberID != "" || d.Task.AppointmentRevisionID != "" {
		return invalid("manual publication does not assign a member")
	}
	for _, p := range d.Task.FileScope {
		if err := domain.ValidateFileScopePattern(p); err != nil {
			return err
		}
	}
	for _, ref := range d.Task.Inputs {
		if err := validateRef(ref); err != nil {
			return err
		}
	}
	return nil
}
func validateRef(ref domain.FixedRef) error {
	n := 0
	if ref.RevisionID != "" {
		n++
	}
	if ref.SubmissionID != "" {
		n++
	}
	if ref.ObjectHash != "" {
		n++
		if err := domain.ValidateSHA256Hex(ref.ObjectHash); err != nil {
			return err
		}
	}
	if n != 1 {
		return invalid("input must name exactly one fixed revision, submission or object")
	}
	return nil
}
func (s *Service) PublishManualTask(ctx context.Context, cmd domain.CommandContext, req PublishManualTaskRequest) (domain.CommitResult, error) {
	if cmd.PrincipalID == "" {
		return domain.CommitResult{}, invalid("principal is required")
	}
	d := req.Document
	if d.Task.Kind == "" {
		d.Task.Kind = domain.TaskKindExecution
	}
	if err := validateDocument(d); err != nil {
		return domain.CommitResult{}, err
	}
	if !utf8.ValidString(req.RawMarkdown) {
		return domain.CommitResult{}, invalid("Markdown must be UTF-8")
	}
	if req.DraftID != "" && req.DraftVersion < 1 {
		return domain.CommitResult{}, invalid("draft version is required")
	}
	// Copy the slice so attaching objects cannot mutate the caller's request.
	d.Task.Inputs = append([]domain.FixedRef(nil), d.Task.Inputs...)
	for _, ref := range d.Task.Inputs {
		if ref.ObjectHash != "" {
			f, err := s.objects.OpenVerified(ctx, domain.ObjectRef{SHA256: ref.ObjectHash})
			if err != nil {
				return domain.CommitResult{}, err
			}
			if err = f.Close(); err != nil {
				return domain.CommitResult{}, err
			}
		}
	}
	for _, a := range req.Attachments {
		ref, err := s.objects.PutVerified(ctx, a.Reader, a.Expectation)
		if err != nil {
			return domain.CommitResult{}, err
		}
		d.Task.Inputs = append(d.Task.Inputs, domain.FixedRef{ObjectHash: ref.SHA256})
	}
	if req.DraftID != "" {
		cmd.ExpectedVersions = append(append([]domain.VersionExpectation(nil), cmd.ExpectedVersions...), domain.VersionExpectation{Target: domain.VersionTaskDraft, DocID: string(req.DraftID), Version: req.DraftVersion})
	}
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if cmd.Permissions.SessionID != "" {
			if _, e := r.Authority(domain.AuthorityQuery{PrincipalID: cmd.PrincipalID, SessionID: cmd.Permissions.SessionID}); e != nil {
				return e
			}
		}

		projects, err := r.List(domain.ListQuery{Kind: domain.ListProjects, ProjectID: d.Task.ProjectID, Limit: 1})
		if err != nil {
			return err
		}
		if len(projects.Projects) != 1 || projects.Projects[0].Archived {
			return invalid("project must exist and be active")
		}
		for _, ref := range d.Task.Inputs {
			if ref.RevisionID != "" {
				if _, err = r.Revision(ref.RevisionID); err != nil {
					return err
				}
			}
			if ref.SubmissionID != "" {
				if _, err = r.Submission(ref.SubmissionID); err != nil {
					return err
				}
			}
		}
		for _, id := range d.Task.DependsOn {
			if _, err = r.Task(id); err != nil {
				return err
			}
		}
		if d.Task.ParentTaskID != "" {
			if _, err = r.Task(d.Task.ParentTaskID); err != nil {
				return err
			}
		}
		if d.Task.Kind == domain.TaskKindReview {
			if d.Task.TargetSubmissionID == "" || len(d.Task.FileScope) != 0 {
				return invalid("review requires a fixed target and empty file scope")
			}
			if _, err = r.Submission(d.Task.TargetSubmissionID); err != nil {
				return err
			}
		} else if d.Task.TargetSubmissionID != "" {
			return invalid("only review tasks have a target submission")
		}
		tid, err := newID("T-")
		if err != nil {
			return err
		}
		rid, err := newID("REV-")
		if err != nil {
			return err
		}
		cid, err := newID("CH-")
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		d.Task.ID = domain.TaskID(tid)
		d.Task.CurrentRevisionID = domain.RevisionID(rid)
		d.Task.CurrentRevision = 1
		d.Task.SpecRevision = 1
		d.Task.BusinessState = domain.BusinessPublished
		d.Task.ActiveSubmissionID = ""
		d.Task.ClarificationPending = false
		d.Task.BlockReason = ""
		d.Task.BlockEvidenceRefs = nil
		d.Task.CreatedAt = now
		d.Task.UpdatedAt = now
		raw := req.RawMarkdown
		if raw == "" {
			raw, err = renderTask(d)
			if err != nil {
				return err
			}
		}
		docType := domain.DocTypeTask
		if d.Task.Kind == domain.TaskKindReview {
			docType = domain.DocTypeReviewTask
		}
		rev := domain.Revision{ID: d.Task.CurrentRevisionID, DocType: docType, DocID: tid, RevNum: 1, SpecRevision: 1, Structured: domain.RevisionContent{Task: &d}, RawMarkdown: raw, ContentSHA256: hash(raw), ChangeID: domain.ChangeID(cid), CreatedAt: now}
		if err = r.AppendChange(domain.Change{ID: rev.ChangeID, PrincipalID: cmd.PrincipalID, Action: "publish_manual_task", EntityType: docType, EntityID: tid, AfterRefs: []domain.FixedRef{{RevisionID: rev.ID}}, RequestSHA256: cmd.RequestSHA256, CreatedAt: now}); err != nil {
			return err
		}
		if err = r.AppendRevision(rev); err != nil {
			return err
		}
		if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &d.Task}); err != nil {
			return err
		}
		if req.DraftID != "" {
			a, e := r.Authority(domain.AuthorityQuery{TaskDraftID: req.DraftID})
			if e != nil {
				return e
			}
			draft := a.TaskDraft
			if draft.Status != domain.TaskDraftStatusEditing {
				return &domain.AppError{Code: domain.ErrInvalidTransition, Message: "draft is not editable"}
			}
			if draft.ProjectID != d.Task.ProjectID {
				return invalid("draft project differs from published task")
			}
			draft.TaskID = d.Task.ID
			draft.Status = domain.TaskDraftStatusPublished
			draft.Version++
			draft.UpdatedAt = now
			if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTaskDraft, TaskDraft: draft}); err != nil {
				return err
			}
		}
		for _, topic := range []domain.OutboxTopic{domain.OutboxTopicExportRevision, domain.OutboxTopicSSEBroadcast} {
			if err = r.AppendOutbox(domain.OutboxEvent{CauseID: cid + "/" + string(topic) + "/" + tid, Topic: topic, EventType: "task.updated", AggregateType: "task", AggregateID: tid, Payload: domain.OutboxPayload{ChangeID: rev.ChangeID, RevisionID: rev.ID, Revision: 1}, CreatedAt: now}); err != nil {
				return err
			}
		}
		return nil
	})
}

// JSON is a YAML 1.2 subset: encoding/json safely serializes the minimal header.
// Full editable YAML sections belong to the P1 document serializer.
func renderTask(d domain.TaskDocument) (string, error) {
	header, err := json.Marshal(struct {
		SchemaVersion int              `json:"schema_version"`
		TaskID        domain.TaskID    `json:"task_id"`
		ProjectID     domain.ProjectID `json:"project_id"`
		Revision      int64            `json:"revision"`
	}{1, d.Task.ID, d.Task.ProjectID, 1})
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "---\n%s\n---\n\n# %s\n\n## 目标\n\n%s\n\n## 验收标准\n", header, d.Task.Title, d.Goal)
	for _, v := range d.AcceptanceCriteria {
		fmt.Fprintf(&b, "\n- %s", v)
	}
	// Include the entire fixed specification, including scope and input identities.
	spec, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "\n\n## 固定规格\n\n```json\n%s\n```\n", spec)
	return b.String(), nil
}
func verifyRevision(v domain.Revision) error {
	if !utf8.ValidString(v.RawMarkdown) || domain.ValidateSHA256Hex(v.ContentSHA256) != nil || hash(v.RawMarkdown) != v.ContentSHA256 {
		return &domain.AppError{Code: domain.ErrIntegrityError, Message: "revision content hash mismatch"}
	}
	return nil
}
func (s *Service) ReadRevision(ctx context.Context, id domain.RevisionID) (domain.Revision, error) {
	v, _, e := s.ReadRevisionAtSeq(ctx, id)
	return v, e
}
func (s *Service) ReadRevisionAtSeq(ctx context.Context, id domain.RevisionID) (v domain.Revision, seq int64, err error) {
	err = s.transactions.View(ctx, func(r store.ReadRepository) error {
		var e error
		v, e = r.Revision(id)
		if e != nil {
			return e
		}
		if e := verifyRevision(v); e != nil {
			return e
		}
		a, e := r.Authority(domain.AuthorityQuery{})
		seq = a.ReadAtSeq
		return e
	})
	return
}
func (s *Service) ReadTask(ctx context.Context, id domain.TaskID) (domain.Task, domain.Revision, error) {
	t, v, _, e := s.ReadTaskAtSeq(ctx, id)
	return t, v, e
}
func (s *Service) ReadTaskAtSeq(ctx context.Context, id domain.TaskID) (t domain.Task, v domain.Revision, seq int64, err error) {
	err = s.transactions.View(ctx, func(r store.ReadRepository) error {
		var e error
		t, e = r.Task(id)
		if e != nil {
			return e
		}
		v, e = r.Revision(t.CurrentRevisionID)
		if e != nil {
			return e
		}
		if v.DocID != string(t.ID) || v.RevNum != t.CurrentRevision || v.SpecRevision != t.SpecRevision {
			return &domain.AppError{Code: domain.ErrIntegrityError, Message: "task head mismatch"}
		}
		if e := verifyRevision(v); e != nil {
			return e
		}
		a, e := r.Authority(domain.AuthorityQuery{})
		seq = a.ReadAtSeq
		return e
	})
	return
}

func (s *Service) GetTaskDraft(ctx context.Context, id domain.TaskDraftID) (domain.TaskDraft, error) {
	d, _, e := s.GetTaskDraftAtSeq(ctx, id)
	return d, e
}
func (s *Service) GetTaskDraftAtSeq(ctx context.Context, id domain.TaskDraftID) (d domain.TaskDraft, seq int64, err error) {
	err = s.transactions.View(ctx, func(r store.ReadRepository) error {
		a, e := r.Authority(domain.AuthorityQuery{TaskDraftID: id})
		if e == nil {
			d = *a.TaskDraft
			seq = a.ReadAtSeq
		}
		return e
	})
	return
}
func (s *Service) List(ctx context.Context, q domain.ListQuery) (p domain.Page, err error) {
	err = s.transactions.View(ctx, func(r store.ReadRepository) error { var e error; p, e = r.List(q); return e })
	return
}
func (s *Service) DiscardTaskDraft(ctx context.Context, cmd domain.CommandContext, id domain.TaskDraftID, version int64) (domain.CommitResult, error) {
	cmd.ExpectedVersions = append(cmd.ExpectedVersions, domain.VersionExpectation{Target: domain.VersionTaskDraft, DocID: string(id), Version: version})
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if cmd.Permissions.SessionID != "" {
			if _, e := r.Authority(domain.AuthorityQuery{PrincipalID: cmd.PrincipalID, SessionID: cmd.Permissions.SessionID}); e != nil {
				return e
			}
		}

		a, e := r.Authority(domain.AuthorityQuery{TaskDraftID: id})
		if e != nil {
			return e
		}
		d := a.TaskDraft
		if d.Status != domain.TaskDraftStatusEditing {
			return &domain.AppError{Code: domain.ErrInvalidTransition, Message: "draft is not editable"}
		}
		d.Status = domain.TaskDraftStatusDiscarded
		d.Version++
		d.UpdatedAt = time.Now().UTC()
		cid, e := newID("CH-")
		if e != nil {
			return e
		}
		if e = r.AppendChange(domain.Change{ID: domain.ChangeID(cid), PrincipalID: cmd.PrincipalID, Action: "discard_task_draft", EntityType: domain.DocTypeTask, EntityID: string(id), RequestSHA256: cmd.RequestSHA256, CreatedAt: d.UpdatedAt}); e != nil {
			return e
		}
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTaskDraft, TaskDraft: d})
	})
}
