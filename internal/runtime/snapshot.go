package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
	"github.com/git-pkgs/gitignore"
)

type SnapshotEntry struct {
	Path       string `json:"path"`
	Type       string `json:"type"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
	Executable bool   `json:"executable"`
	Mode       uint32 `json:"mode"`
}
type FileFingerprint struct {
	Path     string `json:"path"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	Mode     uint32 `json:"mode"`
	Identity string `json:"identity"`
}
type SnapshotManifest struct {
	SchemaVersion         int                 `json:"schema_version"`
	PolicyHash            string              `json:"policy_hash"`
	RootIdentity          domain.RootIdentity `json:"root_identity"`
	Entries               []SnapshotEntry     `json:"entries"`
	SensitiveFingerprints []FileFingerprint   `json:"sensitive_fingerprints"`
	ExcludedFingerprints  []FileFingerprint   `json:"excluded_fingerprints"`
}
type SnapshotResult struct {
	Mode            string
	ManifestHash    string
	Manifest        SnapshotManifest
	ObservedGitHead string
}

type guardedReader struct {
	ctx       context.Context
	r         io.Reader
	remaining int64
}

func (r *guardedReader) Read(p []byte) (int, error) {
	if r.ctx.Err() != nil {
		return 0, snapshotError("snapshot cancelled or timed out")
	}
	if int64(len(p))-1 > r.remaining {
		p = p[:r.remaining+1]
	}
	n, err := r.r.Read(p)
	r.remaining -= int64(n)
	if r.remaining < 0 {
		return 0, snapshotError("file grew beyond budget")
	}
	return n, err
}
func sameMetadata(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime() == b.ModTime() && a.Mode() == b.Mode()
}
func readStable(ctx context.Context, full string, before os.FileInfo, limit int64, consume func(io.Reader) (string, error)) (FileFingerprint, error) {
	if !before.Mode().IsRegular() || linkLike(full, before) {
		return FileFingerprint{}, snapshotError("unsafe file type")
	}
	f, err := os.Open(full)
	if err != nil {
		return FileFingerprint{}, snapshotError("cannot open file")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !sameMetadata(before, opened) {
		return FileFingerprint{}, snapshotError("file replaced before open")
	}
	dev, id, links, err := handleIdentity(f)
	if err != nil || links != 1 {
		return FileFingerprint{}, snapshotError("unsafe file identity or hard link")
	}
	hash, err := consume(&guardedReader{ctx: ctx, r: f, remaining: limit})
	if err != nil {
		return FileFingerprint{}, snapshotError("cannot capture complete file: " + err.Error())
	}
	after, err := f.Stat()
	if err != nil || !sameMetadata(before, after) {
		return FileFingerprint{}, snapshotError("file changed during read")
	}
	current, err := os.Lstat(full)
	if err != nil || linkLike(full, current) || !sameMetadata(after, current) {
		return FileFingerprint{}, snapshotError("path changed during read")
	}
	if ctx.Err() != nil {
		return FileFingerprint{}, snapshotError("snapshot cancelled or timed out")
	}
	return FileFingerprint{Path: full, SHA256: hash, Size: after.Size(), Modified: after.ModTime().UnixNano(), Mode: uint32(after.Mode()), Identity: dev + ":" + id}, nil
}

func CaptureSnapshot(ctx context.Context, root string, policy domain.FilterPolicy, objects store.ObjectStore) (SnapshotResult, error) {
	if root == "" && policy.Mode == "none" {
		return SnapshotResult{Mode: "none"}, nil
	}
	if policy.Mode != "workdir" {
		return SnapshotResult{}, snapshotError("invalid directory mode")
	}
	ctx, cancel := context.WithTimeout(ctx, policy.MaxDuration)
	defer cancel()
	checkPolicy := policy
	checkPolicy.PolicyHash = ""
	raw, _ := json.Marshal(checkPolicy)
	if hashBytes(raw) != policy.PolicyHash {
		return SnapshotResult{}, inputChanged()
	}
	if err := VerifyFilterSources(ctx, root, policy); err != nil {
		return SnapshotResult{}, err
	}
	project, ignores, err := frozenMatchers(ctx, policy, objects)
	if err != nil {
		return SnapshotResult{}, err
	}
	manifest, first, err := scanSnapshot(ctx, root, policy, objects, project, ignores, true)
	if err != nil {
		return SnapshotResult{}, preferFilterChange(ctx, root, policy, err)
	}
	_, second, err := scanSnapshot(ctx, root, policy, objects, project, ignores, false)
	if err != nil {
		return SnapshotResult{}, preferFilterChange(ctx, root, policy, err)
	}
	if err = VerifyFilterSources(ctx, root, policy); err != nil {
		return SnapshotResult{}, err
	}
	if !reflect.DeepEqual(first, second) {
		return SnapshotResult{}, snapshotError("directory changed during capture")
	}
	head := observedHead(ctx, root)
	raw, err = json.Marshal(manifest)
	if err != nil {
		return SnapshotResult{}, err
	}
	ref, err := objects.PutVerified(ctx, bytes.NewReader(raw), domain.ObjectExpectation{})
	if err != nil {
		return SnapshotResult{}, snapshotError("cannot persist manifest")
	}
	if ctx.Err() != nil {
		return SnapshotResult{}, snapshotError("snapshot cancelled or timed out")
	}
	return SnapshotResult{Mode: "workdir", ManifestHash: ref.SHA256, Manifest: manifest, ObservedGitHead: head}, nil
}

// Source mutation is a frozen-input failure even when first noticed by the
// ordinary file stability checks. Never extend an expired scan's budget.
func preferFilterChange(ctx context.Context, root string, policy domain.FilterPolicy, scanErr error) error {
	if ctx.Err() == nil {
		err := VerifyFilterSources(ctx, root, policy)
		var app *domain.AppError
		if errors.As(err, &app) && app.Code == domain.ErrInputChanged {
			return err
		}
	}
	return scanErr
}

func scanSnapshot(ctx context.Context, root string, p domain.FilterPolicy, objects store.ObjectStore, project, ignores *gitignore.Matcher, persist bool) (SnapshotManifest, []FileFingerprint, error) {
	m := SnapshotManifest{SchemaVersion: 1, PolicyHash: p.PolicyHash, RootIdentity: p.RootIdentity, Entries: []SnapshotEntry{}, SensitiveFingerprints: []FileFingerprint{}, ExcludedFingerprints: []FileFingerprint{}}
	all := []FileFingerprint{}
	identity, err := rootIdentity(root)
	if err != nil || identity != p.RootIdentity {
		return m, nil, snapshotError("root identity changed")
	}
	var count, total int64
	err = filepath.Walk(root, func(full string, info os.FileInfo, err error) error {
		if err != nil {
			return snapshotError("cannot enumerate snapshot")
		}
		if ctx.Err() != nil {
			return snapshotError("snapshot cancelled or timed out")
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
			return snapshotError("symlink or reparse point in snapshot")
		}
		rel, err := filepath.Rel(root, full)
		if err != nil {
			return snapshotError("invalid snapshot path")
		}
		rel = filepath.ToSlash(rel)
		if domain.ValidateRelativeSafePath(rel) != nil {
			return snapshotError("unsafe snapshot path")
		}
		// Recheck ancestors before opening, including ignored directories.
		for parent := filepath.Dir(full); parent != root; parent = filepath.Dir(parent) {
			pi, e := os.Lstat(parent)
			if e != nil || linkLike(parent, pi) || !pi.IsDir() {
				return snapshotError("snapshot ancestor changed")
			}
		}
		matchPath := rel
		if p.CaseInsensitive {
			matchPath = strings.ToLower(rel)
		}
		secret := sensitive(rel)
		excluded := ignoredBy(project, matchPath, info.IsDir()) || ignoredBy(ignores, matchPath, info.IsDir())
		entry := SnapshotEntry{Path: rel, Type: "directory", Mode: uint32(info.Mode()), Executable: info.Mode().Perm()&0111 != 0}
		fp := FileFingerprint{Path: rel, Mode: uint32(info.Mode()), Modified: info.ModTime().UnixNano()}
		if !info.IsDir() {
			count++
			if count > p.MaxFiles || info.Size() > p.MaxFileBytes || total+info.Size() > p.MaxTotalBytes {
				return snapshotError("snapshot file or byte budget exceeded")
			}
			total += info.Size()
			limit := min(p.MaxFileBytes, p.MaxTotalBytes-total+info.Size())
			fp, err = readStable(ctx, full, info, limit, func(r io.Reader) (string, error) {
				if persist && !secret && !excluded {
					ref, e := objects.PutVerified(ctx, r, domain.ObjectExpectation{Size: info.Size()})
					return ref.SHA256, e
				}
				h := sha256.New()
				_, e := io.Copy(h, r)
				return fmt.Sprintf("%x", h.Sum(nil)), e
			})
			if err != nil {
				return err
			}
			fp.Path = rel
			entry.Type = "file"
			entry.Size = fp.Size
			entry.SHA256 = fp.SHA256
		}
		all = append(all, fp)
		if secret {
			m.SensitiveFingerprints = append(m.SensitiveFingerprints, fp)
		} else if excluded {
			m.ExcludedFingerprints = append(m.ExcludedFingerprints, fp)
		} else {
			m.Entries = append(m.Entries, entry)
		}
		return nil
	})
	sort.Slice(m.Entries, func(i, j int) bool { return m.Entries[i].Path < m.Entries[j].Path })
	sort.Slice(m.SensitiveFingerprints, func(i, j int) bool { return m.SensitiveFingerprints[i].Path < m.SensitiveFingerprints[j].Path })
	sort.Slice(m.ExcludedFingerprints, func(i, j int) bool { return m.ExcludedFingerprints[i].Path < m.ExcludedFingerprints[j].Path })
	return m, all, err
}

func observedHead(ctx context.Context, root string) string {
	git := filepath.Join(root, ".git")
	i, e := os.Lstat(git)
	if e != nil || !i.IsDir() || linkLike(git, i) {
		return ""
	}
	head := filepath.Join(git, "HEAD")
	i, e = os.Lstat(head)
	if e != nil || !i.Mode().IsRegular() || linkLike(head, i) || i.Size() > 1024 {
		return ""
	}
	var b bytes.Buffer
	_, e = readStable(ctx, head, i, 1024, func(r io.Reader) (string, error) { _, e := io.Copy(&b, r); return "", e })
	if e != nil {
		return ""
	}
	return strings.TrimSpace(b.String())
}
