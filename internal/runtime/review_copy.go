package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

type ReviewCopyPaths struct {
	ReviewCopyDir string            `json:"review_copy"`
	TestCopyDir   string            `json:"test_copy"`
	SnapshotHash  string            `json:"w1_manifest_hash"`
	ManifestPath  string            `json:"w1_manifest_path"`
	DiffPatchPath string            `json:"diff_patch_path"`
	FileCount     int               `json:"file_count"`
	EntryHashes   map[string]string `json:"-"`
	dirs          []string
	rootIDs       []string
}

func loadReviewManifest(ctx context.Context, objects store.ObjectStore, sub domain.Submission) (SnapshotManifest, int64, error) {
	var manifest SnapshotManifest
	var raw bytes.Buffer
	n, err := readContextObject(ctx, objects, domain.ObjectRef{SHA256: sub.ResultSnapshotHash}, &raw)
	if err != nil {
		return manifest, 0, contextBaselineError("review frozen manifest unavailable", err)
	}
	if hashBytes(raw.Bytes()) != sub.ResultSnapshotHash {
		return manifest, 0, contextBaselineError("review frozen manifest hash mismatch", nil)
	}
	if err = json.Unmarshal(raw.Bytes(), &manifest); err != nil || manifest.SchemaVersion != 1 ||
		domain.ValidateSHA256Hex(manifest.PolicyHash) != nil || manifest.PolicyHash != sub.FilterPolicy.PolicyHash {
		return manifest, 0, contextBaselineError("invalid review frozen manifest", err)
	}
	return manifest, n, nil
}

func MaterializeReviewCopies(ctx context.Context, objects store.ObjectStore, targetSubmission domain.Submission, draftPaths RunDraftPaths) (ReviewCopyPaths, error) {
	copies, err := materializeReviewCopies(ctx, objects, targetSubmission, draftPaths)
	if err != nil {
		return ReviewCopyPaths{}, contextBaselineError("cannot materialize frozen review copies", err)
	}
	return copies, nil
}

func materializeReviewCopies(ctx context.Context, objects store.ObjectStore, sub domain.Submission, draft RunDraftPaths) (ReviewCopyPaths, error) {
	copies := ReviewCopyPaths{SnapshotHash: sub.ResultSnapshotHash, EntryHashes: map[string]string{}}
	if !filepath.IsAbs(draft.RootDir) || filepath.Base(filepath.Dir(draft.RootDir)) != "drafts" ||
		draft.InDir != filepath.Join(draft.RootDir, "in") {
		return copies, fmt.Errorf("invalid review draft root")
	}
	ids, err := safeDirs(draft.InDir, draft.RootDir)
	if err != nil {
		return copies, err
	}
	root, err := os.OpenRoot(draft.RootDir)
	if err != nil {
		return copies, err
	}
	defer root.Close()
	if err = checkReviewDirs(draft.InDir, draft.RootDir, ids); err != nil {
		return copies, err
	}
	if sub.ResultSnapshotHash != "" {
		manifest, _, err := loadReviewManifest(ctx, objects, sub)
		if err != nil {
			return copies, err
		}
		copies.dirs, err = reviewManifestPaths(ctx, manifest.Entries, copies.EntryHashes)
		if err != nil {
			return copies, err
		}
		copies.FileCount = len(copies.EntryHashes)
		copies.ReviewCopyDir = filepath.Join(draft.RootDir, "review_copy")
		copies.TestCopyDir = filepath.Join(draft.RootDir, "test_copy")
		if err = writeReviewTree(ctx, objects, root, "review_copy", copies.dirs, manifest.Entries, true); err != nil {
			return copies, err
		}
		copies.rootIDs, err = safeDirs(copies.ReviewCopyDir, draft.RootDir)
		if err != nil {
			return copies, err
		}
		if err = writeReviewTree(ctx, objects, root, "test_copy", copies.dirs, manifest.Entries, false); err != nil {
			return copies, err
		}
		// Expose the frozen reviewable entries without the original root or
		// fingerprint metadata for excluded files.
		copies.ManifestPath = filepath.Join(draft.InDir, "w1_manifest.json")
		if err = writeReviewJSON(root, "in/w1_manifest.json", struct {
			SchemaVersion int             `json:"schema_version"`
			PolicyHash    string          `json:"policy_hash"`
			Entries       []SnapshotEntry `json:"entries"`
		}{manifest.SchemaVersion, manifest.PolicyHash, manifest.Entries}); err != nil {
			return copies, err
		}
	}
	if sub.PatchObjectHash != "" {
		copies.DiffPatchPath = filepath.Join(draft.InDir, "diff.patch")
		if err = writeReviewFile(ctx, objects, root, "in/diff.patch", sub.PatchObjectHash, -1, true); err != nil {
			return copies, err
		}
	}
	return copies, checkReviewDirs(draft.InDir, draft.RootDir, ids)
}

