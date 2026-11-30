//go:build windows

package store

import (
	"github.com/brianuuuu/xinghe/internal/domain"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBindingWindowsJunctionAndCaseAliases(t *testing.T) {
	root, err := os.MkdirTemp("", "xinghe-binding-alias-")
	must(t, err)
	t.Log("retained junction fixture:", root)
	data := filepath.Join(root, ".xinghe")
	must(t, os.MkdirAll(filepath.Join(data, "child"), 0700))
	alias := filepath.Join(root, "alias")
	output, err := exec.Command("cmd.exe", "/c", "mklink", "/J", alias, data).CombinedOutput()
	if err != nil {
		t.Fatalf("junction: %v: %s", err, output)
	}
	for _, path := range []string{alias, filepath.Join(alias, "child"), strings.ToUpper(data), root} {
		_, err = ResolveProjectWorkdir(path, data)
		codeIs(t, err, domain.ErrInvalidRequest)
	}
	work := filepath.Join(root, "work")
	must(t, os.Mkdir(work, 0700))
	canonical, err := ResolveProjectWorkdir(work, data)
	must(t, err)
	upper, err := ResolveProjectWorkdir(strings.ToUpper(work), data)
	must(t, err)
	if canonical != upper {
		t.Fatalf("case alias differs: %s / %s", canonical, upper)
	}
}
