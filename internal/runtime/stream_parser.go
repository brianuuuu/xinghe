package runtime

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/brianuuuu/xinghe/internal/domain"
)

// ParseStreamLogs parses live stdout/stderr logs from native Codex (`--json`) or
// Antigravity (`--output-format stream-json`) CLIs (plus plain-text fallback)
// into structured white-box progress entries.
func ParseStreamLogs(harness domain.Harness, stdout, stderr []byte, scrub func(string) string) []domain.StreamEntry {
	clean := func(s string) string {
		if scrub != nil {
			s = scrub(s)
		}
		return RedactLog(s)
	}
	entries := make([]domain.StreamEntry, 0, 32)
	seq := 0
	appendEntry := func(stream, kind, title, detail string) {
		title = strings.TrimSpace(clean(title))
		detail = strings.TrimSpace(clean(detail))
		if title == "" && detail == "" {
			return
		}
		if len(detail) > 4000 {
			detail = detail[:4000] + "\n…"
		}
		// Collapse consecutive identical streaming delta updates.
		if len(entries) > 0 {
			last := &entries[len(entries)-1]
			if last.Stream == stream && last.Kind == kind && last.Title == title && kind == "thinking" && detail != "" && strings.HasPrefix(detail, last.Detail) {
				last.Detail = detail
				return
			}
			if last.Stream == stream && last.Kind == kind && last.Title == title && last.Detail == detail {
				return
			}
		}
		seq++
		entries = append(entries, domain.StreamEntry{
			Seq:    seq,
			Stream: stream,
			Kind:   kind,
			Title:  title,
			Detail: detail,
		})
	}

	for _, rawLine := range strings.Split(string(stdout), "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "{") && strings.HasSuffix(line, "}") {
			if kind, title, detail, ok := parseJSONStreamLine(harness, line); ok {
				appendEntry("stdout", kind, title, detail)
				continue
			}
		}
		appendEntry("stdout", "log", truncateTitle(line, 120), line)
	}

	for _, rawLine := range strings.Split(string(stderr), "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if line == "" {
			continue
		}
		appendEntry("stderr", "error", truncateTitle(line, 120), line)
	}

	return entries
}

// ExtractFinalAssistantReply extracts the final natural-language/Markdown reply
// from a completed native CLI run, preferring Codex's `--output-last-message` file.
func ExtractFinalAssistantReply(harness domain.Harness, stdout []byte, lastMsgBytes []byte) string {
	if s := strings.TrimSpace(string(lastMsgBytes)); s != "" {
		return s
	}
	var lastMsg string
	var plainLines []string
	for _, rawLine := range strings.Split(string(stdout), "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "{") && strings.HasSuffix(line, "}") {
			if text := extractReplyFromJSONLine(harness, line); text != "" {
				lastMsg = text
				continue
			}
			// Ignore JSON metadata lines when collecting plain fallback.
			var probe map[string]any
			if json.Unmarshal([]byte(line), &probe) == nil {
				continue
			}
		}
		plainLines = append(plainLines, line)
	}
	if lastMsg != "" {
		return strings.TrimSpace(lastMsg)
	}
	return strings.TrimSpace(strings.Join(plainLines, "\n"))
}

