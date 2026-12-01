package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// RunExecutor owns execution only; formal result publication is injected by the composition root.
type RunExecutor struct {
	Transactions store.TxStore
	Objects      store.ObjectStore
	Processes    *ProcessManager
	DataDir      string
	Submitter    CandidateSubmitter
	OnHelpBlock  func(context.Context, domain.RunEvent) error
	mu           sync.Mutex
	workers      sync.WaitGroup
	closed       bool
}

func NewRunExecutor(tx store.TxStore, objects store.ObjectStore, pm *ProcessManager, dir string) *RunExecutor {
	root, e := filepath.Abs(dir)
	if e == nil {
		dir = root
	}
	return &RunExecutor{Transactions: tx, Objects: objects, Processes: pm, DataDir: dir}
}
func (x *RunExecutor) Close() { x.mu.Lock(); x.closed = true; x.mu.Unlock(); x.workers.Wait() }
func (x *RunExecutor) ProbeHarness(ctx context.Context, h domain.Harness, cfg domain.CLIConfig) (domain.CLICapabilities, error) {
	a, e := NewAdapter(h, x.Processes)
	if e != nil {
		return domain.CLICapabilities{}, e
	}
	return a.Probe(ctx, cfg)
}
func (x *RunExecutor) Launch(ctx context.Context, run domain.Run) (handle domain.ProcessHandle, err error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	inquiry := run.Purpose == domain.RunPurposeInquire
	if x.closed || (!inquiry && x.Submitter == nil) || x.OnHelpBlock == nil {
		return handle, &LaunchError{Err: &domain.AppError{Code: domain.ErrNotReady}, NotStarted: true}
	}
	var task domain.Task
	var member domain.Member
	var rev, appointment domain.Revision
	var binding *domain.ProjectBinding
	var question string
	var inquiryRefs *store.ReferenceClosure
	fence := domain.Fence{TaskID: run.TaskID, RunID: run.ID, MemberID: run.MemberID, TaskRevisionID: run.TaskRevisionID, SpecRevision: run.SpecRevision, AppointmentRevisionID: run.AppointmentRevisionID, LeaseEpoch: run.LeaseEpoch, ServiceGeneration: run.ServiceGeneration}
	root := ""
	defer func() {
		if err != nil && handle.PID == 0 {
			err = &LaunchError{Err: err, NotStarted: true}
			_, _ = x.Transactions.Transact(context.WithoutCancel(ctx), domain.CommandContext{}, func(r store.TxRepository) error {
				current, e := r.Run(run.ID)
				if e != nil {
					return e
				}
				if current.State == domain.RunStarting {
					now := time.Now().UTC()
					current.State = domain.RunFailed
					current.EndedAt = &now
					if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &current}); e != nil {
						return e
					}
					if inquiry {
						return releaseRunLease(r, current)
					}
				}
				if root != "" && current.State.IsTerminal() {
					return (WorkdirLockManager{}).ReleaseWorkdirLock(context.WithoutCancel(ctx), r, root, run.ID, run.LeaseEpoch, run.ServiceGeneration)
				}
				return nil
			})
		}
	}()
	err = x.Transactions.View(ctx, func(r store.ReadRepository) error {
		var e error
		task, e = r.Task(run.TaskID)
		if e != nil {
			return e
		}
		a, e := r.Authority(domain.AuthorityQuery{MemberID: run.MemberID})
		if e != nil {
			return e
		}
		member = *a.Member
		rev, e = r.Revision(run.TaskRevisionID)
		if e != nil {
			return e
		}
		appointment, e = r.Revision(run.AppointmentRevisionID)
		if e != nil {
			return e
		}
		if inquiry {
			p, e := r.List(domain.ListQuery{Kind: domain.ListMessages, TaskID: run.TaskID, MessageKind: string(domain.DirectiveInquireWake), MessageRunID: run.ID, Limit: 2})
			if e != nil {
				return e
			}
			if len(p.Messages) != 1 || p.Messages[0].SenderType != domain.SenderTypeAdmin || p.Messages[0].TargetType != domain.TargetTypeMember || p.Messages[0].TargetID != string(run.MemberID) || p.Messages[0].ChangeID != run.AuthorizationChangeID {
				return &domain.AppError{Code: domain.ErrIntegrityError, Message: "missing authorized inquiry"}
			}
			question = p.Messages[0].Body
			inquiryRefs = store.NewReferenceClosure()
			return inquiryRefs.Collect(r, append(append([]domain.FixedRef{}, run.ContextRefs...), p.Messages[0].Refs...))
		}
		binding, e = r.ProjectBinding(task.ProjectID)
		return e
	})
	if err != nil {
		return
	}
	if inquiry {
		if err = inquiryRefs.Verify(ctx, x.Objects); err != nil {
			return
		}
	}
	if binding != nil {
		_, err = x.Transactions.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
			if e := r.CheckFence(fence); e != nil {
				return e
			}
			var e error
			root, e = (WorkdirLockManager{}).AcquireWorkdirLock(ctx, r, binding.LocalWorkdir, x.DataDir, run.ID, run.LeaseEpoch, run.ServiceGeneration)
			return e
		})
		if err != nil {
			return
		}
		fence.BindingVersion = binding.Version
	}
	var policy domain.FilterPolicy
	fence.InputRefs = task.Inputs
	fence.TargetSubmissionID = task.TargetSubmissionID
	version := int64(0)
	var excludes []string
	if binding != nil {
		version = binding.Version
		excludes = binding.ExcludeRules
	}
	policy, err = FreezeFilterPolicy(ctx, root, x.DataDir, version, excludes, SnapshotBudget{}, x.Objects)
	if err != nil {
		return
	}
	base := ""
	if root != "" {
		snap, e := CaptureSnapshot(ctx, root, policy, x.Objects)
		if e != nil {
			err = e
			return
		}
		base = snap.ManifestHash
	}
	paths, e := InitRunDraftDir(x.DataDir, run.ID)
	if e != nil {
		err = e
		return
	}
	refs := make([]wireRef, 0, len(task.Inputs))
	for _, ref := range task.Inputs {
		refs = append(refs, wireRef{RevisionID: ref.RevisionID, SubmissionID: ref.SubmissionID, ObjectHash: ref.ObjectHash})
	}
	protocol := map[string]any{"binding_version": version, "target_submission_id": task.TargetSubmissionID, "schema_version": 1, "run_id": run.ID, "task_id": run.TaskID, "task_revision_id": run.TaskRevisionID, "spec_revision": run.SpecRevision, "appointment_revision_id": run.AppointmentRevisionID, "member_id": run.MemberID, "lease_epoch": run.LeaseEpoch, "service_generation": run.ServiceGeneration, "input_refs": refs, "events": "events/000001.json"}
	if inquiry {
		protocol["purpose"] = run.Purpose
		protocol["question"] = question
	} else {
		protocol["output"] = "out/result.json"
		protocol["report"] = "out/report.md"
	}
	raw, e := json.MarshalIndent(protocol, "", "  ")
	if e != nil {
		err = e
		return
	}
	for name, body := range map[string]string{"task.md": rev.RawMarkdown, "appointment.md": appointment.RawMarkdown, "protocol.json": string(raw)} {
		if err = os.WriteFile(filepath.Join(paths.InDir, name), []byte(body), 0400); err != nil {
			return
		}
	}
	logDir := filepath.Join(x.DataDir, "logs", string(run.ID))
	if err = os.MkdirAll(logDir, 0700); err != nil {
		return
	}
	if _, err = safeDirs(logDir, x.DataDir); err != nil {
		return
	}
	spec := domain.RunSpec{RunID: run.ID, Purpose: run.Purpose, Fence: fence, CLI: member.CLIConfig, DraftDir: paths.RootDir, LogDir: logDir, Workdir: root, ReadOnly: inquiry, ContextRefs: run.ContextRefs, FilterPolicy: policy}
	if !inquiry {
		spec.FileScope = task.FileScope
	}
	spec.CLI.Harness = member.Harness
	spec.CLI.Model = member.Model
	_, err = x.Transactions.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		if e := r.CheckFence(fence); e != nil {
			return e
		}
		v, e := r.Run(run.ID)
		if e != nil {
			return e
		}
		if v.State != domain.RunStarting {
			return &domain.AppError{Code: domain.ErrInvalidTransition}
		}
		v.FilterPolicy = policy
		v.BaseSnapshotHash = base
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &v, ExpectedRunState: domain.RunStarting})
	})
	if err != nil {
		return
	}
	adapter, e := NewAdapter(member.Harness, x.Processes)
	if e != nil {
		err = e
		return
	}
	prompt := fmt.Sprintf("Read %s and the immutable task and appointment in in/. Follow protocol.json identities exactly. Write a schema_version 1 result.json and report.md in out/. Result must contain outcome, input_refs, report {path,sha256,size,media_type}, artifacts, summary, checks, block_reason, block_evidence_refs and every identity from protocol.json. Report events use numbered JSON files in events/ with kind report/help_block/deliver and target admin. Do not modify in/.\n", filepath.Join(paths.InDir, "protocol.json"))
	if inquiry {
		prompt = fmt.Sprintf("Read %s and answer the administrator's question using the immutable task and appointment in in/. Only return numbered schema_version 1 JSON events in events/ with kind report or help_block and target {type: admin, id: admin}. Include the event identities from the protocol, seq, occurred_at, body and refs. Keep task files and workdirs read-only.\n", filepath.Join(paths.InDir, "protocol.json"))
	}
	handle, err = adapter.Start(ctx, spec, strings.NewReader(prompt))
	if err != nil {
		return
	}
	_, err = x.Transactions.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		if e := r.CheckFence(fence); e != nil {
			return e
		}
		v, e := r.Run(run.ID)
		if e != nil {
			return e
		}
		v.ProcessIdentity = &handle
		v.State = domain.RunRunning
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &v, ExpectedRunState: domain.RunStarting})
	})
	if err != nil {
		_, _ = x.Processes.StopTree(context.WithoutCancel(ctx), handle)
		return
	}
	x.workers.Add(1)
	go func() { defer x.workers.Done(); x.collect(ctx, spec, paths, handle, base) }()
	return
}
func (x *RunExecutor) collect(ctx context.Context, spec domain.RunSpec, paths RunDraftPaths, handle domain.ProcessHandle, base string) {
	type completed struct {
		out domain.CLIOutput
		err error
	}
	done := make(chan completed, 1)
	go func() { out, e := x.Processes.Wait(context.WithoutCancel(ctx), handle); done <- completed{out, e} }()
	next := int64(1)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	help := false
	events := func() error {
		if help {
			return nil
		}
		var e error
		next, e = CollectEvents(ctx, spec, paths.EventsDir, next, x.Transactions, func(ev domain.RunEvent) error { help = true; return x.OnHelpBlock(ctx, ev) }, func() error {
			c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_, e := x.Processes.StopTree(c, handle)
			return e
		})
		return e
	}
	for {
		select {
		case <-ticker.C:
			if e := events(); e != nil {
				stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				stopped, _ := x.Processes.StopTree(stopCtx, handle)
				cancel()
				if spec.Purpose == domain.RunPurposeInquire && stopped.ConfirmedStopped {
					_ = x.finishInquiry(context.WithoutCancel(ctx), spec, stopped.ExitCode, e)
					<-done
					_ = x.Processes.Forget(handle)
					return
				}
				_ = collectorAudit(context.WithoutCancel(ctx), x.Transactions, spec, e, true)
				return
			}
		case v := <-done:
			defer x.Processes.Forget(handle)
			if spec.Purpose == domain.RunPurposeInquire && v.out.Stop.ConfirmedStopped {
				var eventErr error
				if ctx.Err() == nil {
					eventErr = events()
				}
				_ = x.finishInquiry(context.WithoutCancel(ctx), spec, v.out.ExitCode, errors.Join(v.err, eventErr))
				return
			}
			if ctx.Err() != nil || v.err != nil {
				_ = collectorAudit(context.WithoutCancel(ctx), x.Transactions, spec, errors.Join(ctx.Err(), v.err), true)
				return
			}
			if e := events(); e != nil {
				_ = collectorAudit(context.WithoutCancel(ctx), x.Transactions, spec, e, true)
				return
			}
			if help {
				_ = x.StopRun(context.WithoutCancel(ctx), spec.RunID)
				return
			}
			var stopping bool
			_ = x.Transactions.View(ctx, func(r store.ReadRepository) error {
				v, e := r.Run(spec.RunID)
				stopping = v.StopRequestedAt != nil
				return e
			})
			if stopping {
				return
			}
			_, _ = CollectFinalResult(ctx, spec, paths, v.out, spec.Workdir, base, x.Objects, x.Transactions, x.Submitter)
			return
		}
	}
}

