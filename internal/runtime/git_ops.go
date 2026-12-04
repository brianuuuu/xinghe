package runtime

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const maxCapturedGitPatchBytes = 512 << 10

// GitDiffSnapshot holds working-tree change summaries captured after a run.
type GitDiffSnapshot struct {
	IsRepo bool
	Head   string
	Status string
	Stat   string
	Patch  string
}

// CaptureGitDiff inspects a workdir with read-only git commands (status/diff/rev-parse).
// Non-git directories return IsRepo=false without error.
func CaptureGitDiff(ctx context.Context, workdir string) GitDiffSnapshot {
	if strings.TrimSpace(workdir) == "" {
		return GitDiffSnapshot{}
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	inside, err := runGit(cctx, workdir, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(inside) != "true" {
		return GitDiffSnapshot{}
	}
	snap := GitDiffSnapshot{IsRepo: true}
	if head, err := runGit(cctx, workdir, "rev-parse", "HEAD"); err == nil {
		snap.Head = strings.TrimSpace(head)
	}
	if status, err := runGit(cctx, workdir, "status", "--short"); err == nil {
		snap.Status = strings.TrimSpace(status)
	}
	if stat, err := runGit(cctx, workdir, "diff", "--stat"); err == nil {
		snap.Stat = strings.TrimSpace(stat)
	}
	if snap.Stat == "" && snap.Status != "" {
		snap.Stat = snap.Status
	}
	if patch, err := runGit(cctx, workdir, "diff"); err == nil {
		if len(patch) > maxCapturedGitPatchBytes {
			patch = patch[:maxCapturedGitPatchBytes] + "\n\n... (diff truncated at 512 KiB)"
		}
		snap.Patch = patch
	}
	return snap
}

// SafeLocalGitCommit stages working-tree changes and creates a local git commit.
// It NEVER executes git push (strictly obeying AGENTS.md §2.3 & ARCHITECTURE.md §3.2).
func SafeLocalGitCommit(ctx context.Context, workdir, message string) (string, error) {
	if strings.TrimSpace(workdir) == "" {
		return "", nil
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	inside, err := runGit(cctx, workdir, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(inside) != "true" {
		return "", nil
	}
	status, err := runGit(cctx, workdir, "status", "--porcelain")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(status) == "" {
		head, _ := runGit(cctx, workdir, "rev-parse", "--short", "HEAD")
		return strings.TrimSpace(head), nil
	}
	if _, err := runGit(cctx, workdir, "add", "-A"); err != nil {
		return "", fmt.Errorf("git add: %w", err)
	}
	msg := strings.TrimSpace(message)
	if msg == "" {
		msg = "chore(xinghe): 自动提交已审核通过的变更"
	}
	if _, err := runGit(cctx, workdir, "commit", "-m", msg); err != nil {
		return "", fmt.Errorf("git commit: %w", err)
	}
	head, err := runGit(cctx, workdir, "rev-parse", "--short", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(head), nil
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(errBuf.String()))
	}
	return out.String(), nil
}
