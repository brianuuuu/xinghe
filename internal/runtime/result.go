package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"

	"github.com/brianuuuu/xinghe/internal/domain"
)

type wireRef struct {
	RevisionID   domain.RevisionID   `json:"revision_id"`
	SubmissionID domain.SubmissionID `json:"submission_id"`
	ObjectHash   string              `json:"object_hash"`
}
type wireArtifact struct {
	Path      string `json:"path"`
	SHA256    string `json:"sha256"`
	Size      *int64 `json:"size"`
	MediaType string `json:"media_type"`
}
type wireResult struct {
	SchemaVersion         int                      `json:"schema_version"`
	RunID                 domain.RunID             `json:"run_id"`
	TaskID                domain.TaskID            `json:"task_id"`
	MemberID              domain.MemberID          `json:"member_id"`
	TaskRevisionID        domain.RevisionID        `json:"task_revision_id"`
	SpecRevision          int64                    `json:"spec_revision"`
	AppointmentRevisionID domain.RevisionID        `json:"appointment_revision_id"`
	LeaseEpoch            int64                    `json:"lease_epoch"`
	ServiceGeneration     int64                    `json:"service_generation"`
	InputRefs             []wireRef                `json:"input_refs"`
	TargetSubmissionID    domain.SubmissionID      `json:"target_submission_id"`
	BindingVersion        int64                    `json:"binding_version"`
	Outcome               domain.SubmissionOutcome `json:"outcome"`
	Report                wireArtifact             `json:"report"`
	Artifacts             []wireArtifact           `json:"artifacts"`
	Summary               string                   `json:"summary"`
	Checks                []struct {
		Name     string `json:"name"`
		Status   string `json:"status"`
		Evidence string `json:"evidence"`
	} `json:"checks"`
	BlockReason       *string   `json:"block_reason"`
	BlockEvidenceRefs []wireRef `json:"block_evidence_refs"`
}

func invalidResult(e error) error {
	return &domain.AppError{Code: domain.ErrInvalidSubmission, Message: "invalid untrusted CLI result", Cause: e}
}

// Scan tokens before decoding: encoding/json otherwise silently accepts duplicate keys.
func uniqueJSON(d *json.Decoder, depth int) error {
	if depth > 64 {
		return fmt.Errorf("JSON nesting exceeds limit")
	}
	t, e := d.Token()
	if e != nil {
		return e
	}
	delim, ok := t.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			k, e := d.Token()
			if e != nil {
				return e
			}
			key, ok := k.(string)
			if !ok || seen[key] {
				return fmt.Errorf("duplicate or invalid JSON key")
			}
			seen[key] = true
			if e = uniqueJSON(d, depth+1); e != nil {
				return e
			}
		}
	case '[':
		for d.More() {
			if e = uniqueJSON(d, depth+1); e != nil {
				return e
			}
		}
	default:
		return fmt.Errorf("unexpected delimiter")
	}
	_, e = d.Token()
	return e
}
func refs(in []wireRef) ([]domain.FixedRef, error) {
	out := make([]domain.FixedRef, 0, len(in))
	for _, r := range in {
		n := 0
		if r.RevisionID != "" {
			n++
		}
		if r.SubmissionID != "" {
			n++
		}
		if r.ObjectHash != "" {
			n++
			if e := domain.ValidateSHA256Hex(r.ObjectHash); e != nil {
				return nil, e
			}
		}
		if n != 1 {
			return nil, fmt.Errorf("invalid fixed reference")
		}
		out = append(out, domain.FixedRef{RevisionID: r.RevisionID, SubmissionID: r.SubmissionID, ObjectHash: r.ObjectHash})
	}
	return out, nil
}
func artifact(w wireArtifact) (domain.ArtifactRef, error) {
	if e := domain.ValidateRelativeSafePath(w.Path); e != nil {
		return domain.ArtifactRef{}, e
	}
	if e := domain.ValidateSHA256Hex(w.SHA256); e != nil {
		return domain.ArtifactRef{}, e
	}
	if w.Size == nil || *w.Size < 0 || w.MediaType == "" {
		return domain.ArtifactRef{}, fmt.Errorf("incomplete artifact")
	}
	return domain.ArtifactRef{Path: w.Path, Object: domain.ObjectRef{SHA256: w.SHA256, Size: *w.Size, MediaType: w.MediaType}}, nil
}

