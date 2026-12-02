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
	"slices"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

type ContextPackBuilder interface {
	BuildContextPack(context.Context, domain.ContextPackInput) (domain.ContextPack, error)
}

// MaterializeContextPack reads one database snapshot and verifies objects before
// allowing any pack files to be written. The manifest is an immutable object.
func MaterializeContextPack(ctx context.Context, r store.TxStore, objects store.ObjectStore, builder ContextPackBuilder, spec domain.RunSpec, paths RunDraftPaths, budget domain.ContextPackBudget) (domain.ContextPack, error) {
	if r == nil || objects == nil || builder == nil {
		return domain.ContextPack{}, &domain.AppError{Code: domain.ErrNotReady, Message: "context pack dependencies unavailable"}
	}
	forbidden := append(slices.Clone(spec.ContextForbiddenValues), EnvCredentialValue(spec.CLI.CredentialRef))
	input := domain.ContextPackInput{Budget: budget, BindingVersion: spec.Fence.BindingVersion, ForbiddenValues: contextForbiddenValues(forbidden)}
	var artifacts []domain.ObjectRef
	err := r.View(ctx, func(repo store.ReadRepository) error {
		var err error
		input.ForbiddenCredentialHashes, err = repo.AdminCredentialHashes()
		if err != nil {
			return err
		}
		artifacts, err = loadContextRecords(repo, spec, &input)
		return err
	})
	if err != nil {
		return domain.ContextPack{}, err
	}
	if err = verifyContextObjects(ctx, objects, &input, artifacts); err != nil {
		return domain.ContextPack{}, err
	}
	pack, err := builder.BuildContextPack(ctx, input)
	if err != nil {
		return domain.ContextPack{}, err
	}
	if err = writeContextPack(ctx, objects, spec, paths, pack, budget); err != nil {
		return domain.ContextPack{}, err
	}
	_, err = r.Transact(ctx, domain.CommandContext{}, func(repo store.TxRepository) error {
		if err := repo.CheckFence(spec.Fence); err != nil {
			return err
		}
		now := time.Now().UTC()
		return repo.ApplyRuntime(domain.RuntimeMutation{Kind: domain.RuntimeMutateRuntimeAudit, RuntimeAudit: &domain.RuntimeAudit{
			ID: domain.AuditID(fmt.Sprintf("AUD-%s-context-%d", spec.RunID, now.UnixNano())), RunID: spec.RunID, PrincipalID: "runtime",
			Action: "context_pack_materialized", SubjectID: string(spec.RunID), CreatedAt: now,
			Details: domain.RuntimeAuditDetails{ContextManifestHash: pack.ContextManifestHash, TokenEstimate: pack.Manifest.TokenEstimate,
				TokenBudget: pack.Manifest.TokenBudget, TrimmedHistoryCount: pack.Manifest.TrimmedHistoryCount, ExcludedForeignMessages: pack.Manifest.ExcludedForeignMessages},
		}})
	})
	if err != nil {
		return domain.ContextPack{}, err
	}
	return pack, nil
}

