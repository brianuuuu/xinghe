package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func policyDigest(t *testing.T, p domain.FilterPolicy) string {
	t.Helper()
	raw, e := json.Marshal(p)
	schedulerMust(t, e)
	return hashBytes(raw)
}
func snapshotCode(t *testing.T, err error, code domain.ErrorCode) {
	t.Helper()
	var app *domain.AppError
	if !errors.As(err, &app) || app.Code != code {
		t.Fatalf("want %s, got %v", code, err)
	}
}
func writeSnapshotFile(t *testing.T, root, p, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(p))
	schedulerMust(t, os.MkdirAll(filepath.Dir(full), 0700))
	schedulerMust(t, os.WriteFile(full, []byte(content), 0600))
}
func snapshotFixture(t *testing.T) (string, string, *store.FileObjects) {
	t.Helper()
	root, data := t.TempDir(), t.TempDir()
	objects, e := store.NewObjectStore(data)
	schedulerMust(t, e)
	return root, data, objects
}
func freezeTest(t *testing.T, root, data string, b SnapshotBudget, objects store.ObjectStore) domain.FilterPolicy {
	t.Helper()
	p, e := FreezeFilterPolicy(context.Background(), root, data, 1, nil, b, objects)
	schedulerMust(t, e)
	return p
}
func captureTest(t *testing.T, root string, p domain.FilterPolicy, objects store.ObjectStore) SnapshotResult {
	t.Helper()
	s, e := CaptureSnapshot(context.Background(), root, p, objects)
	schedulerMust(t, e)
	return s
}
func TestSnapshotNone(t *testing.T) {
	p, e := FreezeFilterPolicy(context.Background(), "", "", 0, nil, SnapshotBudget{}, nil)
	schedulerMust(t, e)
	s, e := CaptureSnapshot(context.Background(), "", p, nil)
	schedulerMust(t, e)
	d, e := CompareSnapshots(context.Background(), "", "", nil, nil, false)
	schedulerMust(t, e)
	if p.Mode != "none" || s.Mode != "none" || s.ManifestHash != "" || s.ObservedGitHead != "" || d.BaseSnapshotHash != "" || d.ResultSnapshotHash != "" || d.PatchObjectHash != "" {
		t.Fatal("none mode performed directory work")
	}
}
func TestSnapshotDirectoryPipeline(t *testing.T) {
	for _, git := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "git"}[git], func(t *testing.T) {
			root, data, objects := snapshotFixture(t)
			if git {
				writeSnapshotFile(t, root, ".git/HEAD", "ref: refs/heads/main\n")
				writeSnapshotFile(t, root, "nested/.git/config", "private")
			}
			for p, v := range map[string]string{"modify.txt": "old\n", "delete.txt": "delete\n", "rename.txt": "rename\n", "Case.txt": "case\n", "binary.bin": "\x00old", "mode.txt": "mode\n", "type.txt": "type\n"} {
				writeSnapshotFile(t, root, p, v)
			}
			p := freezeTest(t, root, data, SnapshotBudget{}, objects)
			w0 := captureTest(t, root, p, objects)
			writeSnapshotFile(t, root, "modify.txt", "new\n")
			writeSnapshotFile(t, root, "add.txt", "added\n")
			writeSnapshotFile(t, root, "binary.bin", "\x00new")
			schedulerMust(t, os.Remove(filepath.Join(root, "delete.txt")))
			schedulerMust(t, os.Rename(filepath.Join(root, "rename.txt"), filepath.Join(root, "renamed.txt")))
			schedulerMust(t, os.Rename(filepath.Join(root, "Case.txt"), filepath.Join(root, "case.txt")))
			schedulerMust(t, os.Chmod(filepath.Join(root, "mode.txt"), 0400))
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, "mode.txt"), 0600) })
			schedulerMust(t, os.Remove(filepath.Join(root, "type.txt")))
			schedulerMust(t, os.Mkdir(filepath.Join(root, "type.txt"), 0700))
			w1 := captureTest(t, root, p, objects)
			d, e := CompareSnapshots(context.Background(), w0.ManifestHash, w1.ManifestHash, objects, []string{"*"}, goruntime.GOOS == "windows")
			schedulerMust(t, e)
			counts := map[string]int{}
			binary := false
			for _, c := range d.Changes {
				counts[c.Kind]++
				binary = binary || c.Binary
			}
			if counts["added"] != 1 || counts["deleted"] != 1 || counts["modified"] != 3 || counts["renamed"] != 2 || counts["mode_changed"] != 1 || !binary {
				t.Fatalf("incorrect diff: %+v", d.Changes)
			}
			f, e := objects.OpenVerified(context.Background(), domain.ObjectRef{SHA256: d.PatchObjectHash})
			schedulerMust(t, e)
			raw, e := io.ReadAll(f)
			f.Close()
			schedulerMust(t, e)
			for _, s := range []string{"--- a/modify.txt", "+++ b/modify.txt", "-old", "+new", "Binary files differ", "rename from Case.txt", "old mode"} {
				if !strings.Contains(string(raw), s) {
					t.Fatalf("missing patch %q: %s", s, raw)
				}
			}
			if git {
				writeSnapshotFile(t, root, ".git/HEAD", "ref: refs/heads/other\n")
				w2 := captureTest(t, root, p, objects)
				if w2.ManifestHash != w1.ManifestHash || w2.ObservedGitHead == w1.ObservedGitHead {
					t.Fatal("HEAD affected manifest or was not observed")
				}
			}
			for _, e := range w1.Manifest.Entries {
				if strings.Contains(e.Path, ".git") {
					t.Fatal("git metadata captured")
				}
			}
		})
	}
}
func TestFrozenGitignoreAndSensitive(t *testing.T) {
	root, data, objects := snapshotFixture(t)
	writeSnapshotFile(t, root, ".gitignore", "*.log\n!keep.log\n/root-only.txt\ncache/\n!.env\n")
	writeSnapshotFile(t, root, "sub/.gitignore", "/local.txt\n!nested.log\n")
	files := map[string]string{"drop.log": "drop", "keep.log": "keep", "root-only.txt": "root", "sub/root-only.txt": "nested", "sub/local.txt": "local", "sub/nested.log": "nested log", "cache/file.txt": "cache", ".env": "unique secret env", "cert.pem": "unique secret pem", "id_rsa": "unique secret rsa", "sub/.xinghe/runtime.txt": "hard excluded", "sub/.git": "git link file"}
	for p, v := range files {
		writeSnapshotFile(t, root, p, v)
	}
	p := freezeTest(t, root, data, SnapshotBudget{}, objects)
	w0 := captureTest(t, root, p, objects)
	have := map[string]bool{}
	for _, e := range w0.Manifest.Entries {
		have[e.Path] = true
	}
	for _, s := range []string{"keep.log", "sub/root-only.txt", "sub/nested.log", ".gitignore", "sub/.gitignore"} {
		if !have[s] {
			t.Fatalf("missing %s", s)
		}
	}
	for _, s := range []string{"drop.log", "root-only.txt", "sub/local.txt", "cache/file.txt", ".env", "cert.pem", "id_rsa", "sub/.xinghe/runtime.txt", "sub/.git"} {
		if have[s] {
			t.Fatalf("unexpected %s", s)
		}
	}
	for _, s := range []string{".env", "cert.pem", "id_rsa"} {
		if _, e := os.Stat(filepath.Join(data, "objects", hashBytes([]byte(files[s])))); !os.IsNotExist(e) {
			t.Fatal("sensitive bytes persisted", s)
		}
	}
	writeSnapshotFile(t, root, ".env", "changed secret")
	w1 := captureTest(t, root, p, objects)
	d, e := CompareSnapshots(context.Background(), w0.ManifestHash, w1.ManifestHash, objects, []string{"*", "sub/**"}, false)
	snapshotCode(t, e, domain.ErrFileScopeViolation)
	if len(d.Violations) == 0 || d.Violations[0].Path != ".env" {
		t.Fatalf("missing sensitive violation: %+v", d.Violations)
	}
}
func TestFilterSourcesChanged(t *testing.T) {
	for _, action := range []string{"modify", "add", "delete"} {
		t.Run(action, func(t *testing.T) {
			root, data, objects := snapshotFixture(t)
			writeSnapshotFile(t, root, ".gitignore", "*.log\n")
			p := freezeTest(t, root, data, SnapshotBudget{}, objects)
			switch action {
			case "modify":
				writeSnapshotFile(t, root, ".gitignore", "*.txt\n")
			case "add":
				writeSnapshotFile(t, root, "new/.gitignore", "*.txt\n")
			case "delete":
				schedulerMust(t, os.Remove(filepath.Join(root, ".gitignore")))
			}
			snapshotCode(t, VerifyFilterSources(context.Background(), root, p), domain.ErrInputChanged)
			_, e := CaptureSnapshot(context.Background(), root, p, objects)
			snapshotCode(t, e, domain.ErrInputChanged)
		})
	}
}
func TestScopeViolationPreservesWorkdir(t *testing.T) {
	root, data, objects := snapshotFixture(t)
	writeSnapshotFile(t, root, "allowed.txt", "one")
	writeSnapshotFile(t, root, "outside.txt", "two")
	p := freezeTest(t, root, data, SnapshotBudget{}, objects)
	w0 := captureTest(t, root, p, objects)
	schedulerMust(t, os.Rename(filepath.Join(root, "outside.txt"), filepath.Join(root, "inside.txt")))
	writeSnapshotFile(t, root, "allowed.txt", "changed")
	w1 := captureTest(t, root, p, objects)
	d, e := CompareSnapshots(context.Background(), w0.ManifestHash, w1.ManifestHash, objects, []string{"allowed.txt", "inside.txt"}, false)
	snapshotCode(t, e, domain.ErrFileScopeViolation)
	if len(d.Violations) != 1 || d.Violations[0].Path != "outside.txt" {
		t.Fatalf("rename old path escaped scope check: %+v", d.Violations)
	}
	b, e := os.ReadFile(filepath.Join(root, "allowed.txt"))
	schedulerMust(t, e)
	if string(b) != "changed" {
		t.Fatal("workdir rolled back")
	}
	if _, e = os.Stat(filepath.Join(root, "inside.txt")); e != nil {
		t.Fatal("rename rolled back")
	}
	_, e = CompareSnapshots(context.Background(), w0.ManifestHash, w1.ManifestHash, objects, nil, false)
	snapshotCode(t, e, domain.ErrFileScopeViolation)
	_, e = CompareSnapshots(context.Background(), w0.ManifestHash, w1.ManifestHash, objects, []string{"*"}, false)
	schedulerMust(t, e)
	for _, c := range []struct {
		p        string
		s        []string
		ci, want bool
	}{{"DIR/a.txt", []string{"dir/*"}, true, true}, {"dir/sub/a", []string{"dir/*"}, false, false}, {"dir/sub/a", []string{"dir/**"}, false, true}, {"dir2/a", []string{"dir/**"}, false, false}} {
		if scopeAllows(c.p, c.s, c.ci) != c.want {
			t.Fatalf("scope mismatch %+v", c)
		}
	}
}

