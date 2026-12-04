package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

type RunDraftPaths struct{ RootDir, InDir, OutDir, EventsDir string }

// Inspect all ancestors for reparse points and pin identities inside the trusted root.
func safeDirs(path, boundary string) ([]string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	var infos []string
	for p := abs; ; p = filepath.Dir(p) {
		st, e := os.Lstat(p)
		if e != nil {
			return nil, e
		}
		if !st.IsDir() || linkLike(p, st) {
			return nil, invalidResult(fmt.Errorf("unsafe directory %s", p))
		}
		var id string
		rel, e := filepath.Rel(boundary, p)
		if e != nil {
			return nil, e
		}
		// Ancestors outside the server-owned root only need reparse checks;
		// opening them may be forbidden even though the root is accessible.
		if rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			id, e = directoryIdentity(p)
			if e != nil {
				return nil, fmt.Errorf("directory identity %s: %w", p, e)
			}
		}
		if linkLike(p, st) {
			return nil, invalidResult(fmt.Errorf("directory replaced %s", p))
		}
		infos = append(infos, id)
		if filepath.Dir(p) == p {
			break
		}
	}
	return infos, nil
}
func InitRunDraftDir(dataDir string, runID domain.RunID) (RunDraftPaths, error) {
	var p RunDraftPaths
	if domain.ValidateRelativeSafePath(string(runID)) != nil || strings.ContainsAny(string(runID), `/\`) {
		return p, invalidResult(fmt.Errorf("invalid run ID"))
	}
	root, err := filepath.Abs(dataDir)
	if err != nil {
		return p, err
	}
	boundary := root
	if _, err = safeDirs(root, boundary); err != nil {
		return p, err
	}
	for _, part := range []string{"drafts", string(runID)} {
		root = filepath.Join(root, part)
		if err = os.Mkdir(root, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return p, err
		}
		if _, err = safeDirs(root, boundary); err != nil {
			return p, err
		}
	}
	p = RunDraftPaths{root, filepath.Join(root, "in"), filepath.Join(root, "out"), filepath.Join(root, "events")}
	for _, dir := range []string{p.InDir, p.OutDir, p.EventsDir} {
		if err = os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return p, err
		}
		if _, err = safeDirs(dir, boundary); err != nil {
			return p, err
		}
	}
	return p, nil
}
func readDraft(ctx context.Context, root, relative string) ([]byte, error) {
	return readDraftLimited(ctx, root, relative, 50<<20)
}

func readDraftLimited(ctx context.Context, root, relative string, limit int64) ([]byte, error) {
	if err := domain.ValidateRelativeSafePath(relative); err != nil {
		return nil, err
	}
	full := filepath.Join(root, filepath.FromSlash(relative))
	parent := filepath.Dir(full)
	before, err := safeDirs(parent, root)
	if err != nil {
		return nil, err
	}
	st, err := os.Lstat(full)
	if err != nil {
		return nil, err
	}
	var raw []byte
	_, err = readStable(ctx, full, st, limit, func(r io.Reader) (string, error) { var e error; raw, e = io.ReadAll(r); return hashBytes(raw), e })
	if err != nil {
		return nil, err
	}
	after, err := safeDirs(parent, root)
	if err != nil {
		return nil, err
	}
	if len(before) != len(after) {
		return nil, snapshotError("directory replaced")
	}
	for i := range before {
		if before[i] != after[i] {
			return nil, snapshotError("directory replaced")
		}
	}
	return raw, nil
}
func collectorAudit(ctx context.Context, tx store.TxStore, spec domain.RunSpec, cause error, unknown bool) error {
	_, err := tx.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		now := time.Now().UTC()
		code := domain.ErrInvalidSubmission
		var app *domain.AppError
		if errors.As(cause, &app) {
			code = app.Code
		}
		action := "collection_rejected"
		if code == domain.ErrForbiddenCrossMember {
			action = "cross_member_blocked"
		}
		if unknown {
			run, e := r.Run(spec.RunID)
			if e != nil {
				return e
			}
			if !run.State.IsTerminal() {
				run.State = domain.RunUnknown
				run.LastErrorCode = code
				if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRun, Run: &run}); e != nil {
					return e
				}
			}
		}
		return r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRuntimeAudit, RuntimeAudit: &domain.RuntimeAudit{ID: domain.AuditID(fmt.Sprintf("AUD-%s-%d", spec.RunID, now.UnixNano())), RunID: spec.RunID, PrincipalID: "runtime", Action: action, SubjectID: string(spec.RunID), Details: domain.RuntimeAuditDetails{Code: code, Message: cause.Error()}, CreatedAt: now}})
	})
	return err
}

type wireEvent struct {
	SchemaVersion     int               `json:"schema_version"`
	RunID             domain.RunID      `json:"run_id"`
	TaskID            domain.TaskID     `json:"task_id"`
	MemberID          domain.MemberID   `json:"member_id"`
	LeaseEpoch        int64             `json:"lease_epoch"`
	ServiceGeneration int64             `json:"service_generation"`
	Seq               int64             `json:"seq"`
	Kind              domain.ReportKind `json:"kind"`
	Target            struct {
		Type domain.TargetType `json:"type"`
		ID   string            `json:"id"`
	} `json:"target"`
	OccurredAt string    `json:"occurred_at"`
	Body       string    `json:"body"`
	Refs       []wireRef `json:"refs"`
}

func parseEvent(raw []byte, s domain.RunSpec, seq int64) (domain.RunEvent, error) {
	var ev domain.RunEvent
	d := json.NewDecoder(bytes.NewReader(raw))
	if e := uniqueJSON(d, 0); e != nil {
		return ev, invalidResult(e)
	}
	if _, e := d.Token(); e != io.EOF {
		return ev, invalidResult(fmt.Errorf("trailing JSON"))
	}
	if e := exactFields(raw, reflect.TypeOf(wireEvent{})); e != nil {
		return ev, invalidResult(e)
	}
	var keys map[string]json.RawMessage
	if e := json.Unmarshal(raw, &keys); e != nil {
		return ev, invalidResult(e)
	}
	typ := reflect.TypeOf(wireEvent{})
	for i := 0; i < typ.NumField(); i++ {
		v, ok := keys[typ.Field(i).Tag.Get("json")]
		if !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return ev, invalidResult(fmt.Errorf("missing event field"))
		}
	}
	var w wireEvent
	if e := json.Unmarshal(raw, &w); e != nil {
		return ev, invalidResult(e)
	}
	if w.Target.Type != domain.TargetTypeAdmin || w.Target.ID != "admin" {
		return ev, &domain.AppError{Code: domain.ErrForbiddenCrossMember, Message: "events may target only admin"}
	}
	at, e := time.Parse(time.RFC3339Nano, w.OccurredAt)
	if e != nil {
		return ev, invalidResult(e)
	}
	rr, e := refs(w.Refs)
	if e != nil {
		return ev, invalidResult(e)
	}
	if w.SchemaVersion != 1 || w.RunID != s.RunID || w.TaskID != s.Fence.TaskID || w.MemberID != s.Fence.MemberID || w.LeaseEpoch != s.Fence.LeaseEpoch || w.ServiceGeneration != s.Fence.ServiceGeneration || w.Seq != seq || seq < 1 || !w.Kind.Valid() {
		return ev, invalidResult(fmt.Errorf("event identity mismatch"))
	}
	if w.Kind == domain.ReportHelpBlock && (strings.TrimSpace(w.Body) == "" || len(rr) == 0) {
		return ev, invalidResult(fmt.Errorf("help_block requires reason and evidence"))
	}
	return domain.RunEvent{RunID: w.RunID, TaskID: w.TaskID, MemberID: w.MemberID, LeaseEpoch: w.LeaseEpoch, ServiceGeneration: w.ServiceGeneration, Seq: seq, Kind: w.Kind, TargetType: w.Target.Type, TargetID: w.Target.ID, Body: w.Body, Refs: rr, OccurredAt: at, ContentSHA256: hashBytes(raw), ReceivedAt: time.Now().UTC()}, nil
}
func CollectEvents(ctx context.Context, spec domain.RunSpec, eventsDir string, nextSeq int64, tx store.TxStore, onHelpBlock func(domain.RunEvent) error, stopTree func() error) (int64, error) {
	if spec.DraftDir == "" || filepath.Clean(eventsDir) != filepath.Join(filepath.Clean(spec.DraftDir), "events") {
		return nextSeq, invalidResult(fmt.Errorf("run event root mismatch"))
	}
	if nextSeq < 1 {
		return nextSeq, invalidResult(fmt.Errorf("sequence starts at one"))
	}
	for {
		raw, err := readDraft(ctx, eventsDir, fmt.Sprintf("%06d.json", nextSeq))
		if errors.Is(err, os.ErrNotExist) {
			return nextSeq, nil
		}
		var ev domain.RunEvent
		if err != nil {
			return nextSeq, errors.Join(err, collectorAudit(ctx, tx, spec, err, false))
		}
		_, err = tx.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
			old, e := r.RunEvent(spec.RunID, nextSeq)
			if e != nil {
				return e
			}
			if old != nil {
				if old.ContentSHA256 != hashBytes(raw) {
					return &domain.AppError{Code: domain.ErrIdempotencyConflict, Message: "event bytes changed"}
				}
				ev = *old
				return nil
			}
			ev, e = parseEvent(raw, spec, nextSeq)
			if e != nil {
				return e
			}
			members, e := store.MemberHandles(r, ev.Body)
			if e != nil {
				return e
			}
			if e = domain.ValidateMemberRoute(spec.Fence.MemberID, ev.TargetType, ev.TargetID, ev.Body, members); e != nil {
				return e
			}
			run, e := r.Run(spec.RunID)
			if e != nil {
				return e
			}
			if run.Purpose == domain.RunPurposeInquire && ev.Kind == domain.ReportDeliver {
				return &domain.AppError{Code: domain.ErrInvalidTransition, Message: "inquiry runs cannot deliver"}
			}
			if e = r.CheckFence(spec.Fence); e != nil {
				return e
			}
			if e = r.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRunEvent, RunEvent: &ev}); e != nil {
				return e
			}
			return nil
		})
		if err != nil {
			return nextSeq, errors.Join(err, collectorAudit(context.WithoutCancel(ctx), tx, spec, err, false))
		}
		if ev.Kind == domain.ReportHelpBlock {
			if onHelpBlock == nil || stopTree == nil {
				return nextSeq, invalidResult(fmt.Errorf("help_block handlers required"))
			}
			// Reinvoke on replay: a crash between event commit and callback must not lose the block.
			err = onHelpBlock(ev)
			stopErr := stopTree()
			if err != nil || stopErr != nil {
				return nextSeq, errors.Join(err, stopErr)
			}
			return nextSeq + 1, nil
		}
		nextSeq++
	}
}
func CollectFinalResult(ctx context.Context, spec domain.RunSpec, draft RunDraftPaths, cliOut domain.CLIOutput, workdirRoot, baseSnapshotHash string, objects store.ObjectStore, tx store.TxStore, submitter CandidateSubmitter) (result domain.CommitResult, err error) {
	if spec.Purpose == domain.RunPurposeInquire {
		return result, &domain.AppError{Code: domain.ErrInvalidTransition, Message: "inquiry runs cannot deliver"}
	}
	if spec.Purpose == domain.RunPurposeReview && (spec.FilterPolicy.Mode != "none" || workdirRoot != "" || baseSnapshotHash != "") {
		return result, invalidResult(fmt.Errorf("review delivery requires directory-free collection"))
	}
	defer func() {
		if err != nil {
			// A rejected execution may already have changed the workdir. Never
			// make it eligible for an automatic retry or release its lock.
			err = errors.Join(err, collectorAudit(context.WithoutCancel(ctx), tx, spec, err, !cliOut.Stop.ConfirmedStopped || spec.Purpose == domain.RunPurposeExecute))
		}
	}()
	if !cliOut.Stop.ConfirmedStopped {
		return result, invalidResult(fmt.Errorf("process tree termination unconfirmed; manual verification required"))
	}
	if spec.DraftDir == "" || filepath.Clean(draft.RootDir) != filepath.Clean(spec.DraftDir) || filepath.Clean(draft.OutDir) != filepath.Join(filepath.Clean(draft.RootDir), "out") || filepath.Base(draft.RootDir) != string(spec.RunID) {
		return result, invalidResult(fmt.Errorf("run draft root mismatch"))
	}
	var hashes []string
	if err = tx.View(ctx, func(r store.ReadRepository) error {
		var e error
		hashes, e = r.AdminCredentialHashes()
		return e
	}); err != nil {
		return
	}
	scrub := domain.KnownCredentialScrubber([]string{EnvCredentialValue(spec.CLI.CredentialRef)}, hashes)
	cliOut.ResultJSON, err = readDraft(ctx, draft.OutDir, "result.json")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return collectNativeResult(ctx, spec, draft, cliOut, workdirRoot, baseSnapshotHash, objects, tx, submitter, scrub)
		}
		return
	}
	if raw := string(cliOut.ResultJSON); scrub(raw) != raw {
		return result, invalidResult(fmt.Errorf("result contains protected credentials"))
	}
	c, e := normalizeResult(ctx, spec, cliOut)
	if e != nil {
		return result, e
	}
	for _, a := range append([]domain.ArtifactRef{c.Report}, c.Artifacts...) {
		raw, e := readDraft(ctx, draft.OutDir, a.Path)
		if e != nil {
			return result, e
		}
		if int64(len(raw)) != a.Object.Size || hashBytes(raw) != a.Object.SHA256 {
			return result, invalidResult(fmt.Errorf("artifact hash or size mismatch"))
		}
		if content := string(raw); scrub(content) != content {
			return result, invalidResult(fmt.Errorf("artifact contains protected credentials"))
		}
		if _, e = objects.PutVerified(ctx, bytes.NewReader(raw), domain.ObjectExpectation{SHA256: a.Object.SHA256, Size: a.Object.Size, MediaType: a.Object.MediaType}); e != nil {
			return result, e
		}
	}
	if spec.FilterPolicy.Mode == "workdir" {
		if e = VerifyFilterSources(ctx, workdirRoot, spec.FilterPolicy); e != nil {
			return result, e
		}
		w1, e := CaptureSnapshot(ctx, workdirRoot, spec.FilterPolicy, objects)
		if e != nil {
			return result, e
		}
		diff, e := CompareSnapshots(ctx, baseSnapshotHash, w1.ManifestHash, objects, spec.FileScope, spec.FilterPolicy.CaseInsensitive)
		if e != nil {
			return result, e
		}
		c.BaseSnapshotHash = baseSnapshotHash
		c.ResultSnapshotHash = w1.ManifestHash
		c.PatchObjectHash = diff.PatchObjectHash
		c.ObservedGitHead = w1.ObservedGitHead
	}
	result, err = submitter.SubmitCandidate(ctx, c)
	if err == nil {
		gitSnap := CaptureGitDiff(ctx, workdirRoot)
		diffPatch := gitSnap.Patch
		if diffPatch == "" && c.PatchObjectHash != "" {
			diffPatch = readPatchPreview(ctx, objects, c.PatchObjectHash)
		}
		updateRunTraceDelivery(ctx, tx, spec.RunID, gitSnap.Stat, scrub(RedactLog(diffPatch)), firstReportRevision(result))
	}
	return result, err
}
