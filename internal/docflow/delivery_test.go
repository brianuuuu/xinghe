package docflow

import (
	"context"
	"errors"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"io"
	"strings"
	"testing"
	"time"
)

func deliveryFixture(t *testing.T, workdir bool) (*Service, *store.DB, domain.Candidate) {
	t.Helper()
	ctx := context.Background()
	s, db := fixture(t)
	if workdir {
		_, e := s.PutProjectBinding(ctx, cmd("binding"), PutProjectBindingRequest{ProjectID: "P-inbox", LocalWorkdir: t.TempDir()})
		require(t, e)
	}
	m, a := assignedMember(t, s)
	req := request()
	if workdir {
		req.Document.Task.FileScope = []string{"src/**"}
	}
	req.Assign = true
	req.Assignment = AssignTaskRequest{MemberID: m.ID, AppointmentRevisionID: a}
	_, e := s.PublishManualTask(ctx, cmd("publish"), req)
	require(t, e)
	page, e := s.List(ctx, domain.ListQuery{Kind: domain.ListRuns, Limit: 100})
	require(t, e)
	run := page.Runs[0]
	task, _, e := s.ReadTask(ctx, run.TaskID)
	require(t, e)
	obj, e := s.objects.PutVerified(ctx, strings.NewReader("hello\n"), domain.ObjectExpectation{SHA256: hash("hello\n"), Size: 6, MediaType: "text/markdown"})
	require(t, e)
	zero := 0
	c := domain.Candidate{SchemaVersion: 1, RunID: run.ID, TaskID: run.TaskID, MemberID: run.MemberID, TaskRevisionID: run.TaskRevisionID, SpecRevision: run.SpecRevision, AppointmentRevisionID: run.AppointmentRevisionID, LeaseEpoch: run.LeaseEpoch, ServiceGeneration: run.ServiceGeneration, InputRefs: task.Inputs, FilterPolicy: domain.FilterPolicy{Mode: "none"}, Outcome: domain.SubmissionOutcomeCompleted, Report: domain.ArtifactRef{Path: "report.md", Object: obj}, Summary: "完成", ProcessTreeStopped: true, ExitCode: &zero}
	if workdir {
		c.FilterPolicy = domain.FilterPolicy{Mode: "workdir", BindingVersion: 1}
		c.BindingVersion = 1
		c.BaseSnapshotHash = obj.SHA256
		c.ResultSnapshotHash = obj.SHA256
	}
	run.State = domain.RunRunning
	run.FilterPolicy = c.FilterPolicy
	run.BaseSnapshotHash = c.BaseSnapshotHash
	_, e = db.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		if e := r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); e != nil {
			return e
		}
		if workdir {
			a, e := r.Authority(domain.AuthorityQuery{TaskID: c.TaskID})
			if e != nil {
				return e
			}
			now := time.Now()
			return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateWorkdirLock, WorkdirLock: &domain.WorkdirLock{CanonicalWorkdir: a.Binding.CanonicalWorkdir, RunID: c.RunID, Epoch: c.LeaseEpoch, ServiceGeneration: c.ServiceGeneration, AcquiredAt: &now}})
		}
		return nil
	})
	require(t, e)
	return s, db, c
}
func deliveryMutate(t *testing.T, db *store.DB, f func(store.TxRepository) error) {
	t.Helper()
	_, e := db.Transact(context.Background(), domain.CommandContext{}, f)
	require(t, e)
}
func TestDeliveryReplayAndOutcomes(t *testing.T) {
	for _, outcome := range []domain.SubmissionOutcome{domain.SubmissionOutcomeCompleted, domain.SubmissionOutcomeBlocked, domain.SubmissionOutcomeFailed} {
		t.Run(string(outcome), func(t *testing.T) {
			s, db, c := deliveryFixture(t, true)
			ctx := context.Background()
			before, old, e := s.ReadTask(ctx, c.TaskID)
			require(t, e)
			c.Outcome = outcome
			if outcome == domain.SubmissionOutcomeBlocked {
				c.BlockReason = "need input"
				c.BlockEvidenceRefs = c.InputRefs
			}
			first, e := s.SubmitCandidate(ctx, c)
			require(t, e)
			again, e := s.SubmitCandidate(ctx, c)
			require(t, e)
			if first.ChangeID != again.ChangeID || first.SubmissionID == "" {
				t.Fatal(first, again)
			}
			after, rev, e := s.ReadTask(ctx, c.TaskID)
			require(t, e)
			if after.SpecRevision != before.SpecRevision || after.CurrentRevision != before.CurrentRevision+1 || rev.Structured.Task.Goal != old.Structured.Task.Goal || !strings.Contains(rev.RawMarkdown, string(first.SubmissionID)) {
				t.Fatal("summary/spec mutation", after, rev)
			}
			if outcome == domain.SubmissionOutcomeCompleted {
				if after.BusinessState != domain.BusinessSubmitted || after.ActiveSubmissionID == "" {
					t.Fatal(after)
				}
			} else {
				if after.BusinessState == domain.BusinessSubmitted || after.ActiveSubmissionID != "" {
					t.Fatal(after)
				}
			}
			if outcome == domain.SubmissionOutcomeBlocked && !after.ClarificationPending {
				t.Fatal("lost block")
			}
			require(t, db.View(ctx, func(r store.ReadRepository) error {
				page, e := r.List(domain.ListQuery{Kind: domain.ListSubmissions, TaskID: c.TaskID, Limit: 100})
				if len(page.Submissions) != 1 {
					t.Fatal(page)
				}
				a, e := r.Authority(domain.AuthorityQuery{TaskID: c.TaskID})
				if e != nil {
					return e
				}
				lock, e := r.WorkdirLock(a.Binding.CanonicalWorkdir)
				if lock.RunID != "" || lock.ReleasedAt == nil || a.Lease.RunID != "" {
					t.Fatal("delivery retained lock/lease")
				}
				return e
			}))
			c.Summary = "different"
			_, e = s.SubmitCandidate(ctx, c)
			wantCode(t, e, domain.ErrIdempotencyConflict)
		})
	}
}
func TestDeliveryIndependentGates(t *testing.T) {
	for _, name := range []string{"identity", "tree", "exit", "object_hash", "object_size", "revoked", "disabled", "epoch", "generation", "expired", "cancelled", "spec", "inputs", "target", "filter", "binding", "baseline", "lock", "inquire", "draft", "unknown"} {
		t.Run(name, func(t *testing.T) {
			s, db, c := deliveryFixture(t, true)
			ctx := context.Background()
			switch name {
			case "identity":
				c.MemberID = "other"
			case "tree":
				c.ProcessTreeStopped = false
			case "exit":
				v := 9
				c.ExitCode = &v
			case "object_hash":
				c.Report.Object.SHA256 = strings.Repeat("a", 64)
			case "object_size":
				c.Report.Object.Size++
			case "epoch":
				c.LeaseEpoch++
			case "generation":
				c.ServiceGeneration++
			case "spec":
				c.SpecRevision++
			case "inputs":
				c.InputRefs = nil
			case "target":
				c.TargetSubmissionID = "wrong"
			case "filter":
				c.FilterPolicy.ExcludeRules = []string{"other"}
			case "binding":
				c.BindingVersion++
			case "baseline":
				c.BaseSnapshotHash = ""
			default:
				deliveryMutate(t, db, func(r store.TxRepository) error {
					a, e := r.Authority(domain.AuthorityQuery{TaskID: c.TaskID, MemberID: c.MemberID})
					if e != nil {
						return e
					}
					switch name {
					case "disabled":
						a.Member.Enabled = false
						return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateMember, Member: a.Member})
					case "expired":
						past := time.Now().Add(-time.Hour)
						a.Lease.ExpiresAt = &past
						return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateLease, Lease: a.Lease})
					case "cancelled":
						a.Task.BusinessState = domain.BusinessCancelled
						return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateTask, Task: a.Task})
					case "revoked":
						v, e := r.Revision(c.AppointmentRevisionID)
						if e != nil {
							return e
						}
						p, e := r.Authority(domain.AuthorityQuery{AppointmentID: v.Structured.Appointment.ID})
						if e != nil {
							return e
						}
						now := time.Now()
						p.Appointment.RevokedAt = &now
						return r.ApplyBusiness(domain.BusinessMutation{Kind: domain.BusinessMutateAppointment, Appointment: p.Appointment})
					case "lock":
						lock, e := r.WorkdirLock(a.Binding.CanonicalWorkdir)
						if e != nil {
							return e
						}
						run, e := r.Run(c.RunID)
						if e != nil {
							return e
						}
						run.State = domain.RunExited
						if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); e != nil {
							return e
						}
						now := time.Now()
						lock.RunID = ""
						lock.ReleasedAt = &now
						if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateWorkdirLock, WorkdirLock: lock, ExpectedLockRunID: c.RunID}); e != nil {
							return e
						}
						run.State = domain.RunRunning
						return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
					default:
						run, e := r.Run(c.RunID)
						if e != nil {
							return e
						}
						if name == "unknown" {
							run.State = domain.RunUnknown
						} else {
							run.Purpose = domain.RunPurpose(name)
						}
						return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
					}
				})
			}
			_, e := s.SubmitCandidate(ctx, c)
			if e == nil {
				t.Fatal("gate accepted")
			}
			require(t, db.View(ctx, func(r store.ReadRepository) error {
				sub, e := r.SubmissionByRun(c.RunID)
				if sub != nil {
					t.Fatal("partial submission")
				}
				task, e := r.Task(c.TaskID)
				if task.ActiveSubmissionID != "" {
					t.Fatal("partial activation")
				}
				return e
			}))
		})
	}
}

