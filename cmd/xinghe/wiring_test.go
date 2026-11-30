package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/brianuuuu/xinghe/internal/docflow"
	"github.com/brianuuuu/xinghe/internal/runtime"
	"github.com/brianuuuu/xinghe/internal/store"
)

var _ runtime.CandidateSubmitter = (*docflow.Service)(nil)

func wiringMust(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

// Infer DTO types from the public component signatures. The composition root
// deliberately has no direct domain import, including in this integration test.
func wiringDecode[T any](t *testing.T, v any) T {
	t.Helper()
	raw, e := json.Marshal(v)
	wiringMust(t, e)
	var out T
	wiringMust(t, json.Unmarshal(raw, &out))
	return out
}
func wiringCall[A, R any](t *testing.T, f func(context.Context, A) (R, error), a any) R {
	t.Helper()
	r, e := f(context.Background(), wiringDecode[A](t, a))
	wiringMust(t, e)
	return r
}
func wiringCommand[A, B, R any](t *testing.T, f func(context.Context, A, B) (R, error), key string, b any) R {
	t.Helper()
	a := map[string]any{"PrincipalID": "admin", "IdempotencyKey": key, "RequestSHA256": fmt.Sprintf("%x", sha256.Sum256([]byte(key)))}
	r, e := f(context.Background(), wiringDecode[A](t, a), wiringDecode[B](t, b))
	wiringMust(t, e)
	return r
}
func wiringTx[C, R any](t *testing.T, f func(context.Context, C, func(store.TxRepository) error) (R, error), fn func(store.TxRepository) error) {
	t.Helper()
	var c C
	_, e := f(context.Background(), c, fn)
	wiringMust(t, e)
}
func wiringApply[T any](f func(T) error, v any) error {
	raw, e := json.Marshal(v)
	if e != nil {
		return e
	}
	var arg T
	if e = json.Unmarshal(raw, &arg); e != nil {
		return e
	}
	return f(arg)
}
func wiringCollect[S, O, R any](t *testing.T, f func(context.Context, S, runtime.RunDraftPaths, O, string, string, store.ObjectStore, store.TxStore, runtime.CandidateSubmitter) (R, error), spec any, p runtime.RunDraftPaths, root, base string, o store.ObjectStore, db store.TxStore, s runtime.CandidateSubmitter) R {
	t.Helper()
	r, e := f(context.Background(), wiringDecode[S](t, spec), p, wiringDecode[O](t, map[string]any{"ExitCode": 0, "Stop": map[string]any{"ConfirmedStopped": true}}), root, base, o, db, s)
	wiringMust(t, e)
	return r
}
func TestWorkdirCandidateWiring(t *testing.T) {
	ctx := context.Background()
	data, e := os.MkdirTemp("", "xinghe-wiring-")
	wiringMust(t, e)
	t.Log("retained database:", data)
	b, e := store.Bootstrap(ctx, store.BootstrapOptions{DataDir: data})
	wiringMust(t, e)
	t.Cleanup(func() { wiringMust(t, b.Close()) })
	objects, e := store.NewObjectStore(data)
	wiringMust(t, e)
	s := docflow.NewService(b.DB, objects)
	root := t.TempDir()
	wiringMust(t, os.WriteFile(filepath.Join(root, "code.txt"), []byte("before\n"), 0600))
	wiringCommand(t, s.PutProjectBinding, "binding", map[string]any{"ProjectID": "P-inbox", "LocalWorkdir": root})
	wiringCommand(t, s.CreateMember, "member", map[string]any{"Name": "worker", "Harness": "codex", "Model": "fixed", "Enabled": true})
	members := wiringCall(t, s.ListMembers, map[string]any{"Limit": 100})
	roles := wiringCall(t, s.List, map[string]any{"Kind": "roles", "Limit": 100})
	appointment := wiringCommand(t, s.CreateAppointment, "appointment", map[string]any{"MemberID": members.Members[0].ID, "RoleRevisionID": roles.Roles[0].CurrentRevisionID})
	wiringCommand(t, s.PublishManualTask, "task", map[string]any{"Assign": true, "Assignment": map[string]any{"MemberID": members.Members[0].ID, "AppointmentRevisionID": appointment.RevisionIDs[0]}, "Document": map[string]any{"Task": map[string]any{"ProjectID": "P-inbox", "Kind": "execution", "Title": "wiring", "FileScope": []string{"code.txt"}}, "Goal": "end to end", "AcceptanceCriteria": []string{"verified"}}})
	runs := wiringCall(t, s.List, map[string]any{"Kind": "runs", "Limit": 100})
	run := runs.Runs[0]
	policy, e := runtime.FreezeFilterPolicy(ctx, root, data, 1, nil, runtime.SnapshotBudget{}, objects)
	wiringMust(t, e)
	w0, e := runtime.CaptureSnapshot(ctx, root, policy, objects)
	wiringMust(t, e)
	run.FilterPolicy = policy
	run.BaseSnapshotHash = w0.ManifestHash
	run.State = "running"
	wiringTx(t, b.DB.Transact, func(r store.TxRepository) error {
		if e := wiringApply(r.ApplyRuntime, map[string]any{"Kind": "run", "Run": run}); e != nil {
			return e
		}
		_, e := (runtime.WorkdirLockManager{}).AcquireWorkdirLock(ctx, r, root, data, run.ID, run.LeaseEpoch, run.ServiceGeneration)
		return e
	})
	draft, e := runtime.InitRunDraftDir(data, run.ID)
	wiringMust(t, e)
	wiringMust(t, os.WriteFile(filepath.Join(root, "code.txt"), []byte("after\n"), 0600))
	result := map[string]any{"schema_version": 1, "run_id": run.ID, "task_id": run.TaskID, "member_id": run.MemberID, "task_revision_id": run.TaskRevisionID, "spec_revision": run.SpecRevision, "appointment_revision_id": run.AppointmentRevisionID, "lease_epoch": run.LeaseEpoch, "service_generation": run.ServiceGeneration, "binding_version": 1, "outcome": "completed", "input_refs": []any{}, "report": map[string]any{"path": "report.md", "sha256": "5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03", "size": 6, "media_type": "text/markdown"}, "artifacts": []any{}, "summary": "完成", "checks": []any{}, "block_reason": nil, "block_evidence_refs": []any{}}
	raw, e := json.Marshal(result)
	wiringMust(t, e)
	wiringMust(t, os.WriteFile(filepath.Join(draft.OutDir, "result.json"), raw, 0600))
	wiringMust(t, os.WriteFile(filepath.Join(draft.OutDir, "report.md"), []byte("hello\n"), 0600))
	spec := map[string]any{"RunID": run.ID, "Purpose": run.Purpose, "DraftDir": draft.RootDir, "Workdir": root, "FileScope": []string{"code.txt"}, "FilterPolicy": policy, "Fence": map[string]any{"RunID": run.ID, "TaskID": run.TaskID, "MemberID": run.MemberID, "TaskRevisionID": run.TaskRevisionID, "SpecRevision": run.SpecRevision, "AppointmentRevisionID": run.AppointmentRevisionID, "LeaseEpoch": run.LeaseEpoch, "ServiceGeneration": run.ServiceGeneration, "BindingVersion": 1}}
	committed := wiringCollect(t, runtime.CollectFinalResult, spec, draft, root, w0.ManifestHash, objects, b.DB, s)
	if committed.SubmissionID == "" {
		t.Fatal("no submission")
	}
	wiringMust(t, b.DB.View(ctx, func(r store.ReadRepository) error {
		sub, e := r.Submission(committed.SubmissionID)
		if e != nil {
			return e
		}
		if sub.BaseSnapshotHash != w0.ManifestHash || sub.ResultSnapshotHash == "" || sub.ResultSnapshotHash == w0.ManifestHash || sub.PatchObjectHash == "" {
			t.Fatal("incomplete W0/W1", sub)
		}
		task, e := r.Task(run.TaskID)
		if e != nil {
			return e
		}
		if task.ActiveSubmissionID != sub.ID || task.BusinessState != "submitted" || task.SpecRevision != run.SpecRevision {
			t.Fatal(task)
		}
		return nil
	}))
}
