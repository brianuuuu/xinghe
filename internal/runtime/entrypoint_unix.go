//go:build !windows

package runtime

import (
	"fmt"
	"os/exec"
	"strings"
)

func resolveNative(name string) (Entrypoint, error) {
	p, e := exec.LookPath(name)
	if e != nil {
		return Entrypoint{}, e
	}
	if !regular(p) || strings.HasSuffix(p, ".ps1") || strings.HasSuffix(p, ".cmd") {
		return Entrypoint{}, fmt.Errorf("invalid executable")
	}
	return Entrypoint{Executable: p}, nil
}