func writeReviewCopyMetadata(paths RunDraftPaths, copies ReviewCopyPaths) error {
	ids, err := safeDirs(paths.InDir, paths.RootDir)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(paths.RootDir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = checkReviewDirs(paths.InDir, paths.RootDir, ids); err != nil {
		return err
	}
	return writeReviewJSON(root, "in/review_copies.json", copies)
}

func writeReviewJSON(root *os.Root, name string, value any) error {
	parent := filepath.Dir(filepath.Join(root.Name(), filepath.FromSlash(name)))
	ids, err := safeDirs(parent, root.Name())
	if err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0400)
	if err != nil {
		return err
	}
	if err = errors.Join(json.NewEncoder(f).Encode(value), f.Close()); err != nil {
		return err
	}
	return checkReviewDirs(parent, root.Name(), ids)
}

// Track implicit parent directories too, since filtering can omit a directory entry.
func reviewManifestPaths(ctx context.Context, entries []SnapshotEntry, hashes map[string]string) ([]string, error) {
	dirs := map[string]bool{}
	folded := map[string]string{}
	seen := map[string]bool{}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := domain.ValidateRelativeSafePath(entry.Path); err != nil || seen[entry.Path] {
			return nil, fmt.Errorf("invalid or duplicate review path %q", entry.Path)
		}
		seen[entry.Path] = true
		for p := entry.Path; p != "."; p = path.Dir(p) {
			key := strings.ToUpper(p)
			if previous, ok := folded[key]; ok && previous != p {
				return nil, fmt.Errorf("case collision in review path %q", p)
			}
			folded[key] = p
			if p != entry.Path {
				dirs[p] = true
			}
		}
		mode := os.FileMode(entry.Mode).Type()
		switch entry.Type {
		case "directory":
			if entry.Size != 0 || entry.SHA256 != "" || mode != 0 && mode != os.ModeDir {
				return nil, fmt.Errorf("invalid review directory %q", entry.Path)
			}
			dirs[entry.Path] = true
		case "file":
			if entry.Size < 0 || domain.ValidateSHA256Hex(entry.SHA256) != nil || mode != 0 {
				return nil, fmt.Errorf("invalid review file %q", entry.Path)
			}
			hashes[entry.Path] = entry.SHA256
		default:
			return nil, fmt.Errorf("unsupported review entry type %q", entry.Type)
		}
	}
	paths := make([]string, 0, len(dirs))
	for dir := range dirs {
		if _, exists := hashes[dir]; exists {
			return nil, fmt.Errorf("file used as review directory %q", dir)
		}
		paths = append(paths, dir)
	}
	slices.Sort(paths)
	return paths, nil
}

