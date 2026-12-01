package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

// Runtime tests use a builder double. The composition test exercises the real
// star policy without importing it across the production dependency boundary.
type contextBuilderFunc func(context.Context, domain.ContextPackInput) (domain.ContextPack, error)

func (f contextBuilderFunc) BuildContextPack(ctx context.Context, input domain.ContextPackInput) (domain.ContextPack, error) {
	return f(ctx, input)
}

func testContextPack(input domain.ContextPackInput, bodies map[string]string) domain.ContextPack {
	file := func(path string, raw []byte) domain.ContextPackFile {
		return domain.ContextPackFile{ContextPackFileInfo: domain.ContextPackFileInfo{Path: path, SHA256: hashBytes(raw), Size: len(raw)}, Body: raw}
	}
	pack := domain.ContextPack{Manifest: domain.ContextPackManifest{PolicyVersion: 1, TokenBudget: 65536, ExcludedForeignMessages: input.ExcludedForeignMessages}}
	for path, body := range bodies {
		pack.Files = append(pack.Files, file(path, []byte(body)))
	}
	slices.SortFunc(pack.Files, func(a, b domain.ContextPackFile) int { return strings.Compare(a.Path, b.Path) })
	size := 0
	for _, f := range pack.Files {
		size += f.Size
		pack.Manifest.Files = append(pack.Manifest.Files, f.ContextPackFileInfo)
	}
	for {
		raw, _ := json.Marshal(pack.Manifest)
		if pack.Manifest.TokenEstimate == size+len(raw) {
			f := file("context_manifest.json", raw)
			pack.ContextManifestHash = f.SHA256
			i, _ := slices.BinarySearchFunc(pack.Files, f.Path, func(file domain.ContextPackFile, path string) int { return strings.Compare(file.Path, path) })
			pack.Files = slices.Insert(pack.Files, i, f)
			return pack
		}
		pack.Manifest.TokenEstimate = size + len(raw)
	}
}

type contextAuditTx struct {
	store.TxStore
	audits []domain.RuntimeAudit
}

type contextAuditRepo struct {
	store.TxRepository
	audits *[]domain.RuntimeAudit
}

func (r contextAuditRepo) ApplyRuntime(m domain.RuntimeMutation) error {
	if m.RuntimeAudit != nil {
		*r.audits = append(*r.audits, *m.RuntimeAudit)
	}
	return r.TxRepository.ApplyRuntime(m)
}

func (tx *contextAuditTx) Transact(ctx context.Context, cmd domain.CommandContext, apply func(store.TxRepository) error) (domain.CommitResult, error) {
	return tx.TxStore.Transact(ctx, cmd, func(r store.TxRepository) error { return apply(contextAuditRepo{r, &tx.audits}) })
}

