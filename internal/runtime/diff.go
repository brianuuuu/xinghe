package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

type SnapshotChange struct {
	Kind    string         `json:"kind"`
	OldPath string         `json:"old_path,omitempty"`
	NewPath string         `json:"new_path,omitempty"`
	Binary  bool           `json:"binary"`
	Before  *SnapshotEntry `json:"before,omitempty"`
	After   *SnapshotEntry `json:"after,omitempty"`
}
type ScopeViolation struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}
type SnapshotDiff struct {
	BaseSnapshotHash   string
	ResultSnapshotHash string
	PatchObjectHash    string
	Changes            []SnapshotChange
	Violations         []ScopeViolation
}

func readManifest(ctx context.Context, hash string, objects store.ObjectStore) (SnapshotManifest, error) {
	var m SnapshotManifest
	f, err := objects.OpenVerified(ctx, domain.ObjectRef{SHA256: hash})
	if err != nil {
		return m, err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err = d.Decode(&m); err != nil {
		return m, snapshotError("invalid manifest")
	}
	var extra any
	if d.Decode(&extra) != io.EOF || m.SchemaVersion != 1 || domain.ValidateSHA256Hex(m.PolicyHash) != nil {
		return m, snapshotError("invalid manifest contract")
	}
	seen := map[string]bool{}
	previous := ""
	for _, e := range m.Entries {
		if domain.ValidateRelativeSafePath(e.Path) != nil || seen[e.Path] || e.Path <= previous || e.Size < 0 || (e.Type != "file" && e.Type != "directory") || e.Type == "file" && domain.ValidateSHA256Hex(e.SHA256) != nil || e.Type == "directory" && (e.Size != 0 || e.SHA256 != "") {
			return m, snapshotError("invalid manifest entry")
		}
		seen[e.Path] = true
		previous = e.Path
	}
	for _, fingerprints := range [][]FileFingerprint{m.SensitiveFingerprints, m.ExcludedFingerprints} {
		previous = ""
		for _, fp := range fingerprints {
			if domain.ValidateRelativeSafePath(fp.Path) != nil || seen[fp.Path] || fp.Path <= previous || fp.Size < 0 || fp.SHA256 != "" && domain.ValidateSHA256Hex(fp.SHA256) != nil {
				return m, snapshotError("invalid manifest fingerprint")
			}
			seen[fp.Path] = true
			previous = fp.Path
		}
	}
	return m, nil
}
func scopeAllows(p string, scope []string, insensitive bool) bool {
	if insensitive {
		p = strings.ToLower(p)
	}
	for _, rule := range scope {
		if insensitive {
			rule = strings.ToLower(rule)
		}
		if strings.HasSuffix(rule, "/**") {
			if strings.HasPrefix(p, strings.TrimSuffix(rule, "**")) {
				return true
			}
		} else if ok, _ := path.Match(rule, p); ok {
			return true
		}
	}
	return false
}

func CompareSnapshots(ctx context.Context, w0Hash, w1Hash string, objects store.ObjectStore, fileScope []string, caseInsensitive bool) (SnapshotDiff, error) {
	return compareSnapshots(ctx, w0Hash, w1Hash, objects, fileScope, caseInsensitive, false)
}

func compareSnapshots(ctx context.Context, w0Hash, w1Hash string, objects store.ObjectStore, fileScope []string, caseInsensitive bool, allowEmptyScope bool) (SnapshotDiff, error) {
	out := SnapshotDiff{BaseSnapshotHash: w0Hash, ResultSnapshotHash: w1Hash, Changes: []SnapshotChange{}, Violations: []ScopeViolation{}}
	for _, rule := range fileScope {
		if err := domain.ValidateFileScopePattern(rule); err != nil {
			return out, err
		}
	}
	if w0Hash == "" && w1Hash == "" {
		return out, nil
	}
	a, err := readManifest(ctx, w0Hash, objects)
	if err != nil {
		return out, err
	}
	b, err := readManifest(ctx, w1Hash, objects)
	if err != nil {
		return out, err
	}
	if a.PolicyHash != b.PolicyHash || a.RootIdentity != b.RootIdentity {
		return out, inputChanged()
	}
	old, newer := map[string]SnapshotEntry{}, map[string]SnapshotEntry{}
	for _, e := range a.Entries {
		old[e.Path] = e
	}
	for _, e := range b.Entries {
		newer[e.Path] = e
	}
	deleted, added := []SnapshotEntry{}, []SnapshotEntry{}
	for _, before := range a.Entries {
		after, ok := newer[before.Path]
		if !ok {
			deleted = append(deleted, before)
			continue
		}
		if before == after {
			continue
		}
		kind := "modified"
		if before.Type == after.Type && before.SHA256 == after.SHA256 && before.Size == after.Size {
			kind = "mode_changed"
		}
		out.Changes = append(out.Changes, SnapshotChange{Kind: kind, OldPath: before.Path, NewPath: after.Path, Before: &before, After: &after})
	}
	for _, after := range b.Entries {
		if _, ok := old[after.Path]; !ok {
			added = append(added, after)
		}
	}
	used := map[int]bool{}
	for _, before := range deleted {
		match := -1
		for i, after := range added {
			if !used[i] && before.Type == "file" && after.Type == "file" && before.SHA256 == after.SHA256 && before.Size == after.Size {
				if match < 0 {
					match = i
				}
				if caseInsensitive && strings.EqualFold(before.Path, after.Path) {
					match = i
					break
				}
			}
		}
		if match >= 0 {
			after := added[match]
			used[match] = true
			out.Changes = append(out.Changes, SnapshotChange{Kind: "renamed", OldPath: before.Path, NewPath: after.Path, Before: &before, After: &after})
		} else {
			out.Changes = append(out.Changes, SnapshotChange{Kind: "deleted", OldPath: before.Path, Before: &before})
		}
	}
	for i, after := range added {
		if !used[i] {
			out.Changes = append(out.Changes, SnapshotChange{Kind: "added", NewPath: after.Path, After: &after})
		}
	}
	sort.Slice(out.Changes, func(i, j int) bool { return changePath(out.Changes[i]) < changePath(out.Changes[j]) })
	if !allowEmptyScope || len(fileScope) > 0 {
		for _, c := range out.Changes {
			for _, p := range []string{c.OldPath, c.NewPath} {
				if p != "" && !scopeAllows(p, fileScope, caseInsensitive) {
					addViolation(&out, p, "outside file_scope")
				}
			}
		}
	}
	compareFingerprints(&out, a.SensitiveFingerprints, b.SensitiveFingerprints, "sensitive path touched")
	compareFingerprints(&out, a.ExcludedFingerprints, b.ExcludedFingerprints, "excluded path touched")
	var patch bytes.Buffer
	for i := range out.Changes {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		c := &out.Changes[i]
		before, err := entryBytes(ctx, c.Before, objects)
		if err != nil {
			return out, err
		}
		after, err := entryBytes(ctx, c.After, objects)
		if err != nil {
			return out, err
		}
		c.Binary = !utf8.Valid(before) || !utf8.Valid(after) || bytes.IndexByte(before, 0) >= 0 || bytes.IndexByte(after, 0) >= 0
		fmt.Fprintf(&patch, "diff --git a/%s b/%s\n", changePath(*c), newChangePath(*c))
		if c.Kind == "renamed" {
			fmt.Fprintf(&patch, "rename from %s\nrename to %s\n", c.OldPath, c.NewPath)
		}
		if c.Before != nil {
			fmt.Fprintf(&patch, "old mode %06o (%s)\n", c.Before.Mode, c.Before.Type)
		}
		if c.After != nil {
			fmt.Fprintf(&patch, "new mode %06o (%s)\n", c.After.Mode, c.After.Type)
		}
		if c.Binary {
			if bytes.Equal(before, after) {
				fmt.Fprintln(&patch, "Binary content unchanged; path or mode changed")
			} else {
				fmt.Fprintln(&patch, "Binary files differ")
			}
			continue
		}
		if bytes.Equal(before, after) {
			continue
		}
		oldName, newName := "/dev/null", "/dev/null"
		if c.Before != nil {
			oldName = "a/" + c.OldPath
		}
		if c.After != nil {
			newName = "b/" + c.NewPath
		}
		left, right := textLines(before), textLines(after)
		fmt.Fprintf(&patch, "--- %s\n+++ %s\n@@ -%d,%d +%d,%d @@\n", oldName, newName, lineStart(left), len(left), lineStart(right), len(right))
		patchLines(&patch, left, '-')
		patchLines(&patch, right, '+')
	}
	ref, err := objects.PutVerified(ctx, &patch, domain.ObjectExpectation{MediaType: "text/x-diff"})
	if err != nil {
		return out, err
	}
	out.PatchObjectHash = ref.SHA256
	sort.Slice(out.Violations, func(i, j int) bool { return out.Violations[i].Path < out.Violations[j].Path })
	if len(out.Violations) > 0 {
		return out, &domain.AppError{Code: domain.ErrFileScopeViolation, Message: "snapshot changes violate frozen scope"}
	}
	return out, nil
}
func changePath(c SnapshotChange) string {
	if c.OldPath != "" {
		return c.OldPath
	}
	return c.NewPath
}
func newChangePath(c SnapshotChange) string {
	if c.NewPath != "" {
		return c.NewPath
	}
	return c.OldPath
}
func addViolation(d *SnapshotDiff, p, reason string) {
	for _, v := range d.Violations {
		if v.Path == p && v.Reason == reason {
			return
		}
	}
	d.Violations = append(d.Violations, ScopeViolation{p, reason})
}
func compareFingerprints(d *SnapshotDiff, a, b []FileFingerprint, reason string) {
	old, newer := map[string]FileFingerprint{}, map[string]FileFingerprint{}
	for _, f := range a {
		old[f.Path] = f
	}
	for _, f := range b {
		newer[f.Path] = f
	}
	for p, f := range old {
		if f != newer[p] {
			addViolation(d, p, reason)
		}
	}
	for p := range newer {
		if _, ok := old[p]; !ok {
			addViolation(d, p, reason)
		}
	}
}
func entryBytes(ctx context.Context, e *SnapshotEntry, objects store.ObjectStore) ([]byte, error) {
	if e == nil || e.Type != "file" {
		return nil, nil
	}
	f, err := objects.OpenVerified(ctx, domain.ObjectRef{SHA256: e.SHA256, Size: e.Size})
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, e.Size+1))
	if err == nil && int64(len(b)) != e.Size {
		return nil, snapshotError("manifest object size mismatch")
	}
	return b, err
}
func textLines(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	s := strings.SplitAfter(string(b), "\n")
	if s[len(s)-1] == "" {
		s = s[:len(s)-1]
	}
	return s
}
func lineStart(s []string) int {
	if len(s) == 0 {
		return 0
	}
	return 1
}
func patchLines(b *bytes.Buffer, lines []string, prefix byte) {
	for _, s := range lines {
		b.WriteByte(prefix)
		b.WriteString(s)
		if !strings.HasSuffix(s, "\n") {
			b.WriteString("\n\\ No newline at end of file\n")
		}
	}
}
