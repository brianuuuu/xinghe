package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"github.com/git-pkgs/gitignore"
)

type SnapshotBudget struct {
	MaxFiles, MaxFileBytes, MaxTotalBytes int64
	MaxDuration                           time.Duration
}

func defaultBudget(b SnapshotBudget) SnapshotBudget {
	if b.MaxFiles == 0 {
		b.MaxFiles = 100000
	}
	if b.MaxFileBytes == 0 {
		b.MaxFileBytes = 50 << 20
	}
	if b.MaxTotalBytes == 0 {
		b.MaxTotalBytes = 2 << 30
	}
	if b.MaxDuration == 0 {
		b.MaxDuration = 120 * time.Second
	}
	return b
}
func snapshotError(message string) error {
	return &domain.AppError{Code: domain.ErrSnapshotAborted, Message: message}
}
func inputChanged() error {
	return &domain.AppError{Code: domain.ErrInputChanged, Message: "frozen filter sources changed"}
}
func hashBytes(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

var sensitiveRules = []string{".env", ".env.*", "*.pem", "*.key", "*.p12", "*.pfx", "id_rsa", "id_ed25519", "*credentials*.json", "*secret*", ".npmrc", ".netrc", "bootstrap.credential"}

func sensitive(p string) bool {
	for _, part := range strings.Split(strings.ToLower(p), "/") {
		for _, rule := range sensitiveRules {
			if ok, _ := path.Match(rule, part); ok {
				return true
			}
		}
	}
	return false
}
func hardExcluded(name string, dir bool) bool {
	return strings.EqualFold(name, ".git") || dir && strings.EqualFold(name, ".xinghe")
}
func rootIdentity(root string) (domain.RootIdentity, error) {
	i, err := os.Lstat(root)
	if err != nil || !i.IsDir() || linkLike(root, i) {
		return domain.RootIdentity{}, snapshotError("unsafe snapshot root")
	}
	f, err := os.Open(root)
	if err != nil {
		return domain.RootIdentity{}, snapshotError("cannot open snapshot root")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(i, opened) {
		return domain.RootIdentity{}, snapshotError("snapshot root replaced")
	}
	d, id, _, err := handleIdentity(f)
	if err != nil {
		return domain.RootIdentity{}, snapshotError("cannot identify snapshot root")
	}
	current, err := os.Lstat(root)
	if err != nil || linkLike(root, current) || !os.SameFile(opened, current) {
		return domain.RootIdentity{}, snapshotError("snapshot root replaced")
	}
	return domain.RootIdentity{Path: root, Device: d, FileID: id}, nil
}

// FreezeFilterPolicy never uses repository discovery, global Git configuration or Git commands.
func FreezeFilterPolicy(ctx context.Context, root, dataDir string, bindingVersion int64, projectExcludes []string, budget SnapshotBudget, objects store.ObjectStore) (domain.FilterPolicy, error) {
	if root == "" {
		return domain.FilterPolicy{Mode: "none"}, nil
	}
	root, err := store.ResolveProjectWorkdir(root, dataDir)
	if err != nil {
		return domain.FilterPolicy{}, err
	}
	identity, err := rootIdentity(root)
	if err != nil {
		return domain.FilterPolicy{}, err
	}
	b := defaultBudget(budget)
	p := domain.FilterPolicy{Mode: "workdir", EngineVersion: "1", CaseInsensitive: goruntime.GOOS == "windows", RootIdentity: identity, BindingVersion: bindingVersion, ExcludeRules: append([]string{}, projectExcludes...), HardExcludes: []string{".git", ".xinghe/"}, SensitiveRules: append([]string{}, sensitiveRules...), MaxFiles: b.MaxFiles, MaxFileBytes: b.MaxFileBytes, MaxTotalBytes: b.MaxTotalBytes, MaxDuration: b.MaxDuration, GitignoreRefs: []domain.ArtifactRef{}}
	ctx, cancel := context.WithTimeout(ctx, p.MaxDuration)
	defer cancel()
	sources, err := filterSources(ctx, root, p)
	if err != nil {
		return domain.FilterPolicy{}, err
	}
	for _, source := range sources {
		ref, err := objects.PutVerified(ctx, bytes.NewReader(source.data), domain.ObjectExpectation{SHA256: source.hash})
		if err != nil {
			return domain.FilterPolicy{}, err
		}
		p.GitignoreRefs = append(p.GitignoreRefs, domain.ArtifactRef{Path: source.path, Object: ref})
	}
	if _, _, err = frozenMatchers(ctx, p, objects); err != nil {
		return domain.FilterPolicy{}, err
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return domain.FilterPolicy{}, err
	}
	p.PolicyHash = hashBytes(raw)
	if err = VerifyFilterSources(ctx, root, p); err != nil {
		return domain.FilterPolicy{}, err
	}
	return p, nil
}

type filterSource struct {
	path, hash string
	data       []byte
}

func filterSources(ctx context.Context, root string, p domain.FilterPolicy) ([]filterSource, error) {
	sources := []filterSource{}
	var count, total int64
	err := filepath.Walk(root, func(full string, info os.FileInfo, err error) error {
		if err != nil {
			return snapshotError("cannot enumerate filter sources")
		}
		if ctx.Err() != nil {
			return snapshotError("filter budget or cancellation")
		}
		if full == root {
			return nil
		}
		if hardExcluded(info.Name(), info.IsDir()) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if linkLike(full, info) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, full)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if domain.ValidateRelativeSafePath(rel) != nil {
			return snapshotError("unsafe filter path")
		}
		if info.IsDir() {
			return nil
		}
		count++
		if count > p.MaxFiles {
			return snapshotError("filter file budget exceeded")
		}
		isIgnore := info.Name() == ".gitignore" || p.CaseInsensitive && strings.EqualFold(info.Name(), ".gitignore")
		if !isIgnore || sensitive(rel) {
			return nil
		}
		if info.Size() > p.MaxFileBytes || total+info.Size() > p.MaxTotalBytes {
			return snapshotError("filter byte budget exceeded")
		}
		var buf bytes.Buffer
		_, err = readStable(ctx, full, info, p.MaxFileBytes, func(r io.Reader) (string, error) { _, e := io.Copy(&buf, r); return hashBytes(buf.Bytes()), e })
		if err != nil {
			return err
		}
		total += int64(buf.Len())
		sources = append(sources, filterSource{rel, hashBytes(buf.Bytes()), buf.Bytes()})
		return nil
	})
	sort.Slice(sources, func(i, j int) bool { return sources[i].path < sources[j].path })
	return sources, err
}

func VerifyFilterSources(ctx context.Context, root string, p domain.FilterPolicy) error {
	if p.Mode == "none" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, p.MaxDuration)
	defer cancel()
	id, err := rootIdentity(root)
	if err != nil || id != p.RootIdentity {
		return inputChanged()
	}
	sources, err := filterSources(ctx, root, p)
	if err != nil {
		return err
	}
	if len(sources) != len(p.GitignoreRefs) {
		return inputChanged()
	}
	for i, source := range sources {
		if source.path != p.GitignoreRefs[i].Path || source.hash != p.GitignoreRefs[i].Object.SHA256 {
			return inputChanged()
		}
	}
	return nil
}

