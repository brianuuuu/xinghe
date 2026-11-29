//go:build windows

package runtime

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

func resolveNative(name string) (Entrypoint, error) {
	path := name
	if !regular(path) {
		var err error
		path, err = exec.LookPath(name)
		if err != nil {
			return Entrypoint{}, err
		}
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return Entrypoint{}, err
	}
	if !regular(path) {
		return Entrypoint{}, fmt.Errorf("not a regular file")
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".exe":
		return Entrypoint{Executable: path}, nil
	case ".cmd":
		data, err := os.ReadFile(path)
		if err != nil {
			return Entrypoint{}, err
		}
		// Accept only a literal quoted npm script path; never interpret batch code.
		re := regexp.MustCompile(`(?i)"%dp0%[\\/]?([^"%\r\n]+\.js)"`)
		matches := re.FindAllStringSubmatch(string(data), -1)
		if len(matches) == 0 {
			return Entrypoint{}, fmt.Errorf("no fixed npm JS entry")
		}
		rel := matches[0][1]
		for _, m := range matches {
			if m[1] != rel {
				return Entrypoint{}, fmt.Errorf("ambiguous npm entry")
			}
		}
		rel = strings.ReplaceAll(rel, "\\", "/")
		if strings.ContainsAny(rel, ":&|<>^`!\x00") || strings.HasPrefix(rel, "/") {
			return Entrypoint{}, fmt.Errorf("invalid npm entry")
		}
		for _, p := range strings.Split(rel, "/") {
			if p == ".." {
				return Entrypoint{}, fmt.Errorf("escaping npm entry")
			}
		}
		script := filepath.Join(filepath.Dir(path), filepath.FromSlash(rel))
		if !regular(script) {
			return Entrypoint{}, fmt.Errorf("missing npm script")
		}
		if strings.EqualFold(rel, "node_modules/@openai/codex/bin/codex.js") {
			arch, target := "x64", "x86_64"
			if runtime.GOARCH == "arm64" {
				arch, target = "arm64", "aarch64"
			}
			for _, base := range []string{filepath.Join(filepath.Dir(path), "node_modules"), filepath.Join(filepath.Dir(path), "node_modules", "@openai", "codex", "node_modules")} {
				native := filepath.Join(base, "@openai", "codex-win32-"+arch, "vendor", target+"-pc-windows-msvc", "codex", "codex.exe")
				if regular(native) {
					return Entrypoint{Executable: native}, nil
				}
			}
		}
		node := filepath.Join(filepath.Dir(path), "node.exe")
		if !regular(node) {
			node, err = exec.LookPath("node.exe")
			if err != nil {
				return Entrypoint{}, err
			}
		}
		if !regular(node) || !strings.EqualFold(filepath.Ext(node), ".exe") {
			return Entrypoint{}, fmt.Errorf("invalid node executable")
		}
		return Entrypoint{Executable: node, Args: []string{script}}, nil
	default:
		return Entrypoint{}, fmt.Errorf("script entrypoints are not executable")
	}
}
