package main

import (
	"context"
	"github.com/brianuuuu/xinghe/internal/docflow"
	"github.com/brianuuuu/xinghe/internal/runtime"
	"github.com/brianuuuu/xinghe/internal/server"
	"github.com/brianuuuu/xinghe/internal/store"
	"log"
	"sync"
	"time"
)

type application struct {
	flow      *docflow.Service
	executor  *runtime.RunExecutor
	processes *runtime.ProcessManager
	harnesses *runtime.HarnessMonitor
	exports   *store.ExportManager
	exporter  *store.RevisionExporter
	scheduler *runtime.WakeupScheduler
	server    *server.Server
	workers   sync.WaitGroup
}

func assemble(boot *store.BootstrapResult, objects store.ObjectStore, dir string) (*application, error) {
	exports, e := store.NewExportManager(boot.DB, dir)
	if e != nil {
		return nil, e
	}
	exporter, e := store.NewRevisionExporter(boot.DB, dir)
	if e != nil {
		exports.Close()
		return nil, e
	}
	pm := runtime.NewProcessManager()
	harnesses := runtime.NewHarnessMonitor(pm)
	executor := runtime.NewRunExecutor(boot.DB, objects, pm, dir)
	flow := docflow.NewService(boot.DB, objects, docflow.WithDataDir(dir), docflow.WithRunStopper(executor), docflow.WithLocalCommitter(runtime.SafeLocalGitCommit))
	executor.Submitter = flow
	executor.DraftSubmitter = flow
	executor.ContextBuilder = flow
	executor.OnHelpBlock = flow.RecordHelpBlock
	executor.OnRunFinished = flow.AdvanceWorkflowOnRunFinished
	return &application{flow: flow, executor: executor, processes: pm, harnesses: harnesses, exports: exports, exporter: exporter, scheduler: runtime.NewWakeupScheduler(boot.DB, boot.DB, executor, boot.ServiceGeneration)}, nil
}
func (a *application) loop(ctx context.Context, name string, step func(context.Context) error) {
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			if ctx.Err() != nil {
				return
			}
			if e := step(ctx); e != nil && ctx.Err() == nil {
				log.Printf("%s consumer failed; will retry", name)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
func (a *application) start(ctx context.Context) {
	a.loop(ctx, "runtime", func(ctx context.Context) error { _, e := a.scheduler.StepOnce(ctx); return e })
	a.loop(ctx, "exporter", func(ctx context.Context) error { _, e := a.exporter.SyncOnce(ctx, 100); return e })
}
func (a *application) startHarnesses(ctx context.Context) {
	if a.harnesses != nil {
		a.harnesses.Start(ctx)
	}
}
func (a *application) startSSE(ctx context.Context) { a.loop(ctx, "sse", a.server.BroadcastOnce) }
func (a *application) close() {
	a.workers.Wait()
	if a.harnesses != nil {
		a.harnesses.Close()
	}
	a.executor.Close()
	a.exports.Close()
}
