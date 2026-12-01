package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func runInquiryHelper() {
	if !slices.Contains(os.Args, "read-only") {
		panic("CLI did not receive read-only mode")
	}
	prompt, err := io.ReadAll(os.Stdin)
	if err != nil || !strings.Contains(string(prompt), "instructions.md") || !strings.Contains(string(prompt), "context_manifest.json") {
		panic("missing inquiry prompt")
	}
	raw, err := os.ReadFile(filepath.Join("in", "protocol.json"))
	if err != nil {
		panic(err)
	}
	var protocol map[string]any
	if err := json.Unmarshal(raw, &protocol); err != nil || protocol["question_file"] != "question.md" || protocol["question"] != nil || protocol["output"] != nil || protocol["report"] != nil {
		panic(fmt.Sprint("wrong protocol ", string(raw)))
	}
	question, err := os.ReadFile(filepath.Join("in", "question.md"))
	if err != nil || !strings.Contains(string(question), "Report the status") {
		panic("missing isolated question")
	}
	event := map[string]any{"seq": 1, "kind": "report", "target": map[string]string{"type": "admin", "id": "admin"}, "body": "progress @admin", "occurred_at": "2026-11-29T03:00:00Z", "refs": []any{}}
	for _, key := range []string{"schema_version", "run_id", "task_id", "member_id", "lease_epoch", "service_generation"} {
		event[key] = protocol[key]
	}
	raw, err = json.Marshal(event)
	if err != nil {
		panic(err)
	}
	tmp := filepath.Join("events", "000001.pending")
	if err := os.WriteFile(tmp, raw, 0600); err != nil {
		panic(err)
	}
	if err := os.Rename(tmp, filepath.Join("events", "000001.json")); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join("out", "result.json"), []byte("must not be collected"), 0600); err != nil {
		panic(err)
	}
}

func TestInquiryExecutorCollectsEventsAndReleasesLease(t *testing.T) {
	b := collectorDB(t)
	ctx := testContext(t)
	t.Setenv("XINGHE_TEST_HELPER", "inquire_events")
	exe, err := os.Executable()
	schedulerMust(t, err)
	workdir, err := store.ResolveProjectWorkdir(t.TempDir(), b.DB.DataDir())
	schedulerMust(t, err)
	_, err = b.DB.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		a, err := r.Authority(domain.AuthorityQuery{MemberID: "M-001"})
		if err != nil {
			return err
		}
		a.Member.CLIConfig.Executable = exe
		if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMember, Member: a.Member}); err != nil {
			return err
		}
		run, err := r.Run("RUN-001")
		if err != nil {
			return err
		}
		run.State = domain.RunExited
		if err = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); err != nil {
			return err
		}
		now := time.Now().UTC()
		binding := domain.ProjectBinding{ProjectID: "P-inbox", LocalWorkdir: workdir, CanonicalWorkdir: workdir, Version: 1, UpdatedAt: now}
		if err = r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateProjectBinding, ProjectBinding: &binding}); err != nil {
			return err
		}
		run.Purpose, run.State = domain.RunPurposeInquire, domain.RunQueued
		run.ContextRefs = []domain.FixedRef{{RevisionID: run.TaskRevisionID}, {RevisionID: run.AppointmentRevisionID}}
		if err = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); err != nil {
			return err
		}
		msg := domain.Message{ID: "inquire", TaskID: run.TaskID, SenderType: domain.SenderTypeAdmin, SenderID: "admin", TargetType: domain.TargetTypeMember, TargetID: string(run.MemberID), Directive: domain.DirectiveInquireWake, Body: "Report the status", ChangeID: run.AuthorizationChangeID, RunID: run.ID, CreatedAt: now}
		return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMessage, Message: &msg})
	})
	schedulerMust(t, err)
	objects, err := store.NewObjectStore(b.DB.DataDir())
	schedulerMust(t, err)
	executor := NewRunExecutor(b.DB, objects, NewProcessManager(), b.DB.DataDir())
	executor.ContextBuilder = contextBuilderFunc(fixtureInquiryPack)
	defer executor.Close()
	executor.OnHelpBlock = func(context.Context, domain.RunEvent) error { return fmt.Errorf("unexpected help block") }
	submissions := 0
	executor.Submitter = candidateFunc(func(context.Context, domain.Candidate) (domain.CommitResult, error) {
		submissions++
		return domain.CommitResult{}, fmt.Errorf("unexpected candidate")
	})
	launches := 0
	outbox := &failAck{OutboxStore: b.DB, fail: true}
	scheduler := NewWakeupScheduler(b.DB, outbox, launchFunc(func(ctx context.Context, run domain.Run) (domain.ProcessHandle, error) {
		launches++
		return executor.Launch(ctx, run)
	}), b.ServiceGeneration)
	if n, err := scheduler.StepOnce(ctx); n != 1 || err == nil {
		t.Fatal("ack should fail after one launch", n, err)
	}
	if n, err := scheduler.StepOnce(ctx); n != 0 || err != nil {
		t.Fatal("a replay must only acknowledge the wakeup", n, err)
	}
	executor.Close()
	if launches != 1 || submissions != 0 {
		t.Fatal(launches, submissions)
	}
	schedulerMust(t, b.DB.View(ctx, func(r store.ReadRepository) error {
		run, e := r.Run("RUN-001")
		schedulerMust(t, e)
		a, e := r.Authority(domain.AuthorityQuery{TaskID: run.TaskID})
		schedulerMust(t, e)
		lock, e := r.WorkdirLock(workdir)
		schedulerMust(t, e)
		sub, e := r.SubmissionByRun(run.ID)
		schedulerMust(t, e)
		event, e := r.RunEvent(run.ID, 1)
		schedulerMust(t, e)
		if run.State != domain.RunExited || run.ExitCode == nil || *run.ExitCode != 0 || run.FilterPolicy.Mode != "none" || run.BaseSnapshotHash != "" || run.ResultSnapshotHash != "" || lock != nil || sub != nil || a.Lease.RunID != "" || a.Lease.Epoch != 2 || event == nil || event.Body != "progress @admin" {
			t.Fatal("wrong inquiry outcome", run, a.Lease, lock, sub, event)
		}
		return nil
	}))
}
