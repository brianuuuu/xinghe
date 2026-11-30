//go:build windows

package store

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func TestRestoreWindowsJunctionAndCaseAliases(t *testing.T) {
	m, _, root := backupFixture(t)
	ctx := context.Background()
	if _, err := m.CreateBackup(ctx, "safe", "admin", "junction guard"); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "junction")
	// Creating a directory junction needs no symbolic-link privilege. The entire
	// isolated fixture, including the junction, is retained; nothing is deleted.
	output, err := exec.Command("cmd.exe", "/c", "mklink", "/J", alias, m.dataDir).CombinedOutput()
	if err != nil {
		t.Fatalf("create test junction: %v: %s", err, output)
	}
	for _, dst := range []string{alias, filepath.Join(alias, "new"), strings.ToUpper(m.dataDir)} {
		_, err = m.RestoreBackup(ctx, "safe", dst, true, "admin")
		backupWantError(t, err, domain.ErrInvalidRequest)
	}
}