func (x *RunExecutor) finishInquiry(ctx context.Context, spec domain.RunSpec, exitCode *int, cause error) error {
	_, err := x.Transactions.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		run, err := r.Run(spec.RunID)
		if err != nil || run.State.IsTerminal() || run.State == domain.RunUnknown {
			return err
		}
		prior := run.State
		now := time.Now().UTC()
		run.State, run.EndedAt, run.ExitCode = domain.RunExited, &now, exitCode
		var app *domain.AppError
		if errors.As(cause, &app) {
			run.LastErrorCode = app.Code
		}
		if err = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run, ExpectedRunState: prior}); err != nil {
			return err
		}
		if err = releaseRunLease(r, run); err != nil {
			return err
		}
		return auditRun(r, run, "run_exited")
	})
	return err
}

func releaseRunLease(r store.TxRepository, run domain.Run) error {
	if run.TaskID == "" {
		return nil
	}
	a, err := r.Authority(domain.AuthorityQuery{TaskID: run.TaskID})
	if err != nil || a.Lease == nil || a.Lease.RunID != run.ID || a.Lease.Epoch != run.LeaseEpoch || a.Lease.ServiceGeneration != run.ServiceGeneration {
		return err
	}
	l := *a.Lease
	l.Epoch++
	l.RunID, l.MemberID, l.ExpiresAt = "", "", nil
	return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateLease, Lease: &l})
}

