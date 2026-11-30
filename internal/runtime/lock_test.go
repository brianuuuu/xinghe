package runtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func TestWorkdirLockManager(t *testing.T) {
	b := schedulerFixture(t)
	ctx := context.Background()
	manager := WorkdirLockManager{}
	root, data := t.TempDir(), t.TempDir()
	var canonical string
	_, e := b.DB.Transact(ctx, domain.CommandContext{}, func(tx store.TxRepository) error {
		var e error
		canonical, e = manager.AcquireWorkdirLock(ctx, tx, root, data, "r", 1, b.ServiceGeneration)
		return e
	})
	schedulerMust(t, e)
	_, e = b.DB.Transact(ctx, domain.CommandContext{}, func(tx store.TxRepository) error {
		return manager.ReleaseWorkdirLock(ctx, tx, canonical, "r", 1, b.ServiceGeneration)
	})
	snapshotCode(t, e, domain.ErrWorkdirLocked)
	_, e = b.DB.Transact(ctx, domain.CommandContext{}, func(tx store.TxRepository) error {
		r, e := tx.Run("r")
		if e != nil {
			return e
		}
		r.State = domain.RunFailed
		return tx.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &r})
	})
	schedulerMust(t, e)
	_, e = b.DB.Transact(ctx, domain.CommandContext{}, func(tx store.TxRepository) error {
		return manager.ReleaseWorkdirLock(ctx, tx, canonical, "r", 1, b.ServiceGeneration)
	})
	schedulerMust(t, e)
	p, e := manager.AcquireWorkdirLock(ctx, nil, "", "", "", 0, 0)
	schedulerMust(t, e)
	if p != "" {
		t.Fatal(p)
	}
	schedulerMust(t, manager.ReleaseWorkdirLock(ctx, nil, "", "", 0, 0))
	schedulerMust(t, os.MkdirAll(filepath.Join(data, "child"), 0700))
	_, e = manager.AcquireWorkdirLock(ctx, nil, filepath.Join(data, "child"), data, "r", 1, b.ServiceGeneration)
	snapshotCode(t, e, domain.ErrInvalidRequest)
}