type captureHookObjects struct {
	store.ObjectStore
	hook func()
	once bool
}

func (o *captureHookObjects) PutVerified(ctx context.Context, r io.Reader, e domain.ObjectExpectation) (domain.ObjectRef, error) {
	ref, err := o.ObjectStore.PutVerified(ctx, r, e)
	if !o.once {
		o.once = true
		o.hook()
	}
	return ref, err
}
func TestSnapshotBudgetsAndConcurrentChanges(t *testing.T) {
	for _, kind := range []string{"files", "single", "total", "timeout", "cancel", "modify", "add", "delete", "symlink", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			root, data, objects := snapshotFixture(t)
			writeSnapshotFile(t, root, "a.txt", "1234")
			writeSnapshotFile(t, root, "b.txt", "5678")
			b := SnapshotBudget{}
			switch kind {
			case "single":
				b.MaxFileBytes = 3
			case "total":
				b.MaxTotalBytes = 7
			}
			p := freezeTest(t, root, data, b, objects)
			if kind == "files" {
				writeSnapshotFile(t, root, "c.txt", "extra")
				p.MaxFiles = 2
			}
			if kind == "timeout" {
				p.MaxDuration = time.Nanosecond
			}
			// Re-freeze the policy hash for intentionally configured smaller test budgets.
			if kind == "files" || kind == "timeout" {
				p.PolicyHash = ""
				p.PolicyHash = policyDigest(t, p)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if kind == "cancel" {
				cancel()
			}
			var target store.ObjectStore = objects
			if kind == "modify" || kind == "add" || kind == "delete" {
				target = &captureHookObjects{ObjectStore: objects, hook: func() {
					switch kind {
					case "modify":
						writeSnapshotFile(t, root, "a.txt", "ABCD")
					case "add":
						writeSnapshotFile(t, root, "c.txt", "new")
					case "delete":
						schedulerMust(t, os.Remove(filepath.Join(root, "b.txt")))
					}
				}}
			}
			if kind == "symlink" {
				if e := os.Symlink(data, filepath.Join(root, "escape")); e != nil {
					t.Skipf("symlink unavailable: %v", e)
				}
			}
			if kind == "hardlink" {
				schedulerMust(t, os.Link(filepath.Join(root, "a.txt"), filepath.Join(root, "hard")))
			}
			result, e := CaptureSnapshot(ctx, root, p, target)
			snapshotCode(t, e, domain.ErrSnapshotAborted)
			if result.ManifestHash != "" {
				t.Fatal("aborted snapshot exposed manifest")
			}
		})
	}
}

