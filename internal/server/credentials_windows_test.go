//go:build windows

package server

import (
	"context"
	"github.com/brianuuuu/xinghe/internal/runtime"
	"golang.org/x/sys/windows"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func init() {
	checkInheritedCredential = func() {
		n, _ := strconv.ParseUint(os.Getenv("XINGHE_TEST_P06_HANDLE"), 10, 64)
		if n == 0 {
			return
		}
		var b [4096]byte
		var read uint32
		if windows.ReadFile(windows.Handle(n), b[:], &read, nil) == nil {
			os.Stdout.Write(b[:read])
		}
	}
}
func TestCredentialHandleNotInherited(t *testing.T) {
	f := setup(t)
	f.login(t)
	file, e := os.CreateTemp("", "xinghe-credential-handle-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, e = file.WriteString(f.credential + f.token); e != nil {
		t.Fatal(e)
	}
	if _, e = file.Seek(0, 0); e != nil {
		t.Fatal(e)
	}
	if e = windows.SetHandleInformation(windows.Handle(file.Fd()), windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); e != nil {
		t.Fatal(e)
	}
	t.Setenv("XINGHE_TEST_P06_HANDLE", strconv.FormatUint(uint64(file.Fd()), 10))
	t.Setenv("XINGHE_TEST_P06_HELPER", "1")
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pm := runtime.NewProcessManager()
	h, e := pm.StartNative(ctx, runtime.Entrypoint{Executable: exe}, []string{"-test.run=^TestCredentialProcessHelper$"}, "", f.b.ServiceGeneration, nil)
	if e != nil {
		t.Fatal(e)
	}
	out, e := pm.Wait(ctx, h)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(out.Stdout), f.credential) || strings.Contains(string(out.Stdout), f.token) {
		t.Fatal("credential file handle inherited")
	}
}
