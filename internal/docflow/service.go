package docflow

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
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
type LocalCommitter func(ctx context.Context, workdir, message string) (string, error)

type Service struct {
	transactions store.TxStore
	objects      store.ObjectStore
	dataDir      string
	stopper      RunStopper
	committer    LocalCommitter
}

type Option func(*Service)

func WithDataDir(dir string) Option               { return func(s *Service) { s.dataDir = dir } }
func WithLocalCommitter(fn LocalCommitter) Option { return func(s *Service) { s.committer = fn } }
func NewService(tx store.TxStore, objects store.ObjectStore, options ...Option) *Service {
	s := &Service{transactions: tx, objects: objects}
	if provider, ok := tx.(interface{ DataDir() string }); ok {
		s.dataDir = provider.DataDir()
	}
	for _, option := range options {
		option(s)
	}
	return s
}

type Attachment struct {
	Reader      io.Reader
	Expectation domain.ObjectExpectation
}
type PublishManualTaskRequest struct {
	Assign         bool
	AcceptanceNode bool
	Assignment     AssignTaskRequest
	Document       domain.TaskDocument
	// RawMarkdown is a draft preview; formal publication renders Document.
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
	return s.saveTaskDraft(ctx, cmd, d, false)
}

func (s *Service) MoveTaskDraft(ctx context.Context, cmd domain.CommandContext, d domain.TaskDraft) (domain.CommitResult, error) {
	if err := requireAdmin(cmd); err != nil {
		return domain.CommitResult{}, err
	}
	if d.Version < 2 {
		return domain.CommitResult{}, deliveryError(domain.ErrPreconditionRequired, "expected draft version required")
	}
	if d.ProjectID == "" || d.TaskID != "" {
		return domain.CommitResult{}, invalid("only a new task draft can move to a target project")
	}
	if err := s.verifyActionRefs(ctx, d.Draft.Task.Inputs); err != nil {
		return domain.CommitResult{}, err
	}
	return s.saveTaskDraft(ctx, cmd, d, true)
}

func (s *Service) saveTaskDraft(ctx context.Context, cmd domain.CommandContext, d domain.TaskDraft, move bool) (domain.CommitResult, error) {
	if d.ID == "" || d.Version < 1 || cmd.PrincipalID == "" {
		return domain.CommitResult{}, invalid("draft ID, next version and principal are required")
	}
	if d.ProjectID == "" {
		d.ProjectID = "P-inbox"
	}
	normalizeDraft(&d)
	d.Status = domain.TaskDraftStatusEditing
	d.CreatedBy = cmd.PrincipalID
	d.UpdatedAt = time.Now().UTC()
	cmd.ExpectedVersions = append(append([]domain.VersionExpectation(nil), cmd.ExpectedVersions...), domain.VersionExpectation{Target: domain.VersionTaskDraft, DocID: string(d.ID), Version: d.Version - 1})
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		if err := authorize(r, cmd); err != nil {
			return err
		}
		if d.Version > 1 {
			a, err := r.Authority(domain.AuthorityQuery{TaskDraftID: d.ID})
			if err != nil {
				return err
			}
			old := a.TaskDraft
			normalizeDraft(old)
			if old.Status != domain.TaskDraftStatusEditing {
				return deliveryError(domain.ErrInvalidTransition, "draft is not editable")
			}
			d.CreatedBy = old.CreatedBy
			if d.TaskID != old.TaskID || d.BaseRevisionID != old.BaseRevisionID || d.ParentTaskID != old.ParentTaskID || d.Draft.Task.ID != old.Draft.Task.ID {
				return invalid("draft identity is immutable")
			}
			if move && d.ProjectID == old.ProjectID {
				return invalid("draft move requires a different project")
			}
			if !move && d.ProjectID != old.ProjectID {
				return invalid("use the draft move action to change project")
			}
		}
		if d.TaskID != "" {
			t, err := r.Task(d.TaskID)
			if err != nil {
				return err
			}
			if t.ProjectID != d.ProjectID || d.BaseRevisionID == "" {
				return invalid("editing draft requires project and base revision")
			}
			v, err := r.Revision(d.BaseRevisionID)
			if err != nil {
				return err
			}
			if v.DocID != string(t.ID) {
				return invalid("draft base belongs to another task")
			}
		}
		if d.ParentTaskID != "" {
			if err := checkTaskParent(r, d.Draft.Task); err != nil {
				return err
			}
		}
		if move {
			if err := activeProject(r, d.ProjectID); err != nil {
				return err
			}
			if err := validateTaskScope(r, d.Draft.Task); err != nil {
				return err
			}
			proposed := d.Draft.Task
			if proposed.ID == "" {
				proposed.ID = domain.TaskID(d.ID)
			}
			if err := ValidateTaskDAG(r, d.ProjectID, proposed); err != nil {
				return err
			}
		}
		action := "save_task_draft"
		if move {
			action = "move_project"
		}
		return saveDraftChange(r, cmd, d, action)
	})
}

