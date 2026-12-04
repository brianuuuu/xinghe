package runtime

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/brianuuuu/xinghe/internal/domain"
	"github.com/brianuuuu/xinghe/internal/store"
)

// PromptContext captures the inputs used by the CLI Instruction Generator (要素 ②).
// Keeping instruction generation isolated in this file makes post-v1 prompt
// optimization straightforward without touching process or storage code.
type PromptContext struct {
	Run      domain.Run
	Task     domain.Task
	TaskDoc  *domain.TaskDocument
	Member   domain.Member
	Workdir  string
	Paths    RunDraftPaths
	Workflow *domain.TaskWorkflow
	Messages []domain.Message
	Docs     []domain.ProjectDoc
	Reports  []string
}

// BuildPromptContext loads the task, recent chat history, project reference docs,
// and upstream report excerpts from the read-only repository snapshot.
func BuildPromptContext(r store.ReadRepository, run domain.Run, task domain.Task, member domain.Member, workdir string, paths RunDraftPaths) PromptContext {
	pc := PromptContext{
		Run:     run,
		Task:    task,
		Member:  member,
		Workdir: workdir,
		Paths:   paths,
	}
	if rev, err := r.Revision(task.CurrentRevisionID); err == nil && rev.Structured.Task != nil {
		pc.TaskDoc = rev.Structured.Task
	}
	if wf, err := r.TaskWorkflow(task.ID); err == nil {
		pc.Workflow = wf
	}
	if msgs, err := r.List(domain.ListQuery{Kind: domain.ListMessages, TaskID: task.ID, Limit: 30}); err == nil {
		pc.Messages = msgs.Messages
	}
	if docs, err := r.List(domain.ListQuery{Kind: domain.ListProjectDocs, ProjectID: task.ProjectID, Limit: 20}); err == nil {
		for _, d := range docs.ProjectDocs {
			if d.Archived {
				continue
			}
			if rev, err := r.Revision(d.CurrentRevisionID); err == nil && rev.Structured.ProjectDoc != nil {
				pc.Docs = append(pc.Docs, *rev.Structured.ProjectDoc)
			} else {
				pc.Docs = append(pc.Docs, d)
			}
		}
	}
	// Pull referenced upstream report.md contents (e.g., review target or dependency delivery).
	seenRev := map[domain.RevisionID]bool{}
	addReport := func(revID domain.RevisionID) {
		if revID == "" || seenRev[revID] {
			return
		}
		seenRev[revID] = true
		if rev, err := r.Revision(revID); err == nil && strings.TrimSpace(rev.RawMarkdown) != "" {
			body := strings.TrimSpace(rev.RawMarkdown)
			if len(body) > 12000 {
				body = body[:12000] + "\n\n…(内容过长已截断，完整文件见上下文包)"
			}
			pc.Reports = append(pc.Reports, body)
		}
	}
	if task.TargetSubmissionID != "" {
		if sub, err := r.Submission(task.TargetSubmissionID); err == nil {
			addReport(sub.ReportRevisionID)
		}
	}
	for _, ref := range task.Inputs {
		if ref.SubmissionID != "" {
			if sub, err := r.Submission(ref.SubmissionID); err == nil {
				addReport(sub.ReportRevisionID)
			}
		} else if ref.RevisionID != "" {
			addReport(ref.RevisionID)
		}
	}
	return pc
}

