package runtime

import (
	"context"
	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"time"
)

type WorkdirLockManager struct{}

func (WorkdirLockManager) AcquireWorkdirLock(ctx context.Context, tx store.TxRepository, workdir, dataDir string, runID domain.RunID, epoch, gen int64) (string, error) {
	if workdir == "" {
		return "", nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	root, err := store.ResolveProjectWorkdir(workdir, dataDir)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	err = tx.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateWorkdirLock, WorkdirLock: &domain.WorkdirLock{CanonicalWorkdir: root, RunID: runID, Epoch: epoch, ServiceGeneration: gen, AcquiredAt: &now}})
	return root, err
}

// Release uses the canonical path returned by Acquire, never a newly resolved alias.
func (WorkdirLockManager) ReleaseWorkdirLock(ctx context.Context, tx store.TxRepository, canonical string, runID domain.RunID, epoch, gen int64) error {
	if canonical == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	now := time.Now().UTC()
	return tx.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateWorkdirLock, ExpectedLockRunID: runID, WorkdirLock: &domain.WorkdirLock{CanonicalWorkdir: canonical, Epoch: epoch, ServiceGeneration: gen, ReleasedAt: &now}})
}