func TestProjectExcludesHardRulesAndFrozenBytes(t *testing.T) {
	root, data, objects := snapshotFixture(t)
	t.Setenv("PATH", "") // No Git executable may be needed even for nested repositories.
	writeSnapshotFile(t, root, ".gitignore", "!project.txt\n!.git/\n!.xinghe/\n!private.key\n")
	writeSnapshotFile(t, root, "project.txt", "project excluded body")
	writeSnapshotFile(t, root, ".git/config", "git body")
	writeSnapshotFile(t, root, ".xinghe/data", "runtime body")
	writeSnapshotFile(t, root, "private.key", "key body")
	writeSnapshotFile(t, root, "a/z.txt", "z")
	writeSnapshotFile(t, root, "a.txt", "a")
	p, e := FreezeFilterPolicy(context.Background(), root, data, 3, []string{"project.txt"}, SnapshotBudget{}, objects)
	schedulerMust(t, e)
	if len(p.GitignoreRefs) != 1 || p.BindingVersion != 3 || p.RootIdentity.Device == "" || p.RootIdentity.FileID == "" {
		t.Fatalf("incomplete policy: %+v", p)
	}
	raw, e := os.ReadFile(filepath.Join(root, ".gitignore"))
	schedulerMust(t, e)
	if p.GitignoreRefs[0].Object.SHA256 != hashBytes(raw) {
		t.Fatal("frozen bytes differ")
	}
	w0 := captureTest(t, root, p, objects)
	prev := ""
	for _, entry := range w0.Manifest.Entries {
		if entry.Path <= prev {
			t.Fatal("manifest is not slash-path sorted")
		}
		prev = entry.Path
		if entry.Path == "project.txt" || entry.Path == "private.key" || strings.Contains(entry.Path, ".git/") || strings.Contains(entry.Path, ".xinghe/") {
			t.Fatal("exclusion bypass", entry.Path)
		}
	}
	writeSnapshotFile(t, root, "project.txt", "touched excluded file")
	w1 := captureTest(t, root, p, objects)
	d, e := CompareSnapshots(context.Background(), w0.ManifestHash, w1.ManifestHash, objects, []string{"*", "a/**"}, false)
	snapshotCode(t, e, domain.ErrFileScopeViolation)
	if len(d.Violations) != 1 || d.Violations[0].Reason != "excluded path touched" {
		t.Fatalf("missing excluded fingerprint gate: %+v", d.Violations)
	}
}

