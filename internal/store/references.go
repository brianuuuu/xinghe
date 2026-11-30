package store

import (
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
	Objects map[string]*int64
	seen    map[domain.FixedRef]bool
}

func NewReferenceClosure() *ReferenceClosure {
	return &ReferenceClosure{Objects: map[string]*int64{}, seen: map[domain.FixedRef]bool{}}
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
					if e := domain.ValidateSHA256Hex(h); e != nil {
						return e
					}
					old, exists := c.Objects[h]
					if exists && old != nil && size != nil && *old != *size {
						return integrity("conflicting object sizes", nil)
					}
					if !exists || old == nil {
						c.Objects[h] = size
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
	for {
		pending := false
		for h, size := range c.Objects {
			if seen[h] {
				continue
			}
			pending = true
			if objects == nil {
				return problem(domain.ErrObjectMissing, "object store required")
			}
			f, e := objects.OpenVerified(ctx, domain.ObjectRef{SHA256: h})
			if e != nil {
				return e
			}
			b, e := io.ReadAll(f)
			ce := f.Close()
			if e != nil {
				return e
			}
			if ce != nil {
				return ce
			}
			if fmt.Sprintf("%x", sha256.Sum256(b)) != h || size != nil && int64(len(b)) != *size {
				return integrity("object hash or size mismatch", nil)
			}
			seen[h] = true
			if json.Valid(b) {
				if e = c.addJSON(b); e != nil {
					return e
				}
			}
			// Retain actual size, so recursive references cannot contradict it.
			actual := int64(len(b))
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
