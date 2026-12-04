package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func runTraceRecord(v *domain.RunTrace) record {
	return record{table: "run_traces", key: "run_id", columns: []column{
		col("run_id", &v.RunID),
		opt("task_id", &v.TaskID),
		opt("trigger_message_id", &v.TriggerMessageID),
		col("member_id", &v.MemberID),
		col("harness", &v.Harness),
		col("model", &v.Model),
		col("reasoning_effort", &v.ReasoningEffort),
		col("role_title", &v.RoleTitle),
		col("role_prompt", &v.RolePrompt),
		js("command_argv_json", &v.CommandArgv),
		col("prompt_text", &v.PromptText),
		col("workdir", &v.Workdir),
		col("git_diff_stat", &v.GitDiffStat),
		col("git_diff_patch", &v.GitDiffPatch),
		col("git_commit_sha", &v.GitCommitSHA),
		col("report_revision_id", &v.ReportRevisionID),
		col("created_at", &v.CreatedAt),
		col("updated_at", &v.UpdatedAt),
	}}
}

func taskWorkflowRecord(v *domain.TaskWorkflow) record {
	return record{table: "task_workflows", key: "task_id", columns: []column{
		col("task_id", &v.TaskID),
		col("flow_mode", &v.FlowMode),
		col("orchestrator_member_id", &v.OrchestratorMemberID),
		col("worker_member_id", &v.WorkerMemberID),
		col("reviewer_member_id", &v.ReviewerMemberID),
		col("max_revisions", &v.MaxRevisions),
		col("revision_count", &v.RevisionCount),
		col("current_phase", &v.CurrentPhase),
		col("status_note", &v.StatusNote),
		col("updated_at", &v.UpdatedAt),
	}}
}

func (r *readRepository) RunTrace(runID domain.RunID) (*domain.RunTrace, error) {
	if !r.active {
		return nil, problem(domain.ErrInvalidRequest, "repository expired")
	}
	var v domain.RunTrace
	if err := r.load(runTraceRecord(&v), runID); err != nil {
		return nil, optionalRecord(err)
	}
	if v.CommandArgv == nil {
		v.CommandArgv = []string{}
	}
	return &v, nil
}

func (r *readRepository) ListRunTracesByTask(taskID domain.TaskID) ([]domain.RunTrace, error) {
	if !r.active {
		return nil, problem(domain.ErrInvalidRequest, "repository expired")
	}
	rows, err := r.q.QueryContext(r.ctx,
		`SELECT run_id, coalesce(task_id,''), coalesce(trigger_message_id,''), member_id, harness, model,
		        reasoning_effort, role_title, role_prompt, command_argv_json, prompt_text, workdir,
		        git_diff_stat, git_diff_patch, git_commit_sha, report_revision_id, created_at, updated_at
		 FROM run_traces WHERE task_id=? ORDER BY created_at ASC, run_id ASC`, taskID)
	if err != nil {
		return nil, readError(err)
	}
	defer rows.Close()
	out := []domain.RunTrace{}
	for rows.Next() {
		var v domain.RunTrace
		var argvRaw, createdRaw, updatedRaw string
		if err := rows.Scan(
			&v.RunID, &v.TaskID, &v.TriggerMessageID, &v.MemberID, &v.Harness, &v.Model,
			&v.ReasoningEffort, &v.RoleTitle, &v.RolePrompt, &argvRaw, &v.PromptText, &v.Workdir,
			&v.GitDiffStat, &v.GitDiffPatch, &v.GitCommitSHA, &v.ReportRevisionID, &createdRaw, &updatedRaw,
		); err != nil {
			return nil, readError(err)
		}
		if argvRaw != "" {
			_ = json.Unmarshal([]byte(argvRaw), &v.CommandArgv)
		}
		if v.CommandArgv == nil {
			v.CommandArgv = []string{}
		}
		v.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdRaw)
		v.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedRaw)
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, readError(err)
	}
	return out, nil
}

func (r *readRepository) TaskWorkflow(taskID domain.TaskID) (*domain.TaskWorkflow, error) {
	if !r.active {
		return nil, problem(domain.ErrInvalidRequest, "repository expired")
	}
	var v domain.TaskWorkflow
	if err := r.load(taskWorkflowRecord(&v), taskID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, optionalRecord(err)
	}
	return &v, nil
}

func (r *repository) SaveRunTrace(v domain.RunTrace) (err error) {
	defer func() { r.remember(err) }()
	if v.RunID == "" || v.MemberID == "" {
		return problem(domain.ErrInvalidRequest, "run trace identity required")
	}
	if v.CommandArgv == nil {
		v.CommandArgv = []string{}
	}
	now := time.Now().UTC()
	if v.CreatedAt.IsZero() {
		v.CreatedAt = now
	}
	if v.UpdatedAt.IsZero() {
		v.UpdatedAt = now
	}
	return r.save(runTraceRecord(&v), true)
}

func (r *repository) SaveTaskWorkflow(v domain.TaskWorkflow) (err error) {
	defer func() { r.remember(err) }()
	if v.TaskID == "" {
		return problem(domain.ErrInvalidRequest, "task workflow task_id required")
	}
	if !v.FlowMode.Valid() {
		return problem(domain.ErrInvalidRequest, "invalid flow_mode")
	}
	if v.MaxRevisions <= 0 {
		v.MaxRevisions = 3
	}
	if v.CurrentPhase == "" {
		v.CurrentPhase = "idle"
	}
	if v.UpdatedAt.IsZero() {
		v.UpdatedAt = time.Now().UTC()
	}
	return r.save(taskWorkflowRecord(&v), true)
}
