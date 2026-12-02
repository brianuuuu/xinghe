package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func reviewSnapshot(t *testing.T, objects store.ObjectStore, dataDir, workdir string) (domain.Submission, SnapshotManifest) {
	t.Helper()
	writeSnapshotFile(t, workdir, "readme.txt", "frozen\n")
	writeSnapshotFile(t, workdir, "src/data.bin", "\x00\xff\x80\x01")
	schedulerMust(t, os.Mkdir(filepath.Join(workdir, "empty"), 0700))
	policy, err := FreezeFilterPolicy(t.Context(), workdir, dataDir, 1, nil, SnapshotBudget{}, objects)
	schedulerMust(t, err)
	w1, err := CaptureSnapshot(t.Context(), workdir, policy, objects)
	schedulerMust(t, err)
	patch, err := objects.PutVerified(t.Context(), strings.NewReader("+frozen\n"), domain.ObjectExpectation{})
	schedulerMust(t, err)
	return domain.Submission{ID: "SUB-AUTHOR", FilterPolicy: policy, BaseSnapshotHash: w1.ManifestHash, ResultSnapshotHash: w1.ManifestHash, PatchObjectHash: patch.SHA256}, w1.Manifest
}

func TestReviewCopyIsolation(t *testing.T) {
	dataDir, workdir := t.TempDir(), t.TempDir()
	objects, err := store.NewObjectStore(dataDir)
	schedulerMust(t, err)
	target, manifest := reviewSnapshot(t, objects, dataDir, workdir)
	draft, err := InitRunDraftDir(dataDir, "RUN-REVIEW")
	schedulerMust(t, err)
	copies, err := MaterializeReviewCopies(t.Context(), objects, target, draft)
	schedulerMust(t, err)
	// Allow TempDir to remove the read-only tree on both Windows and Unix.
	t.Cleanup(func() {
		_ = filepath.WalkDir(copies.ReviewCopyDir, func(full string, entry os.DirEntry, err error) error {
			if err == nil {
				_ = os.Chmod(full, 0700)
			}
			return nil
		})
		_ = os.Chmod(copies.DiffPatchPath, 0600)
		_ = os.Chmod(copies.ManifestPath, 0600)
	})
	if copies.FileCount != 2 || copies.SnapshotHash != target.ResultSnapshotHash {
		t.Fatal(copies)
	}
	for _, entry := range manifest.Entries {
		for _, root := range []string{copies.ReviewCopyDir, copies.TestCopyDir} {
			full := filepath.Join(root, filepath.FromSlash(entry.Path))
			info, err := os.Stat(full)
			schedulerMust(t, err)
			if (info.Mode().Perm()&0222 == 0) != (root == copies.ReviewCopyDir) {
				t.Fatal("wrong copy access mode", full, info.Mode())
			}
			if !info.IsDir() {
				raw, err := os.ReadFile(full)
				schedulerMust(t, err)
				if hashBytes(raw) != entry.SHA256 || int64(len(raw)) != entry.Size || copies.EntryHashes[entry.Path] != entry.SHA256 {
					t.Fatal("wrong copy bytes", full)
				}
			}
		}
	}
	patch, err := os.ReadFile(copies.DiffPatchPath)
	schedulerMust(t, err)
	info, err := os.Stat(copies.DiffPatchPath)
	schedulerMust(t, err)
	if hashBytes(patch) != target.PatchObjectHash || info.Mode().Perm()&0222 != 0 {
		t.Fatal("wrong frozen diff")
	}
	changed := make(chan error, 1)
	go func() {
		changed <- errors.Join(
			os.WriteFile(filepath.Join(workdir, "readme.txt"), []byte("external edit"), 0600),
			os.Remove(filepath.Join(workdir, "src", "data.bin")),
			os.WriteFile(filepath.Join(copies.TestCopyDir, "readme.txt"), []byte("test edit"), 0600),
			os.WriteFile(filepath.Join(copies.TestCopyDir, "build.tmp"), []byte("test output"), 0600),
		)
	}()
	schedulerMust(t, VerifyReviewCopyUnmodified(t.Context(), copies))
	schedulerMust(t, <-changed)
	schedulerMust(t, VerifyReviewCopyUnmodified(t.Context(), copies))
	original, err := os.ReadFile(filepath.Join(workdir, "readme.txt"))
	schedulerMust(t, err)
	if string(original) != "external edit" {
		t.Fatal("engine changed original file", string(original))
	}
	for _, name := range []string{"src/data.bin", "build.tmp"} {
		if _, err := os.Stat(filepath.Join(workdir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unexpected original file", name, err)
		}
	}
	file := filepath.Join(copies.ReviewCopyDir, "readme.txt")
	schedulerMust(t, os.Chmod(file, 0600))
	schedulerMust(t, os.WriteFile(file, []byte("tamper\n"), 0600))
	schedulerMust(t, os.Chmod(file, 0444))
	if VerifyReviewCopyUnmodified(t.Context(), copies) == nil {
		t.Fatal("review file tampering went undetected")
	}
}

func TestReviewCopyRejectsCorruptInputs(t *testing.T) {
	for _, fault := range []string{"missing", "corrupt", "size", "case", "traversal", "duplicate", "symlink", "occupied_root", "no_workdir"} {
		t.Run(fault, func(t *testing.T) {
			dataDir, workdir := t.TempDir(), t.TempDir()
			objects, err := store.NewObjectStore(dataDir)
			schedulerMust(t, err)
			target, manifest := reviewSnapshot(t, objects, dataDir, workdir)
			draft, err := InitRunDraftDir(dataDir, "RUN-REVIEW")
			schedulerMust(t, err)
			objPath := filepath.Join(dataDir, "objects", manifest.Entries[1].SHA256)
			switch fault {
			case "missing":
				schedulerMust(t, os.Remove(objPath))
			case "corrupt":
				schedulerMust(t, os.WriteFile(objPath, []byte("corrupt"), 0600))
			case "occupied_root":
				schedulerMust(t, os.Mkdir(filepath.Join(draft.RootDir, "review_copy"), 0700))
			case "no_workdir":
				copies, err := MaterializeReviewCopies(t.Context(), objects, domain.Submission{}, draft)
				schedulerMust(t, err)
				if copies.ReviewCopyDir != "" || copies.TestCopyDir != "" || copies.FileCount != 0 {
					t.Fatal(copies)
				}
				schedulerMust(t, VerifyReviewCopyUnmodified(t.Context(), copies))
				return
			default:
				entry := manifest.Entries[1]
				switch fault {
				case "size":
					manifest.Entries[1].Size++
				case "case":
					entry.Path = strings.ToUpper(entry.Path)
				case "traversal":
					entry.Path = "../escape"
				case "symlink":
					entry.Type = "symlink"
					entry.Path = "link"
				}
				if fault != "size" {
					manifest.Entries = append(manifest.Entries, entry)
				}
				raw, err := json.Marshal(manifest)
				schedulerMust(t, err)
				ref, err := objects.PutVerified(t.Context(), strings.NewReader(string(raw)), domain.ObjectExpectation{})
				schedulerMust(t, err)
				target.ResultSnapshotHash = ref.SHA256
			}
			if _, err = MaterializeReviewCopies(t.Context(), objects, target, draft); err == nil {
				t.Fatal("invalid review inputs were accepted")
			}
		})
	}
}

func runReviewHelper() {
	readJSON := func(path string, dst any) {
		raw, err := os.ReadFile(path)
		if err != nil {
			panic(err)
		}
		if err = json.Unmarshal(raw, dst); err != nil {
			panic(err)
		}
	}
	write := func(path string, raw []byte) {
		if err := os.WriteFile(path, raw, 0600); err != nil {
			panic(err)
		}
	}
	prompt, err := io.ReadAll(os.Stdin)
	if err != nil || !strings.Contains(string(prompt), "review_copies.json") {
		panic("missing review copy instructions")
	}
	var copies ReviewCopyPaths
	readJSON(filepath.Join("in", "review_copies.json"), &copies)
	if copies.ReviewCopyDir == copies.TestCopyDir || copies.FileCount != 2 || copies.DiffPatchPath == "" || copies.ManifestPath == "" {
		panic("missing independent copies")
	}
	var manifest SnapshotManifest
	readJSON(copies.ManifestPath, &manifest)
	if manifest.SchemaVersion != 1 || len(manifest.Entries) != 4 || manifest.RootIdentity.Path != "" {
		panic("incorrect frozen entry list")
	}
	write(filepath.Join(copies.TestCopyDir, "readme.txt"), []byte("test modification"))
	write(filepath.Join(copies.TestCopyDir, "build.tmp"), []byte("test output"))
	if os.Getenv("XINGHE_TEST_REVIEW_TAMPER") == "1" {
		file := filepath.Join(copies.ReviewCopyDir, "readme.txt")
		if err := os.Chmod(file, 0600); err != nil {
			panic(err)
		}
		write(file, []byte("modified frozen bytes"))
		if err := os.Chmod(file, 0444); err != nil {
			panic(err)
		}
	}
	var result map[string]any
	readJSON(filepath.Join("in", "protocol.json"), &result)
	report := []byte("hello\n")
	result["outcome"] = "completed"
	result["summary"] = "review complete"
	result["report"] = map[string]any{"path": "report.md", "sha256": hashBytes(report), "size": len(report), "media_type": "text/markdown"}
	for _, key := range []string{"artifacts", "checks", "block_evidence_refs"} {
		result[key] = []any{}
	}
	result["block_reason"] = nil
	raw, err := json.Marshal(result)
	if err != nil {
		panic(err)
	}
	write(filepath.Join("out", "report.md"), report)
	write(filepath.Join("out", "result.json"), raw)
}

func TestReviewExecutorUsesOnlyFrozenCopies(t *testing.T) {
	for _, fault := range []string{"clean", "missing_object", "tampered_copy"} {
		t.Run(fault, func(t *testing.T) {
			b := collectorDB(t)
			ctx := testContext(t)
			t.Setenv("XINGHE_TEST_HELPER", "review_copies")
			objects, err := store.NewObjectStore(b.DB.DataDir())
			schedulerMust(t, err)
			workdir, err := store.ResolveProjectWorkdir(t.TempDir(), b.DB.DataDir())
			schedulerMust(t, err)
			target, _ := reviewSnapshot(t, objects, b.DB.DataDir(), workdir)
			_, err = objects.PutVerified(ctx, strings.NewReader("author"), domain.ObjectExpectation{})
			schedulerMust(t, err)
			run := seedExecutorReview(t, b, &target, workdir)
			writeSnapshotFile(t, workdir, "readme.txt", "external modification")
			if fault == "missing_object" {
				schedulerMust(t, os.Remove(filepath.Join(b.DB.DataDir(), "objects", hashBytes([]byte("frozen\n")))))
			}
			if fault == "tampered_copy" {
				t.Setenv("XINGHE_TEST_REVIEW_TAMPER", "1")
			}
			executor := NewRunExecutor(b.DB, objects, NewProcessManager(), b.DB.DataDir())
			defer executor.Close()
			executor.OnHelpBlock = func(context.Context, domain.RunEvent) error { return fmt.Errorf("unexpected help block") }
			executor.ContextBuilder = contextBuilderFunc(func(_ context.Context, input domain.ContextPackInput) (domain.ContextPack, error) {
				v := input.Run
				protocol, err := json.Marshal(map[string]any{"schema_version": 1, "task_id": v.TaskID, "run_id": v.ID, "task_revision_id": v.TaskRevisionID,
					"spec_revision": v.SpecRevision, "appointment_revision_id": v.AppointmentRevisionID, "member_id": v.MemberID,
					"lease_epoch": v.LeaseEpoch, "service_generation": v.ServiceGeneration, "target_submission_id": target.ID, "input_refs": []map[string]string{
						{"submission_id": string(target.ID)}, {"revision_id": string(target.ReportRevisionID)},
					}})
				return testContextPack(input, map[string]string{"instructions.md": "review", "protocol.json": string(protocol), "schema.json": "{}",
					"task.md": "review task", "appointment.md": "reviewer", "role.md": "role"}), err
			})
			var candidate domain.Candidate
			executor.Submitter = candidateFunc(func(ctx context.Context, c domain.Candidate) (domain.CommitResult, error) {
				candidate = c
				return b.DB.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
					return r.CheckFence(domain.Fence{RunID: run.ID, TaskID: run.TaskID, MemberID: run.MemberID, LeaseEpoch: run.LeaseEpoch,
						ServiceGeneration: run.ServiceGeneration, SpecRevision: run.SpecRevision, AppointmentRevisionID: run.AppointmentRevisionID})
				})
			})
			handle, err := executor.Launch(ctx, run)
			if fault == "missing_object" {
				var launchErr *LaunchError
				if handle.PID != 0 || !errors.As(err, &launchErr) || !launchErr.NotStarted || candidate.RunID != "" {
					t.Fatal("missing object permitted launch", handle, err)
				}
			} else {
				schedulerMust(t, err)
				executor.Close()
				if fault == "tampered_copy" {
					schedulerMust(t, b.DB.View(ctx, func(r store.ReadRepository) error {
						failed, err := r.Run(run.ID)
						if failed.State != domain.RunFailed || failed.LastErrorCode != domain.ErrInvalidSubmission || candidate.RunID != "" {
							t.Fatal("tampered review copy permitted delivery", failed, candidate)
						}
						return err
					}))
				} else if handle.PID == 0 || candidate.RunID != run.ID || candidate.TargetSubmissionID != target.ID ||
					candidate.Outcome != domain.SubmissionOutcomeCompleted || candidate.FilterPolicy.Mode != "none" ||
					candidate.BaseSnapshotHash != "" || candidate.ResultSnapshotHash != "" || candidate.PatchObjectHash != "" || candidate.BindingVersion != 0 {
					stderr, _ := os.ReadFile(filepath.Join(b.DB.DataDir(), "logs", string(run.ID), "stderr.log"))
					t.Fatalf("wrong review result: %v, stderr: %s", candidate, stderr)
				}
			}
			schedulerMust(t, b.DB.View(ctx, func(r store.ReadRepository) error {
				lock, err := r.WorkdirLock(workdir)
				if lock != nil {
					t.Fatal("review obtained a workdir lock", lock)
				}
				return err
			}))
			raw, err := os.ReadFile(filepath.Join(workdir, "readme.txt"))
			schedulerMust(t, err)
			if string(raw) != "external modification" {
				t.Fatal("executor touched original directory", string(raw))
			}
			if _, err := os.Stat(filepath.Join(workdir, "build.tmp")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("test output leaked to original directory", err)
			}
		})
	}
}

