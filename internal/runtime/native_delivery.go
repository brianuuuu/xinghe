package runtime

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

// collectNativeResult wraps the natural output of a native Codex / Antigravity CLI
// into a formal, immutable `report.md` delivery when the CLI did not write private
// `out/result.json`. Both code deliveries and analysis/review reports always produce
// a persisted Markdown result document (`report.md`) linked into the audit chain.
func collectNativeResult(
	ctx context.Context,
	spec domain.RunSpec,
	draft RunDraftPaths,
	cliOut domain.CLIOutput,
	workdirRoot, baseSnapshotHash string,
	objects store.ObjectStore,
	tx store.TxStore,
	submitter CandidateSubmitter,
	scrub func(string) string,
) (domain.CommitResult, error) {
	exitCode := 0
	if cliOut.ExitCode != nil {
		exitCode = *cliOut.ExitCode
	}

	// 1. Gather member's explanation: prefer explicit out/report.md, else Codex -o file, else parsed stream reply.
	var explicitReport string
	if raw, err := readDraft(ctx, draft.OutDir, "report.md"); err == nil && strings.TrimSpace(string(raw)) != "" {
		explicitReport = strings.TrimSpace(string(raw))
	}
	var lastMsgBytes []byte
	if raw, err := readDraft(ctx, draft.OutDir, "last_message.md"); err == nil {
		lastMsgBytes = raw
	}
	replyText := explicitReport
	if replyText == "" {
		replyText = ExtractFinalAssistantReply(spec.CLI.Harness, cliOut.Stdout, lastMsgBytes)
	}
	stderrText := strings.TrimSpace(string(cliOut.Stderr))

	// 2. Capture git diff (when workdir is a git repository).
	gitSnap := CaptureGitDiff(ctx, workdirRoot)

	// 3. Determine outcome & human-readable one-line summary.
	outcome := domain.SubmissionOutcomeCompleted
	if exitCode != 0 {
		outcome = domain.SubmissionOutcomeFailed
	}

	// 4. Build formal Markdown report.md (要素 ③).
	reportBody := buildFormalReportMarkdown(spec, outcome, exitCode, replyText, stderrText, gitSnap)
	reportBody = scrub(RedactLog(reportBody))
	reportBody = neutralizeProseMentions(reportBody)
	if !strings.HasSuffix(reportBody, "\n") {
		reportBody += "\n"
	}

	summary := extractConciseSummary(outcome, exitCode, replyText, stderrText, gitSnap)
	summary = scrub(RedactLog(summary))
	summary = neutralizeProseMentions(summary)

	// Persist formal report.md into draft out/ and immutable object store.
	reportBytes := []byte(reportBody)
	_ = os.WriteFile(filepath.Join(draft.OutDir, "report.md"), reportBytes, 0600)
	reportHash := hashBytes(reportBytes)
	reportRef, err := objects.PutVerified(ctx, bytes.NewReader(reportBytes), domain.ObjectExpectation{
		SHA256:    reportHash,
		Size:      int64(len(reportBytes)),
		MediaType: "text/markdown",
	})
	if err != nil {
		return domain.CommitResult{}, err
	}

	c := domain.Candidate{
		SchemaVersion:         1,
		RunID:                 spec.RunID,
		TaskID:                spec.Fence.TaskID,
		MemberID:              spec.Fence.MemberID,
		TaskRevisionID:        spec.Fence.TaskRevisionID,
		SpecRevision:          spec.Fence.SpecRevision,
		AppointmentRevisionID: spec.Fence.AppointmentRevisionID,
		LeaseEpoch:            spec.Fence.LeaseEpoch,
		ServiceGeneration:     spec.Fence.ServiceGeneration,
		InputRefs:             spec.Fence.InputRefs,
		TargetSubmissionID:    spec.Fence.TargetSubmissionID,
		BindingVersion:        spec.Fence.BindingVersion,
		Outcome:               outcome,
		Report:                domain.ArtifactRef{Path: "report.md", Object: reportRef},
		Artifacts:             []domain.ArtifactRef{},
		Summary:               summary,
		Checks:                []domain.CheckResult{},
		FilterPolicy:          spec.FilterPolicy,
		ExitCode:              &exitCode,
		ProcessTreeStopped:    true,
	}

	// 5. Capture workdir snapshot & diff (allow empty file_scope on native runs while still protecting sensitive paths).
	var fallbackPatch string
	if spec.FilterPolicy.Mode == "workdir" {
		if err := VerifyFilterSources(ctx, workdirRoot, spec.FilterPolicy); err != nil {
			return domain.CommitResult{}, err
		}
		w1, err := CaptureSnapshot(ctx, workdirRoot, spec.FilterPolicy, objects)
		if err != nil {
			return domain.CommitResult{}, err
		}
		diff, err := compareSnapshots(ctx, baseSnapshotHash, w1.ManifestHash, objects, spec.FileScope, spec.FilterPolicy.CaseInsensitive, true)
		if err != nil {
			return domain.CommitResult{}, err
		}
		c.BaseSnapshotHash = baseSnapshotHash
		c.ResultSnapshotHash = w1.ManifestHash
		c.PatchObjectHash = diff.PatchObjectHash
		c.ObservedGitHead = w1.ObservedGitHead
		if !gitSnap.IsRepo && diff.PatchObjectHash != "" {
			fallbackPatch = readPatchPreview(ctx, objects, diff.PatchObjectHash)
			if len(diff.Changes) > 0 && gitSnap.Stat == "" {
				var lines []string
				for _, ch := range diff.Changes {
					p := ch.NewPath
					if p == "" {
						p = ch.OldPath
					}
					lines = append(lines, fmt.Sprintf("%s %s", ch.Kind, p))
				}
				gitSnap.Stat = strings.Join(lines, "\n")
			}
		}
	}

	res, err := submitter.SubmitCandidate(ctx, c)
	if err != nil {
		return res, err
	}

	// 6. Enrich run_traces with captured git diff & report revision ID (三要素串联).
	diffPatch := gitSnap.Patch
	if diffPatch == "" {
		diffPatch = fallbackPatch
	}
	updateRunTraceDelivery(ctx, tx, spec.RunID, gitSnap.Stat, scrub(RedactLog(diffPatch)), firstReportRevision(res))
	return res, nil
}

