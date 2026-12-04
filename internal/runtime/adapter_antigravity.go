package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/brianuuuu/xinghe/internal/domain"
)

type AntigravityAdapter struct{ adapter }

func BuildAntigravityArgs(s domain.RunSpec) []string {
	args := []string{"--input-format", "stream-json", "--output-format", "stream-json", "--disable-slash-commands"}
	if s.CLI.Model != "" {
		args = append(args, "--model", s.CLI.Model)
	}
	if effort := strings.TrimSpace(s.CLI.ReasoningEffort); effort != "" {
		args = append(args, "--effort", effort)
	}
	if s.Workdir != "" {
		args = append(args, "--add-dir", s.Workdir)
	}
	mode := "accept-edits"
	if s.ReadOnly {
		mode = "plan"
	}
	args = append(args, "--mode", mode)
	return args
}

func BuildCLIArgs(s domain.RunSpec) []string {
	prefix := append([]string{}, s.CLI.Args...)
	switch s.CLI.Harness {
	case domain.HarnessCodex:
		return append(append([]string{"codex"}, prefix...), BuildCodexArgs(s)...)
	case domain.HarnessAntigravity:
		return append(append([]string{"agy"}, prefix...), BuildAntigravityArgs(s)...)
	default:
		return prefix
	}
}

func (a *AntigravityAdapter) Start(ctx context.Context, s domain.RunSpec, input io.Reader) (domain.ProcessHandle, error) {
	args := BuildAntigravityArgs(s)

	event := struct {
		Event   string `json:"event"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}{Event: "user"}
	if input != nil {
		prompt, err := io.ReadAll(input)
		if err != nil {
			return domain.ProcessHandle{}, fmt.Errorf("read Antigravity prompt: %w", err)
		}
		event.Message.Content = string(prompt)
	}
	var stdin bytes.Buffer
	if err := json.NewEncoder(&stdin).Encode(event); err != nil {
		return domain.ProcessHandle{}, fmt.Errorf("encode Antigravity prompt: %w", err)
	}
	return a.start(ctx, s, &stdin, args)
}
