CREATE TABLE run_traces (
    run_id TEXT PRIMARY KEY REFERENCES runs(id),
    task_id TEXT,
    trigger_message_id TEXT,
    member_id TEXT NOT NULL,
    harness TEXT NOT NULL,
    model TEXT NOT NULL,
    reasoning_effort TEXT NOT NULL DEFAULT '',
    role_title TEXT NOT NULL DEFAULT '',
    role_prompt TEXT NOT NULL DEFAULT '',
    command_argv_json TEXT NOT NULL CHECK(json_valid(command_argv_json)),
    prompt_text TEXT NOT NULL DEFAULT '',
    workdir TEXT NOT NULL DEFAULT '',
    git_diff_stat TEXT NOT NULL DEFAULT '',
    git_diff_patch TEXT NOT NULL DEFAULT '',
    git_commit_sha TEXT NOT NULL DEFAULT '',
    report_revision_id TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX run_traces_by_task ON run_traces(task_id, created_at);

CREATE TABLE task_workflows (
    task_id TEXT PRIMARY KEY REFERENCES tasks(id),
    flow_mode TEXT NOT NULL CHECK(flow_mode IN ('step', 'auto', 'auto_commit')),
    orchestrator_member_id TEXT NOT NULL DEFAULT '',
    worker_member_id TEXT NOT NULL DEFAULT '',
    reviewer_member_id TEXT NOT NULL DEFAULT '',
    max_revisions INTEGER NOT NULL DEFAULT 3 CHECK(max_revisions >= 0 AND max_revisions <= 20),
    revision_count INTEGER NOT NULL DEFAULT 0 CHECK(revision_count >= 0),
    current_phase TEXT NOT NULL DEFAULT 'idle',
    status_note TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL
);