func buildFormalReportMarkdown(spec domain.RunSpec, outcome domain.SubmissionOutcome, exitCode int, replyText, stderrText string, gitSnap GitDiffSnapshot) string {
	var b strings.Builder
	effort := strings.TrimSpace(spec.CLI.ReasoningEffort)
	if effort == "" {
		effort = "default"
	}
	fmt.Fprintf(&b, "---\nrun_id: %s\ntask_id: %s\nmember_id: %s\nharness: %s\nmodel: %s\nreasoning_effort: %s\noutcome: %s\nexit_code: %d\ngenerated_at: %s\n---\n\n",
		spec.RunID, spec.Fence.TaskID, spec.Fence.MemberID, spec.CLI.Harness, spec.CLI.Model, effort, outcome, exitCode, time.Now().UTC().Format(time.RFC3339))

	if replyText != "" {
		b.WriteString(replyText)
		b.WriteString("\n")
	} else if outcome == domain.SubmissionOutcomeFailed {
		fmt.Fprintf(&b, "# 执行失败说明\n\nCLI 以退出码 `%d` 结束，未返回正文内容。\n", exitCode)
	} else {
		b.WriteString("# 交付说明\n\nCLI 执行完成（退出码 `0`）。\n")
	}

	if gitSnap.Status != "" || gitSnap.Stat != "" {
		b.WriteString("\n## 工作区变更摘要\n\n```text\n")
		if gitSnap.Status != "" {
			b.WriteString(gitSnap.Status)
			if gitSnap.Stat != "" && gitSnap.Stat != gitSnap.Status {
				b.WriteString("\n\n")
				b.WriteString(gitSnap.Stat)
			}
		} else {
			b.WriteString(gitSnap.Stat)
		}
		b.WriteString("\n```\n")
	}

	if outcome == domain.SubmissionOutcomeFailed && stderrText != "" {
		excerpt := stderrText
		if len(excerpt) > 4000 {
			excerpt = excerpt[:4000] + "\n…"
		}
		b.WriteString("\n## 错误日志（stderr）\n\n```text\n")
		b.WriteString(excerpt)
		b.WriteString("\n```\n")
	}
	return b.String()
}

func extractConciseSummary(outcome domain.SubmissionOutcome, exitCode int, replyText, stderrText string, gitSnap GitDiffSnapshot) string {
	source := replyText
	if source == "" && outcome == domain.SubmissionOutcomeFailed {
		source = stderrText
	}
	for _, raw := range strings.Split(source, "\n") {
		line := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(raw), "#-*>` "))
		if line == "" || strings.HasPrefix(line, "---") || strings.HasPrefix(line, "```") {
			continue
		}
		runes := []rune(line)
		if len(runes) > 160 {
			return string(runes[:160]) + "…"
		}
		return line
	}
	if outcome == domain.SubmissionOutcomeFailed {
		return fmt.Sprintf("CLI 执行失败（exit %d）", exitCode)
	}
	if gitSnap.Status != "" {
		return "已完成代码修改并生成交付说明文件"
	}
	return "已完成执行并生成交付说明文件"
}

