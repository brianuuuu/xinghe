package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

var platformHelper = func() {}

func TestMain(m *testing.M) {
	if mode := os.Getenv("XINGHE_TEST_HELPER"); mode != "" {
		platformHelper()
		helper(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}
func helper(mode string) {
	switch mode {
	case "tree":
		level, _ := strconv.Atoi(os.Args[len(os.Args)-1])
		dir := os.Getenv("XINGHE_TEST_DIR")
		if level < 2 {
			c := exec.Command(os.Args[0], strconv.Itoa(level+1))
			if e := c.Start(); e != nil {
				panic(e)
			}
		}
		if e := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.pid", level)), []byte(strconv.Itoa(os.Getpid())), 0600); e != nil {
			panic(e)
		}
		for {
			time.Sleep(time.Second)
		}
	case "streams", "overflow":
		size := 1 << 20
		if mode == "overflow" {
			size = streamLimit + 65536
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _, _ = io.WriteString(os.Stdout, strings.Repeat("o", size)) }()
		go func() { defer wg.Done(); _, _ = io.WriteString(os.Stderr, strings.Repeat("e", size)) }()
		b, e := io.ReadAll(os.Stdin)
		if e != nil || len(b) <= 512<<10 {
			os.Exit(7)
		}
		wg.Wait()
	case "env":
		json.NewEncoder(os.Stdout).Encode(os.Environ())
	case "cli":
		args := os.Args[1:]
		if len(args) > 0 && args[len(args)-1] == "--version" {
			fmt.Println("fake-cli 1.2.3")
			return
		}
		if len(args) > 0 && args[len(args)-1] == "--help" {
			if help, ok := os.LookupEnv("XINGHE_TEST_HELP"); ok {
				fmt.Println(help)
				return
			}
			fmt.Println("--input-format --output-format --json-schema --model --add-dir --output-schema -o stdin")
			return
		}
		b, _ := io.ReadAll(os.Stdin)
		cwd, _ := os.Getwd()
		json.NewEncoder(os.Stdout).Encode(struct {
			Args       []string
			Input, Cwd string
		}{args, string(b), cwd})
	case "inquire_events":
		runInquiryHelper()
	case "review_copies":
		runReviewHelper()
	case "sleep":
		for {
			time.Sleep(time.Second)
		}
	}
}
func testContext(t *testing.T) context.Context {
	t.Helper()
	c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return c
}
func testStart(t *testing.T, pm *ProcessManager, ctx context.Context, mode, dir string, args []string, input io.Reader) domain.ProcessHandle {
	t.Helper()
	t.Setenv("XINGHE_TEST_HELPER", mode)
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	h, e := pm.StartNative(ctx, Entrypoint{Executable: exe}, args, dir, 17, input)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = pm.StopTree(c, h)
	})
	return h
}
func TestConcurrentStreamsAndLongStdin(t *testing.T) {
	for _, mode := range []string{"streams", "overflow"} {
		t.Run(mode, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "中文 空格 & 引号目录")
			if e := os.Mkdir(dir, 0700); e != nil {
				t.Fatal(e)
			}
			pm := NewProcessManager()
			ctx := testContext(t)
			h := testStart(t, pm, ctx, mode, dir, nil, strings.NewReader(strings.Repeat("长提示\n", 200000)))
			o, e := pm.Wait(ctx, h)
			if mode == "overflow" {
				var app *domain.AppError
				if !errors.As(e, &app) || app.Code != domain.ErrPayloadTooLarge {
					t.Fatalf("expected limit error: %v", e)
				}
				if len(o.Stdout) != streamLimit || len(o.Stderr) != streamLimit {
					t.Fatal("stream cap not enforced")
				}
			} else if e != nil || len(o.Stdout) != 1<<20 || len(o.Stderr) != 1<<20 {
				t.Fatalf("streams: %v %d %d", e, len(o.Stdout), len(o.Stderr))
			}
			if !o.Stop.ConfirmedStopped || o.ExitCode == nil || *o.ExitCode != 0 {
				t.Fatalf("bad exit: %+v", o.Stop)
			}
			if e = pm.Forget(h); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestCredentialIsolation(t *testing.T) {
	keys := []string{"XINGHE_ADMIN_TOKEN", "XINGHE_SESSION_TOKEN", "XINGHE_CSRF_TOKEN", "XINGHE_BOOTSTRAP_CREDENTIAL", "prefix_XINGHE_SECRET_suffix", "prefix_XINGHE_TOKEN_suffix"}
	for _, k := range keys {
		t.Setenv(k, "sensitive-value-never-in-child")
	}
	t.Setenv("XINGHE_TEST_PUBLIC", "visible")
	pm := NewProcessManager()
	ctx := testContext(t)
	h := testStart(t, pm, ctx, "env", "", nil, nil)
	o, e := pm.Wait(ctx, h)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(o.Stdout), "sensitive-value") || !strings.Contains(string(o.Stdout), "XINGHE_TEST_PUBLIC=visible") {
		t.Fatal("environment isolation failed")
	}
}
func TestStopIdentityAndCancellation(t *testing.T) {
	pm := NewProcessManager()
	ctx, cancel := context.WithCancel(testContext(t))
	h := testStart(t, pm, ctx, "sleep", "", nil, nil)
	expired, expire := context.WithCancel(context.Background())
	expire()
	if stop, err := pm.StopTree(expired, h); err == nil || stop.ConfirmedStopped || stop.Reason == "" {
		t.Fatal("expired stop falsely confirmed")
	}
	for _, mutate := range []func(*domain.ProcessHandle){func(h *domain.ProcessHandle) { h.JobID = "unknown" }, func(h *domain.ProcessHandle) { h.PID++ }, func(h *domain.ProcessHandle) { h.CreationTime = h.CreationTime.Add(time.Nanosecond) }, func(h *domain.ProcessHandle) { h.ServiceGeneration++ }} {
		bad := h
		mutate(&bad)
		s, e := pm.StopTree(context.Background(), bad)
		if e == nil || s.ConfirmedStopped || s.Reason == "" {
			t.Fatal("false stop confirmation")
		}
	}
	cancel()
	o, e := pm.Wait(testContext(t), h)
	if e != nil || !o.Stop.ConfirmedStopped {
		t.Fatalf("cancel failed: %v", e)
	}
	s, e := pm.StopTree(testContext(t), h)
	if e != nil || !s.ConfirmedStopped {
		t.Fatal("repeat stop failed")
	}
}
func TestAdapters(t *testing.T) {
	t.Setenv("XINGHE_TEST_HELPER", "cli")
	exe, _ := os.Executable()
	for _, harness := range []domain.Harness{domain.HarnessCodex, domain.HarnessAntigravity} {
		t.Run(string(harness), func(t *testing.T) {
			pm := NewProcessManager()
			a, e := NewAdapter(harness, pm)
			if e != nil {
				t.Fatal(e)
			}
			ctx := testContext(t)
			config := domain.CLIConfig{Harness: harness, Executable: exe, Model: "模型 name \" &"}
			caps, e := a.Probe(ctx, config)
			if e != nil || !caps.SupportsSchema || !caps.SupportsStdin || caps.Version != "fake-cli 1.2.3" {
				t.Fatalf("probe %+v %v", caps, e)
			}
			for _, work := range []bool{false, true} {
				for _, ro := range []bool{false, true} {
					s := domain.RunSpec{CLI: config, DraftDir: t.TempDir(), ReadOnly: ro, Fence: domain.Fence{ServiceGeneration: 12}}
					if work {
						s.Workdir = t.TempDir()
					}
					prompt := strings.Repeat("长提示词 & \"\n", 70000)
					h, e := a.Start(ctx, s, strings.NewReader(prompt))
					if e != nil {
						t.Fatal(e)
					}
					o, e := pm.Wait(ctx, h)
					if e != nil {
						t.Fatal(e)
					}
					var got struct {
						Args       []string
						Input, Cwd string
					}
					if e = json.Unmarshal(o.Stdout, &got); e != nil {
						t.Fatal(e)
					}
					dir := s.Workdir
					if dir == "" {
						dir = s.DraftDir
					}
					var want []string
					if harness == domain.HarnessCodex {
						want = []string{"exec", "--ephemeral", "--skip-git-repo-check", "--json", "-m", config.Model, "-C", dir}
						if ro {
							want = append(want, "-s", "read-only")
						}
						if s.DraftDir != "" {
							want = append(want, "--output-last-message", filepath.Join(s.DraftDir, "out", "last_message.md"))
						}
						want = append(want, "-")
						if got.Input != prompt {
							t.Fatal("Codex stdin did not preserve the prompt")
						}
					} else {
						want = []string{"--input-format", "stream-json", "--output-format", "stream-json", "--disable-slash-commands", "--model", config.Model}
						if work {
							want = append(want, "--add-dir", dir)
						}
						mode := "accept-edits"
						if ro {
							mode = "plan"
						}
						want = append(want, "--mode", mode)
						checkAntigravityStdin(t, got.Input, prompt)
					}
					if !reflect.DeepEqual(got.Args, want) || !strings.EqualFold(got.Cwd, dir) {
						t.Fatalf("argv/cwd mismatch: got %q in %q, want %q in %q", got.Args, got.Cwd, want, dir)
					}
					stop, e := a.StopTree(ctx, h)
					if e != nil || !stop.ConfirmedStopped {
						t.Fatal("adapter stop")
					}
					_ = pm.Forget(h)
				}
			}
		})
	}
	for _, h := range []domain.Harness{"claude", "unknown"} {
		_, e := NewAdapter(h, nil)
		var a *domain.AppError
		if !errors.As(e, &a) || a.Code != domain.ErrUnsupportedCapability {
			t.Fatal(e)
		}
	}
}

func checkAntigravityStdin(t *testing.T, input, prompt string) {
	t.Helper()
	if !strings.HasSuffix(input, "\n") || strings.Count(input, "\n") != 1 || strings.Contains(input, "\r") {
		t.Fatal("Antigravity stdin must contain one newline-terminated JSON event")
	}
	var event struct {
		Event   string `json:"event"`
		Message struct {
			Content *string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(input), &event); err != nil {
		t.Fatal(err)
	}
	if event.Event != "user" || event.Message.Content == nil || *event.Message.Content != prompt {
		t.Fatal("Antigravity stdin did not preserve the prompt in a user event")
	}
}

func TestAntigravityAdapterNilInput(t *testing.T) {
	t.Setenv("XINGHE_TEST_HELPER", "cli")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pm := NewProcessManager()
	a, err := NewAdapter(domain.HarnessAntigravity, pm)
	if err != nil {
		t.Fatal(err)
	}
	ctx := testContext(t)
	h, err := a.Start(ctx, domain.RunSpec{CLI: domain.CLIConfig{Executable: exe}, DraftDir: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.Forget(h)
	out, err := pm.Wait(ctx, h)
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Input string }
	if err := json.Unmarshal(out.Stdout, &got); err != nil {
		t.Fatal(err)
	}
	checkAntigravityStdin(t, got.Input, "")
}

func TestProbeRejectsMissingCapabilities(t *testing.T) {
	t.Setenv("XINGHE_TEST_HELPER", "cli")
	exe, _ := os.Executable()
	for _, tc := range []struct {
		name       string
		harness    domain.Harness
		help, want string
	}{
		{"codex schema flag", domain.HarnessCodex, "stdin --output-schema-other -o", "missing capability --output-schema"},
		{"codex stdin", domain.HarnessCodex, "--output-schema -o", "version or stdin capability missing"},
		{"antigravity input flag", domain.HarnessAntigravity, "stdin -p --input-format-other --output-format --json-schema --model --add-dir", "missing capability --input-format"},
		{"antigravity stdin", domain.HarnessAntigravity, "--input-format --output-format --json-schema --model --add-dir", "version or stdin capability missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XINGHE_TEST_HELP", tc.help)
			a, _ := NewAdapter(tc.harness, NewProcessManager())
			_, err := a.Probe(testContext(t), domain.CLIConfig{Executable: exe})
			var app *domain.AppError
			if !errors.As(err, &app) || app.Code != domain.ErrUnsupportedCapability {
				t.Fatalf("expected unsupported capability, got %v", err)
			}
			if app.Cause == nil || app.Cause.Error() != tc.want {
				t.Fatalf("expected cause %q, got %v", tc.want, app.Cause)
			}
		})
	}
}

const validResult = `{"schema_version":1,"run_id":"run","task_id":"task","member_id":"member","task_revision_id":"rev","spec_revision":1,"appointment_revision_id":"appointment","lease_epoch":1,"service_generation":1,"outcome":"completed","input_refs":[],"report":{"path":"report.md","sha256":"5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03","size":6,"media_type":"text/markdown"},"artifacts":[],"summary":"完成","checks":[],"block_reason":null,"block_evidence_refs":[]}`

func resultSpec() domain.RunSpec {
	return domain.RunSpec{RunID: "run", Fence: domain.Fence{RunID: "run", TaskID: "task", MemberID: "member", TaskRevisionID: "rev", SpecRevision: 1, AppointmentRevisionID: "appointment", LeaseEpoch: 1, ServiceGeneration: 1}}
}
func TestNormalizeResult(t *testing.T) {
	for _, h := range []domain.Harness{domain.HarnessCodex, domain.HarnessAntigravity} {
		t.Run(string(h), func(t *testing.T) {
			a, _ := NewAdapter(h, nil)
			zero := 0
			o := domain.CLIOutput{ResultJSON: []byte(validResult), ExitCode: &zero, Stop: domain.StopResult{ConfirmedStopped: true}}
			c, e := a.NormalizeResult(context.Background(), resultSpec(), o)
			if e != nil || c.RunID != "run" || !c.ProcessTreeStopped || c.ExitCode == nil || *c.ExitCode != 0 {
				t.Fatalf("candidate %+v %v", c, e)
			}
			for _, bad := range []string{
				strings.Replace(validResult, `"schema_version":1`, `"schema_version":1,"schema_version":1`, 1),
				strings.Replace(validResult, `"size":6`, `"size":6,"size":6`, 1),
				strings.Replace(validResult, `"size":6`, `"size":6,"Size":7`, 1),
				strings.Replace(validResult, `"summary":"完成",`, "", 1),
				strings.Replace(validResult, `"run_id":"run"`, `"run_id":"other"`, 1),
				strings.Replace(validResult, `"checks":[]`, `"checks":null`, 1),
				strings.Replace(validResult, `"report.md"`, `"../report.md"`, 1),
				strings.Replace(validResult, `"size":6`, `"size":-1`, 1),
				validResult + `{}`,
			} {
				o.ResultJSON = []byte(bad)
				if _, e = a.NormalizeResult(context.Background(), resultSpec(), o); e == nil {
					t.Fatal("accepted invalid candidate")
				}
			}
			for _, key := range []string{"permissions", "principal_id", "authorization_change_id", "is_admin", "submitted_by", "change_id", "exit_code", "process_tree_stopped"} {
				o.ResultJSON = []byte(strings.TrimSuffix(validResult, "}") + `,"` + key + `":true}`)
				if _, e = a.NormalizeResult(context.Background(), resultSpec(), o); e == nil {
					t.Fatalf("accepted authority %s", key)
				}
			}
			o.ResultJSON = []byte(validResult)
			o.Stop.ConfirmedStopped = false
			if _, e = a.NormalizeResult(context.Background(), resultSpec(), o); e == nil {
				t.Fatal("accepted unconfirmed completed result")
			}
		})
	}
}
func TestRealCLILiveProbe(t *testing.T) {
	if os.Getenv("XINGHE_LIVE_CLI_TEST") != "1" {
		t.Skip("set XINGHE_LIVE_CLI_TEST=1 to probe and run installed CLIs")
	}
	for _, harness := range []domain.Harness{domain.HarnessCodex, domain.HarnessAntigravity} {
		config := domain.CLIConfig{Harness: harness}
		_, e := ResolveEntrypoint(config)
		if e != nil && harness == domain.HarnessAntigravity {
			if _, look := exec.LookPath("agy"); look != nil {
				t.Log("agy not installed on host, skipped")
				continue
			}
		}
		if e != nil {
			t.Fatal(e)
		}
		pm := NewProcessManager()
		a, _ := NewAdapter(harness, pm)
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		caps, e := a.Probe(ctx, config)
		if e != nil {
			cancel()
			t.Fatal(e)
		}
		t.Logf("%s: %+v", harness, caps)
		h, e := a.Start(ctx, domain.RunSpec{CLI: config, DraftDir: t.TempDir(), ReadOnly: true}, strings.NewReader("Reply only OK. Do not call tools or write files."))
		if e != nil {
			cancel()
			t.Fatal(e)
		}
		o, e := pm.Wait(ctx, h)
		cancel()
		if e != nil || o.ExitCode == nil || *o.ExitCode != 0 || !o.Stop.ConfirmedStopped {
			t.Fatalf("%s live invocation failed: %v", harness, e)
		}
	}
}