func normalizeDraft(d *domain.TaskDraft) {
	// Earlier drafts could store the parent in the spec alone.
	if d.TaskID == "" && d.ParentTaskID == "" {
		d.ParentTaskID = d.Draft.Task.ParentTaskID
	}
	d.Draft.Task.ProjectID = d.ProjectID
	d.Draft.Task.ParentTaskID = d.ParentTaskID
}

func saveDraftChange(r store.TxRepository, cmd domain.CommandContext, d domain.TaskDraft, action string) error {
	id, err := newID("CH-")
	if err != nil {
		return err
	}
	change := domain.Change{ID: domain.ChangeID(id), PrincipalID: cmd.PrincipalID, Action: action, EntityType: domain.DocTypeTask, EntityID: string(d.ID), RequestSHA256: cmd.RequestSHA256, CreatedAt: d.UpdatedAt}
	if err = r.AppendChange(change); err != nil {
		return err
	}
	if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTaskDraft, TaskDraft: &d}); err != nil {
		return err
	}
	return r.AppendOutbox(domain.OutboxEvent{CauseID: id + "/sse_broadcast/" + string(d.ID), Topic: domain.OutboxTopicSSEBroadcast, EventType: "draft.updated", AggregateType: "task_draft", AggregateID: string(d.ID), Payload: domain.OutboxPayload{ChangeID: change.ID, Revision: d.Version}, CreatedAt: d.UpdatedAt})
}
func validateDocument(d domain.TaskDocument) error {
	if strings.TrimSpace(d.Task.Title) == "" || strings.TrimSpace(d.Goal) == "" || len(d.AcceptanceCriteria) == 0 {
		return invalid("title, goal and acceptance criteria are required")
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
	return s.publishManualTask(ctx, cmd, req, "")
}

func (s *Service) publishManualTask(ctx context.Context, cmd domain.CommandContext, req PublishManualTaskRequest, childOf domain.TaskID) (domain.CommitResult, error) {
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
	if req.DraftID != "" {
		if req.DraftVersion < 1 {
			return domain.CommitResult{}, deliveryError(domain.ErrPreconditionRequired, "draft version is required")
		}
		cmd.ExpectedVersions = append(append([]domain.VersionExpectation(nil), cmd.ExpectedVersions...), domain.VersionExpectation{Target: domain.VersionTaskDraft, DocID: string(req.DraftID), Version: req.DraftVersion})
	}
	if err := s.verifyObjects(ctx, d.Task.Inputs, nil); err != nil {
		return domain.CommitResult{}, err
	}
	d.Task.Inputs = append([]domain.FixedRef(nil), d.Task.Inputs...)
	for _, a := range req.Attachments {
		ref, err := s.objects.PutVerified(ctx, a.Reader, a.Expectation)
		if err != nil {
			return domain.CommitResult{}, err
		}
		d.Task.Inputs = append(d.Task.Inputs, domain.FixedRef{ObjectHash: ref.SHA256})
	}
	return s.transactions.Transact(ctx, cmd, func(r store.TxRepository) error {
		return publishManualTask(r, cmd, req, d, childOf)
	})
}

func publishManualTask(r store.TxRepository, cmd domain.CommandContext, req PublishManualTaskRequest, d domain.TaskDocument, childOf domain.TaskID) error {
	if err := authorize(r, cmd); err != nil {
		return err
	}
	if childOf != "" {
		parent, err := actionTask(r, cmd, childOf)
		if err != nil {
			return err
		}
		if d.Task.ParentTaskID != "" && d.Task.ParentTaskID != childOf {
			return invalid("spec parent differs from the requested parent")
		}
		d.Task.ParentTaskID = childOf
		d.Task.ProjectID = parent.Task.ProjectID
	}
	d.Task.ID = ""
	var draft *domain.TaskDraft
	if req.DraftID != "" {
		a, err := r.Authority(domain.AuthorityQuery{TaskDraftID: req.DraftID})
		if err != nil {
			return err
		}
		draft = a.TaskDraft
		normalizeDraft(draft)
		if draft.Status != domain.TaskDraftStatusEditing {
			return deliveryError(domain.ErrInvalidTransition, "draft is not editable")
		}
		if draft.TaskID != "" || draft.ProjectID != d.Task.ProjectID || draft.ParentTaskID != "" && draft.ParentTaskID != d.Task.ParentTaskID {
			return invalid("draft task, project or parent differs from publication")
		}
		d.Task.ID = draft.Draft.Task.ID
	}
	if err := activeProject(r, d.Task.ProjectID); err != nil {
		return err
	}
	if err := checkTaskParent(r, d.Task); err != nil {
		return err
	}
	docs, err := publicationNodes(d, req.AcceptanceNode)
	if err != nil {
		return err
	}
	tasks := make([]domain.Task, len(docs))
	for i, doc := range docs {
		if err = validateTaskSpec(r, doc); err != nil {
			return err
		}
		tasks[i] = doc.Task
	}
	if err = ValidateTaskDAG(r, d.Task.ProjectID, tasks...); err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, doc := range docs {
		cid, err := publishTaskNode(r, cmd, doc, now)
		if err != nil {
			return err
		}
		if req.Assign && (len(docs) == 1 || doc.Task.Kind == domain.TaskKindExecution) {
			assignment := req.Assignment
			assignment.TaskID = doc.Task.ID
			if err = assignTask(r, cmd, assignment, cid, false); err != nil {
				return err
			}
		}
	}
	if draft != nil {
		draft.TaskID = docs[0].Task.ID
		draft.ParentTaskID = d.Task.ParentTaskID
		normalizeDraft(draft)
		draft.Status = domain.TaskDraftStatusPublished
		draft.Version++
		draft.UpdatedAt = now
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTaskDraft, TaskDraft: draft})
	}
	return nil
}