func (x *RunExecutor) StopRun(ctx context.Context, id domain.RunID) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	var run domain.Run
	e := x.Transactions.View(ctx, func(r store.ReadRepository) error { var e error; run, e = r.Run(id); return e })
	if e != nil || run.State.IsTerminal() {
		return e
	}
	if run.ProcessIdentity == nil {
		if run.State == domain.RunQueued {
			return nil
		}
		return &domain.AppError{Code: domain.ErrRunUnknown}
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	stopped, stopErr := x.Processes.StopTree(c, *run.ProcessIdentity)
	_, e = x.Transactions.Transact(context.WithoutCancel(ctx), domain.CommandContext{}, func(r store.TxRepository) error {
		v, e := r.Run(id)
		if e != nil || v.State.IsTerminal() {
			return e
		}
		if stopped.ConfirmedStopped {

			now := time.Now().UTC()
			v.State = domain.RunExited
			v.EndedAt = &now
			v.ExitCode = stopped.ExitCode
		} else {
			v.State = domain.RunUnknown
		}
		if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &v}); e != nil {
			return e
		}
		if stopped.ConfirmedStopped {
			if e = releaseRunLease(r, v); e != nil {
				return e
			}
			if root := v.FilterPolicy.RootIdentity.Path; root != "" {
				if e = (WorkdirLockManager{}).ReleaseWorkdirLock(ctx, r, root, id, v.LeaseEpoch, v.ServiceGeneration); e != nil {
					return e
				}
			}
		}
		return auditRun(r, v, "process_stop")
	})
	return errors.Join(stopErr, e)
}

var _ RunLauncher = (*RunExecutor)(nil)