func parseJSONStreamLine(harness domain.Harness, line string) (kind, title, detail string, ok bool) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(line), &obj); err != nil {
		return "", "", "", false
	}

	// 1. Codex `exec --json` event shapes (`type` + `item` or `msg`).
	if typ := strField(obj, "type"); typ != "" {
		switch typ {
		case "thread.started":
			return "log", "已建立 Codex 会话", strField(obj, "thread_id"), true
		case "turn.started":
			return "thinking", "开始新一轮思考与执行", "", true
		case "turn.completed":
			if usage, _ := obj["usage"].(map[string]any); usage != nil {
				return "result", "本轮执行完成", formatUsage(usage), true
			}
			return "result", "本轮执行完成", "", true
		case "turn.failed", "error":
			msg := strField(obj, "message")
			if errObj, _ := obj["error"].(map[string]any); errObj != nil && msg == "" {
				msg = strField(errObj, "message")
			}
			return "error", "执行异常", msg, true
		case "item.started", "item.updated", "item.completed":
			if item, _ := obj["item"].(map[string]any); item != nil {
				return parseCodexItem(typ, item)
			}
		}
		if msg, _ := obj["msg"].(map[string]any); msg != nil {
			return parseCodexLegacyMsg(msg)
		}
	}

	// 2. Antigravity `--output-format stream-json` shapes (`event` field).
	if ev := strField(obj, "event"); ev != "" {
		switch strings.ToLower(ev) {
		case "init", "session", "system", "start":
			return "log", "已建立 Antigravity 会话", strField(obj, "model"), true
		case "thinking", "thought", "reasoning":
			text := firstNonEmpty(strField(obj, "text"), strField(obj, "content"), nestedStr(obj, "message", "content"))
			return "thinking", "思考中", text, true
		case "tool_use", "tool_call", "command", "function_call":
			name := firstNonEmpty(strField(obj, "name"), strField(obj, "tool"), strField(obj, "command"), "调用工具")
			args := firstNonEmpty(strField(obj, "command"), strField(obj, "input"), marshalCompact(obj["arguments"]), marshalCompact(obj["args"]))
			k := "tool"
			if strings.Contains(strings.ToLower(name), "command") || strings.Contains(strings.ToLower(name), "shell") || strings.Contains(strings.ToLower(name), "bash") {
				k = "command"
			}
			return k, name, args, true
		case "tool_result", "command_result":
			name := firstNonEmpty(strField(obj, "name"), strField(obj, "tool"), "工具返回")
			out := firstNonEmpty(strField(obj, "output"), strField(obj, "result"), strField(obj, "content"))
			return "tool", name + " 完成", truncateTitle(out, 600), true
		case "assistant", "message", "delta", "content":
			text := firstNonEmpty(strField(obj, "text"), strField(obj, "content"), strField(obj, "delta"), nestedStr(obj, "message", "content"))
			if text == "" {
				return "", "", "", true
			}
			return "message", "成员输出", text, true
		case "result", "done", "complete":
			text := firstNonEmpty(strField(obj, "response"), strField(obj, "result"), strField(obj, "text"), nestedStr(obj, "message", "content"))
			return "result", "执行完成", text, true
		case "error":
			text := firstNonEmpty(strField(obj, "message"), strField(obj, "error"), nestedStr(obj, "error", "message"))
			return "error", "执行异常", text, true
		default:
			if text := firstNonEmpty(strField(obj, "text"), strField(obj, "message"), strField(obj, "response")); text != "" {
				return "log", ev, text, true
			}
			return "", "", "", true
		}
	}

	_ = harness
	return "", "", "", false
}

func parseCodexItem(eventType string, item map[string]any) (kind, title, detail string, ok bool) {
	itemType := strField(item, "type")
	status := strField(item, "status")
	switch itemType {
	case "reasoning":
		text := firstNonEmpty(strField(item, "text"), strField(item, "summary"))
		return "thinking", "思考中", text, true
	case "command_execution":
		cmd := firstNonEmpty(strField(item, "command"), "执行命令")
		out := strField(item, "aggregated_output")
		if exitCode, hasExit := item["exit_code"]; hasExit && exitCode != nil {
			title = fmt.Sprintf("$ %s (exit %v)", truncateTitle(cmd, 90), exitCode)
		} else if status != "" {
			title = fmt.Sprintf("$ %s [%s]", truncateTitle(cmd, 90), status)
		} else {
			title = "$ " + truncateTitle(cmd, 100)
		}
		return "command", title, truncateTitle(out, 1200), true
	case "file_change":
		var paths []string
		if changes, _ := item["changes"].([]any); len(changes) > 0 {
			for _, raw := range changes {
				if c, _ := raw.(map[string]any); c != nil {
					p := strField(c, "path")
					k := strField(c, "kind")
					if p != "" {
						if k != "" {
							paths = append(paths, k+": "+p)
						} else {
							paths = append(paths, p)
						}
					}
				}
			}
		}
		return "file", "文件变更", strings.Join(paths, "\n"), true
	case "mcp_tool_call", "web_search", "tool_call":
		name := firstNonEmpty(strField(item, "tool"), strField(item, "name"), itemType)
		detail := firstNonEmpty(strField(item, "query"), marshalCompact(item["arguments"]), strField(item, "status"))
		return "tool", name, detail, true
	case "agent_message":
		text := firstNonEmpty(strField(item, "text"), strField(item, "content"))
		if text == "" {
			return "", "", "", true
		}
		if eventType == "item.completed" {
			return "message", "成员答复", text, true
		}
		return "message", "生成中", text, true
	case "todo_list":
		return "thinking", "更新步骤清单", marshalCompact(item["items"]), true
	default:
		if text := firstNonEmpty(strField(item, "text"), strField(item, "message")); text != "" {
			return "log", firstNonEmpty(itemType, eventType), text, true
		}
		return "", "", "", true
	}
}