// encoding/json matches struct fields case-insensitively. Protocol keys must be
// exact at every depth so aliases cannot overwrite an already validated field.
func exactFields(data []byte, typ reflect.Type) error {
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	switch typ.Kind() {
	case reflect.Struct:
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			return err
		}
		allowed := make(map[string]reflect.Type)
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			allowed[f.Tag.Get("json")] = f.Type
		}
		for key, value := range fields {
			field, ok := allowed[key]
			if !ok {
				return fmt.Errorf("unknown field %s", key)
			}
			if err := exactFields(value, field); err != nil {
				return err
			}
		}
	case reflect.Slice:
		var items []json.RawMessage
		if err := json.Unmarshal(data, &items); err != nil {
			return err
		}
		for _, item := range items {
			if err := exactFields(item, typ.Elem()); err != nil {
				return err
			}
		}
	}
	return nil
}
func normalizeResult(ctx context.Context, s domain.RunSpec, o domain.CLIOutput) (domain.Candidate, error) {
	fail := func(e error) (domain.Candidate, error) { return domain.Candidate{}, invalidResult(e) }
	if e := ctx.Err(); e != nil {
		return domain.Candidate{}, e
	}
	if len(o.ResultJSON) > streamLimit {
		return fail(fmt.Errorf("result too large"))
	}
	d := json.NewDecoder(bytes.NewReader(o.ResultJSON))
	d.UseNumber()
	if e := uniqueJSON(d, 0); e != nil {
		return fail(e)
	}
	if _, e := d.Token(); e != io.EOF {
		return fail(fmt.Errorf("trailing JSON"))
	}
	var keys map[string]json.RawMessage
	if e := json.Unmarshal(o.ResultJSON, &keys); e != nil {
		return fail(e)
	}
	for _, k := range []string{"schema_version", "run_id", "task_id", "member_id", "task_revision_id", "spec_revision", "appointment_revision_id", "lease_epoch", "service_generation", "outcome", "input_refs", "report", "artifacts", "summary", "checks", "block_reason", "block_evidence_refs"} {
		v, ok := keys[k]
		if !ok || (k != "block_reason" && bytes.Equal(bytes.TrimSpace(v), []byte("null"))) {
			return fail(fmt.Errorf("missing required %s", k))
		}
	}
	// Require exact protocol spelling, including nested fields. Unknown keys cannot carry authority.
	if e := exactFields(o.ResultJSON, reflect.TypeOf(wireResult{})); e != nil {
		return fail(e)
	}
	var w wireResult
	d = json.NewDecoder(bytes.NewReader(o.ResultJSON))
	d.DisallowUnknownFields()
	if e := d.Decode(&w); e != nil {
		return fail(e)
	}
	f := s.Fence
	if w.SchemaVersion != 1 || w.RunID == "" || w.RunID != s.RunID || w.TaskID == "" || w.TaskID != f.TaskID || w.MemberID == "" || w.MemberID != f.MemberID || w.TaskRevisionID == "" || w.TaskRevisionID != f.TaskRevisionID || w.SpecRevision <= 0 || w.SpecRevision != f.SpecRevision || w.AppointmentRevisionID == "" || w.AppointmentRevisionID != f.AppointmentRevisionID || w.LeaseEpoch <= 0 || w.LeaseEpoch != f.LeaseEpoch || w.ServiceGeneration <= 0 || w.ServiceGeneration != f.ServiceGeneration || w.TargetSubmissionID != f.TargetSubmissionID || w.BindingVersion != f.BindingVersion {
		return fail(fmt.Errorf("result identity or baseline mismatch"))
	}
	if !w.Outcome.Valid() {
		return fail(fmt.Errorf("invalid outcome"))
	}
	if w.Outcome == domain.SubmissionOutcomeCompleted && (o.ExitCode == nil || *o.ExitCode != 0 || !o.Stop.ConfirmedStopped) {
		return fail(fmt.Errorf("completed result requires successful stopped process tree"))
	}
	if w.Outcome == domain.SubmissionOutcomeBlocked && (w.BlockReason == nil || *w.BlockReason == "" || len(w.BlockEvidenceRefs) == 0) {
		return fail(fmt.Errorf("blocked result requires reason and evidence"))
	}
	if w.Outcome == domain.SubmissionOutcomeFailed && w.Summary == "" {
		return fail(fmt.Errorf("failed result requires summary"))
	}
	inputs, e := refs(w.InputRefs)
	if e != nil {
		return fail(e)
	}
	if len(inputs) != len(f.InputRefs) {
		return fail(fmt.Errorf("input baseline mismatch"))
	}
	for i := range inputs {
		if inputs[i] != f.InputRefs[i] {
			return fail(fmt.Errorf("input baseline mismatch"))
		}
	}
	evidence, e := refs(w.BlockEvidenceRefs)
	if e != nil {
		return fail(e)
	}
	report, e := artifact(w.Report)
	if e != nil {
		return fail(e)
	}
	c := domain.Candidate{SchemaVersion: w.SchemaVersion, RunID: w.RunID, TaskID: w.TaskID, MemberID: w.MemberID, TaskRevisionID: w.TaskRevisionID, SpecRevision: w.SpecRevision, AppointmentRevisionID: w.AppointmentRevisionID, LeaseEpoch: w.LeaseEpoch, ServiceGeneration: w.ServiceGeneration, InputRefs: inputs, TargetSubmissionID: w.TargetSubmissionID, BindingVersion: w.BindingVersion, Outcome: w.Outcome, Report: report, Summary: w.Summary, BlockEvidenceRefs: evidence, FilterPolicy: s.FilterPolicy, ProcessTreeStopped: o.Stop.ConfirmedStopped}
	if o.ExitCode != nil {
		code := *o.ExitCode
		c.ExitCode = &code
	}
	if w.BlockReason != nil {
		c.BlockReason = *w.BlockReason
	}
	for _, a := range w.Artifacts {
		ar, e := artifact(a)
		if e != nil {
			return fail(e)
		}
		c.Artifacts = append(c.Artifacts, ar)
	}
	for _, ch := range w.Checks {
		if ch.Name == "" || ch.Status == "" {
			return fail(fmt.Errorf("incomplete check"))
		}
		c.Checks = append(c.Checks, domain.CheckResult{Name: ch.Name, Status: ch.Status, Evidence: ch.Evidence})
	}
	return c, nil
}