func TestSensitivePatternsNeverPersist(t *testing.T) {
	root, data, objects := snapshotFixture(t)
	names := []string{".env", ".env.local", "cert.pem", "private.key", "cert.p12", "cert.pfx", "id_rsa", "id_ed25519", "mycredentials-dev.json", "my-secret.txt", ".npmrc", ".netrc", "bootstrap.credential"}
	for _, p := range names {
		writeSnapshotFile(t, root, p, "credential body for "+p)
	}
	p := freezeTest(t, root, data, SnapshotBudget{}, objects)
	w0 := captureTest(t, root, p, objects)
	if len(w0.Manifest.SensitiveFingerprints) != len(names) || len(w0.Manifest.Entries) != 0 {
		t.Fatalf("sensitive manifest: %+v", w0.Manifest)
	}
	for _, p := range names {
		if _, e := os.Stat(filepath.Join(data, "objects", hashBytes([]byte("credential body for "+p)))); !os.IsNotExist(e) {
			t.Fatal("credential persisted", p)
		}
	}
	schedulerMust(t, os.Remove(filepath.Join(root, "id_rsa")))
	writeSnapshotFile(t, root, "new-secret.txt", "new")
	w1 := captureTest(t, root, p, objects)
	d, e := CompareSnapshots(context.Background(), w0.ManifestHash, w1.ManifestHash, objects, []string{"*"}, false)
	snapshotCode(t, e, domain.ErrFileScopeViolation)
	if len(d.Violations) != 2 {
		t.Fatalf("missing sensitive add/delete: %+v", d.Violations)
	}
}

func TestFilterChangedDuringCapture(t *testing.T) {
	for _, action := range []string{"modify", "add", "delete"} {
		t.Run(action, func(t *testing.T) {
			root, data, objects := snapshotFixture(t)
			writeSnapshotFile(t, root, ".gitignore", "*.log\n")
			writeSnapshotFile(t, root, "a.txt", "data")
			p := freezeTest(t, root, data, SnapshotBudget{}, objects)
			target := &captureHookObjects{ObjectStore: objects, hook: func() {
				switch action {
				case "modify":
					writeSnapshotFile(t, root, ".gitignore", "*.txt\n")
				case "add":
					writeSnapshotFile(t, root, "nested/.gitignore", "*.txt\n")
				case "delete":
					// Windows keeps the current read handle open; remove a different source.
					schedulerMust(t, os.Remove(filepath.Join(root, "nested", ".gitignore")))
				}
			}}
			if action == "delete" {
				writeSnapshotFile(t, root, "nested/.gitignore", "*.tmp\n")
				p = freezeTest(t, root, data, SnapshotBudget{}, objects)
			}
			result, e := CaptureSnapshot(context.Background(), root, p, target)
			snapshotCode(t, e, domain.ErrInputChanged)
			if result.ManifestHash != "" {
				t.Fatal("changed filters produced a manifest")
			}
		})
	}
}
