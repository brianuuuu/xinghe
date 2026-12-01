package docflow

import (
	"context"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func fixture(t *testing.T) (*Service, *store.DB) {
	t.Helper()
	dir, err := os.MkdirTemp("", "xinghe-p04-docflow-")
	if err != nil {
		t.Fatal(err)
	}
	t.Log("retained database:", dir)
	b, err := store.Bootstrap(context.Background(), store.BootstrapOptions{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if e := b.Close(); e != nil {
			t.Error(e)
		}
	})
	objects, err := store.NewObjectStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	return NewService(b.DB, objects), b.DB
}
func require(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%v (%v)", err, errors.Unwrap(err))
	}
}
func wantCode(t *testing.T, err error, code domain.ErrorCode) {
	t.Helper()
	var a *domain.AppError
	if !errors.As(err, &a) || a.Code != code {
		t.Fatalf("want %s: %v", code, err)
	}
}
func cmd(key string) domain.CommandContext {
	return domain.CommandContext{PrincipalID: "admin", IdempotencyKey: key, RequestSHA256: hash(key)}
}
func request() PublishManualTaskRequest {
	return PublishManualTaskRequest{Document: domain.TaskDocument{Task: domain.Task{ProjectID: "P-inbox", Title: "手动任务", Kind: domain.TaskKindExecution, Inputs: []domain.FixedRef{{RevisionID: "REV-SEED-PROJECT-INBOX-1"}}}, Goal: "实现最小闭环", AcceptanceCriteria: []string{"原字节一致", "事务原子提交"}}, RawMarkdown: "# 手动任务\r\n\r\n完整原稿：目标与验收。\n"}
}
func taskCount(t *testing.T, db *store.DB) int {
	t.Helper()
	n := 0
	require(t, db.View(context.Background(), func(r store.ReadRepository) error {
		p, e := r.List(domain.ListQuery{Kind: domain.ListTasks, Limit: 100})
		n = len(p.Tasks)
		return e
	}))
	return n
}
func TestPublishReadAndReplay(t *testing.T) {
	s, db := fixture(t)
	ctx := context.Background()
	req := request()
	req.Attachments = []Attachment{{Reader: strings.NewReader("附件"), Expectation: domain.ObjectExpectation{SHA256: hash("附件")}}}
	result, err := s.PublishManualTask(ctx, cmd("publish"), req)
	require(t, err)
	if result.ChangeID == "" || len(result.RevisionIDs) != 1 || result.OutboxSeq == 0 {
		t.Fatal(result)
	}
	rev, err := s.ReadRevision(ctx, result.RevisionIDs[0])
	require(t, err)
	expectedRaw, err := renderTask(*rev.Structured.Task)
	require(t, err)
	if rev.RawMarkdown != expectedRaw || rev.ContentSHA256 != hash(expectedRaw) {
		t.Fatal(rev)
	}
	task, read, err := s.ReadTask(ctx, domain.TaskID(rev.DocID))
	require(t, err)
	if !reflect.DeepEqual(read, rev) || task.CurrentRevision != 1 || len(task.Inputs) != 2 {
		t.Fatal(task, read)
	}
	// A fresh reader models replaying the same HTTP request bytes.
	req.Attachments[0].Reader = strings.NewReader("附件")
	again, err := s.PublishManualTask(ctx, cmd("publish"), req)
	require(t, err)
	if !reflect.DeepEqual(result, again) || taskCount(t, db) != 1 {
		t.Fatal("duplicate task or response")
	}
	for _, c := range []domain.Consumer{domain.ConsumerExporter, domain.ConsumerSSE} {
		events, e := db.ReadAfter(ctx, c, 0, 100)
		require(t, e)
		if len(events) != 1 || events[0].Payload.RevisionID != rev.ID {
			t.Fatal(events)
		}
	}
	conflict := cmd("publish")
	conflict.RequestSHA256 = hash("changed")
	req.Attachments = nil
	_, err = s.PublishManualTask(ctx, conflict, req)
	wantCode(t, err, domain.ErrIdempotencyConflict)
}
func TestSavePartialDraftAndPublishCAS(t *testing.T) {
	s, db := fixture(t)
	ctx := context.Background()
	draft := domain.TaskDraft{ID: "D1", Version: 1}
	first, err := s.SaveTaskDraft(ctx, cmd("draft1"), draft)
	require(t, err)
	again, err := s.SaveTaskDraft(ctx, cmd("draft1"), draft)
	require(t, err)
	if !reflect.DeepEqual(first, again) {
		t.Fatal("draft replay")
	}
	_, err = s.SaveTaskDraft(ctx, cmd("stale"), draft)
	wantCode(t, err, domain.ErrVersionConflict)
	draft.Version = 2
	draft.Draft = request().Document
	draft.RawMarkdown = request().RawMarkdown
	_, err = s.SaveTaskDraft(ctx, cmd("draft2"), draft)
	require(t, err)
	req := request()
	req.DraftID = draft.ID
	req.DraftVersion = 1
	_, err = s.PublishManualTask(ctx, cmd("stale-publish"), req)
	wantCode(t, err, domain.ErrVersionConflict)
	if taskCount(t, db) != 0 {
		t.Fatal("stale publication committed")
	}
	req.DraftVersion = 2
	result, err := s.PublishManualTask(ctx, cmd("publish-draft"), req)
	require(t, err)
	require(t, db.View(ctx, func(r store.ReadRepository) error {
		a, e := r.Authority(domain.AuthorityQuery{TaskDraftID: "D1"})
		if e != nil {
			return e
		}
		if a.TaskDraft.Status != domain.TaskDraftStatusPublished || a.TaskDraft.Version != 3 || a.TaskDraft.TaskID == "" {
			t.Fatal(a.TaskDraft)
		}
		return nil
	}))
	replay, err := s.PublishManualTask(ctx, cmd("publish-draft"), req)
	require(t, err)
	if !reflect.DeepEqual(result, replay) || taskCount(t, db) != 1 {
		t.Fatal("draft publication replay")
	}
	draft.Version = 4
	_, err = s.SaveTaskDraft(ctx, cmd("edit-published"), draft)
	wantCode(t, err, domain.ErrInvalidTransition)
}