type failingDeliveryTx struct{ store.TxStore }
type failingDeliveryRepo struct{ store.TxRepository }

func (r failingDeliveryRepo) AppendOutbox(domain.OutboxEvent) error {
	return errors.New("injected outbox failure")
}
func (s failingDeliveryTx) Transact(ctx context.Context, c domain.CommandContext, f func(store.TxRepository) error) (domain.CommitResult, error) {
	return s.TxStore.Transact(ctx, c, func(r store.TxRepository) error { return f(failingDeliveryRepo{r}) })
}
func TestDeliveryAtomicRollback(t *testing.T) {
	s, db, c := deliveryFixture(t, true)
	s.transactions = failingDeliveryTx{db}
	_, e := s.SubmitCandidate(context.Background(), c)
	if e == nil {
		t.Fatal("accepted")
	}
	require(t, db.View(context.Background(), func(r store.ReadRepository) error {
		sub, e := r.SubmissionByRun(c.RunID)
		if sub != nil {
			t.Fatal("partial submission")
		}
		task, e := r.Task(c.TaskID)
		if task.ActiveSubmissionID != "" || task.BusinessState != domain.BusinessPublished {
			t.Fatal(task)
		}
		run, e := r.Run(c.RunID)
		if run.State != domain.RunRunning {
			t.Fatal(run)
		}
		return e
	}))
	s.transactions = db
	_, e = s.SubmitCandidate(context.Background(), c)
	require(t, e)
}
func TestHelpBlockPersists(t *testing.T) {
	s, db, c := deliveryFixture(t, false)
	ctx := context.Background()
	ev := domain.RunEvent{RunID: c.RunID, TaskID: c.TaskID, MemberID: c.MemberID, LeaseEpoch: c.LeaseEpoch, ServiceGeneration: c.ServiceGeneration, Seq: 1, Kind: domain.ReportHelpBlock, TargetType: domain.TargetTypeAdmin, TargetID: "admin", Body: "need clarification", Refs: c.InputRefs, ContentSHA256: hash("help"), OccurredAt: time.Now(), ReceivedAt: time.Now()}
	require(t, s.RecordHelpBlock(ctx, ev))
	require(t, s.RecordHelpBlock(ctx, ev))
	_, e := s.SubmitCandidate(ctx, c)
	wantCode(t, e, domain.ErrInvalidTransition)
	deliveryMutate(t, db, func(r store.TxRepository) error {
		run, e := r.Run(c.RunID)
		if e != nil {
			return e
		}
		run.State = domain.RunExited
		if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); e != nil {
			return e
		}
		ev.Seq = 2
		ev.Kind = domain.ReportProgress
		ev.ContentSHA256 = hash("progress")
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRunEvent, RunEvent: &ev})
	})
	task, _, e := s.ReadTask(ctx, c.TaskID)
	require(t, e)
	if !task.ClarificationPending || task.BlockReason != "need clarification" || len(task.BlockEvidenceRefs) == 0 {
		t.Fatal(task)
	}
}
func TestResolveUnknownEvidenceAndLock(t *testing.T) {
	for _, name := range []string{"missing", "wrong_expected", "wrong_resolution", "missing_object", "unauthorized", "exited", "failed"} {
		t.Run(name, func(t *testing.T) {
			s, db, c := deliveryFixture(t, true)
			ctx := context.Background()
			deliveryMutate(t, db, func(r store.TxRepository) error {
				run, e := r.Run(c.RunID)
				if e != nil {
					return e
				}
				run.State = domain.RunUnknown
				return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
			})
			evidence, e := s.objects.PutVerified(ctx, strings.NewReader("process tree independently verified stopped"), domain.ObjectExpectation{})
			require(t, e)
			req := ResolveUnknownRunRequest{RunID: c.RunID, ExpectedState: domain.RunUnknown, Evidence: []domain.FixedRef{{ObjectHash: evidence.SHA256}}, Resolution: domain.RunExited}
			command := cmd("resolve")
			command.Permissions = domain.PermissionSnapshot{PrincipalID: "admin", IsAdmin: true}
			switch name {
			case "missing":
				req.Evidence = nil
			case "wrong_expected":
				req.ExpectedState = domain.RunRunning
			case "wrong_resolution":
				req.Resolution = domain.RunRunning
			case "missing_object":
				req.Evidence[0].ObjectHash = strings.Repeat("b", 64)
			case "unauthorized":
				command.Permissions.IsAdmin = false
			case "failed":
				req.Resolution = domain.RunFailed
			}
			_, e = s.ResolveUnknownRun(ctx, command, req)
			success := name == "exited" || name == "failed"
			if success {
				require(t, e)
			} else if e == nil {
				t.Fatal("accepted unverified resolution")
			}
			require(t, db.View(ctx, func(r store.ReadRepository) error {
				a, e := r.Authority(domain.AuthorityQuery{TaskID: c.TaskID})
				if e != nil {
					return e
				}
				lock, e := r.WorkdirLock(a.Binding.CanonicalWorkdir)
				if (lock.ReleasedAt != nil) != success {
					t.Fatal("incorrect lock release", lock)
				}
				run, e := r.Run(c.RunID)
				if !success && run.State != domain.RunUnknown {
					t.Fatal(run)
				}
				return e
			}))
		})
	}
}

// A corrupt object provider cannot bypass the service's independent readback.
type corruptDeliveryObjects struct{ store.ObjectStore }

func (o corruptDeliveryObjects) OpenVerified(context.Context, domain.ObjectRef) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("corrupt")), nil
}
func TestDeliveryObjectReadback(t *testing.T) {
	s, _, c := deliveryFixture(t, false)
	s.objects = corruptDeliveryObjects{s.objects}
	_, e := s.SubmitCandidate(context.Background(), c)
	wantCode(t, e, domain.ErrInvalidSubmission)
}