func loadContextRecords(r store.ReadRepository, spec domain.RunSpec, input *domain.ContextPackInput) ([]domain.ObjectRef, error) {
	f := spec.Fence
	run, err := r.Run(spec.RunID)
	if err != nil {
		return nil, err
	}
	if run.ID != f.RunID || run.State != domain.RunStarting || run.StopRequestedAt != nil || run.TaskID != f.TaskID || run.MemberID != f.MemberID || run.Purpose != spec.Purpose || run.TaskRevisionID != f.TaskRevisionID || run.SpecRevision != f.SpecRevision || run.AppointmentRevisionID != f.AppointmentRevisionID || run.LeaseEpoch != f.LeaseEpoch || run.ServiceGeneration != f.ServiceGeneration || !slices.Equal(run.ContextRefs, spec.ContextRefs) {
		return nil, contextBaselineError("run context authorization changed", nil)
	}
	input.Run = run
	current, err := r.Task(run.TaskID)
	if err != nil {
		return nil, err
	}
	if current.SpecRevision != f.SpecRevision || current.TargetSubmissionID != f.TargetSubmissionID || !slices.Equal(current.Inputs, f.InputRefs) {
		return nil, contextBaselineError("task context baseline changed", nil)
	}
	if input.TaskRevision, err = loadContextRevision(r, run.TaskRevisionID); err != nil {
		return nil, err
	}
	doc := input.TaskRevision.Structured.Task
	if doc == nil || doc.Task.ID != run.TaskID || input.TaskRevision.SpecRevision != f.SpecRevision || doc.Task.TargetSubmissionID != f.TargetSubmissionID || !slices.Equal(doc.Task.Inputs, f.InputRefs) {
		return nil, contextBaselineError("fixed task context does not match authorization", nil)
	}
	if input.AppointmentRevision, err = loadContextRevision(r, run.AppointmentRevisionID); err != nil {
		return nil, err
	}
	appointment := input.AppointmentRevision.Structured.Appointment
	if input.AppointmentRevision.DocType != domain.DocTypeAppointment || appointment == nil || appointment.MemberID != run.MemberID || appointment.RevokedAt != nil {
		return nil, contextBaselineError("fixed appointment does not authorize this member", nil)
	}
	if input.RoleRevision, err = loadContextRevision(r, appointment.RoleRevisionID); err != nil {
		return nil, err
	}
	refs, err := domain.ContextPackRefs(run, doc.Task)
	if err != nil {
		return nil, err
	}
	var artifacts []domain.ObjectRef
	reportRefs := map[domain.RevisionID]bool{}
	for _, ref := range refs {
		if ref.SubmissionID == "" {
			continue
		}
		sub, e := r.Submission(ref.SubmissionID)
		if e != nil {
			return nil, contextBaselineError("selected submission is unavailable", e)
		}
		report, e := loadContextRevision(r, sub.ReportRevisionID)
		if e != nil {
			return nil, e
		}
		input.Submissions = append(input.Submissions, domain.ContextPackSubmission{Submission: sub, Report: report})
		reportRefs[report.ID] = true
		for _, artifact := range sub.ArtifactRefs {
			artifacts = append(artifacts, artifact.Object)
		}
	}
	for _, ref := range refs {
		switch {
		case ref.RevisionID == run.TaskRevisionID, ref.RevisionID == run.AppointmentRevisionID, ref.RevisionID == appointment.RoleRevisionID:
		case reportRefs[ref.RevisionID]:
		case ref.RevisionID != "":
			rev, e := loadContextRevision(r, ref.RevisionID)
			if e != nil {
				return nil, e
			}
			if rev.DocType != domain.DocTypeProjectDoc || rev.Structured.ProjectDoc == nil {
				return nil, contextBaselineError("selected context revision is not a project document", nil)
			}
			input.ProjectDocs = append(input.ProjectDocs, rev)
			for _, artifact := range rev.Structured.ProjectDoc.ArtifactRefs {
				artifacts = append(artifacts, artifact.Object)
			}
		case ref.ObjectHash != "":
			input.Objects = append(input.Objects, domain.ObjectRef{SHA256: ref.ObjectHash})
		}
	}
	q := domain.ListQuery{Kind: domain.ListMessages, TaskID: run.TaskID, Limit: 1000}
	for {
		page, err := r.List(q)
		if err != nil {
			return nil, err
		}
		for _, message := range page.Messages {
			if domain.ContextMessageVisible(message, run.TaskID, run.MemberID) {
				input.Messages = append(input.Messages, message)
			} else {
				input.ExcludedForeignMessages++
			}
		}
		if page.NextCursor == "" {
			return artifacts, nil
		}
		q.Cursor = page.NextCursor
	}
}

func contextBaselineError(message string, cause error) error {
	if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return cause
	}
	return &domain.AppError{Code: domain.ErrInputChanged, Message: message, Cause: cause}
}