func publishTaskNode(r store.TxRepository, cmd domain.CommandContext, d domain.TaskDocument, now time.Time) (domain.ChangeID, error) {
	rid, err := newID("REV-")
	if err != nil {
		return "", err
	}
	cid, err := newID("CH-")
	if err != nil {
		return "", err
	}
	t := d.Task
	d.Task = domain.Task{
		ID: t.ID, ProjectID: t.ProjectID, ParentTaskID: t.ParentTaskID, Kind: t.Kind, Title: t.Title,
		DependsOn: t.DependsOn, FileScope: t.FileScope, Inputs: t.Inputs, TargetSubmissionID: t.TargetSubmissionID,
		OwnerMemberID: t.OwnerMemberID, AppointmentRevisionID: t.AppointmentRevisionID,
		CurrentRevisionID: domain.RevisionID(rid), CurrentRevision: 1, SpecRevision: 1,
		BusinessState: domain.BusinessPublished, CreatedAt: now, UpdatedAt: now,
	}
	d.Summary = ""
	raw, err := renderTask(d)
	if err != nil {
		return "", err
	}
	rev := domain.Revision{ID: d.Task.CurrentRevisionID, DocType: taskDocType(d.Task), DocID: string(t.ID), RevNum: 1, SpecRevision: 1, Structured: domain.RevisionContent{Task: &d}, RawMarkdown: raw, ContentSHA256: hash(raw), ChangeID: domain.ChangeID(cid), CreatedAt: now}
	if err = r.AppendChange(domain.Change{ID: rev.ChangeID, PrincipalID: cmd.PrincipalID, Action: "publish_manual_task", EntityType: rev.DocType, EntityID: rev.DocID, AfterRefs: []domain.FixedRef{{RevisionID: rev.ID}}, RequestSHA256: cmd.RequestSHA256, CreatedAt: now}); err != nil {
		return "", err
	}
	if err = r.AppendRevision(rev); err != nil {
		return "", err
	}
	if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &d.Task}); err != nil {
		return "", err
	}
	return rev.ChangeID, appendTaskOutbox(r, rev)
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
			normalizeDraft(&d)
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