func TestClosedDraftRejectsMutations(t *testing.T) {
	for _, status := range []domain.TaskDraftStatus{domain.TaskDraftStatusDiscarded, domain.TaskDraftStatusPublished} {
		t.Run(string(status), func(t *testing.T) {
			s, db := fixture(t)
			ctx := context.Background()
			draft := domain.TaskDraft{ID: "closed-draft", Version: 1}
			_, err := s.SaveTaskDraft(ctx, cmd("create"), draft)
			require(t, err)
			req := request()
			req.DraftID, req.DraftVersion = draft.ID, 1
			if status == domain.TaskDraftStatusPublished {
				_, err = s.PublishManualTask(ctx, cmd("close"), req)
			} else {
				_, err = s.DiscardTaskDraft(ctx, cmd("close"), draft.ID, 1)
			}
			require(t, err)
			before, seq, err := s.GetTaskDraftAtSeq(ctx, draft.ID)
			require(t, err)
			count := taskCount(t, db)
			for _, operation := range []string{"save", "discard", "publish"} {
				t.Run(operation, func(t *testing.T) {
					// Use the current version and a fresh key to exercise the status gate.
					switch operation {
					case "save":
						draft.Version = before.Version + 1
						_, err = s.SaveTaskDraft(ctx, cmd(operation), draft)
					case "discard":
						_, err = s.DiscardTaskDraft(ctx, cmd(operation), draft.ID, before.Version)
					case "publish":
						req.DraftVersion = before.Version
						_, err = s.PublishManualTask(ctx, cmd(operation), req)
					}
					var appErr *domain.AppError
					if !errors.As(err, &appErr) || appErr.Code != domain.ErrInvalidTransition || appErr.Message != "draft is not editable" {
						t.Fatalf("want draft status rejection, got %v", err)
					}
					after, afterSeq, err := s.GetTaskDraftAtSeq(ctx, draft.ID)
					require(t, err)
					if !reflect.DeepEqual(before, after) || seq != afterSeq || taskCount(t, db) != count {
						t.Fatal("rejected operation changed the draft, tasks or outbox")
					}
				})
			}
		})
	}
}

type brokenObjects struct{}

func (brokenObjects) PutVerified(context.Context, io.Reader, domain.ObjectExpectation) (domain.ObjectRef, error) {
	return domain.ObjectRef{}, &domain.AppError{Code: domain.ErrStorageUnavailable, Message: "injected disk failure"}
}
func (brokenObjects) OpenVerified(context.Context, domain.ObjectRef) (io.ReadCloser, error) {
	return nil, errors.New("unexpected read")
}

type countingTx struct {
	store.TxStore
	calls int
}

