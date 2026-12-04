package server

import (
	"net/http"
	"testing"
)

func TestChatWorkflowAndTracesHTTP(t *testing.T) {
	f := setupP16(t)

	// 1. Create orchestrator & worker members with embedded role prompts (no manual appointment!).
	orch := postData(t, f, "members", map[string]any{
		"name": "总控 Antigravity", "harness": "antigravity", "model": "gemini-3.1-pro",
		"cli_config": map[string]any{
			"reasoning_effort": "high",
			"role_title":       "总控与审核者",
			"role_prompt":      "负责拆解步骤并独立审核代码交付。",
			"is_orchestrator":  true,
		},
	}, "cw-orch")
	worker := postData(t, f, "members", map[string]any{
		"name": "Codex 工程师", "harness": "codex", "model": "gpt-6.2-sol",
		"cli_config": map[string]any{
			"reasoning_effort": "high",
			"role_title":       "后端工程师",
			"role_prompt":      "实现功能并产出 report.md。",
		},
	}, "cw-worker")
	if orch["member_id"] == "" || worker["member_id"] == "" {
		t.Fatalf("missing member IDs: orch=%+v worker=%+v", orch, worker)
	}

	// 2. Start task with 1 sentence via POST /api/v1/projects/P-inbox/chat.
	started := data(t, f.req(http.MethodPost, "/api/v1/projects/P-inbox/chat", jsonBody(map[string]any{
		"body":             "检查登录接口安全边界并输出报告",
		"target_member_id": worker["member_id"],
		"flow_mode":        "step",
	}), "cw-start", false, nil), http.StatusCreated)
	taskID, _ := started["task_id"].(string)
	runID, _ := started["run_id"].(string)
	if taskID == "" || runID == "" {
		t.Fatalf("unexpected chat start response: %+v", started)
	}

	// 3. Switch workflow rhythm via PATCH /api/v1/tasks/{id}/workflow.
	wf := data(t, f.req(http.MethodPatch, "/api/v1/tasks/"+taskID+"/workflow", jsonBody(map[string]any{
		"flow_mode": "auto",
	}), "cw-wf", false, nil), http.StatusOK)
	if wf["flow_mode"] != "auto" {
		t.Fatalf("unexpected workflow after patch: %+v", wf)
	}

	// 4. Inspect unified Three-Part Audit payload via GET /api/v1/tasks/{id}/traces.
	traces := data(t, f.req(http.MethodGet, "/api/v1/tasks/"+taskID+"/traces", "", "", false, nil), http.StatusOK)
	msgs, _ := traces["messages"].([]any)
	runs, _ := traces["runs"].([]any)
	if len(msgs) != 1 || len(runs) != 1 {
		t.Fatalf("expected 1 message and 1 run in traces, got msgs=%d runs=%d", len(msgs), len(runs))
	}
	if traces["workflow"].(map[string]any)["flow_mode"] != "auto" {
		t.Fatalf("workflow missing or stale in traces: %+v", traces["workflow"])
	}

	// 5. Inspect live stream endpoint GET /api/v1/runs/{id}/stream.
	stream := data(t, f.req(http.MethodGet, "/api/v1/runs/"+runID+"/stream", "", "", false, nil), http.StatusOK)
	if stream["run_id"] != runID || stream["harness"] != "codex" {
		t.Fatalf("unexpected stream response: %+v", stream)
	}
}
