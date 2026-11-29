package runtime

import (
	"context"
	"io"

	"github.com/brianuuuu/xinghe/internal/domain"
)

type AntigravityAdapter struct{ adapter }

func (a *AntigravityAdapter) Start(ctx context.Context, s domain.RunSpec, input io.Reader) (domain.ProcessHandle, error) {
	args := []string{"-p", "--output-format", "json", "--disable-slash-commands"}
	if s.CLI.Model != "" {
		args = append(args, "--model", s.CLI.Model)
	}
	if s.Workdir != "" {
		args = append(args, "--add-dir", s.Workdir)
	}
	mode := "accept-edits"
	if s.ReadOnly {
		mode = "plan"
	}
	args = append(args, "--mode", mode)
	return a.start(ctx, s, input, args)
}
