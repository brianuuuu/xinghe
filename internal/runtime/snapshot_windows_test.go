//go:build windows

package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func makeSnapshotJunction(t *testing.T, alias, target string) {
	t.Helper()
	out, e := exec.Command("cmd.exe", "/c", "mklink", "/J", alias, target).CombinedOutput()
	if e != nil {
		t.Fatalf("junction: %v: %s", e, out)
	}
}
func TestSnapshotWindowsJunction(t *testing.T) {
	root, data, objects := snapshotFixture(t)
	writeSnapshotFile(t, root, "a.txt", "data")
	p := freezeTest(t, root, data, SnapshotBudget{}, objects)
	makeSnapshotJunction(t, filepath.Join(root, "escape"), data)
	_, e := CaptureSnapshot(context.Background(), root, p, objects)
	snapshotCode(t, e, domain.ErrSnapshotAborted)
}
func TestLockWindowsAliasesConcurrent(t *testing.T) {
	b := schedulerFixture(t)
	ctx := context.Background()
	manager := WorkdirLockManager{}
	root, data := t.TempDir(), t.TempDir()
	work := filepath.Join(root, "work")
	schedulerMust(t, os.Mkdir(work, 0700))
	alias := filepath.Join(root, "alias")
	makeSnapshotJunction(t, alias, work)
	_, e := b.DB.Transact(ctx, domain.CommandContext{}, func(tx store.TxRepository) error {
		r, e := tx.Run("r")
		if e != nil {
			return e
		}
		r.ID = "other"
		r.AuthorizationKey = "other"
		return tx.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &r})
	})
	schedulerMust(t, e)
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i, p := range []string{strings.ToUpper(work), alias} {
		wg.Go(func() {
			<-start
			_, e := b.DB.Transact(ctx, domain.CommandContext{}, func(tx store.TxRepository) error {
				_, e := manager.AcquireWorkdirLock(ctx, tx, p, data, []domain.RunID{"r", "other"}[i], 1, b.ServiceGeneration)
				return e
			})
			results <- e
		})
	}
	close(start)
	wg.Wait()
	close(results)
	success, locked := 0, 0
	for e := range results {
		if e == nil {
			success++
		} else {
			snapshotCode(t, e, domain.ErrWorkdirLocked)
			locked++
		}
	}
	if success != 1 || locked != 1 {
		t.Fatalf("success %d locked %d", success, locked)
	}
}
