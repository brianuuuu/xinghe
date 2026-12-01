package runtime

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

const streamLimit = 8 << 20

type ProcessManager struct {
	mu        sync.Mutex
	processes map[string]*managedProcess
}
type managedProcess struct {
	mu     sync.Mutex
	handle domain.ProcessHandle
	native *nativeProcess
	done   chan struct{}
	output domain.CLIOutput
	err    error
}

func NewProcessManager() *ProcessManager {
	return &ProcessManager{processes: make(map[string]*managedProcess)}
}
func cleanEnvironment() []string {
	var env []string
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		if adminEnvironment(strings.ToUpper(key)) {
			continue
		}
		env = append(env, v)
	}
	return env
}

func adminEnvironment(key string) bool {
	for _, name := range []string{"XINGHE_ADMIN", "XINGHE_SESSION", "XINGHE_BOOTSTRAP", "XINGHE_CSRF", "BOOTSTRAP_CREDENTIAL"} {
		if key == name || strings.HasPrefix(key, name+"_") {
			return true
		}
	}
	return strings.Contains(key, "XINGHE_SECRET") || strings.Contains(key, "XINGHE_TOKEN")
}

// StartNative accepts an already resolved entry and argv, never a shell command.
// Readers should be finite or caller-cancellable; an arbitrary blocking Reader cannot be interrupted by Go.
func (pm *ProcessManager) StartNative(ctx context.Context, ep Entrypoint, args []string, dir string, generation int64, input io.Reader) (domain.ProcessHandle, error) {
	return pm.startLogged(ctx, ep, args, dir, generation, input, "")
}
func (pm *ProcessManager) startLogged(ctx context.Context, ep Entrypoint, args []string, dir string, generation int64, input io.Reader, logDir string) (domain.ProcessHandle, error) {
	if err := ctx.Err(); err != nil {
		return domain.ProcessHandle{}, err
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return domain.ProcessHandle{}, err
	}
	n, in, out, stderr, err := startNative(ep.Executable, append(append([]string{}, ep.Args...), args...), dir, cleanEnvironment())
	if err != nil {
		return domain.ProcessHandle{}, &domain.AppError{Code: domain.ErrNotReady, Message: "native process could not be contained", Cause: err}
	}
	h := domain.ProcessHandle{PID: n.pid, CreationTime: n.created, JobID: hex.EncodeToString(id), NativeExecutable: ep.Executable, ServiceGeneration: generation}
	p := &managedProcess{handle: h, native: n, done: make(chan struct{})}
	pm.mu.Lock()
	if pm.processes == nil {
		pm.processes = make(map[string]*managedProcess)
	}
	pm.processes[h.JobID] = p
	pm.mu.Unlock()
	go func() {
		defer in.Close()
		if input != nil {
			_, _ = io.Copy(in, input)
		}
	}()
	go func() {
		var wg sync.WaitGroup
		wg.Add(2)
		var stdoutBytes, stderrBytes []byte
		var outErr, errErr error
		go func() { defer wg.Done(); stdoutBytes, outErr = drainLogged(out, logDir, "stdout") }()
		go func() { defer wg.Done(); stderrBytes, errErr = drainLogged(stderr, logDir, "stderr") }()
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		var code int
		var verificationErr error
		for {
			p.mu.Lock()
			exited, c, e := n.poll()
			if e == nil && exited {
				code = c
				_ = n.terminate()
			}
			stopped, se := n.stopped()
			p.mu.Unlock()
			if e != nil || se != nil {
				verificationErr = fmt.Errorf("cannot verify process tree: %v %v", e, se)
				p.mu.Lock()
				_ = n.terminate()
				p.mu.Unlock()
				_ = out.Close()
				_ = stderr.Close()
				break
			}
			if exited && e == nil && se == nil && stopped {
				break
			}
			select {
			case <-ctx.Done():
				p.mu.Lock()
				_ = n.terminate()
				p.mu.Unlock()
			case <-ticker.C:
			}
			// Polling remains bounded in frequency even after cancellation.
			if ctx.Err() != nil {
				<-ticker.C
			}
		}
		_ = in.Close()
		wg.Wait()
		p.mu.Lock()
		p.output = domain.CLIOutput{Stdout: stdoutBytes, Stderr: stderrBytes, Process: h, ExitCode: &code, Stop: domain.StopResult{ConfirmedStopped: true, ExitCode: &code}}
		if verificationErr != nil {
			p.output.ExitCode = nil
			p.output.Stop = domain.StopResult{Reason: verificationErr.Error()}
			p.err = verificationErr
		} else if outErr != nil {
			p.err = outErr
		} else {
			p.err = errErr
		}
		n.close()
		p.native = nil
		close(p.done)
		p.mu.Unlock()
	}()
	return h, nil
}
func drainLogged(r *os.File, dir, stream string) ([]byte, error) {
	defer r.Close()
	var source io.Reader = r
	if dir != "" {
		f, e := os.OpenFile(filepath.Join(dir, stream+".log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			_, _ = io.Copy(io.Discard, r)
			return nil, e
		}
		defer f.Close()
		sink := &redactedWriter{out: f}
		defer sink.flush()
		source = io.TeeReader(r, sink)
	}
	var b bytes.Buffer
	_, err := io.Copy(&b, io.LimitReader(source, streamLimit+1))
	if b.Len() > streamLimit {
		_, _ = io.Copy(io.Discard, source)
		return b.Bytes()[:streamLimit], &domain.AppError{Code: domain.ErrPayloadTooLarge, Message: "CLI stream exceeded 8 MiB"}
	}
	return b.Bytes(), err
}
func (pm *ProcessManager) lookup(h domain.ProcessHandle) (*managedProcess, error) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	p := pm.processes[h.JobID]
	if p == nil || p.handle != h {
		return nil, &domain.AppError{Code: domain.ErrRunUnknown, Message: "unknown or mismatched process identity"}
	}
	return p, nil
}
func (pm *ProcessManager) Wait(ctx context.Context, h domain.ProcessHandle) (domain.CLIOutput, error) {
	p, err := pm.lookup(h)
	if err != nil {
		return domain.CLIOutput{}, err
	}
	select {
	case <-ctx.Done():
		return domain.CLIOutput{}, ctx.Err()
	case <-p.done:
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.output, p.err
}
func (pm *ProcessManager) StopTree(ctx context.Context, h domain.ProcessHandle) (domain.StopResult, error) {
	if err := ctx.Err(); err != nil {
		return domain.StopResult{Reason: err.Error()}, err
	}
	p, err := pm.lookup(h)
	if err != nil {
		return domain.StopResult{Reason: err.Error()}, err
	}
	p.mu.Lock()
	if p.native == nil {
		s := p.output.Stop
		p.mu.Unlock()
		return s, nil
	}
	err = p.native.terminate()
	p.mu.Unlock()
	if err != nil {
		return domain.StopResult{Reason: err.Error()}, err
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		p.mu.Lock()
		if p.native == nil {
			s := p.output.Stop
			p.mu.Unlock()
			return s, nil
		}
		stopped, e := p.native.stopped()
		exited, code, pe := p.native.poll()
		p.mu.Unlock()
		if e != nil || pe != nil {
			return domain.StopResult{Reason: fmt.Sprint(e, pe)}, fmt.Errorf("cannot verify process tree: %v %v", e, pe)
		}
		if stopped && exited {
			return domain.StopResult{ConfirmedStopped: true, ExitCode: &code}, nil
		}
		select {
		case <-ctx.Done():
			return domain.StopResult{Reason: ctx.Err().Error()}, ctx.Err()
		case <-ticker.C:
		}
	}
}

// Forget releases retained output only after process-tree completion.
func (pm *ProcessManager) Forget(h domain.ProcessHandle) error {
	p, e := pm.lookup(h)
	if e != nil {
		return e
	}
	select {
	case <-p.done:
	default:
		return &domain.AppError{Code: domain.ErrNotReady, Message: "process is still active"}
	}
	p.mu.Lock()
	confirmed := p.output.Stop.ConfirmedStopped
	p.mu.Unlock()
	if !confirmed {
		return &domain.AppError{Code: domain.ErrRunUnknown, Message: "cannot forget an unverified process tree"}
	}
	pm.mu.Lock()
	delete(pm.processes, h.JobID)
	pm.mu.Unlock()
	return nil
}