func firstReportRevision(res domain.CommitResult) domain.RevisionID {
	if len(res.RevisionIDs) > 0 {
		return res.RevisionIDs[0]
	}
	return ""
}

func readPatchPreview(ctx context.Context, objects store.ObjectStore, hash string) string {
	f, err := objects.OpenVerified(ctx, domain.ObjectRef{SHA256: hash})
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxCapturedGitPatchBytes))
	if err != nil {
		return ""
	}
	return string(b)
}

func updateRunTraceDelivery(ctx context.Context, tx store.TxStore, runID domain.RunID, stat, patch string, reportRevID domain.RevisionID) {
	if tx == nil || runID == "" {
		return
	}
	_, _ = tx.Transact(context.WithoutCancel(ctx), domain.CommandContext{}, func(r store.TxRepository) error {
		trace, err := r.RunTrace(runID)
		if err != nil || trace == nil {
			return err
		}
		if stat != "" {
			trace.GitDiffStat = stat
		}
		if patch != "" {
			trace.GitDiffPatch = patch
		}
		if reportRevID != "" {
			trace.ReportRevisionID = reportRevID
		}
		trace.UpdatedAt = time.Now().UTC()
		return r.SaveRunTrace(*trace)
	})
}

// neutralizeProseMentions wraps bare `@token` mentions in Markdown prose inside
// backticks so native CLI outputs mentioning packages (e.g. `@types/node`) or
// annotations (`@Override`) are never rejected by the cross-member mention gate.
func neutralizeProseMentions(body string) string {
	if len(domain.DirectedMentions(body)) == 0 {
		return body
	}
	var out strings.Builder
	var fence byte
	var width int
	lines := strings.Split(body, "\n")
	for idx, rawLine := range lines {
		if idx > 0 {
			out.WriteByte('\n')
		}
		line := strings.TrimSuffix(rawLine, "\r")
		trimmed := strings.TrimLeft(line, " ")
		if len(line)-len(trimmed) <= 3 && len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
			marker := trimmed[0]
			n := len(trimmed) - len(strings.TrimLeft(trimmed, string(marker)))
			if fence == 0 && n >= 3 && (marker != '`' || !strings.ContainsRune(trimmed[n:], '`')) {
				fence, width = marker, n
				out.WriteString(rawLine)
				continue
			}
			if marker == fence && n >= width && strings.TrimSpace(trimmed[n:]) == "" {
				fence = 0
				out.WriteString(rawLine)
				continue
			}
		}
		if fence != 0 || !strings.ContainsRune(line, '@') {
			out.WriteString(rawLine)
			continue
		}
		out.WriteString(neutralizeLineMentions(line))
	}
	return out.String()
}

func neutralizeLineMentions(line string) string {
	runes := []rune(line)
	ends := map[int]int{}
	next := map[int]int{}
	for i := len(runes); i > 0; {
		i--
		if runes[i] != '`' {
			continue
		}
		end := i + 1
		for i > 0 && runes[i-1] == '`' {
			i--
		}
		n := end - i
		ends[i] = next[n]
		next[n] = end
	}
	isWord := func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '-' || r == '_'
	}
	var b strings.Builder
	for i := 0; i < len(runes); i++ {
		if end := ends[i]; end > 0 {
			b.WriteString(string(runes[i:end]))
			i = end - 1
			continue
		}
		if runes[i] == '@' && (i == 0 || unicode.IsSpace(runes[i-1]) || unicode.IsPunct(runes[i-1]) || unicode.IsSymbol(runes[i-1])) {
			end := i + 1
			for end < len(runes) && (isWord(runes[end]) || runes[end] == '.' && end > i+1 && end+1 < len(runes) && isWord(runes[end+1])) {
				end++
			}
			if end > i+1 {
				token := string(runes[i+1 : end])
				if !strings.EqualFold(token, "admin") {
					b.WriteByte('`')
					b.WriteString(string(runes[i:end]))
					b.WriteByte('`')
					i = end - 1
					continue
				}
			}
		}
		b.WriteRune(runes[i])
	}
	return b.String()
}
