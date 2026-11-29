package runtime

import (
	"context"
	"io"

	"github.com/brianuuuu/xinghe/internal/domain"
)

type CandidateSubmitter interface {
	SubmitCandidate(context.Context, domain.Candidate) (domain.CommitResult, error)
}
type CLIAdapter interface {
	Probe(context.Context, domain.CLIConfig) (domain.CLICapabilities, error)
	Start(context.Context, domain.RunSpec, io.Reader) (domain.ProcessHandle, error)
	StopTree(context.Context, domain.ProcessHandle) (domain.StopResult, error)
	NormalizeResult(context.Context, domain.RunSpec, domain.CLIOutput) (domain.Candidate, error)
}