// GeneratePrompt renders the complete CLI prompt passed via stdin to Codex or Antigravity.
func GeneratePrompt(pc PromptContext) string {
	var b strings.Builder

	// 0. Trusted context pack anchor (first line preserves compatibility with protocol-aware runners).
	fmt.Fprintf(&b, "Read %q, %q and %q. Follow the trusted instructions and use the manifest to locate fixed input files.\n",
		filepath.ToSlash(filepath.Join(pc.Paths.InDir, "instructions.md")),
		filepath.ToSlash(filepath.Join(pc.Paths.InDir, "protocol.json")),
		filepath.ToSlash(filepath.Join(pc.Paths.InDir, "context_manifest.json")),
	)
	if pc.Run.Purpose == domain.RunPurposeReview {
		fmt.Fprintf(&b, "Read %q for the frozen manifest, read-only review copy, writable test copy and optional diff.\n",
			filepath.ToSlash(filepath.Join(pc.Paths.InDir, "review_copies.json")),
		)
	}
	b.WriteString("\n")

	// 1. Role persona
	roleTitle := strings.TrimSpace(pc.Member.CLIConfig.RoleTitle)
	if roleTitle == "" {
		roleTitle = pc.Member.Name
	}
	fmt.Fprintf(&b, "# 你的身份与角色：%s\n\n", roleTitle)
	if rp := strings.TrimSpace(pc.Member.CLIConfig.RolePrompt); rp != "" {
		b.WriteString(rp)
		b.WriteString("\n\n")
	}

	// 2. Task & Goal
	fmt.Fprintf(&b, "# 当前任务：%s（`%s`）\n\n", pc.Task.Title, pc.Task.ID)
	if pc.TaskDoc != nil && strings.TrimSpace(pc.TaskDoc.Goal) != "" {
		b.WriteString("## 目标\n")
		b.WriteString(strings.TrimSpace(pc.TaskDoc.Goal))
		b.WriteString("\n\n")
		if len(pc.TaskDoc.AcceptanceCriteria) > 0 {
			b.WriteString("## 验收要点\n")
			for _, c := range pc.TaskDoc.AcceptanceCriteria {
				if strings.TrimSpace(c) != "" {
					fmt.Fprintf(&b, "- %s\n", strings.TrimSpace(c))
				}
			}
			b.WriteString("\n")
		}
	}

	if pc.Workdir != "" {
		fmt.Fprintf(&b, "## 工作目录\n- 目录：`%s`\n", pc.Workdir)
		if len(pc.Task.FileScope) > 0 {
			fmt.Fprintf(&b, "- 限定修改范围：`%s`\n", strings.Join(pc.Task.FileScope, "`, `"))
		}
		b.WriteString("\n")
	}

	// 3. Conversation history (要素 ① -> 要素 ②)
	if len(pc.Messages) > 0 {
		b.WriteString("## 最近对话与指令记录\n")
		start := 0
		if len(pc.Messages) > 12 {
			start = len(pc.Messages) - 12
		}
		for _, m := range pc.Messages[start:] {
			body := strings.TrimSpace(m.Body)
			if body == "" || body == "assign" {
				continue
			}
			sender := string(m.SenderType)
			if m.SenderType == domain.SenderTypeAdmin {
				sender = "管理员"
			} else if m.SenderID != "" {
				sender = m.SenderID
			}
			fmt.Fprintf(&b, "- [%s] %s\n", sender, body)
		}
		b.WriteString("\n")
	}

	// 4. Project docs & upstream reports
	if len(pc.Docs) > 0 {
		b.WriteString("## 项目参考文档\n")
		for _, d := range pc.Docs {
			body := strings.TrimSpace(d.Body)
			if len(body) > 4000 {
				body = body[:4000] + "\n…"
			}
			fmt.Fprintf(&b, "### %s\n%s\n\n", d.Name, body)
		}
	}
	if len(pc.Reports) > 0 {
		b.WriteString("## 上游交付说明文件（report.md）\n")
		for i, rep := range pc.Reports {
			fmt.Fprintf(&b, "### 上游报告 %d\n%s\n\n", i+1, rep)
		}
	}

	// 5. Mode-specific execution & mandatory file delivery instructions (要素 ③)
	reportPath := filepath.ToSlash(filepath.Join(pc.Paths.OutDir, "report.md"))
	isPlanning := pc.Workflow != nil && pc.Workflow.CurrentPhase == "planning"

	switch {
	case pc.Run.Purpose == domain.RunPurposeReview:
		b.WriteString("## 评审交付要求\n")
		b.WriteString("1. 结合上方交付说明文件与工作区代码变更（或冻结审阅副本）独立核验正确性、边界条件与测试。\n")
		b.WriteString("2. 请勿执行 `git push`。\n")
		b.WriteString("3. **结论第一行必须明确写出** `VERDICT: APPROVE`（通过）或 `VERDICT: REJECT`（需退回修改）。\n")
		fmt.Fprintf(&b, "4. 输出完整 Markdown 评审报告（涵盖结论、检查项、发现的问题与修改建议）；优先写入 `%s`，也可直接作为最终答复输出（系统会自动封装落盘为正式 `report.md`）。\n\n", reportPath)
	case isPlanning:
		b.WriteString("## 总控拆解与规划要求\n")
		b.WriteString("1. 请充分理解目标与代码现状，输出清晰的分步执行计划。\n")
		b.WriteString("2. 在你的最终答复中包含一个标准 JSON 代码块（` ```json `）列出按顺序执行的步骤：\n")
		b.WriteString("```json\n{\"steps\": [{\"title\": \"步骤标题\", \"goal\": \"具体实现与验证要求\", \"acceptance_criteria\": [\"验收点1\"]}]}\n```\n")
		fmt.Fprintf(&b, "3. 同时给出完整的 Markdown 方案说明；可写入 `%s` 或直接输出（系统会自动留痕为正式 `report.md`）。\n\n", reportPath)
	default:
		b.WriteString("## 执行与文件交付要求\n")
		b.WriteString("1. 直接在工作目录完成所需代码修改、调研或验证，并运行必要的构建与测试。\n")
		b.WriteString("2. **严禁执行 `git push`**；如需确认改动范围可使用 `git status` / `git diff`。\n")
		fmt.Fprintf(&b, "3. **必须产出正式结果说明文档**：请总结你的改动/分析结论、涉及文件、验证命令与结果及风险提示；可直接写入 `%s`，或在最终答复中输出完整 Markdown 说明（星河会自动封装并持久化为不可变 `report.md` 留痕文件）。\n", reportPath)
	}

	return b.String()
}