func writeReviewTree(ctx context.Context, objects store.ObjectStore, root *os.Root, name string, dirs []string, entries []SnapshotEntry, readOnly bool) error {
	dirPaths := append([]string{name}, dirs...)
	for i, dir := range dirPaths {
		if i != 0 {
			dirPaths[i] = path.Join(name, dir)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		full := filepath.Join(root.Name(), filepath.FromSlash(dirPaths[i]))
		parent := filepath.Dir(full)
		ids, err := safeDirs(parent, root.Name())
		if err != nil {
			return err
		}
		if err = root.Mkdir(dirPaths[i], 0700); err != nil {
			return err
		}
		after, err := safeDirs(full, root.Name())
		if err != nil || !slices.Equal(after[1:], ids) {
			return fmt.Errorf("review directory changed: %s", full)
		}
	}
	for _, entry := range entries {
		if entry.Type == "file" {
			if err := writeReviewFile(ctx, objects, root, path.Join(name, entry.Path), entry.SHA256, entry.Size, readOnly); err != nil {
				return err
			}
		}
	}
	if readOnly {
		for i := len(dirPaths) - 1; i >= 0; i-- {
			full := filepath.Join(root.Name(), filepath.FromSlash(dirPaths[i]))
			ids, err := safeDirs(full, root.Name())
			if err != nil {
				return err
			}
			if err = root.Chmod(dirPaths[i], 0500); err != nil {
				return err
			}
			if err = checkReviewDirs(full, root.Name(), ids); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkReviewDirs(dir, boundary string, before []string) error {
	after, err := safeDirs(dir, boundary)
	if err != nil {
		return err
	}
	if !slices.Equal(before, after) {
		return fmt.Errorf("review directory replaced: %s", dir)
	}
	return nil
}

func writeReviewFile(ctx context.Context, objects store.ObjectStore, root *os.Root, name, hash string, size int64, readOnly bool) error {
	if err := domain.ValidateSHA256Hex(hash); err != nil {
		return err
	}
	f, err := objects.OpenVerified(ctx, domain.ObjectRef{SHA256: hash})
	if err != nil {
		return err
	}
	defer f.Close()
	full := filepath.Join(root.Name(), filepath.FromSlash(name))
	parent := filepath.Dir(full)
	ids, err := safeDirs(parent, root.Name())
	if err != nil {
		return err
	}
	out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	var reader io.Reader = f
	if size >= 0 {
		reader = &guardedReader{ctx: ctx, r: f, remaining: size}
	}
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, digest), reader)
	if err == nil && (fmt.Sprintf("%x", digest.Sum(nil)) != hash || size >= 0 && n != size) {
		err = fmt.Errorf("review object hash or size mismatch: %s", name)
	}
	if readOnly && err == nil {
		err = out.Chmod(0444)
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	return checkReviewDirs(parent, root.Name(), ids)
}

func VerifyReviewCopyUnmodified(ctx context.Context, paths ReviewCopyPaths) error {
	if paths.ReviewCopyDir == "" {
		return nil
	}
	root := paths.ReviewCopyDir
	boundary := filepath.Dir(root)
	if err := checkReviewDirs(root, boundary, paths.rootIDs); err != nil {
		return err
	}
	dirs := make(map[string]bool, len(paths.dirs))
	for _, dir := range paths.dirs {
		dirs[dir] = true
	}
	count := 0
	err := filepath.WalkDir(root, func(full string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if linkLike(full, info) || info.Mode().Perm()&0222 != 0 {
			return fmt.Errorf("review copy contains an unsafe or writable path: %s", full)
		}
		rel, err := filepath.Rel(root, full)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if rel != "." && !dirs[rel] {
				return fmt.Errorf("unexpected review directory %q", rel)
			}
			delete(dirs, rel)
			_, err = safeDirs(full, boundary)
			return err
		}
		expected, ok := paths.EntryHashes[rel]
		if !ok {
			return fmt.Errorf("unexpected review file %q", rel)
		}
		parent := filepath.Dir(full)
		ids, err := safeDirs(parent, boundary)
		if err != nil {
			return err
		}
		fp, err := readStable(ctx, full, info, info.Size(), func(r io.Reader) (string, error) {
			h := sha256.New()
			_, err := io.Copy(h, r)
			return fmt.Sprintf("%x", h.Sum(nil)), err
		})
		if err != nil {
			return err
		}
		if fp.SHA256 != expected {
			return fmt.Errorf("review file changed: %q", rel)
		}
		count++
		return checkReviewDirs(parent, boundary, ids)
	})
	if err != nil {
		return err
	}
	if count != paths.FileCount || len(dirs) != 0 {
		return fmt.Errorf("review copy entries are missing")
	}
	return checkReviewDirs(root, boundary, paths.rootIDs)
}