func loadContextRevision(r store.ReadRepository, id domain.RevisionID) (domain.Revision, error) {
	if !domain.IsFixedContextID(string(id)) {
		return domain.Revision{}, contextBaselineError("fixed context revision required", nil)
	}
	rev, err := r.Revision(id)
	if err != nil || rev.ID != id || !rev.HasVerifiedContextContent() {
		return domain.Revision{}, contextBaselineError("context revision unavailable or hash mismatch", err)
	}
	return rev, nil
}

func verifyContextObjects(ctx context.Context, objects store.ObjectStore, input *domain.ContextPackInput, artifacts []domain.ObjectRef) error {
	for _, ref := range artifacts {
		size, err := readContextObject(ctx, objects, ref, io.Discard)
		if err != nil || size != ref.Size {
			return contextBaselineError("fixed context artifact unavailable or size mismatch", err)
		}
	}
	for i, ref := range input.Objects {
		size, err := readContextObject(ctx, objects, ref, io.Discard)
		if err != nil {
			return contextBaselineError("fixed context object unavailable", err)
		}
		input.Objects[i].Size = size
	}
	target := input.TaskRevision.Structured.Task.Task.TargetSubmissionID
	for _, item := range input.Submissions {
		sub := item.Submission
		if sub.ID == target {
			input.ReviewTarget = &domain.ContextPackReviewTarget{SubmissionID: target}
			if input.Run.Purpose == domain.RunPurposeReview {
				report := domain.ObjectRef{SHA256: item.Report.ContentSHA256, Size: int64(len(item.Report.RawMarkdown))}
				size, err := readContextObject(ctx, objects, report, io.Discard)
				if err != nil || size != report.Size {
					return contextBaselineError("fixed review report object unavailable or size mismatch", err)
				}
			}
		}
		for _, hash := range []string{sub.BaseSnapshotHash, sub.ResultSnapshotHash, sub.PatchObjectHash} {
			if hash == "" {
				continue
			}
			if sub.ID == target && hash == sub.ResultSnapshotHash {
				continue // Read and summarize the W1 manifest below.
			}
			f, err := objects.OpenVerified(ctx, domain.ObjectRef{SHA256: hash})
			if err != nil {
				return contextBaselineError("upstream snapshot or patch unavailable", err)
			}
			if err = f.Close(); err != nil {
				return err
			}
		}
		if sub.ID == target && sub.ResultSnapshotHash != "" {
			snapshot, size, err := loadReviewManifest(ctx, objects, sub)
			if err != nil {
				return err
			}
			input.ReviewTarget.FrozenManifest = &domain.ContextPackFrozenManifest{SHA256: sub.ResultSnapshotHash, Size: size, EntryCount: len(snapshot.Entries)}
		}
	}
	return nil
}

func readContextObject(ctx context.Context, objects store.ObjectStore, ref domain.ObjectRef, dst io.Writer) (int64, error) {
	f, err := objects.OpenVerified(ctx, ref)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(dst, f)
	return n, errors.Join(err, f.Close())
}

func contextForbiddenValues(explicit []string) []string {
	values := append([]string{}, explicit...)
	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		name = strings.ToUpper(name)
		if adminEnvironment(name) {
			values = append(values, value)
			continue
		}
		for _, suffix := range []string{"API_KEY", "APIKEY", "TOKEN", "PASSWORD", "PASSWD", "SECRET", "SECRET_KEY", "CREDENTIAL", "COOKIE", "PRIVATE_KEY", "CSRF"} {
			if name == suffix || strings.HasSuffix(name, "_"+suffix) {
				values = append(values, value)
				break
			}
		}
	}
	return values
}

// EnvCredentialValue resolves only symbolic environment references for redaction.
func EnvCredentialValue(ref string) string {
	kind, name, _ := strings.Cut(ref, ":")
	if kind != "env" || name == "" {
		return ""
	}
	return os.Getenv(name)
}