func TestMaterializeContextPackLoadsOnlyFixedRunInputs(t *testing.T) {
	b := collectorDB(t)
	ctx := testContext(t)
	objects, err := store.NewObjectStore(b.DB.DataDir())
	schedulerMust(t, err)
	object, err := objects.PutVerified(ctx, strings.NewReader("immutable object"), domain.ObjectExpectation{})
	schedulerMust(t, err)
	t.Setenv("XINGHE_ADMIN_TOKEN", "opaque-environment-secret")
	var run domain.Run
	_, err = b.DB.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		run, err = r.Run("RUN-001")
		if err != nil {
			return err
		}
		run.State = domain.RunQueued
		run.ContextRefs = []domain.FixedRef{{RevisionID: "REV-D1"}, {ObjectHash: object.SHA256}}
		if err := r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); err != nil {
			return err
		}
		run.State = domain.RunStarting
		if err := r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run, ExpectedRunState: domain.RunQueued}); err != nil {
			return err
		}
		m := domain.Member{ID: "M-002", Name: "other", Harness: domain.HarnessCodex, Model: "fixed", Enabled: true, Version: 1}
		if err := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMember, Member: &m}); err != nil {
			return err
		}
		now := time.Now().UTC()
		for _, id := range []string{"D1", "D2"} {
			doc := domain.ProjectDoc{ID: id, ProjectID: "P-inbox", Name: id, CurrentRevisionID: domain.RevisionID("REV-" + id), CurrentRevision: 1}
			raw := "document " + id
			if err := r.AppendRevision(domain.Revision{ID: doc.CurrentRevisionID, DocType: domain.DocTypeProjectDoc, DocID: id, RevNum: 1, SpecRevision: 1, Structured: domain.RevisionContent{ProjectDoc: &doc}, RawMarkdown: raw, ContentSHA256: hashBytes([]byte(raw)), ChangeID: "c", CreatedAt: now}); err != nil {
				return err
			}
		}
		for _, m := range []domain.Message{
			{ID: "msg-m1", TaskID: run.TaskID, SenderType: domain.SenderTypeAdmin, SenderID: "admin", TargetType: domain.TargetTypeMember, TargetID: "M-001", Directive: domain.DirectiveSupplement, Body: "visible M1 history", CreatedAt: now},
			{ID: "msg-m2", TaskID: run.TaskID, SenderType: domain.SenderTypeAdmin, SenderID: "admin", TargetType: domain.TargetTypeMember, TargetID: "M-002", Directive: domain.DirectiveSupplement, Body: "private M2 history", CreatedAt: now},
		} {
			if err := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMessage, Message: &m}); err != nil {
				return err
			}
		}
		return nil
	})
	schedulerMust(t, err)
	paths, err := InitRunDraftDir(b.DB.DataDir(), run.ID)
	schedulerMust(t, err)
	spec := domain.RunSpec{RunID: run.ID, Purpose: run.Purpose, ContextRefs: run.ContextRefs, DraftDir: paths.RootDir, Fence: domain.Fence{RunID: run.ID, TaskID: run.TaskID, MemberID: run.MemberID, TaskRevisionID: run.TaskRevisionID, AppointmentRevisionID: run.AppointmentRevisionID, SpecRevision: run.SpecRevision, LeaseEpoch: run.LeaseEpoch, ServiceGeneration: run.ServiceGeneration}}
	tx := &contextAuditTx{TxStore: b.DB}
	builder := contextBuilderFunc(func(_ context.Context, input domain.ContextPackInput) (domain.ContextPack, error) {
		if input.TaskRevision.ID != run.TaskRevisionID || input.AppointmentRevision.ID != run.AppointmentRevisionID || input.RoleRevision.ID != input.AppointmentRevision.Structured.Appointment.RoleRevisionID || len(input.ProjectDocs) != 1 || input.ProjectDocs[0].ID != "REV-D1" || len(input.Messages) != 1 || input.Messages[0].ID != "msg-m1" || input.ExcludedForeignMessages != 1 || len(input.Objects) != 1 || input.Objects[0].SHA256 != object.SHA256 || input.Objects[0].Size != object.Size || !slices.Contains(input.ForbiddenValues, "opaque-environment-secret") {
			t.Fatal("runtime builder received incorrect context")
		}
		return testContextPack(input, map[string]string{
			"task.md": input.TaskRevision.RawMarkdown, "appointment.md": input.AppointmentRevision.RawMarkdown, "role.md": input.RoleRevision.RawMarkdown,
			"project-doc.md": input.ProjectDocs[0].RawMarkdown, "message.md": input.Messages[0].Body,
			"instructions.md": "fixture", "protocol.json": "{}", "schema.json": "{}",
		}), nil
	})
	pack, err := MaterializeContextPack(ctx, tx, objects, builder, spec, paths, domain.ContextPackBudget{})
	schedulerMust(t, err)
	if len(tx.audits) != 1 || tx.audits[0].Action != "context_pack_materialized" || tx.audits[0].Details.ContextManifestHash != pack.ContextManifestHash || tx.audits[0].Details.ExcludedForeignMessages != 1 {
		t.Fatal(tx.audits)
	}
	for _, f := range pack.Files {
		path := filepath.Join(paths.InDir, f.Path)
		st, err := os.Stat(path)
		schedulerMust(t, err)
		body, err := os.ReadFile(path)
		schedulerMust(t, err)
		if st.Mode().Perm()&0222 != 0 || !bytes.Equal(body, f.Body) || strings.Contains(string(body), "private M2 history") || strings.Contains(string(body), "document D2") || strings.Contains(string(body), "opaque-environment-secret") {
			t.Fatal("invalid isolated file", f.Path)
		}
	}
	var manifest bytes.Buffer
	_, err = readContextObject(ctx, objects, domain.ObjectRef{SHA256: pack.ContextManifestHash}, &manifest)
	schedulerMust(t, err)
	if hashBytes(manifest.Bytes()) != pack.ContextManifestHash {
		t.Fatal("manifest object mismatch")
	}
	again, err := MaterializeContextPack(ctx, tx, objects, builder, spec, paths, domain.ContextPackBudget{})
	schedulerMust(t, err)
	if again.ContextManifestHash != pack.ContextManifestHash {
		t.Fatal("identical retry changed manifest address")
	}
	schedulerMust(t, os.WriteFile(filepath.Join(paths.InDir, "stale.md"), []byte("unexpected"), 0600))
	if _, err := MaterializeContextPack(ctx, tx, objects, builder, spec, paths, domain.ContextPackBudget{}); err == nil {
		t.Fatal("stale input file was accepted")
	}
}

