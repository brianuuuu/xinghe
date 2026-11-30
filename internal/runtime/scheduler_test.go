package runtime

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func schedulerMust(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatalf("%v (%v)", e, errors.Unwrap(e))
	}
}
func schedulerFixture(t *testing.T) *store.BootstrapResult {
	t.Helper()
	ctx := context.Background()
	dir, e := os.MkdirTemp("", "xinghe-scheduler-")
	schedulerMust(t, e)
	t.Log("retained database:", dir)
	b, e := store.Bootstrap(ctx, store.BootstrapOptions{DataDir: dir})
	schedulerMust(t, e)
	t.Cleanup(func() { schedulerMust(t, b.Close()) })
	_, e = b.DB.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		now := time.Now().UTC()
		expires := now.Add(time.Hour)
		if e := r.AppendChange(domain.Change{ID: "c", PrincipalID: "admin", Action: "assign", CreatedAt: now}); e != nil {
			return e
		}
		m := domain.Member{ID: "m", Name: "member", Harness: domain.HarnessCodex, Model: "fixed", Enabled: true, Version: 1}
		if e := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMember, Member: &m}); e != nil {
			return e
		}
		for _, v := range []domain.Revision{{ID: "a-rev", DocType: domain.DocTypeAppointment, DocID: "a", RevNum: 1, SpecRevision: 1}, {ID: "t-rev", DocType: domain.DocTypeTask, DocID: "t", RevNum: 1, SpecRevision: 1}} {
			v.RawMarkdown = "fixture"
			v.ContentSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(v.RawMarkdown)))
			v.ChangeID = "c"
			v.CreatedAt = now
			if e := r.AppendRevision(v); e != nil {
				return e
			}
		}
		task := domain.Task{ID: "t", ProjectID: "P-inbox", Kind: domain.TaskKindExecution, Title: "task", OwnerMemberID: "m", AppointmentRevisionID: "a-rev", BusinessState: domain.BusinessPublished, CurrentRevisionID: "t-rev", CurrentRevision: 1, SpecRevision: 1, CreatedAt: now, UpdatedAt: now}
		if e := r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: &task}); e != nil {
			return e
		}
		run := domain.Run{ID: "r", TaskID: "t", MemberID: "m", Purpose: domain.RunPurposeExecute, State: domain.RunQueued, AuthorizationChangeID: "c", AuthorizationKey: "c/assign/t", TaskRevisionID: "t-rev", SpecRevision: 1, AppointmentRevisionID: "a-rev", LeaseEpoch: 1, ServiceGeneration: b.ServiceGeneration, CreatedAt: now}
		if e := r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); e != nil {
			return e
		}
		if e := r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateLease, Lease: &domain.Lease{TaskID: "t", RunID: "r", MemberID: "m", Epoch: 1, ServiceGeneration: b.ServiceGeneration, ExpiresAt: &expires}}); e != nil {
			return e
		}
		return r.AppendOutbox(domain.OutboxEvent{CauseID: "c/wakeup", Topic: domain.OutboxTopicRuntimeWakeup, EventType: "run.queued", AggregateType: "run", AggregateID: "r", Payload: domain.OutboxPayload{RunID: "r"}, CreatedAt: now})
	})
	schedulerMust(t, e)
	return b
}

type launchFunc func(context.Context, domain.Run) (domain.ProcessHandle, error)

func (f launchFunc) Launch(c context.Context, r domain.Run) (domain.ProcessHandle, error) {
	return f(c, r)
}

type failAck struct {
	store.OutboxStore
	fail bool
}