func (s *countingTx) Transact(ctx context.Context, c domain.CommandContext, fn func(store.TxRepository) error) (domain.CommitResult, error) {
	s.calls++
	return s.TxStore.Transact(ctx, c, fn)
}
func TestObjectFailureHasZeroReferencesOrCommit(t *testing.T) {
	_, db := fixture(t)
	tx := &countingTx{TxStore: db}
	s := NewService(tx, brokenObjects{})
	req := request()
	req.Attachments = []Attachment{{Reader: strings.NewReader("bytes")}}
	_, err := s.PublishManualTask(context.Background(), cmd("failure"), req)
	wantCode(t, err, domain.ErrStorageUnavailable)
	if tx.calls != 0 || taskCount(t, db) != 0 {
		t.Fatal("object failure reached transaction")
	}
	for _, c := range []domain.Consumer{domain.ConsumerExporter, domain.ConsumerSSE} {
		events, e := db.ReadAfter(context.Background(), c, 0, 100)
		require(t, e)
		if len(events) != 0 {
			t.Fatal(events)
		}
	}
}
func TestPublicationValidationAndGeneratedOriginal(t *testing.T) {
	s, db := fixture(t)
	ctx := context.Background()
	for _, change := range []func(*PublishManualTaskRequest){func(r *PublishManualTaskRequest) { r.Document.Task.Title = "" }, func(r *PublishManualTaskRequest) { r.Document.Task.ProjectID = "" }, func(r *PublishManualTaskRequest) { r.Document.Goal = "" }, func(r *PublishManualTaskRequest) { r.Document.AcceptanceCriteria = nil }, func(r *PublishManualTaskRequest) { r.Document.Task.FileScope = []string{"../escape"} }, func(r *PublishManualTaskRequest) { r.Document.Task.Inputs = []domain.FixedRef{{}} }, func(r *PublishManualTaskRequest) { r.Document.Task.ProjectID = "missing" }} {
		req := request()
		change(&req)
		_, err := s.PublishManualTask(ctx, cmd("invalid"), req)
		if err == nil {
			t.Fatal("accepted invalid task")
		}
	}
	if taskCount(t, db) != 0 {
		t.Fatal("invalid publication committed")
	}
	req := request()
	req.RawMarkdown = ""
	_, err := s.PutProjectBinding(ctx, cmd("generated-binding"), PutProjectBindingRequest{ProjectID: "P-inbox", LocalWorkdir: t.TempDir()})
	require(t, err)
	req.Document.Task.FileScope = []string{"src/**"}
	res, err := s.PublishManualTask(ctx, cmd("generated"), req)
	require(t, err)
	rev, err := s.ReadRevision(ctx, res.RevisionIDs[0])
	require(t, err)
	for _, s := range []string{req.Document.Goal, "src/**", "REV-SEED-PROJECT-INBOX-1", "原字节一致"} {
		if !strings.Contains(rev.RawMarkdown, s) {
			t.Fatal("missing specification", s)
		}
	}
}

type corruptReads struct{ store.TxStore }
type corruptRepository struct{ store.ReadRepository }

func (r corruptRepository) Revision(id domain.RevisionID) (domain.Revision, error) {
	v, e := r.ReadRepository.Revision(id)
	v.RawMarkdown += "corrupt"
	return v, e
}
func (s corruptReads) View(ctx context.Context, fn func(store.ReadRepository) error) error {
	return s.TxStore.View(ctx, func(r store.ReadRepository) error { return fn(corruptRepository{r}) })
}
func TestReadRechecksRawHash(t *testing.T) {
	s, db := fixture(t)
	ctx := context.Background()
	res, err := s.PublishManualTask(ctx, cmd("read-hash"), request())
	require(t, err)
	rev, err := s.ReadRevision(ctx, res.RevisionIDs[0])
	require(t, err)
	broken := NewService(corruptReads{db}, s.objects)
	_, err = broken.ReadRevision(ctx, rev.ID)
	wantCode(t, err, domain.ErrIntegrityError)
	_, _, err = broken.ReadTask(ctx, domain.TaskID(rev.DocID))
	wantCode(t, err, domain.ErrIntegrityError)
}
func TestRealObjectHashFailureBeforeTransaction(t *testing.T) {
	s, db := fixture(t)
	tx := &countingTx{TxStore: db}
	s.transactions = tx
	req := request()
	req.Attachments = []Attachment{{Reader: strings.NewReader("actual"), Expectation: domain.ObjectExpectation{SHA256: hash("expected")}}}
	_, err := s.PublishManualTask(context.Background(), cmd("bad-hash"), req)
	wantCode(t, err, domain.ErrIntegrityError)
	if tx.calls != 0 || taskCount(t, db) != 0 {
		t.Fatal("unverified object referenced")
	}
}