func frozenMatchers(ctx context.Context, p domain.FilterPolicy, objects store.ObjectStore) (*gitignore.Matcher, *gitignore.Matcher, error) {
	// Empty root is essential: New(nonempty) consults Git global excludes.
	project, ignores := gitignore.New(""), gitignore.New("")
	rules := strings.Join(p.ExcludeRules, "\n")
	if p.CaseInsensitive {
		rules = strings.ToLower(rules)
	}
	project.AddPatterns([]byte(rules), "")
	for _, ref := range p.GitignoreRefs {
		f, err := objects.OpenVerified(ctx, ref.Object)
		if err != nil {
			return nil, nil, err
		}
		raw, err := io.ReadAll(io.LimitReader(f, p.MaxFileBytes+1))
		f.Close()
		if err != nil || int64(len(raw)) > p.MaxFileBytes {
			return nil, nil, snapshotError("invalid frozen filter object")
		}
		dir := path.Dir(ref.Path)
		if dir == "." {
			dir = ""
		}
		if p.CaseInsensitive {
			raw = bytes.ToLower(raw)
			dir = strings.ToLower(dir)
		}
		ignores.AddPatterns(raw, dir)
	}
	if len(project.Errors()) != 0 || len(ignores.Errors()) != 0 {
		return nil, nil, snapshotError("invalid exclusion pattern")
	}
	return project, ignores, nil
}
func ignoredBy(m *gitignore.Matcher, rel string, dir bool) bool {
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		if m.MatchPath(strings.Join(parts[:i], "/"), true) {
			return true
		}
	}
	return m.MatchPath(rel, dir)
}