func TestContextPackReadsFrozenReviewManifest(t *testing.T) {
	ctx := testContext(t)
	objects, err := store.NewObjectStore(t.TempDir())
	schedulerMust(t, err)
	policy := hashBytes([]byte("frozen policy"))
	manifest := SnapshotManifest{SchemaVersion: 1, PolicyHash: policy, RootIdentity: domain.RootIdentity{Path: "private-workdir"}, Entries: []SnapshotEntry{{Path: "a.txt", Type: "file"}}}
	raw, err := json.Marshal(manifest)
	schedulerMust(t, err)
	ref, err := objects.PutVerified(ctx, bytes.NewReader(raw), domain.ObjectExpectation{})
	schedulerMust(t, err)
	input := domain.ContextPackInput{
		TaskRevision: domain.Revision{Structured: domain.RevisionContent{Task: &domain.TaskDocument{Task: domain.Task{TargetSubmissionID: "SUB-W1"}}}},
		Submissions:  []domain.ContextPackSubmission{{Submission: domain.Submission{ID: "SUB-W1", BaseSnapshotHash: ref.SHA256, ResultSnapshotHash: ref.SHA256, FilterPolicy: domain.FilterPolicy{PolicyHash: policy}}}},
	}
	schedulerMust(t, verifyContextObjects(ctx, objects, &input, nil))
	frozen := input.ReviewTarget.FrozenManifest
	if input.ReviewTarget.SubmissionID != "SUB-W1" || frozen == nil || frozen.SHA256 != ref.SHA256 || frozen.EntryCount != 1 || frozen.Size != ref.Size {
		t.Fatal(input.ReviewTarget)
	}
}

func fixtureInquiryPack(_ context.Context, input domain.ContextPackInput) (domain.ContextPack, error) {
	run := input.Run
	protocol, _ := json.Marshal(map[string]any{"schema_version": 1, "run_id": run.ID, "task_id": run.TaskID, "member_id": run.MemberID, "lease_epoch": run.LeaseEpoch, "service_generation": run.ServiceGeneration, "question_file": "question.md"})
	return testContextPack(input, map[string]string{
		"instructions.md": "Answer with report or help_block", "protocol.json": string(protocol), "question.md": input.Messages[0].Body,
		"task.md": input.TaskRevision.RawMarkdown, "appointment.md": input.AppointmentRevision.RawMarkdown, "role.md": input.RoleRevision.RawMarkdown, "schema.json": "{}",
	}), nil
}