func writeContextPack(ctx context.Context, objects store.ObjectStore, spec domain.RunSpec, paths RunDraftPaths, pack domain.ContextPack, budget domain.ContextPackBudget) error {
	if !filepath.IsAbs(paths.RootDir) || paths.RootDir != spec.DraftDir || filepath.Base(paths.RootDir) != string(spec.RunID) || filepath.Base(filepath.Dir(paths.RootDir)) != "drafts" || paths.InDir != filepath.Join(paths.RootDir, "in") {
		return contextBaselineError("unsafe context input directory", nil)
	}
	before, err := safeDirs(paths.InDir, paths.RootDir)
	if err != nil {
		return err
	}
	files, raw, err := validateContextFiles(pack, budget)
	if err != nil {
		return err
	}
	checkDir := func() error {
		after, err := safeDirs(paths.InDir, paths.RootDir)
		if err != nil || !slices.Equal(before, after) {
			return contextBaselineError("context input directory changed", err)
		}
		return nil
	}
	entries, err := os.ReadDir(paths.InDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		file, ok := files[entry.Name()]
		if !ok {
			return contextBaselineError("unexpected existing context input file", nil)
		}
		info, err := entry.Info()
		if err != nil || info.Mode().Perm()&0222 != 0 {
			return contextBaselineError("existing context input file is not read-only", err)
		}
		existing, err := readDraft(ctx, paths.InDir, file.Path)
		if err != nil || !bytes.Equal(existing, file.Body) {
			return contextBaselineError("existing context input file differs from fixed pack", err)
		}
		delete(files, entry.Name())
	}
	ref, err := objects.PutVerified(ctx, bytes.NewReader(raw), domain.ObjectExpectation{SHA256: pack.ContextManifestHash, Size: int64(len(raw)), MediaType: "application/json"})
	if err != nil || ref.SHA256 != pack.ContextManifestHash || ref.Size != int64(len(raw)) {
		return contextBaselineError("context manifest object verification failed", err)
	}
	for _, file := range pack.Files {
		if _, missing := files[file.Path]; !missing {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := checkDir(); err != nil {
			return err
		}
		f, err := os.OpenFile(filepath.Join(paths.InDir, file.Path), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0400)
		if err != nil {
			return err
		}
		_, err = f.Write(file.Body)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	entries, err = os.ReadDir(paths.InDir)
	if err != nil || len(entries) != len(pack.Files) {
		return contextBaselineError("context input directory contents changed", err)
	}
	return checkDir()
}

func validateContextFiles(pack domain.ContextPack, budget domain.ContextPackBudget) (map[string]domain.ContextPackFile, []byte, error) {
	files := make(map[string]domain.ContextPackFile, len(pack.Files))
	var listed []domain.ContextPackFileInfo
	var total int
	for i, file := range pack.Files {
		if domain.ValidateRelativeSafePath(file.Path) != nil || strings.Contains(file.Path, "/") || file.Path != strings.ToLower(file.Path) ||
			(i > 0 && pack.Files[i-1].Path >= file.Path) || file.Size != len(file.Body) || file.SHA256 != hashBytes(file.Body) {
			return nil, nil, contextBaselineError("invalid context pack file metadata", nil)
		}
		files[file.Path] = file
		total += file.Size
		if file.Path != "context_manifest.json" {
			listed = append(listed, file.ContextPackFileInfo)
		}
	}
	for _, path := range []string{"task.md", "appointment.md", "role.md", "instructions.md", "protocol.json", "schema.json", "context_manifest.json"} {
		if file, ok := files[path]; !ok || file.Size == 0 {
			return nil, nil, contextBaselineError("required context pack file is missing", nil)
		}
	}
	manifest := files["context_manifest.json"]
	raw, err := json.Marshal(pack.Manifest)
	if err != nil || manifest.SHA256 != pack.ContextManifestHash || !bytes.Equal(raw, manifest.Body) || !slices.Equal(listed, pack.Manifest.Files) || total != pack.Manifest.TokenEstimate || total > pack.Manifest.TokenBudget || (budget.TokenBudget != 0 && budget.TokenBudget != pack.Manifest.TokenBudget) {
		return nil, nil, contextBaselineError("context manifest does not match the fixed pack or budget", err)
	}
	return files, raw, nil
}