func (f *failAck) Ack(ctx context.Context, c domain.Consumer, a, b int64) error {
	if f.fail {
		f.fail = false
		return errors.New("ack interrupted")
	}
	return f.OutboxStore.Ack(ctx, c, a, b)
}
func getScheduledRun(t *testing.T, db *store.DB) domain.Run {
	t.Helper()
	var run domain.Run
	schedulerMust(t, db.View(context.Background(), func(r store.ReadRepository) error { var e error; run, e = r.Run("r"); return e }))
	return run
}
func TestWakeupReplayStartsOnce(t *testing.T) {
	b := schedulerFixture(t)
	calls := 0
	out := &failAck{OutboxStore: b.DB, fail: true}
	s := NewWakeupScheduler(b.DB, out, launchFunc(func(ctx context.Context, r domain.Run) (domain.ProcessHandle, error) {
		calls++
		if getScheduledRun(t, b.DB).State != domain.RunStarting {
			t.Fatal("launch before commit")
		}
		return domain.ProcessHandle{PID: 42, CreationTime: time.Now(), JobID: "job", ServiceGeneration: r.ServiceGeneration}, nil
	}), b.ServiceGeneration)
	if _, e := s.StepOnce(context.Background()); e == nil {
		t.Fatal("ack should fail")
	}
	_, e := s.StepOnce(context.Background())
	schedulerMust(t, e)
	_, e = s.StepOnce(context.Background())
	schedulerMust(t, e)
	if calls != 1 || getScheduledRun(t, b.DB).State != domain.RunRunning {
		t.Fatal(calls)
	}
	schedulerMust(t, b.DB.View(context.Background(), func(r store.ReadRepository) error {
		p, e := r.List(domain.ListQuery{Kind: domain.ListRuns, Limit: 100})
		if len(p.Runs) != 1 {
			t.Fatal(p)
		}
		return e
	}))
	// The store itself rejects attempts to overwrite running with starting.
	run := getScheduledRun(t, b.DB)
	run.State = domain.RunStarting
	_, e = b.DB.Transact(context.Background(), domain.CommandContext{}, func(r store.TxRepository) error {
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run, ExpectedRunState: domain.RunQueued})
	})
	if e == nil {
		t.Fatal("CAS overwrite accepted")
	}
}
func TestStartingCrashRecoveryNeverRelaunches(t *testing.T) {
	b := schedulerFixture(t)
	ctx := context.Background()
	s := NewWakeupScheduler(b.DB, b.DB, launchFunc(func(context.Context, domain.Run) (domain.ProcessHandle, error) { panic("crash after starting commit") }), b.ServiceGeneration)
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("crash not injected")
			}
		}()
		_, _ = s.StepOnce(ctx)
	}()
	if run := getScheduledRun(t, b.DB); run.State != domain.RunStarting || run.ProcessIdentity != nil {
		t.Fatal(run)
	}
	dir := b.DB.DataDir()
	schedulerMust(t, b.Close())
	restarted, e := store.Bootstrap(ctx, store.BootstrapOptions{DataDir: dir})
	schedulerMust(t, e)
	t.Cleanup(func() { schedulerMust(t, restarted.Close()) })
	if restarted.ServiceGeneration <= b.ServiceGeneration || getScheduledRun(t, restarted.DB).State != domain.RunUnknown {
		t.Fatal("recovery")
	}
	calls := 0
	s = NewWakeupScheduler(restarted.DB, restarted.DB, launchFunc(func(context.Context, domain.Run) (domain.ProcessHandle, error) {
		calls++
		return domain.ProcessHandle{}, nil
	}), restarted.ServiceGeneration)
	_, e = s.StepOnce(ctx)
	schedulerMust(t, e)
	if calls != 0 {
		t.Fatal(calls)
	}
}
func TestDelayedWakeupDoesNotLaunch(t *testing.T) {
	for _, mode := range []string{"cancelled", "expired", "lost", "generation"} {
		t.Run(mode, func(t *testing.T) {
			b := schedulerFixture(t)
			ctx := context.Background()
			_, e := b.DB.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
				a, e := r.Authority(domain.AuthorityQuery{TaskID: "t"})
				if e != nil {
					return e
				}
				if mode == "cancelled" {
					a.Task.BusinessState = domain.BusinessCancelled
					return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: a.Task})
				}
				if mode == "expired" {
					past := time.Now().Add(-time.Hour)
					a.Lease.ExpiresAt = &past
				} else if mode == "lost" {
					a.Lease.Epoch++
				} else {
					a.Lease.ServiceGeneration++
				}
				return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateLease, Lease: a.Lease})
			})
			schedulerMust(t, e)
			calls := 0
			s := NewWakeupScheduler(b.DB, b.DB, launchFunc(func(context.Context, domain.Run) (domain.ProcessHandle, error) {
				calls++
				return domain.ProcessHandle{}, nil
			}), b.ServiceGeneration)
			_, e = s.StepOnce(ctx)
			schedulerMust(t, e)
			if calls != 0 {
				t.Fatal(calls)
			}
			cursor, e := b.DB.Cursor(ctx, domain.ConsumerRuntimeWakeup)
			schedulerMust(t, e)
			if cursor == 0 {
				t.Fatal("stale event not acknowledged")
			}
		})
	}
}
func TestLaunchFailureClassification(t *testing.T) {
	for _, mode := range []string{"not_started", "uncertain", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			b := schedulerFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := NewWakeupScheduler(b.DB, b.DB, launchFunc(func(context.Context, domain.Run) (domain.ProcessHandle, error) {
				if mode == "cancelled" {
					cancel()
					return domain.ProcessHandle{}, context.Canceled
				}
				if mode == "not_started" {
					return domain.ProcessHandle{}, &LaunchError{Err: errors.New("exec unavailable"), NotStarted: true}
				}
				return domain.ProcessHandle{}, errors.New("uncertain")
			}), b.ServiceGeneration)
			_, e := s.StepOnce(ctx)
			if mode != "cancelled" {
				schedulerMust(t, e)
			}
			run := getScheduledRun(t, b.DB)
			want := domain.RunUnknown
			if mode == "not_started" {
				want = domain.RunFailed
			}
			if run.State != want {
				t.Fatal(run)
			}
		})
	}
}
