package store

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func TestWorkdirOverlapAndReleaseFence(t *testing.T) {
	db := p04DB(t)
	fenceFixture(t, db)
	ctx := context.Background()
	root := t.TempDir()
	now := time.Now().UTC()
	acquire := func(path string, id domain.RunID) error {
		_, e := db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
			return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateWorkdirLock, WorkdirLock: &domain.WorkdirLock{CanonicalWorkdir: path, RunID: id, Epoch: 7, ServiceGeneration: 1, AcquiredAt: &now}})
		})
		return e
	}
	release := func(id domain.RunID, epoch, gen int64) error {
		_, e := db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
			return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateWorkdirLock, ExpectedLockRunID: id, WorkdirLock: &domain.WorkdirLock{CanonicalWorkdir: root, Epoch: epoch, ServiceGeneration: gen, ReleasedAt: &now}})
		})
		return e
	}
	_, e := db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
		run, e := r.Run("RUN")
		if e != nil {
			return e
		}
		run.ID = "OTHER"
		run.AuthorizationKey = "other"
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
	})
	must(t, e)
	must(t, acquire(root, "RUN"))
	must(t, acquire(root, "RUN"))
	for _, state := range []domain.RunState{domain.RunRunning, domain.RunUnknown} {
		_, e = db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
			run, e := r.Run("RUN")
			if e != nil {
				return e
			}
			run.State = state
			if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); e != nil {
				return e
			}
			expired := now.Add(-time.Hour)
			return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateLease, Lease: &domain.Lease{TaskID: run.TaskID, RunID: "RUN", MemberID: "M", Epoch: 7, ServiceGeneration: 1, ExpiresAt: &expired}})
		})
		must(t, e)
		codeIs(t, release("RUN", 7, 1), domain.ErrWorkdirLocked)
		paths := []string{root, filepath.Dir(root), filepath.Join(root, "child")}
		if runtime.GOOS == "windows" {
			paths = append(paths, strings.ToUpper(root))
		}
		for _, p := range paths {
			codeIs(t, acquire(p, "OTHER"), domain.ErrWorkdirLocked)
		}
	}
	for _, test := range []struct {
		id         domain.RunID
		epoch, gen int64
	}{{"OTHER", 7, 1}, {"RUN", 8, 1}, {"RUN", 7, 2}} {
		codeIs(t, release(test.id, test.epoch, test.gen), domain.ErrWorkdirLocked)
	}
	_, e = db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
		run, e := r.Run("RUN")
		if e != nil {
			return e
		}
		run.State = domain.RunExited
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
	})
	must(t, e)
	must(t, release("RUN", 7, 1))
	must(t, acquire(filepath.Join(root, "child"), "OTHER"))
	codeIs(t, acquire(root, "RUN"), domain.ErrWorkdirLocked)
	// A lexical prefix is not an ancestor.
	must(t, acquire(root+"-sibling", "RUN"))
}
func TestWorkdirConcurrentParentChild(t *testing.T) {
	db := p04DB(t)
	fenceFixture(t, db)
	ctx := context.Background()
	_, e := db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
		run, e := r.Run("RUN")
		if e != nil {
			return e
		}
		run.ID = "OTHER"
		run.AuthorizationKey = "other"
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run})
	})
	must(t, e)
	root := t.TempDir()
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i, p := range []string{root, filepath.Join(root, "child")} {
		wg.Go(func() {
			<-start
			_, e := db.Transact(ctx, domain.CommandContext{}, func(r TxRepository) error {
				return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateWorkdirLock, WorkdirLock: &domain.WorkdirLock{CanonicalWorkdir: p, RunID: []domain.RunID{"RUN", "OTHER"}[i], Epoch: 7, ServiceGeneration: 1}})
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
			codeIs(t, e, domain.ErrWorkdirLocked)
			locked++
		}
	}
	if success != 1 || locked != 1 {
		t.Fatalf("success=%d locked=%d", success, locked)
	}
}
