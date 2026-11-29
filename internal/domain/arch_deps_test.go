package domain_test

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var allowedDependencies = map[string][]string{
	"cmd/xinghe": {"server", "docflow", "runtime", "store"},
	"server":     {"docflow", "runtime", "store", "domain"},
	"docflow":    {"assistant", "star", "member", "store", "domain"},
	"runtime":    {"store", "domain"},
	"assistant":  {"domain"}, "star": {"domain"}, "member": {"domain"},
	"store": {"domain"}, "domain": {},
}

func moduleOwner(path string) string {
	if path == "cmd/xinghe" || strings.HasPrefix(path, "cmd/xinghe/") {
		return "cmd/xinghe"
	}
	if strings.HasPrefix(path, "internal/") {
		return strings.Split(strings.TrimPrefix(path, "internal/"), "/")[0]
	}
	return ""
}

// Both real source files and synthetic negative fixtures use this parser/checker.
// Parsing imports without build filtering also covers Windows and future tags.
func checkDependencies(module, sourcePath string, source []byte) error {
	f, err := parser.ParseFile(token.NewFileSet(), sourcePath, source, parser.ImportsOnly)
	if err != nil {
		return err
	}
	owner := moduleOwner(filepath.ToSlash(filepath.Dir(sourcePath)))
	for _, imp := range f.Imports {
		imported, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(imported, module+"/") {
			continue
		}
		targetPath := strings.TrimPrefix(imported, module+"/")
		target := moduleOwner(targetPath)
		_, knownSource := allowedDependencies[owner]
		_, knownTarget := allowedDependencies[target]
		allowed := false
		if knownSource && knownTarget {
			// Subpackages belong to their top-level layer, but domain remains pure.
			allowed = owner == target && owner != "domain" && targetPath != "internal/"+owner && targetPath != owner
			// External tests may import the package under test, never another layer.
			if owner == target && strings.HasSuffix(sourcePath, "_test.go") && f.Name.Name == owner+"_test" && targetPath == "internal/"+owner {
				allowed = true
			}
			for _, dependency := range allowedDependencies[owner] {
				if target == dependency {
					allowed = true
				}
			}
		}
		if !allowed {
			return fmt.Errorf("%s: forbidden internal import %s -> %s (%s)", sourcePath, owner, target, imported)
		}
	}
	return nil
}

func TestRepositoryDependencyDAG(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(mod))
	if len(fields) < 2 || fields[0] != "module" {
		t.Fatal("cannot find module declaration")
	}
	count := 0
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", ".xinghe", "node_modules", "vendor":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		count++
		if err := checkDependencies(fields[1], rel, source); err != nil {
			t.Error(err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		t.Fatal("no Go sources scanned")
	}
}

func TestDependencyAllowlist(t *testing.T) {
	// Independent specification ensures exactly the contract's 19 edges are allowed.
	edges := []string{
		"cmd/xinghe:server", "cmd/xinghe:docflow", "cmd/xinghe:runtime", "cmd/xinghe:store",
		"server:docflow", "server:runtime", "server:store", "server:domain",
		"docflow:assistant", "docflow:star", "docflow:member", "docflow:store", "docflow:domain",
		"runtime:store", "runtime:domain", "assistant:domain", "star:domain", "member:domain", "store:domain",
	}
	expected := make(map[string]bool)
	for _, edge := range edges {
		expected[edge] = true
	}
	count := 0
	for _, targets := range allowedDependencies {
		count += len(targets)
	}
	if count != 19 {
		t.Fatalf("got %d edges, want 19", count)
	}
	for source := range allowedDependencies {
		for target := range allowedDependencies {
			path := "internal/" + source
			if source == "cmd/xinghe" {
				path = source
			}
			targetPath := "internal/" + target
			if target == "cmd/xinghe" {
				targetPath = target
			}
			t.Run(source+"_to_"+target, func(t *testing.T) {
				code := []byte("package fixture\nimport _ \"example.test/x/" + targetPath + "\"")
				err := checkDependencies("example.test/x", path+"/fixture.go", code)
				if (err == nil) != expected[source+":"+target] {
					t.Fatalf("unexpected dependency result: %v", err)
				}
				if err != nil && (!strings.Contains(err.Error(), source) || !strings.Contains(err.Error(), target)) {
					t.Fatalf("unclear error: %v", err)
				}
			})
		}
	}
}

func TestDependencySubpackagesAndUnknownModules(t *testing.T) {
	for _, tc := range []struct {
		source, target string
		valid          bool
	}{
		{"internal/server/http", "internal/store/read", true},
		{"internal/runtime/cli", "internal/docflow/submit", false},
		{"internal/docflow/submit", "internal/runtime/cli", false},
		{"internal/store/read", "internal/server/http", false},
		{"internal/domain/value", "internal/store", false},
		{"internal/domain", "internal/domain/value", false},
		{"internal/star/route", "internal/store/read", false},
		{"cmd/xinghe/wiring", "internal/domain", false},
		{"internal/new", "internal/domain", false},
		{"internal/server", "internal/new", false},
		{"cmd/other", "internal/store", false},
		{"internal/server", "internal/server/http", true},
	} {
		t.Run(tc.source+"_to_"+tc.target, func(t *testing.T) {
			err := checkDependencies("example.test/x", tc.source+"/fixture.go", []byte("package fixture\nimport _ \"example.test/x/"+tc.target+"\""))
			if (err == nil) != tc.valid {
				t.Fatalf("unexpected result: %v", err)
			}
		})
	}
	if err := checkDependencies("example.test/x", "internal/domain/f.go", []byte("package fixture\nimport \"strings\"")); err != nil {
		t.Fatal(err)
	}
	if err := checkDependencies("example.test/x", "internal/domain/f.go", []byte("not go")); err == nil {
		t.Fatal("invalid source accepted")
	}
}
