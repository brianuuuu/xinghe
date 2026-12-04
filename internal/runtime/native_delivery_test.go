package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func TestParseStreamLogsAndExtractReply(t *testing.T) {
	codexStdout := strings.Join([]string{
		`{"type":"thread.started","thread_id":"th-1"}`,
		`{"type":"turn.started"}`,
		`{"type":"item.completed","item":{"id":"i1","type":"reasoning","text":"检查代码结构"}}`,
		`{"type":"item.completed","item":{"id":"i2","type":"command_execution","command":"go test ./...","exit_code":0,"aggregated_output":"ok"}}`,
		`{"type":"item.completed","item":{"id":"i3","type":"file_change","changes":[{"path":"main.go","kind":"update"}]}}`,
		`{"type":"item.completed","item":{"id":"i4","type":"agent_message","text":"# 交付报告\n已完成修复并验证测试通过。"}}`,
		`{"type":"turn.completed","usage":{"input_tokens":120,"output_tokens":45}}`,
	}, "\n")

	entries := ParseStreamLogs(domain.HarnessCodex, []byte(codexStdout), nil, nil)
	if len(entries) < 6 {
		t.Fatalf("expected >=6 parsed entries, got %d: %+v", len(entries), entries)
	}
	kinds := map[string]bool{}
	for _, e := range entries {
		kinds[e.Kind] = true
	}
	for _, want := range []string{"thinking", "command", "file", "message", "result"} {
		if !kinds[want] {
			t.Fatalf("missing stream kind %q in %+v", want, entries)
		}
	}

	reply := ExtractFinalAssistantReply(domain.HarnessCodex, []byte(codexStdout), nil)
	if !strings.Contains(reply, "已完成修复") {
		t.Fatalf("unexpected codex reply: %q", reply)
	}
	override := ExtractFinalAssistantReply(domain.HarnessCodex, []byte(codexStdout), []byte("最终消息文件内容"))
	if override != "最终消息文件内容" {
		t.Fatalf("expected last_message.md priority, got %q", override)
	}

	agyStdout := strings.Join([]string{
		`{"event":"thinking","text":"分析评审内容"}`,
		`{"event":"tool_use","name":"read_file","input":"main.go"}`,
		`{"event":"result","response":"VERDICT: APPROVE\n\n代码清晰，测试通过。"}`,
	}, "\n")
	agyEntries := ParseStreamLogs(domain.HarnessAntigravity, []byte(agyStdout), nil, nil)
	if len(agyEntries) != 3 {
		t.Fatalf("expected 3 agy entries, got %+v", agyEntries)
	}
	agyReply := ExtractFinalAssistantReply(domain.HarnessAntigravity, []byte(agyStdout), nil)
	if !strings.HasPrefix(agyReply, "VERDICT: APPROVE") {
		t.Fatalf("unexpected agy reply: %q", agyReply)
	}
}

func TestNeutralizeProseMentions(t *testing.T) {
	in := "Updated @types/react and notified @reviewer, kept @admin and user@example.com and `@keep`.\n```\n@inside_fence\n```"
	out := neutralizeProseMentions(in)
	mentions := domain.DirectedMentions(out)
	for _, m := range mentions {
		if !strings.EqualFold(m, "admin") {
			t.Fatalf("stray mention %q remained in %q", m, out)
		}
	}
	if !strings.Contains(out, "user@example.com") || !strings.Contains(out, "@inside_fence") {
		t.Fatalf("corrupted email or fence: %q", out)
	}
}

func TestCollectFinalResultNativeFallbackGeneratesReportAndTrace(t *testing.T) {
	b, s, p, o := collectorSetup(t)
	ctx := context.Background()
	// Remove private result.json and report.md so native CLI fallback runs.
	_ = os.Remove(filepath.Join(p.OutDir, "result.json"))
	_ = os.Remove(filepath.Join(p.OutDir, "report.md"))
	// Seed a run trace row (as RunExecutor.Launch does).
	_, err := b.DB.Transact(ctx, domain.CommandContext{}, func(r store.TxRepository) error {
		return r.SaveRunTrace(domain.RunTrace{
			RunID:       s.RunID,
			TaskID:      s.Fence.TaskID,
			MemberID:    s.Fence.MemberID,
			Harness:     domain.HarnessCodex,
			Model:       "gpt-6.2-sol",
			CommandArgv: []string{"codex", "exec", "--json"},
			PromptText:  "test prompt",
			CreatedAt:   time.Now().UTC(),
			UpdatedAt:   time.Now().UTC(),
		})
	})
	schedulerMust(t, err)

	s.CLI = domain.CLIConfig{Harness: domain.HarnessCodex, Model: "gpt-6.2-sol", ReasoningEffort: "high"}
	zero := 0
	out := domain.CLIOutput{
		Stdout:   []byte(`{"type":"item.completed","item":{"type":"agent_message","text":"# 实现总结\n已更新 @types/node 并通过验证。"}}` + "\n"),
		ExitCode: &zero,
		Stop:     domain.StopResult{ConfirmedStopped: true, ExitCode: &zero},
	}

	var gotCandidate domain.Candidate
	submit := candidateFunc(func(_ context.Context, c domain.Candidate) (domain.CommitResult, error) {
		gotCandidate = c
		return domain.CommitResult{SubmissionID: "SUB-native", RevisionIDs: []domain.RevisionID{"REV-report-1"}}, nil
	})

	res, err := CollectFinalResult(ctx, s, p, out, "", "", o, b.DB, submit)
	schedulerMust(t, err)
	if res.SubmissionID != "SUB-native" {
		t.Fatalf("unexpected commit result: %+v", res)
	}
	if gotCandidate.Outcome != domain.SubmissionOutcomeCompleted || gotCandidate.Report.Path != "report.md" {
		t.Fatalf("unexpected candidate: %+v", gotCandidate)
	}
	reportBytes, err := os.ReadFile(filepath.Join(p.OutDir, "report.md"))
	schedulerMust(t, err)
	if !strings.Contains(string(reportBytes), "实现总结") || !strings.Contains(string(reportBytes), "reasoning_effort: high") {
		t.Fatalf("unexpected generated report.md:\n%s", string(reportBytes))
	}
	var trace *domain.RunTrace
	schedulerMust(t, b.DB.View(ctx, func(r store.ReadRepository) error {
		var e error
		trace, e = r.RunTrace(s.RunID)
		return e
	}))
	if trace == nil || trace.ReportRevisionID != "REV-report-1" {
		t.Fatalf("expected run trace report_revision_id updated, got %+v", trace)
	}
}
