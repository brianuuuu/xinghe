package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

// RunExecutor owns execution only; formal result publication is injected by the composition root.
type RunExecutor struct {
	Transactions           store.TxStore
	Objects                store.ObjectStore
	Processes              *ProcessManager
	DataDir                string
	Submitter              CandidateSubmitter
	DraftSubmitter         AssistantDraftSubmitter
	ContextBuilder         ContextPackBuilder
	ContextBudget          domain.ContextPackBudget
	ContextForbiddenValues []string
	OnHelpBlock            func(context.Context, domain.RunEvent) error
	OnRunFinished          func(context.Context, domain.RunID)
	mu                     sync.Mutex
	workers                sync.WaitGroup
	closed                 bool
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
	review := run.Purpose == domain.RunPurposeReview
	draft := run.Purpose == domain.RunPurposeDraft
	taskRuntimeReady := x.ContextBuilder != nil && (inquiry || x.Submitter != nil) && x.OnHelpBlock != nil
	if x.closed || draft && x.DraftSubmitter == nil || !draft && !taskRuntimeReady {
		return handle, &LaunchError{Err: &domain.AppError{Code: domain.ErrNotReady}, NotStarted: true}
	}
	var task domain.Task
	var member domain.Member
	var binding *domain.ProjectBinding
	var target domain.Submission
	fence := fenceForRun(run)
	root := ""
	defer func() {
		if err != nil && handle.PID == 0 {
			err = &LaunchError{Err: err, NotStarted: true}
			_, _ = x.Transactions.Transact(context.WithoutCancel(ctx), domain.CommandContext{}, func(r store.TxRepository) error {
				current, e := r.Run(run.ID)
				if e != nil {
					return e
				}
				if current.State == domain.RunStarting || (review || draft) && current.State == domain.RunStopping && current.ProcessIdentity == nil {
					prior := current.State
					now := time.Now().UTC()
					current.State = domain.RunFailed
					if prior == domain.RunStopping {
						current.State = domain.RunExited
					}
					current.EndedAt = &now
					var launchCause *domain.AppError
					if errors.As(err, &launchCause) {
						current.LastErrorCode = launchCause.Code
					}
					if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &current}); e != nil {
						return e
					}
					if inquiry || review || current.LastErrorCode == domain.ErrInputChanged {
						if e = releaseRunLease(r, current); e != nil {
							return e
						}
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
		if !draft {
			task, e = r.Task(run.TaskID)
			if e != nil {
				return e
			}
		}
		a, e := r.Authority(domain.AuthorityQuery{MemberID: run.MemberID})
		if e != nil {
			return e
		}
		member = *a.Member
		if run.Purpose == domain.RunPurposeExecute {
			binding, e = r.ProjectBinding(task.ProjectID)
		}
		if review {
			if task.Kind != domain.TaskKindReview || task.TargetSubmissionID == "" || len(task.FileScope) != 0 {
				return contextBaselineError("invalid fixed review task", nil)
			}
			target, e = r.Submission(task.TargetSubmissionID)
			if e != nil || target.Outcome != domain.SubmissionOutcomeCompleted || target.MemberID == run.MemberID {
				return contextBaselineError("invalid fixed review target", e)
			}
		}
		return e
	})
	if err != nil {
		return
	}
	fence.InputRefs = task.Inputs
	fence.TargetSubmissionID = task.TargetSubmissionID
	if binding != nil {
		fence.BindingVersion = binding.Version
	}
	paths, e := InitRunDraftDir(x.DataDir, run.ID)
	if e != nil {
		err = e
		return
	}
	spec := domain.RunSpec{RunID: run.ID, Purpose: run.Purpose, Fence: fence, CLI: member.CLIConfig, DraftDir: paths.RootDir, ReadOnly: inquiry || draft, ContextRefs: run.ContextRefs, ContextForbiddenValues: x.ContextForbiddenValues}
	if draft {
		err = x.materializeDraftRequest(ctx, run, paths)
	} else {
		_, err = MaterializeContextPack(ctx, x.Transactions, x.Objects, x.ContextBuilder, spec, paths, x.ContextBudget)
	}
	if err != nil {
		return
	}
	var copies ReviewCopyPaths
	if review {
		copies, err = MaterializeReviewCopies(ctx, x.Objects, target, paths)
		if err != nil {
			return
		}
		if err = writeReviewCopyMetadata(paths, copies); err != nil {
			return
		}
	}
	spec.ContextForbiddenValues = nil
	var excludes []string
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
		excludes = binding.ExcludeRules
		spec.FileScope = task.FileScope
	}
	spec.Workdir = root
	policy, err := FreezeFilterPolicy(ctx, root, x.DataDir, fence.BindingVersion, excludes, SnapshotBudget{}, x.Objects)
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
	logDir := filepath.Join(x.DataDir, "logs", string(run.ID))
	if err = os.MkdirAll(logDir, 0700); err != nil {
		return
	}
	if _, err = safeDirs(logDir, x.DataDir); err != nil {
		return
	}
	spec.LogDir = logDir
	spec.FilterPolicy = policy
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
	var prompt string
	var triggerMsgID domain.MessageID
	var credHashes []string
	if draft {
		prompt = draftPrompt(paths)
	} else {
		var pc PromptContext
		_ = x.Transactions.View(ctx, func(r store.ReadRepository) error {
			pc = BuildPromptContext(r, run, task, member, root, paths)
			credHashes, _ = r.AdminCredentialHashes()
			for i := len(pc.Messages) - 1; i >= 0; i-- {
				if pc.Messages[i].RunID == run.ID || pc.Messages[i].SenderType == domain.SenderTypeAdmin {
					triggerMsgID = pc.Messages[i].ID
					break
				}
			}
			return nil
		})
		prompt = GeneratePrompt(pc)
	}
	scrub := domain.KnownCredentialScrubber(append([]string{EnvCredentialValue(member.CLIConfig.CredentialRef)}, x.ContextForbiddenValues...), credHashes)
	argv := BuildCLIArgs(spec)
	cleanArgv := make([]string, len(argv))
	for i, arg := range argv {
		cleanArgv[i] = RedactLog(scrub(arg))
	}
	cleanPrompt := RedactLog(scrub(prompt))
	// Persist 要素 ② (generated CLI command & prompt) before starting the CLI process.
	_, _ = x.Transactions.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		now := time.Now().UTC()
		if err := r.SaveRunTrace(domain.RunTrace{
			RunID:            run.ID,
			TaskID:           run.TaskID,
			TriggerMessageID: triggerMsgID,
			MemberID:         member.ID,
			Harness:          member.Harness,
			Model:            member.Model,
			ReasoningEffort:  member.CLIConfig.ReasoningEffort,
			RoleTitle:        member.CLIConfig.RoleTitle,
			RolePrompt:       member.CLIConfig.RolePrompt,
			CommandArgv:      cleanArgv,
			PromptText:       cleanPrompt,
			Workdir:          root,
			CreatedAt:        now,
			UpdatedAt:        now,
		}); err != nil {
			return err
		}
		if run.TaskID != "" {
			_ = r.AppendOutbox(domain.OutboxEvent{
				CauseID:       fmt.Sprintf("trace/%s/started", run.ID),
				Topic:         domain.OutboxTopicSSEBroadcast,
				EventType:     "run.started",
				AggregateType: "task",
				AggregateID:   string(run.TaskID),
				Payload:       domain.OutboxPayload{RunID: run.ID, ServiceGeneration: run.ServiceGeneration},
				CreatedAt:     now,
			})
		}
		return nil
	})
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
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		stopped, _ := x.Processes.StopTree(stopCtx, handle)
		if draft {
			_ = x.finishDraftRun(context.WithoutCancel(ctx), spec, &handle, stopped, err, nil, 0)
			_ = x.Processes.Forget(handle)
		}
		if review {
			_ = x.finishReviewRun(context.WithoutCancel(ctx), spec, &handle, stopped, err)
			_ = x.Processes.Forget(handle)
		}
		return
	}
	x.workers.Add(1)
	go func() {
		defer x.workers.Done()
		if draft {
			x.collectAssistantDraft(ctx, spec, paths, adapter, handle, prompt)
			return
		}
		x.collect(ctx, spec, paths, handle, base, copies)
	}()
	return
}
func (x *RunExecutor) collect(ctx context.Context, spec domain.RunSpec, paths RunDraftPaths, handle domain.ProcessHandle, base string, copies ReviewCopyPaths) {
	type completed struct {
		out domain.CLIOutput
		err error
	}
	done := make(chan completed, 1)
	go func() { out, e := x.Processes.Wait(context.WithoutCancel(ctx), handle); done <- completed{out, e} }()
	next := int64(1)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	streamPulse := time.NewTicker(650 * time.Millisecond)
	defer streamPulse.Stop()
	var lastLogSize int64
	streamSeq := int64(0)
	emitStreamPulse := func() {
		if spec.LogDir == "" || spec.Fence.TaskID == "" {
			return
		}
		var total int64
		for _, name := range []string{"stdout.log", "stderr.log"} {
			if st, err := os.Stat(filepath.Join(spec.LogDir, name)); err == nil {
				total += st.Size()
			}
		}
		if total <= lastLogSize {
			return
		}
		lastLogSize = total
		streamSeq++
		_, _ = x.Transactions.Transact(context.WithoutCancel(ctx), domain.CommandContext{}, func(r store.TxRepository) error {
			return r.AppendOutbox(domain.OutboxEvent{
				CauseID:       fmt.Sprintf("stream/%s/%d", spec.RunID, streamSeq),
				Topic:         domain.OutboxTopicSSEBroadcast,
				EventType:     "run.stream",
				AggregateType: "task",
				AggregateID:   string(spec.Fence.TaskID),
				Payload:       domain.OutboxPayload{RunID: spec.RunID, Revision: streamSeq, ServiceGeneration: spec.Fence.ServiceGeneration},
				CreatedAt:     time.Now().UTC(),
			})
		})
	}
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
		case <-streamPulse.C:
			emitStreamPulse()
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
				if spec.Purpose == domain.RunPurposeReview {
					_ = x.finishReviewRun(context.WithoutCancel(ctx), spec, nil, v.out.Stop, nil)
				}
				return
			}
			if spec.Purpose == domain.RunPurposeReview && v.out.Stop.ConfirmedStopped {
				if e := VerifyReviewCopyUnmodified(ctx, copies); e != nil {
					e = invalidResult(e)
					_ = collectorAudit(context.WithoutCancel(ctx), x.Transactions, spec, e, false)
					_ = x.finishReviewRun(context.WithoutCancel(ctx), spec, nil, v.out.Stop, e)
					return
				}
			}
			_, e := CollectFinalResult(ctx, spec, paths, v.out, spec.Workdir, base, x.Objects, x.Transactions, x.Submitter)
			if e != nil && spec.Purpose == domain.RunPurposeReview && v.out.Stop.ConfirmedStopped {
				_ = x.finishReviewRun(context.WithoutCancel(ctx), spec, nil, v.out.Stop, e)
			}
			if e == nil && x.OnRunFinished != nil {
				go x.OnRunFinished(context.WithoutCancel(ctx), spec.RunID)
			}
			return
		}
	}
}

func (x *RunExecutor) finishReviewRun(ctx context.Context, spec domain.RunSpec, handle *domain.ProcessHandle, stop domain.StopResult, cause error) error {
	_, err := x.Transactions.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		run, err := r.Run(spec.RunID)
		if err != nil || run.State.IsTerminal() || run.State == domain.RunUnknown {
			return err
		}
		prior := run.State
		if handle != nil {
			run.ProcessIdentity = handle
		}
		run.State = domain.RunUnknown
		if stop.ConfirmedStopped {
			now := time.Now().UTC()
			run.EndedAt, run.ExitCode = &now, stop.ExitCode
			run.State = domain.RunExited
			if run.StopRequestedAt == nil {
				run.State = domain.RunFailed
				run.LastErrorCode = domain.ErrInvalidSubmission
				var app *domain.AppError
				if errors.As(cause, &app) {
					run.LastErrorCode = app.Code
				}
			}
		}
		if err = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run, ExpectedRunState: prior}); err != nil || !stop.ConfirmedStopped {
			return err
		}
		return releaseRunLease(r, run)
	})
	return err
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
	if run.TaskID == "" || run.Purpose == domain.RunPurposeDraft {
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