func parseCodexLegacyMsg(msg map[string]any) (kind, title, detail string, ok bool) {
	t := strField(msg, "type")
	switch t {
	case "agent_reasoning", "agent_reasoning_delta":
		return "thinking", "思考中", firstNonEmpty(strField(msg, "text"), strField(msg, "delta")), true
	case "exec_command_begin":
		return "command", "$ " + truncateTitle(firstNonEmpty(strField(msg, "command"), marshalCompact(msg["command"])), 100), "", true
	case "exec_command_end":
		return "command", "命令执行完成", truncateTitle(firstNonEmpty(strField(msg, "formatted_output"), strField(msg, "stdout")), 1000), true
	case "agent_message":
		return "message", "成员答复", strField(msg, "message"), true
	case "error":
		return "error", "执行错误", strField(msg, "message"), true
	}
	return "", "", "", false
}

func extractReplyFromJSONLine(harness domain.Harness, line string) string {
	var obj map[string]any
	if err := json.Unmarshal([]byte(line), &obj); err != nil {
		return ""
	}
	// Antigravity final result or assistant reply.
	if ev := strings.ToLower(strField(obj, "event")); ev != "" {
		if ev == "result" || ev == "done" || ev == "complete" {
			return firstNonEmpty(strField(obj, "response"), strField(obj, "result"), strField(obj, "text"), nestedStr(obj, "message", "content"))
		}
		if ev == "assistant" || ev == "message" {
			return firstNonEmpty(strField(obj, "content"), strField(obj, "text"), nestedStr(obj, "message", "content"))
		}
	}
	// Codex item.completed -> agent_message.
	if strField(obj, "type") == "item.completed" {
		if item, _ := obj["item"].(map[string]any); item != nil && strField(item, "type") == "agent_message" {
			return firstNonEmpty(strField(item, "text"), strField(item, "content"))
		}
	}
	if msg, _ := obj["msg"].(map[string]any); msg != nil && strField(msg, "type") == "agent_message" {
		return strField(msg, "message")
	}
	_ = harness
	return ""
}

func strField(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func nestedStr(m map[string]any, outer, inner string) string {
	if sub, _ := m[outer].(map[string]any); sub != nil {
		return strField(sub, inner)
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func truncateTitle(s string, max int) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexByte(s, '\n'); idx >= 0 && idx < max {
		s = strings.TrimSpace(s[:idx])
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

func formatUsage(usage map[string]any) string {
	var parts []string
	for _, k := range []string{"input_tokens", "cached_input_tokens", "output_tokens"} {
		if v, ok := usage[k]; ok && v != nil {
			parts = append(parts, fmt.Sprintf("%s=%v", k, v))
		}
	}
	return strings.Join(parts, ", ")
}

func marshalCompact(v any) string {
	if v == nil {
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	s := string(b)
	if s == "null" || s == "{}" || s == "[]" {
		return ""
	}
	if len(s) > 400 {
		return s[:400] + "…"
	}
	return s
}
