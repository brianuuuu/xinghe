//go:build !windows

package runtime

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

type nativeProcess struct {
	pid     int
	created time.Time
	cmd     *exec.Cmd
	done    chan struct{}
	code    int
}

func startNative(exe string, args []string, dir string, env []string) (_ *nativeProcess, _ *os.File, _ *os.File, _ *os.File, err error) {
	var files []*os.File
	ok := false
	defer func() {
		if !ok {
			for _, f := range files {
				f.Close()
			}
		}
	}()
	inR, inW, e := os.Pipe()
	if e != nil {
		return nil, nil, nil, nil, e
	}
	files = append(files, inR, inW)
	outR, outW, e := os.Pipe()
	if e != nil {
		return nil, nil, nil, nil, e
	}
	files = append(files, outR, outW)
	errR, errW, e := os.Pipe()
	if e != nil {
		return nil, nil, nil, nil, e
	}
	files = append(files, errR, errW)
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = inR
	cmd.Stdout = outW
	cmd.Stderr = errW
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if e = cmd.Start(); e != nil {
		return nil, nil, nil, nil, e
	}
	inR.Close()
	outW.Close()
	errW.Close()
	ok = true
	n := &nativeProcess{pid: cmd.Process.Pid, created: time.Now().UTC(), cmd: cmd, done: make(chan struct{})}
	go func() { _ = cmd.Wait(); n.code = cmd.ProcessState.ExitCode(); close(n.done) }()
	return n, inW, outR, errR, nil
}
func (n *nativeProcess) terminate() error {
	// SIGKILL is required for a hard StopTree; signal the entire process group.
	e := syscall.Kill(-n.pid, syscall.SIGKILL)
	if errors.Is(e, syscall.ESRCH) {
		return nil
	}
	return e
}
func (n *nativeProcess) poll() (bool, int, error) {
	select {
	case <-n.done:
		return true, n.code, nil
	default:
		return false, 0, nil
	}
}
func (n *nativeProcess) stopped() (bool, error) {
	e := syscall.Kill(-n.pid, 0)
	if errors.Is(e, syscall.ESRCH) {
		return true, nil
	}
	return false, e
}
func (n *nativeProcess) close() {}
