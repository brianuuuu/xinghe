package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/brianuuuu/xinghe/internal/domain"
)

// ReferenceClosure collects immutable references in a single database snapshot.
// Object bytes are verified separately, outside business write transactions.
type ReferenceClosure struct {
	Objects   map[string]*int64
	seen      map[domain.FixedRef]bool
	snapshots map[string]string
	opaque    map[string]bool
}

func NewReferenceClosure() *ReferenceClosure {
	return &ReferenceClosure{Objects: map[string]*int64{}, seen: map[domain.FixedRef]bool{}, snapshots: map[string]string{}, opaque: map[string]bool{}}
}

// AddObject verifies an object as bytes, without treating its contents as references.
func (c *ReferenceClosure) AddObject(ref domain.ObjectRef) error {
	if ref.Size < 0 {
		return integrity("invalid object size", nil)
	}
	if err := c.addHash(ref.SHA256, &ref.Size); err != nil {
		return err
	}
	c.opaque[ref.SHA256] = true
	return nil
}

func (c *ReferenceClosure) addHash(hash string, size *int64) error {
	if err := domain.ValidateSHA256Hex(hash); err != nil {
		return err
	}
	old := c.Objects[hash]
	if old != nil && size != nil && *old != *size {
		return integrity("conflicting object sizes", nil)
	}
	if old == nil {
		c.Objects[hash] = size
	}
	return nil
}

