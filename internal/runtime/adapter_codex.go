package runtime

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/brianuuuu/xinghe/internal/domain"
)

type CodexAdapter struct{ adapter }

func (a *CodexAdapter) Start(ctx context.Context, s domain.RunSpec, input io.Reader) (domain.ProcessHandle, error) {
	args := []string{"exec", "--ephemeral", "--skip-git-repo-check"}
	if s.CLI.Model != "" {
		args = append(args, "-m", s.CLI.Model)
	}
	if effort := strings.TrimSpace(s.CLI.ReasoningEffort); effort != "" {
		args = append(args, "-c", fmt.Sprintf("model_reasoning_effort=%q", effort))
	}
	dir := s.Workdir
	if dir == "" {
		dir = s.DraftDir
	}
	if dir != "" {
		args = append(args, "-C", dir)
	}
	if s.ReadOnly {
		args = append(args, "-s", "read-only")
	}
	if s.Purpose == domain.RunPurposeDraft {
		args = append(args, "--output-last-message", filepath.Join(s.DraftDir, "out", "draft.json"))
	}
	args = append(args, "-")
	return a.start(ctx, s, input, args)
}
