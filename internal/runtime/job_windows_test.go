//go:build windows

package runtime

import (
	"context"
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
	"unsafe"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func TestWindowsJobThreeGenerations(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XINGHE_TEST_DIR", dir)
	pm := NewProcessManager()
	ctx := testContext(t)
	h := testStart(t, pm, ctx, "tree", "", []string{"0"}, nil)
	var handles []windows.Handle
	defer func() {
		for _, p := range handles {
			windows.CloseHandle(p)
		}
	}()
	for level := 0; level < 3; level++ {
		var pid int
		for {
			b, e := os.ReadFile(filepath.Join(dir, strconv.Itoa(level)+".pid"))
			if e == nil {
				pid, _ = strconv.Atoi(string(b))
				if pid > 0 {
					break
				}
			}
			select {
			case <-ctx.Done():
				t.Fatal("tree helper not ready")
			case <-time.After(10 * time.Millisecond):
			}
		}
		p, e := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if e != nil {
			t.Fatal(e)
		}
		handles = append(handles, p)
	}
	p := handles[0]
	var creation, exit, kernel, user windows.Filetime
	if e := windows.GetProcessTimes(p, &creation, &exit, &kernel, &user); e != nil {
		t.Fatal(e)
	}
	if !h.CreationTime.Equal(time.Unix(0, creation.Nanoseconds())) || h.JobID == "" || h.NativeExecutable == "" || h.ServiceGeneration != 17 {
		t.Fatal("missing exact process identity")
	}
	stop, e := pm.StopTree(ctx, h)
	if e != nil || !stop.ConfirmedStopped {
		t.Fatalf("stop: %+v %v", stop, e)
	}
	for i, p := range handles {
		state, e := windows.WaitForSingleObject(p, 0)
		if e != nil || state != windows.WAIT_OBJECT_0 {
			t.Fatalf("generation %d still alive", i)
		}
	}
	if _, e := pm.Wait(ctx, h); e != nil {
		t.Fatal(e)
	}
}
func TestWindowsEntrypoints(t *testing.T) {
	dir := t.TempDir()
	write := func(p, s string) {
		t.Helper()
		if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(p, []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	exe := filepath.Join(dir, "native.exe")
	write(exe, "")
	ep, e := ResolveEntrypoint(domain.CLIConfig{Executable: exe})
	if e != nil || ep.Executable != exe || len(ep.Args) != 0 {
		t.Fatal(ep, e)
	}
	node := filepath.Join(dir, "node.exe")
	write(node, "")
	script := filepath.Join(dir, "node_modules", "fake", "bin", "entry.js")
	write(script, "")
	shim := filepath.Join(dir, "fake.cmd")
	write(shim, "@echo off\r\n\"%dp0%\\node.exe\" \"%dp0%\\node_modules\\fake\\bin\\entry.js\" %*\r\n")
	ep, e = ResolveEntrypoint(domain.CLIConfig{Executable: shim})
	if e != nil || ep.Executable != node || len(ep.Args) != 1 || ep.Args[0] != script {
		t.Fatal(ep, e)
	}
	ps := filepath.Join(dir, "fake.ps1")
	write(ps, "Write-Output unsafe")
	badShim := filepath.Join(dir, "bad.cmd")
	write(badShim, `node "%dp0%\..\outside.js"`)
	for _, p := range []string{ps, badShim, filepath.Join(dir, "missing.exe"), dir} {
		_, e = ResolveEntrypoint(domain.CLIConfig{Executable: p})
		var app *domain.AppError
		if !errors.As(e, &app) {
			t.Fatalf("expected structured error %q: %v", p, e)
		}
	}
	codex := filepath.Join(dir, "codex.cmd")
	write(codex, `"%dp0%\node_modules\@openai\codex\bin\codex.js"`)
	write(filepath.Join(dir, "node_modules", "@openai", "codex", "bin", "codex.js"), "")
	native := filepath.Join(dir, "node_modules", "@openai", "codex-win32-x64", "vendor", "x86_64-pc-windows-msvc", "codex", "codex.exe")
	write(native, "")
	ep, e = ResolveEntrypoint(domain.CLIConfig{Executable: codex})
	if e != nil || ep.Executable != native || len(ep.Args) != 0 {
		t.Fatal(ep, e)
	}
}
func TestCancelledStart(t *testing.T) {
	c, cancel := context.WithCancel(context.Background())
	cancel()
	_, e := NewProcessManager().StartNative(c, Entrypoint{Executable: "missing.exe"}, nil, "", 1, nil)
	if !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}

func init() {
	platformHelper = func() {
		raw := os.Getenv("XINGHE_TEST_INHERIT_HANDLE")
		if raw == "" {
			return
		}
		value, e := strconv.ParseUint(raw, 10, 64)
		if e == nil {
			_ = windows.SetEvent(windows.Handle(value))
		}
	}
}
func TestWindowsOnlyStdioInherited(t *testing.T) {
	attrs := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), InheritHandle: 1}
	event, e := windows.CreateEvent(&attrs, 1, 0, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer windows.CloseHandle(event)
	t.Setenv("XINGHE_TEST_INHERIT_HANDLE", strconv.FormatUint(uint64(event), 10))
	pm := NewProcessManager()
	ctx := testContext(t)
	h := testStart(t, pm, ctx, "env", "", nil, nil)
	if _, e = pm.Wait(ctx, h); e != nil {
		t.Fatal(e)
	}
	state, e := windows.WaitForSingleObject(event, 0)
	if e != nil || state != uint32(windows.WAIT_TIMEOUT) {
		t.Fatal("non-stdio server handle leaked to child")
	}
}
