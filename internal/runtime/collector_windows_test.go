//go:build windows

package runtime

import (
	"context"
	"github.com/brianuuuu/xinghe/internal/domain"
	"os"
	"path/filepath"
	"testing"
)

func TestCollectorWindowsJunction(t *testing.T) {
	t.Run("init", func(t *testing.T) {
		root, outside := t.TempDir(), t.TempDir()
		makeSnapshotJunction(t, filepath.Join(root, "drafts"), outside)
		if _, e := InitRunDraftDir(root, "RUN-001"); e == nil {
			t.Fatal("accepted junction")
		}
		if _, e := os.Stat(filepath.Join(outside, "RUN-001")); !os.IsNotExist(e) {
			t.Fatal("created outside root")
		}
	})
	t.Run("read", func(t *testing.T) {
		b, s, p, o := collectorSetup(t)
		outside := t.TempDir()
		schedulerMust(t, os.Rename(p.OutDir, filepath.Join(p.RootDir, "retained-out")))
		makeSnapshotJunction(t, p.OutDir, outside)
		writeSnapshotFile(t, outside, "report.md", "hello\n")
		writeSnapshotFile(t, outside, "result.json", string(appendix(t, "C.1")))
		zero := 0
		calls := 0
		_, e := CollectFinalResult(context.Background(), s, p, domain.CLIOutput{ExitCode: &zero, Stop: domain.StopResult{ConfirmedStopped: true}}, "", "", o, b.DB, candidateFunc(func(context.Context, domain.Candidate) (domain.CommitResult, error) {
			calls++
			return domain.CommitResult{}, nil
		}))
		if e == nil || calls != 0 {
			t.Fatal("accepted junction candidate")
		}
	})
}
