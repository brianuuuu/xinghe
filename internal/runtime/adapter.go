package runtime

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/brianuuuu/xinghe/internal/domain"
)

type adapter struct {
	harness domain.Harness
	pm      *ProcessManager
}

func NewAdapter(harness domain.Harness, pm *ProcessManager) (CLIAdapter, error) {
	if pm == nil {
		pm = NewProcessManager()
	}
	a := adapter{harness: harness, pm: pm}
	switch harness {
	case domain.HarnessCodex:
		return &CodexAdapter{adapter: a}, nil
	case domain.HarnessAntigravity:
		return &AntigravityAdapter{adapter: a}, nil
	default:
		return nil, &domain.AppError{Code: domain.ErrUnsupportedCapability, Message: "v1 supports only codex and antigravity"}
	}
}
func (a *adapter) StopTree(ctx context.Context, h domain.ProcessHandle) (domain.StopResult, error) {
	return a.pm.StopTree(ctx, h)
}
func (a *adapter) NormalizeResult(ctx context.Context, s domain.RunSpec, o domain.CLIOutput) (domain.Candidate, error) {
	return normalizeResult(ctx, s, o)
}
func (a *adapter) config(c domain.CLIConfig) (Entrypoint, error) {
	if c.Harness != "" && c.Harness != a.harness {
		return Entrypoint{}, entryError(fmt.Errorf("harness mismatch"))
	}
	c.Harness = a.harness
	return ResolveEntrypoint(c)
}
func (a *adapter) start(ctx context.Context, s domain.RunSpec, input io.Reader, args []string) (domain.ProcessHandle, error) {
	ep, e := a.config(s.CLI)
	if e != nil {
		return domain.ProcessHandle{}, e
	}
	dir := s.Workdir
	if dir == "" {
		dir = s.DraftDir
	}
	return a.pm.startLogged(ctx, ep, append(append([]string{}, s.CLI.Args...), args...), dir, s.Fence.ServiceGeneration, input, s.LogDir)
}
func (a *adapter) Probe(ctx context.Context, c domain.CLIConfig) (domain.CLICapabilities, error) {
	ep, e := a.config(c)
	if e != nil {
		return domain.CLICapabilities{}, e
	}
	run := func(args ...string) (string, error) {
		h, e := a.pm.StartNative(ctx, ep, append(append([]string{}, c.Args...), args...), "", 0, strings.NewReader(""))
		if e != nil {
			return "", e
		}
		o, e := a.pm.Wait(ctx, h)
		if e != nil {
			return "", e
		}
		defer a.pm.Forget(h)
		if o.ExitCode == nil || *o.ExitCode != 0 {
			return "", entryError(fmt.Errorf("probe exited unsuccessfully"))
		}
		return string(o.Stdout) + string(o.Stderr), nil
	}
	version, e := run("--version")
	if e != nil {
		return domain.CLICapabilities{}, e
	}
	helpArgs := []string{"--help"}
	required := []string{"--input-format", "--output-format", "--json-schema", "--model", "--add-dir"}
	if a.harness == domain.HarnessCodex {
		helpArgs = []string{"exec", "--help"}
		required = []string{"--output-schema", "-o"}
	}
	help, e := run(helpArgs...)
	if e != nil {
		return domain.CLICapabilities{}, e
	}
	for _, flag := range required {
		if !hasFlag(help, flag) {
			return domain.CLICapabilities{}, entryError(fmt.Errorf("missing capability %s", flag))
		}
	}
	if strings.TrimSpace(version) == "" || !strings.Contains(strings.ToLower(help), "stdin") {
		return domain.CLICapabilities{}, entryError(fmt.Errorf("version or stdin capability missing"))
	}
	caps := domain.CLICapabilities{Harness: a.harness, Version: strings.TrimSpace(version), NativeExecutable: ep.Executable, NativeArgs: ep.Args, SupportsSchema: true, SupportsStdin: true}
	if c.Model != "" {
		caps.Models = []string{c.Model}
	}
	return caps, nil
}
func hasFlag(help, flag string) bool {
	for _, word := range strings.Fields(help) {
		if strings.Trim(word, ",[]()=") == flag {
			return true
		}
	}
	return false
}

var _ CLIAdapter = (*CodexAdapter)(nil)
var _ CLIAdapter = (*AntigravityAdapter)(nil)
