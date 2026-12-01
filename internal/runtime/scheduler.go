package runtime

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

// Launch runs outside SQLite transactions. Implementations must explicitly use
// LaunchError{NotStarted:true} only when no process could have been started.
type RunLauncher interface {
	Launch(context.Context, domain.Run) (domain.ProcessHandle, error)
}
type LaunchError struct {
	Err        error
	NotStarted bool
}

func (e *LaunchError) Error() string { return "run launch failed" }
func (e *LaunchError) Unwrap() error { return e.Err }

type WakeupScheduler struct {
	Transactions      store.TxStore
	Outbox            store.OutboxStore
	Launcher          RunLauncher
	ServiceGeneration int64
	BatchSize         int
	PollInterval      time.Duration
}

func NewWakeupScheduler(tx store.TxStore, outbox store.OutboxStore, launcher RunLauncher, generation int64) *WakeupScheduler {
	return &WakeupScheduler{Transactions: tx, Outbox: outbox, Launcher: launcher, ServiceGeneration: generation, BatchSize: 100, PollInterval: time.Second}
}
func staleWakeup(err error) bool {
	var a *domain.AppError
	if !errors.As(err, &a) {
		return false
	}
	switch a.Code {
	case domain.ErrLeaseLost, domain.ErrInvalidTransition, domain.ErrVersionConflict, domain.ErrNotFound:
		return true
	}
	return false
}
func auditRun(r store.TxRepository, run domain.Run, action string) error {
	now := time.Now().UTC()
	return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRuntimeAudit, RuntimeAudit: &domain.RuntimeAudit{ID: domain.AuditID(fmt.Sprintf("AUD-%s-%s-%d", run.ID, action, now.UnixNano())), RunID: run.ID, PrincipalID: "runtime", Action: action, SubjectID: string(run.ID), Details: domain.RuntimeAuditDetails{Process: run.ProcessIdentity}, CreatedAt: now}})
}
func (s *WakeupScheduler) StepOnce(ctx context.Context) (int, error) {
	if s.Transactions == nil || s.Outbox == nil || s.Launcher == nil || s.ServiceGeneration < 1 {
		return 0, &domain.AppError{Code: domain.ErrInvalidRequest, Message: "scheduler dependencies and generation required"}
	}
	cursor, e := s.Outbox.Cursor(ctx, domain.ConsumerRuntimeWakeup)
	if e != nil {
		return 0, e
	}
	limit := s.BatchSize
	if limit <= 0 {
		limit = 100
	}
	events, e := s.Outbox.ReadAfter(ctx, domain.ConsumerRuntimeWakeup, cursor, limit)
	if e != nil {
		return 0, e
	}
	count := 0
	next := cursor
	for _, event := range events {
		if e = ctx.Err(); e != nil {
			return count, e
		}
		if event.Payload.RunID == "" {
			return count, &domain.AppError{Code: domain.ErrInvalidRequest, Message: "wakeup missing run_id"}
		}
		var run domain.Run
		claimed := false
		_, e = s.Transactions.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
			var err error
			run, err = r.Run(event.Payload.RunID)
			if err != nil {
				return err
			}
			if run.State != domain.RunQueued || run.ServiceGeneration != s.ServiceGeneration {
				return nil
			}
			if err = r.CheckFence(domain.Fence{TaskID: run.TaskID, RunID: run.ID, MemberID: run.MemberID, TaskRevisionID: run.TaskRevisionID, SpecRevision: run.SpecRevision, AppointmentRevisionID: run.AppointmentRevisionID, LeaseEpoch: run.LeaseEpoch, ServiceGeneration: run.ServiceGeneration}); err != nil {
				return err
			}
			now := time.Now().UTC()
			run.State = domain.RunStarting
			run.StartedAt = &now
			if err = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run, ExpectedRunState: domain.RunQueued}); err != nil {
				return err
			}
			if err = auditRun(r, run, "run_starting"); err != nil {
				return err
			}
			claimed = true
			return nil
		})
		if e != nil && !staleWakeup(e) {
			return count, e
		}
		if e != nil && run.Purpose == domain.RunPurposeInquire {
			if e = s.rejectQueuedInquiry(ctx, run.ID, e); e != nil {
				return count, e
			}
		}
		if e == nil && claimed {
			handle, launchErr := s.Launcher.Launch(ctx, run)
			count++
			// Persist uncertainty even if cancellation caused Launch to return. Never
			// release a directory lock here: only confirmed process resolution may do so.
			persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_, e = s.Transactions.Transact(persistCtx, domain.CommandContext{}, func(r store.TxRepository) error {
				current, err := r.Run(run.ID)
				if err != nil {
					return err
				}
				gen, err := r.ServiceGeneration()
				if err != nil {
					return err
				}
				if current.State != domain.RunStarting || gen != run.ServiceGeneration {
					return nil
				}
				now := time.Now().UTC()
				action := "run_running"
				if handle.PID > 0 {
					current.ProcessIdentity = &handle
				}
				if launchErr == nil && ctx.Err() == nil && handle.PID > 0 && !handle.CreationTime.IsZero() && handle.ServiceGeneration == run.ServiceGeneration {
					current.State = domain.RunRunning
				} else {
					current.State = domain.RunUnknown
					action = "run_unknown"
					var failure *LaunchError
					if ctx.Err() == nil && errors.As(launchErr, &failure) && failure.NotStarted && handle.PID == 0 && !errors.Is(launchErr, context.Canceled) && !errors.Is(launchErr, context.DeadlineExceeded) {
						current.State = domain.RunFailed
						current.EndedAt = &now
						action = "run_failed"
					}
				}
				if err = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &current, ExpectedRunState: domain.RunStarting}); err != nil {
					return err
				}
				if current.Purpose == domain.RunPurposeInquire && current.State == domain.RunFailed {
					if err = releaseRunLease(r, current); err != nil {
						return err
					}
				}
				return auditRun(r, current, action)
			})
			cancel()
			if e != nil {
				return count, e
			}
		}
		next = event.Seq
	}
	if next != cursor {
		e = s.Outbox.Ack(ctx, domain.ConsumerRuntimeWakeup, cursor, next)
	}
	return count, e
}

func (s *WakeupScheduler) rejectQueuedInquiry(ctx context.Context, id domain.RunID, cause error) error {
	var app *domain.AppError
	if !errors.As(cause, &app) {
		return cause
	}
	_, err := s.Transactions.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		run, err := r.Run(id)
		if err != nil || run.State != domain.RunQueued || run.ServiceGeneration != s.ServiceGeneration {
			return err
		}
		now := time.Now().UTC()
		run.State, run.EndedAt, run.LastErrorCode = domain.RunFailed, &now, app.Code
		if err = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run, ExpectedRunState: domain.RunQueued}); err != nil {
			return err
		}
		if err = releaseRunLease(r, run); err != nil {
			return err
		}
		return auditRun(r, run, "run_failed")
	})
	return err
}

func (s *WakeupScheduler) Run(ctx context.Context) error {
	interval := s.PollInterval
	if interval <= 0 {
		interval = time.Second
	}
	for {
		if _, e := s.StepOnce(ctx); e != nil {
			return e
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
