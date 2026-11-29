package runtime

import (
	"context"
	"io"

	"github.com/brianuuuu/xinghe/internal/domain"
)

type CodexAdapter struct{ adapter }

func (a *CodexAdapter) Start(ctx context.Context, s domain.RunSpec, input io.Reader) (domain.ProcessHandle, error) {
	args := []string{"exec", "--ephemeral", "--skip-git-repo-check"}
	if s.CLI.Model != "" {
		args = append(args, "-m", s.CLI.Model)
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
	args = append(args, "-")
	return a.start(ctx, s, input, args)
}
