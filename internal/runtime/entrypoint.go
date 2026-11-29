package runtime

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/brianuuuu/xinghe/internal/domain"
)

type Entrypoint struct {
	Executable string
	Args       []string
}

func entryError(err error) error {
	return &domain.AppError{Code: domain.ErrUnsupportedCapability, Message: "no safe native CLI entrypoint", Cause: err}
}
func regular(path string) bool { s, e := os.Stat(path); return e == nil && s.Mode().IsRegular() }
func ResolveEntrypoint(config domain.CLIConfig) (Entrypoint, error) {
	name := config.Executable
	if name == "" {
		switch config.Harness {
		case domain.HarnessCodex:
			name = "codex"
		case domain.HarnessAntigravity:
			name = "agy"
		default:
			return Entrypoint{}, entryError(fmt.Errorf("unsupported harness"))
		}
	}
	ep, err := resolveNative(name)
	if err != nil {
		return Entrypoint{}, entryError(err)
	}
	ep.Executable, err = filepath.Abs(ep.Executable)
	if err != nil {
		return Entrypoint{}, entryError(err)
	}
	return ep, nil
}
