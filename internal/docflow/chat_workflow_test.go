package docflow

import (
	"context"
	"strings"
	"testing"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

func TestParsePlanStepsAndReviewVerdict(t *testing.T) {
	jsonMD := "# 执行计划\n\n```json\n{\"steps\": [{\"title\": \"搭建接口\", \"goal\": \"新增路由\"}, {\"title\": \"补齐测试\", \"goal\": \"验证边界\"}]}\n```\n"
	steps := ParsePlanSteps(jsonMD)
	if len(steps) != 2 || steps[0].Title != "搭建接口" || steps[1].Goal != "验证边界" {
		t.Fatalf("unexpected JSON plan steps: %+v", steps)
	}

	listMD := "计划拆解如下：\n1. 数据库迁移：新增 trace 表\n2. 前端改造：接入实时流\n"
	listSteps := ParsePlanSteps(listMD)
	if len(listSteps) != 2 || listSteps[0].Title != "数据库迁移" || listSteps[1].Goal != "接入实时流" {
		t.Fatalf("unexpected list plan steps: %+v", listSteps)
	}

	if ok, _ := ParseReviewVerdict("VERDICT: APPROVE\n\n实现完整"); !ok {
		t.Fatal("expected APPROVE verdict")
	}
	if ok, reason := ParseReviewVerdict("VERDICT: REJECT\n\n缺少空指针校验"); ok || !strings.Contains(reason, "缺少空指针校验") {
		t.Fatalf("expected REJECT with reason, got ok=%v reason=%q", ok, reason)
	}
}

func TestMemberEmbeddedRoleAndStartProjectChat(t *testing.T) {
	s, db := fixture(t)
	ctx := context.Background()

	// Create orchestrator + worker WITHOUT calling CreateAppointment manually!
	orchRes, err := s.CreateMember(ctx, cmd("m-orch"), domain.Member{
		Name:    "总控 Antigravity",
		Harness: domain.HarnessAntigravity,
		Model:   "gemini-3.1-pro",
		Enabled: true,
		CLIConfig: domain.CLIConfig{
			ReasoningEffort: "high",
			RoleTitle:       "总控与审核者",
			RolePrompt:      "负责拆解计划并独立评审代码变更。",
			IsOrchestrator:  true,
		},
	})
	require(t, err)
	workerRes, err := s.CreateMember(ctx, cmd("m-worker"), domain.Member{
		Name:    "Codex 工程师",
		Harness: domain.HarnessCodex,
		Model:   "gpt-6.2-sol",
		Enabled: true,
		CLIConfig: domain.CLIConfig{
			ReasoningEffort: "high",
			RoleTitle:       "后端开发",
			RolePrompt:      "负责代码实现与单测。",
		},
	})
	require(t, err)

	// Verify AssistantPolicy was automatically synced to orchestrator!
	policy, err := s.GetAssistantPolicy(ctx)
	require(t, err)
	if policy.MemberID != domain.MemberID(orchRes.EntityID) || policy.AppointmentRevisionID == "" {
		t.Fatalf("orchestrator policy not auto-synced: %+v", policy)
	}

	// Start a task directly from one chat sentence (no manual appointment or 7-field form!).
	chatRes, err := s.StartProjectChat(ctx, adminAction("chat-start"), StartProjectChatRequest{
		ProjectID:      "P-inbox",
		Body:           "帮我检查登录接口并补充测试报告",
		TargetMemberID: domain.MemberID(workerRes.EntityID),
		FlowMode:       domain.FlowModeStep,
	})
	require(t, err)
	if chatRes.TaskID == "" || chatRes.RunID == "" || chatRes.MessageID == "" {
		t.Fatalf("incomplete chat dispatch result: %+v", chatRes)
	}

	// Verify task workflow saved and run queued.
	require(t, db.View(ctx, func(r store.ReadRepository) error {
		wf, err := r.TaskWorkflow(chatRes.TaskID)
		if err != nil || wf == nil || wf.FlowMode != domain.FlowModeStep {
			t.Fatalf("unexpected workflow: %+v err=%v", wf, err)
		}
		run, err := r.Run(chatRes.RunID)
		if err != nil || run.State != domain.RunQueued || run.AppointmentRevisionID == "" {
			t.Fatalf("unexpected run: %+v err=%v", run, err)
		}
		return nil
	}))
}