func seedExecutorReview(t *testing.T, b *store.BootstrapResult, target *domain.Submission, workdir string) domain.Run {
	t.Helper()
	exe, err := os.Executable()
	schedulerMust(t, err)
	var run domain.Run
	_, err = b.DB.Transact(t.Context(), domain.CommandContext{}, func(r store.TxRepository) error {
		now := time.Now().UTC()
		author, err := r.Run("RUN-001")
		if err != nil {
			return err
		}
		target.TaskID, target.TaskRevisionID, target.RunID, target.MemberID = author.TaskID, author.TaskRevisionID, author.ID, author.MemberID
		target.AppointmentRevisionID, target.SpecRevision, target.LeaseEpoch = author.AppointmentRevisionID, author.SpecRevision, author.LeaseEpoch
		target.ReportRevisionID, target.ChangeID, target.SubmittedBy, target.CreatedAt = "REV-REPORT", "c", "runtime", now
		target.Outcome = domain.SubmissionOutcomeCompleted
		report := domain.ReportDocument{TaskID: author.TaskID, RunID: author.ID, Outcome: target.Outcome}
		if err = r.AppendRevision(domain.Revision{ID: target.ReportRevisionID, DocType: domain.DocTypeReport, DocID: string(target.ID), RevNum: 1,
			SpecRevision: 1, Structured: domain.RevisionContent{Report: &report}, RawMarkdown: "author", ContentSHA256: hashBytes([]byte("author")), ChangeID: "c", CreatedAt: now}); err != nil {
			return err
		}
		if err = r.AppendSubmission(*target); err != nil {
			return err
		}
		author.State = domain.RunExited
		if err = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &author}); err != nil {
			return err
		}
		binding := domain.ProjectBinding{ProjectID: "P-inbox", LocalWorkdir: workdir, CanonicalWorkdir: workdir, Version: 1, UpdatedAt: now}
		if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateProjectBinding, ProjectBinding: &binding}); err != nil {
			return err
		}
		member := domain.Member{ID: "M-REVIEW", Name: "reviewer", Enabled: true, Harness: domain.HarnessCodex, Model: "fixed",
			CLIConfig: domain.CLIConfig{Executable: exe}, Version: 1}
		if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMember, Member: &member}); err != nil {
			return err
		}
		previous, err := r.Revision(author.AppointmentRevisionID)
		if err != nil {
			return err
		}
		appointment := *previous.Structured.Appointment
		appointment.ID, appointment.MemberID, appointment.CurrentRevisionID = "APP-REVIEW", member.ID, "REV-APP-REVIEW"
		if err = r.AppendRevision(domain.Revision{ID: appointment.CurrentRevisionID, DocType: domain.DocTypeAppointment, DocID: string(appointment.ID), RevNum: 1,
			SpecRevision: 1, Structured: domain.RevisionContent{Appointment: &appointment}, RawMarkdown: "reviewer", ContentSHA256: hashBytes([]byte("reviewer")), ChangeID: "c", CreatedAt: now}); err != nil {
			return err
		}
		if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAppointment, Appointment: &appointment}); err != nil {
			return err
		}
		task := domain.Task{ID: "T-REVIEW", ProjectID: binding.ProjectID, ParentTaskID: author.TaskID, Title: "review",
			Kind: domain.TaskKindReview, BusinessState: domain.BusinessPublished, CurrentRevisionID: "REV-T-REVIEW", CurrentRevision: 1,
			SpecRevision: 1, OwnerMemberID: member.ID, AppointmentRevisionID: appointment.CurrentRevisionID,
			TargetSubmissionID: target.ID, Inputs: []domain.FixedRef{{SubmissionID: target.ID}, {RevisionID: target.ReportRevisionID}}, CreatedAt: now, UpdatedAt: now}
		if err = r.AppendRevision(domain.Revision{ID: task.CurrentRevisionID, DocType: domain.DocTypeReviewTask, DocID: string(task.ID), RevNum: 1, SpecRevision: 1,
			Structured: domain.RevisionContent{Task: &domain.TaskDocument{Task: task}}, RawMarkdown: "review", ContentSHA256: hashBytes([]byte("review")), ChangeID: "c", CreatedAt: now}); err != nil {
			return err
		}
		if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &task}); err != nil {
			return err
		}
		run = domain.Run{ID: "RUN-REVIEW", TaskID: task.ID, MemberID: member.ID, Purpose: domain.RunPurposeReview, State: domain.RunQueued,
			AuthorizationChangeID: "c", AuthorizationKey: "c/review", TaskRevisionID: task.CurrentRevisionID, SpecRevision: 1, AppointmentRevisionID: appointment.CurrentRevisionID,
			ContextRefs: task.Inputs, LeaseEpoch: 1, ServiceGeneration: b.ServiceGeneration, CreatedAt: now}
		if err = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); err != nil {
			return err
		}
		run.State = domain.RunStarting
		if err = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run, ExpectedRunState: domain.RunQueued}); err != nil {
			return err
		}
		expires := now.Add(time.Hour)
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateLease, Lease: &domain.Lease{TaskID: run.TaskID, RunID: run.ID, MemberID: run.MemberID,
			Epoch: run.LeaseEpoch, ServiceGeneration: run.ServiceGeneration, ExpiresAt: &expires}})
	})
	schedulerMust(t, err)
	return run
}