func (c *ReferenceClosure) AddValue(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.addJSON(b)
}
func (c *ReferenceClosure) addJSON(b []byte) error {
	var v any
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		return err
	}
	var walk func(any) error
	walk = func(v any) error {
		switch x := v.(type) {
		case []any:
			for _, item := range x {
				if err := walk(item); err != nil {
					return err
				}
			}
		case map[string]any:
			var size *int64
			for k, v := range x {
				if strings.EqualFold(k, "size") {
					if n, ok := v.(json.Number); ok {
						z, e := n.Int64()
						if e != nil || z < 0 {
							return integrity("invalid object size", e)
						}
						size = &z
					}
				}
			}
			for k, v := range x {
				switch strings.ReplaceAll(strings.ToLower(k), "_", "") {
				case "sha256", "objecthash", "basesnapshothash", "resultsnapshothash", "patchobjecthash":
					if v == nil {
						continue
					}
					h, ok := v.(string)
					if !ok {
						return integrity("invalid object reference", nil)
					}
					if h == "" {
						continue
					}
					if e := c.addHash(h, size); e != nil {
						return e
					}
				default:
					if e := walk(v); e != nil {
						return e
					}
				}
			}
		}
		return nil
	}
	return walk(v)
}
func (c *ReferenceClosure) Collect(r ReadRepository, refs []domain.FixedRef) error {
	for _, ref := range refs {
		n := 0
		if ref.RevisionID != "" {
			n++
		}
		if ref.SubmissionID != "" {
			n++
		}
		if ref.ObjectHash != "" {
			n++
		}
		if n != 1 {
			return problem(domain.ErrInvalidRequest, "exactly one fixed reference required")
		}
		if c.seen[ref] {
			continue
		}
		c.seen[ref] = true
		if ref.ObjectHash != "" {
			if e := c.AddValue(ref); e != nil {
				return e
			}
		}
		if ref.RevisionID != "" {
			v, e := r.Revision(ref.RevisionID)
			if e != nil {
				return e
			}
			if fmt.Sprintf("%x", sha256.Sum256([]byte(v.RawMarkdown))) != v.ContentSHA256 {
				return integrity("revision hash mismatch", nil)
			}
			if e = c.AddValue(v.Structured); e != nil {
				return e
			}
			var next []domain.FixedRef
			if d := v.Structured.Project; d != nil {
				next = append(next, d.SharedDocs...)
			}
			if d := v.Structured.Appointment; d != nil && d.RoleRevisionID != "" {
				next = append(next, domain.FixedRef{RevisionID: d.RoleRevisionID})
			}
			if d := v.Structured.Task; d != nil {
				next = append(next, d.Task.Inputs...)
				next = append(next, d.Task.BlockEvidenceRefs...)
				if d.Task.AppointmentRevisionID != "" {
					next = append(next, domain.FixedRef{RevisionID: d.Task.AppointmentRevisionID})
				}
				if d.Task.ActiveSubmissionID != "" {
					next = append(next, domain.FixedRef{SubmissionID: d.Task.ActiveSubmissionID})
				}
				if d.Task.TargetSubmissionID != "" {
					next = append(next, domain.FixedRef{SubmissionID: d.Task.TargetSubmissionID})
				}
			}
			if e = c.Collect(r, next); e != nil {
				return e
			}
		}
		if ref.SubmissionID != "" {
			v, e := r.Submission(ref.SubmissionID)
			if e != nil {
				return e
			}
			report, e := r.Revision(v.ReportRevisionID)
			if e != nil {
				return e
			}
			if report.DocType != domain.DocTypeReport || report.SpecRevision != v.SpecRevision || report.Structured.Report == nil || report.Structured.Report.TaskID != v.TaskID || report.Structured.Report.RunID != v.RunID || report.Structured.Report.Outcome != v.Outcome {
				return integrity("submission report identity mismatch", nil)
			}
			if e = c.AddValue(v); e != nil {
				return e
			}
			if v.FilterPolicy.PolicyHash != "" {
				for _, h := range []string{v.BaseSnapshotHash, v.ResultSnapshotHash} {
					if h != "" {
						if policy, ok := c.snapshots[h]; ok && policy != v.FilterPolicy.PolicyHash {
							return integrity("conflicting snapshot policies", nil)
						}
						c.snapshots[h] = v.FilterPolicy.PolicyHash
					}
				}
			}
			next := append([]domain.FixedRef{}, v.InputRefs...)
			next = append(next, domain.FixedRef{RevisionID: v.ReportRevisionID}, domain.FixedRef{RevisionID: v.TaskRevisionID}, domain.FixedRef{RevisionID: v.AppointmentRevisionID})
			if e = c.Collect(r, next); e != nil {
				return e
			}
		}
	}
	return nil
}
func (c *ReferenceClosure) Verify(ctx context.Context, objects ObjectStore) error {
	seen := map[string]bool{}
	for h, policy := range c.snapshots {
		var raw bytes.Buffer
		size, err := verifyReferenceObject(ctx, objects, h, c.Objects[h], &raw)
		if err != nil {
			return err
		}
		var manifest struct {
			SchemaVersion int    `json:"schema_version"`
			PolicyHash    string `json:"policy_hash"`
			Entries       []struct {
				Type   string `json:"type"`
				Path   string `json:"path"`
				SHA256 string `json:"sha256"`
				Size   int64  `json:"size"`
			} `json:"entries"`
		}
		if err = json.Unmarshal(raw.Bytes(), &manifest); err != nil || manifest.SchemaVersion != 1 ||
			manifest.PolicyHash != policy || domain.ValidateSHA256Hex(policy) != nil {
			return integrity("invalid frozen snapshot manifest", err)
		}
		c.Objects[h] = &size
		seen[h] = true
		for _, entry := range manifest.Entries {
			if err = domain.ValidateRelativeSafePath(entry.Path); err != nil {
				return integrity("invalid frozen snapshot path", err)
			}
			if entry.Type == "directory" && entry.SHA256 == "" && entry.Size == 0 {
				continue
			}
			if entry.Type != "file" || entry.Size < 0 || domain.ValidateSHA256Hex(entry.SHA256) != nil {
				return integrity("invalid frozen snapshot entry", nil)
			}
			if err = c.AddObject(domain.ObjectRef{SHA256: entry.SHA256, Size: entry.Size}); err != nil {
				return err
			}
		}
	}
	for {
		pending := false
		for h, size := range c.Objects {
			if seen[h] {
				continue
			}
			pending = true
			var raw bytes.Buffer
			var dst io.Writer = io.Discard
			if !c.opaque[h] {
				dst = &raw
			}
			actual, e := verifyReferenceObject(ctx, objects, h, size, dst)
			if e != nil {
				return e
			}
			seen[h] = true
			if json.Valid(raw.Bytes()) {
				if e = c.addJSON(raw.Bytes()); e != nil {
					return e
				}
			}
			// Retain actual size, so recursive references cannot contradict it.
			if expected := c.Objects[h]; expected != nil && *expected != actual {
				return integrity("recursive object size mismatch", nil)
			}
			c.Objects[h] = &actual
		}
		if !pending {
			return nil
		}
	}
}

func verifyReferenceObject(ctx context.Context, objects ObjectStore, hash string, size *int64, dst io.Writer) (int64, error) {
	if objects == nil {
		return 0, problem(domain.ErrObjectMissing, "object store required")
	}
	f, err := objects.OpenVerified(ctx, domain.ObjectRef{SHA256: hash})
	if err != nil {
		return 0, err
	}
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, digest), contextReader{ctx, f})
	closeErr := f.Close()
	if err != nil {
		return 0, err
	}
	if closeErr != nil {
		return 0, closeErr
	}
	if fmt.Sprintf("%x", digest.Sum(nil)) != hash || size != nil && n != *size {
		return 0, integrity("object hash or size mismatch", nil)
	}
	return n, nil
}
