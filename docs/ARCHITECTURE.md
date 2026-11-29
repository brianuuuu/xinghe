# 星河（Xinghe）唯一架构事实真相

本文是 v1 的实施契约，仲裁架构边界、数据模型、状态与接口；与历史需求、概要设计、原型示例或占位代码冲突时，以本文为准。
工程纪律继续遵守根目录 `AGENTS.md`。本文描述目标实现，不代表当前仓库已实现；P0 必须同步占位类型与注释。

## 1. 架构定位、核心铁律与系统总览

星河是可视化工作台与黑盒多 Harness Agent 协同框架。管理员决定正式动作，Go 服务控制授权与交付，模型输出候选。
v1 连接本地 Codex CLI / Claude Code；v2 扩展 PK 独立分支 + PR、云端 MCP/HTTP Agent，沿用同一发布与授权边界。

![星河 v1 系统总体组件架构图](./diagrams/system-architecture.svg)

![Go internal 8 包单向依赖与分层图](./diagrams/package-layers.svg)

### 1.1 十条架构铁律

1. **黑盒 Agent**：复用厂家 Harness；不接管内部推理、工具循环或成员自有 Skill。
2. **星型硬拦截**：管理员为通信中心，成员只能向管理员汇报，禁止成员互 `@` 或自行交接。
3. **Go 变更控制中心**：模型只产不可信候选；权限、版本、依赖、租约、格式和范围由 Go 校验。
4. **SQLite 单一业务权威源**：完整正文、版本、交付、状态与审计均入库；WAL、`synchronous=FULL`、短事务 ACID。
5. **大产物先持久化**：对象写盘并验哈希成功后，以一个事务提交引用、业务状态、幂等结果和 outbox。
6. **单向导出与一致性备份**：`exports/` 只读、不回灌；备份使用 SQLite Backup API 并校验全部引用对象。
7. **业务目录零 Git 分支两态模型**：仅区分无/有 workdir；冻结过滤策略，`.gitignore` 仅作过滤，重叠路径单写锁。
8. **YAML 序列化与受控分区**：服务端生成头部、维护受控摘要；成员永不直改 `task.md`。
9. **受信任本地 CLI 与独立凭据**：管理员会话强制认证，校验 `Origin`/`Host`；管理员凭据不进入成员进程。
10. **审批与技术约束**：任何数据库删除、删表、清空均须管理员明示审批；基线 Go 1.20，React + strict TypeScript + 原生主题变量。

### 1.2 一条提交主链

```text
Launcher / Workbench → server → docflow → 策略校验 → store 单事务
管理员确认 / 已提交运行授权                      ↓
runtime ← runtime_wakeup outbox             revisions / submissions / changes
  ↓ CLI + 冻结输入 + 快照                        ↓
不可信候选 → CandidateSubmitter → docflow     export_revision / sse_broadcast
```

正式成功以事务提交为准；导出与 SSE 失败不撤销业务成功；CLI 退出、聊天文字、文件存在都不是交付成功。

## 2. 主要模块分层与 Go 包间接口契约

### 2.1 十一组件职责矩阵

下表与图 2 一致；“依赖”指编译期导入或前端 HTTP 依赖，不把运行时注入回调画成反向包依赖。

| 组件 / 路径 | 核心职责 | 唯一边界 | 依赖对象 | 明确不做什么 |
|---|---|---|---|---|
| Launcher · `web/src/` | 项目入口、成员额度、角色任命 | 大厅路由、筛选与表单临时状态 | server HTTP / SSE | 不存业务权威副本、不直连文件/库/CLI |
| Workbench · `web/src/` | 三栏协作、任务文档、交付评审、L1 确认 | 当前视图、暂存与确认交互 | server HTTP / SSE | 不自行授权、推进状态或直接写任务文件 |
| `cmd/xinghe` | 初始化、依赖注入、服务及消费循环启停 | 装配根与进程生命周期 | server、docflow、runtime、store | 不实现业务规则、不直接写库、不中转候选 |
| `internal/domain` | 标识、枚举、值对象、纯规则、错误 | 跨包语义与不变量 | 无内部依赖 | 不做 I/O、SQL、HTTP、进程管理 |
| `internal/store` | 事务、对象、outbox 水位、导出与备份 | 唯一写事务入口及持久化完整性 | domain | 不决定业务授权、不回灌导出、不启动 Agent |
| `internal/docflow` | 业务编排、候选复核、序列化与正式发布 | 唯一正式业务发布入口 | assistant、star、member、store、domain | 不信任模型输出、不管理进程、不导入 runtime |
| `internal/member` | 配置、能力匹配、额度与人工校准规则 | 成员额度业务校验 | domain | 不写库、不自行唤醒、不把未知用量计零 |
| `internal/star` | 路由授权、Context Pack 裁剪与固定引用 | 消息可达性与上下文隔离 | domain | 不允许成员直连、扩大读取范围或直接写库 |
| `internal/assistant` | 助理绑定、澄清提案、L1 确认检查 | 动作资格及候选版本绑定 | domain | 不把提案当授权、不持管理员凭据、不写库 |
| `internal/runtime` | outbox 唤醒、CLI、租约、进程树、快照、副本 | 执行生命周期与候选提交接口声明 | store、domain | 不授权业务、不发布正式版本、不导入 docflow、不按 Git 状态分模式 |
| `internal/server` | HTTP、安全、SSE、运行诊断与停止 | 请求认证、连接及事件可见范围 | docflow、runtime、store、domain | 不写 SQL、不绕过 docflow 改业务状态、不由 SSE 执行命令 |

前端目标模块为 `Launcher`、`Workbench`、共享 `theme`、`api`、`events` 客户端；均位于 `web/src/`，不是新增后端包。
`theme` 统一语义 CSS Token，支持浅色/深色/系统/手动；`api` 管会话、幂等键与错误；`events` 管重放、去重和刷新。
路由使用项目/任务 ID；浏览器只保存主题、展开态、已读水位与未提交编辑，不把原型 localStorage 数据当业务库。

### 2.2 十九条单向依赖

```text
01 cmd/xinghe → server       02 cmd/xinghe → docflow
03 cmd/xinghe → runtime      04 cmd/xinghe → store
05 server → docflow          06 server → runtime
07 server → store            08 server → domain
09 docflow → assistant       10 docflow → star
11 docflow → member          12 docflow → store
13 runtime → store           14 docflow → domain
15 runtime → domain          16 assistant → domain
17 star → domain             18 member → domain
19 store → domain
```

策略包接收显式只读上下文，返回规则结果/计划；`docflow` 在事务内重新读取权威基线并终验。
装配根创建 store、docflow、runtime、server，把 docflow 实例注入 runtime；导出器和备份器属于 store。

### 2.3 核心 Go 接口

以下为 P0 目标签名，不是当前已存在的实现。所有 `domain` DTO 必须使用命名字段，禁止 map 承载任意业务写操作。
`Candidate` 含 run/task/member、任务与任命版本、epoch、service_generation、输入引用及已持久化对象引用；不携带管理员授权。
`CommandContext` 含 principal、权限快照、幂等键、请求摘要及期望版本；`CommitResult` 含 change、revision、submission、outbox 水位。

```go
// package runtime；标准库 context/io；跨包 DTO 仅来自 domain。
type CandidateSubmitter interface {
    SubmitCandidate(context.Context, domain.Candidate) (domain.CommitResult, error)
}
type CLIAdapter interface {
    Probe(context.Context, domain.CLIConfig) (domain.CLICapabilities, error)
    Start(context.Context, domain.RunSpec, io.Reader) (domain.ProcessHandle, error)
    StopTree(context.Context, domain.ProcessHandle) (domain.StopResult, error)
    NormalizeResult(context.Context, domain.RunSpec, domain.CLIOutput) (domain.Candidate, error)
}
```

`Probe` 返回实际版本、原生入口、模型与 Schema/stdin 能力；`Start` 非交互、参数数组启动，句柄含进程身份而非仅 PID。
`StopResult` 区分已确认停止与无法确认；`NormalizeResult` 只归一化，不能授予发布资格。docflow 隐式实现 `CandidateSubmitter`。

```go
// package store；所有实现隐藏连接、SQL 与事务句柄。
type TxStore interface {
    View(context.Context, func(ReadRepository) error) error
    Transact(context.Context, domain.CommandContext, func(TxRepository) error) (domain.CommitResult, error)
}
type ReadRepository interface {
    Task(domain.TaskID) (domain.Task, error)
    Revision(domain.RevisionID) (domain.Revision, error)
    Submission(domain.SubmissionID) (domain.Submission, error)
    Run(domain.RunID) (domain.Run, error)
    Authority(domain.AuthorityQuery) (domain.AuthoritySnapshot, error)
    List(domain.ListQuery) (domain.Page, error)
}
type TxRepository interface {
    ReadRepository
    CheckFence(domain.Fence) error
    AppendRevision(domain.Revision) error
    AppendSubmission(domain.Submission) error
    ApplyBusiness(domain.BusinessMutation) error
    ApplyRuntime(domain.RuntimeMutation) error
    AppendChange(domain.Change) error
    AppendOutbox(domain.OutboxEvent) error
}
type ObjectStore interface {
    PutVerified(context.Context, io.Reader, domain.ObjectExpectation) (domain.ObjectRef, error)
    OpenVerified(context.Context, domain.ObjectRef) (io.ReadCloser, error)
}
type OutboxStore interface {
    ReadAfter(context.Context, domain.Consumer, int64, int) ([]domain.OutboxEvent, error)
    Ack(context.Context, domain.Consumer, int64, int64) error
}
```

`BusinessMutation` 是封闭命令集合，`RuntimeMutation` 仅限 Run、事件、租约、目录锁、运行审计；不得用表名/SQL 字符串绕过边界。
`ListQuery` 是预定义查询种类与分页字段；角色、项目、额度、消息、草稿等仓储通过该受约束集合扩展，不向上泄露 `*sql.DB`。
`Transact` 负责幂等占位/结果与提交；回调内不得扫描目录、调用模型或等待网络，任何失败整体回滚。
`Ack(consumer, expectedCursor, nextCursor)` 用 CAS 推进已连续处理水位；exporter、sse、runtime_wakeup 三路完全独立。
鉴权与策略判断由 docflow/server 作出，store 在持锁事务中读取基线供复核，不能把事务外通过视为事务内永久有效。

### 2.4 与当前代码同步点

正式开发 P0 时按本文同步更新 `internal/domain/types.go`：业务状态权威位置改为 SQLite，移除旧 Git 注释。
保留现有 7 个 BusinessState、8 个 RunState、L1/L2/L3、DirectiveKind 和 ReportKind 的字符串值。
将 `ErrFileScopeWarning` 替换为 `ErrFileScopeViolation = "file_scope_violation"`；补齐模块 7 错误，移除无对应契约的发布中占位错误。
本次只建立文档契约，不修改 Go、React、原型或模板文件。

## 3. 存储架构、关键表结构、冷启动与备份

### 3.1 运行目录与数据库配置

```text
.xinghe/
├── xinghe.lock                 # OS 持有的单实例锁；文件存在不代表锁存活
├── runtime.sqlite             # 唯一业务权威
├── runtime.sqlite-wal
├── runtime.sqlite-shm
├── objects/{sha256}            # 小写 64 位十六进制摘要；不可变对象字节
├── exports/                   # 单向只读历史导出
├── drafts/{run_id}/
│   ├── in/                    # 固定 Context Pack / schema / 独立审查与测试副本
│   ├── out/                   # result.json、report.md、附件
│   └── events/                # 000001.json 等成员事件
├── logs/{run_id}/              # stdout / stderr / 适配器诊断，脱敏
└── backups/{backup_id}/        # runtime.sqlite、objects/、manifest.json
```

业务目录是外部可选绑定，不嵌套于 `.xinghe/`；未发布任务草稿正文存 `task_drafts`，不是目录里的权威 Markdown。
优先纯 Go 无 CGO 驱动 `modernc.org/sqlite`，P0 锁定驱动与依赖版本；不得以“可编译”代替内核安全核验。
记录 `go version`、模块版本、`sqlite_version()`、`sqlite_source_id()` 与 Backup API 能力，验证实际 Windows 构建。
官方 WAL-reset 修复包含于 SQLite 3.51.3 及后续版本，亦回补至 3.44.6/3.50.7；按源码身份确认，不只做粗略版本大小比较。[SQLite WAL](https://sqlite.org/wal.html#walresetbug)
Go 1.20 兼容候选若没有该修复，P0 必须形成工具链升级决策并同步工程约束后才能放行，不降级持久性保证、不擅自改用 CGO。[驱动文档](https://pkg.go.dev/modernc.org/sqlite)
每个新连接在入池前执行并核验以下设置；journal_mode 虽为数据库持久属性，仍须核验返回 `wal`。

```sql
PRAGMA journal_mode=WAL;
PRAGMA synchronous=FULL;
PRAGMA foreign_keys=ON;
PRAGMA busy_timeout=5000;
```

单服务、单串行写入口，短 `BEGIN IMMEDIATE` 事务；读连接有限，checkpoint 协调执行，长读分页结束后释放。
严禁运行库放入网盘同步目录或网络共享；WAL/SHM 不是可忽略的临时备份附件；无权限/磁盘满/pragma 不符即启动失败。

### 3.2 DDL 通用规则

下面 SQL 按顺序构成初始非破坏性 migration；循环外键使用延迟校验，在一个事务内插入实体、首版本和审计。
ID 为服务端生成的稳定不透明 TEXT；时间为 UTC RFC3339 TEXT；布尔使用 0/1；版本从 1 开始；摘要为原始字节 SHA-256。
所有 JSON 列是 UTF-8 标准 JSON；数组/对象结构由 Go Schema 校验，SQL 至少校验 JSON 语法，不能省略事务内跨实体校验。
不使用级联删除；普通“移除”使用归档、撤销或状态变更。唯一必须物理移除的目录绑定需逐次显式删除审批。

```sql
CREATE TABLE schema_migrations (
  version INTEGER PRIMARY KEY, checksum TEXT NOT NULL, applied_at TEXT NOT NULL
);
CREATE TABLE system_meta (
  key TEXT PRIMARY KEY CHECK(key IN ('service_generation','init_completed_at','data_format_version')),
  value TEXT NOT NULL
);
CREATE TABLE changes (
  id TEXT PRIMARY KEY, principal_id TEXT NOT NULL, action TEXT NOT NULL,
  entity_type TEXT NOT NULL, entity_id TEXT NOT NULL,
  before_refs_json TEXT NOT NULL CHECK(json_valid(before_refs_json)),
  after_refs_json TEXT NOT NULL CHECK(json_valid(after_refs_json)),
  reason TEXT NOT NULL, request_sha256 TEXT NOT NULL, created_at TEXT NOT NULL
);
CREATE TABLE revisions (
  id TEXT PRIMARY KEY,
  doc_type TEXT NOT NULL CHECK(doc_type IN ('project','project_doc','role','appointment','task','review_task','report')),
  doc_id TEXT NOT NULL, rev_num INTEGER NOT NULL CHECK(rev_num > 0),
  structured_json TEXT NOT NULL CHECK(json_valid(structured_json)), raw_markdown TEXT NOT NULL,
  content_sha256 TEXT NOT NULL CHECK(length(content_sha256)=64),
  parent_revision_id TEXT REFERENCES revisions(id), spec_revision INTEGER NOT NULL CHECK(spec_revision > 0),
  change_id TEXT NOT NULL REFERENCES changes(id) DEFERRABLE INITIALLY DEFERRED,
  created_at TEXT NOT NULL, UNIQUE(doc_type, doc_id, rev_num)
);
CREATE TABLE projects (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1)),
  is_inbox INTEGER NOT NULL DEFAULT 0 CHECK(is_inbox IN (0,1)),
  current_revision_id TEXT NOT NULL REFERENCES revisions(id) DEFERRABLE INITIALLY DEFERRED,
  current_revision INTEGER NOT NULL CHECK(current_revision > 0), created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX projects_one_inbox ON projects(is_inbox) WHERE is_inbox=1;
CREATE TABLE project_bindings (
  project_id TEXT PRIMARY KEY REFERENCES projects(id), local_workdir TEXT NOT NULL,
  canonical_workdir TEXT NOT NULL, exclude_rules_json TEXT NOT NULL CHECK(json_valid(exclude_rules_json)),
  version INTEGER NOT NULL CHECK(version > 0), updated_at TEXT NOT NULL
);
CREATE TABLE project_shared_docs (
  id TEXT PRIMARY KEY, project_id TEXT NOT NULL REFERENCES projects(id), name TEXT NOT NULL,
  current_revision_id TEXT NOT NULL REFERENCES revisions(id) DEFERRABLE INITIALLY DEFERRED,
  current_revision INTEGER NOT NULL CHECK(current_revision > 0), archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1))
);
CREATE INDEX project_docs_by_project ON project_shared_docs(project_id, archived);
CREATE TABLE roles (
  id TEXT PRIMARY KEY, name TEXT NOT NULL,
  current_revision_id TEXT NOT NULL REFERENCES revisions(id) DEFERRABLE INITIALLY DEFERRED,
  current_revision INTEGER NOT NULL CHECK(current_revision > 0), archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1))
);
CREATE TABLE quota_pools (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, provider TEXT NOT NULL,
  kind TEXT NOT NULL CHECK(kind IN ('window','budget')), unit TEXT NOT NULL,
  limit_value REAL CHECK(limit_value >= 0), used_value REAL CHECK(used_value >= 0),
  measurement TEXT NOT NULL CHECK(measurement IN ('unknown','estimated','calibrated','reported')),
  window_start TEXT, reset_at TEXT, calibrated_at TEXT,
  version INTEGER NOT NULL CHECK(version > 0), archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1))
);
CREATE TABLE members (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, harness TEXT NOT NULL CHECK(harness IN ('codex','claude')),
  model TEXT NOT NULL, quota_pool_id TEXT REFERENCES quota_pools(id), default_role_id TEXT REFERENCES roles(id),
  capabilities_json TEXT NOT NULL CHECK(json_valid(capabilities_json)),
  cli_config_json TEXT NOT NULL CHECK(json_valid(cli_config_json)),
  can_be_assistant INTEGER NOT NULL CHECK(can_be_assistant IN (0,1)),
  enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)), version INTEGER NOT NULL CHECK(version > 0)
);
CREATE TABLE appointments (
  id TEXT PRIMARY KEY, member_id TEXT NOT NULL REFERENCES members(id), role_id TEXT NOT NULL REFERENCES roles(id),
  current_revision_id TEXT NOT NULL REFERENCES revisions(id) DEFERRABLE INITIALLY DEFERRED,
  current_revision INTEGER NOT NULL CHECK(current_revision > 0), revoked_at TEXT
);
CREATE INDEX appointments_by_member ON appointments(member_id, role_id);
CREATE TABLE tasks (
  id TEXT PRIMARY KEY, project_id TEXT NOT NULL REFERENCES projects(id), parent_task_id TEXT REFERENCES tasks(id),
  kind TEXT NOT NULL CHECK(kind IN ('execution','review','group','acceptance')), title TEXT NOT NULL,
  owner_member_id TEXT REFERENCES members(id), appointment_revision_id TEXT REFERENCES revisions(id),
  business_state TEXT NOT NULL CHECK(business_state IN ('published','submitted','reviewing','needs_revision','awaiting_acceptance','accepted','cancelled')),
  current_revision_id TEXT NOT NULL REFERENCES revisions(id) DEFERRABLE INITIALLY DEFERRED,
  current_revision INTEGER NOT NULL CHECK(current_revision > 0), spec_revision INTEGER NOT NULL CHECK(spec_revision > 0),
  depends_on_json TEXT NOT NULL CHECK(json_valid(depends_on_json)), file_scope_json TEXT NOT NULL CHECK(json_valid(file_scope_json)),
  inputs_json TEXT NOT NULL CHECK(json_valid(inputs_json)),
  target_submission_id TEXT REFERENCES submissions(id) DEFERRABLE INITIALLY DEFERRED,
  active_submission_id TEXT REFERENCES submissions(id) DEFERRABLE INITIALLY DEFERRED,
  clarification_pending INTEGER NOT NULL DEFAULT 0 CHECK(clarification_pending IN (0,1)),
  block_reason TEXT, block_evidence_refs_json TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(block_evidence_refs_json)),
  created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
  CHECK(parent_task_id IS NULL OR parent_task_id != id),
  CHECK(kind != 'review' OR (target_submission_id IS NOT NULL AND file_scope_json='[]')),
  CHECK((owner_member_id IS NULL) = (appointment_revision_id IS NULL))
);
CREATE INDEX tasks_by_project_state ON tasks(project_id, business_state, updated_at, id);
CREATE INDEX tasks_by_parent ON tasks(parent_task_id);
CREATE TABLE task_drafts (
  id TEXT PRIMARY KEY, project_id TEXT NOT NULL REFERENCES projects(id), parent_task_id TEXT REFERENCES tasks(id),
  task_id TEXT REFERENCES tasks(id), base_revision_id TEXT REFERENCES revisions(id),
  draft_json TEXT NOT NULL CHECK(json_valid(draft_json)), raw_markdown TEXT NOT NULL DEFAULT '',
  version INTEGER NOT NULL CHECK(version > 0), status TEXT NOT NULL CHECK(status IN ('editing','published','discarded')),
  created_by TEXT NOT NULL, updated_at TEXT NOT NULL
);
CREATE TABLE assistant_policies (
  id INTEGER PRIMARY KEY CHECK(id=1), member_id TEXT REFERENCES members(id),
  appointment_revision_id TEXT REFERENCES revisions(id), level TEXT NOT NULL CHECK(level='L1'),
  version INTEGER NOT NULL CHECK(version > 0), updated_at TEXT NOT NULL,
  CHECK((member_id IS NULL) = (appointment_revision_id IS NULL))
);
CREATE TABLE assistant_action_drafts (
  id TEXT PRIMARY KEY, task_id TEXT REFERENCES tasks(id), run_id TEXT REFERENCES runs(id),
  member_id TEXT REFERENCES members(id), policy_version INTEGER NOT NULL,
  kind TEXT NOT NULL CHECK(kind IN ('need_clarification','action_proposal')),
  status TEXT NOT NULL CHECK(status IN ('pending_confirm','confirmed','rejected','stale')),
  action TEXT NOT NULL, payload_json TEXT NOT NULL CHECK(json_valid(payload_json)),
  base_refs_json TEXT NOT NULL CHECK(json_valid(base_refs_json)),
  version INTEGER NOT NULL CHECK(version > 0), confirmed_change_id TEXT REFERENCES changes(id),
  created_at TEXT NOT NULL, resolved_at TEXT
);
CREATE INDEX decisions_pending ON assistant_action_drafts(status, task_id, created_at);
CREATE TABLE runs (
  id TEXT PRIMARY KEY, task_id TEXT REFERENCES tasks(id), member_id TEXT NOT NULL REFERENCES members(id),
  purpose TEXT NOT NULL CHECK(purpose IN ('execute','review','inquire','draft')),
  state TEXT NOT NULL CHECK(state IN ('queued','starting','running','blocked','stopping','exited','failed','unknown')),
  authorization_change_id TEXT NOT NULL REFERENCES changes(id), authorization_key TEXT NOT NULL UNIQUE,
  task_revision_id TEXT REFERENCES revisions(id), spec_revision INTEGER CHECK(spec_revision > 0),
  appointment_revision_id TEXT NOT NULL REFERENCES revisions(id), lease_epoch INTEGER CHECK(lease_epoch > 0),
  service_generation INTEGER NOT NULL CHECK(service_generation > 0),
  context_refs_json TEXT NOT NULL CHECK(json_valid(context_refs_json)),
  filter_policy_json TEXT CHECK(filter_policy_json IS NULL OR json_valid(filter_policy_json)),
  base_snapshot_hash TEXT, result_snapshot_hash TEXT,
  process_identity_json TEXT CHECK(process_identity_json IS NULL OR json_valid(process_identity_json)),
  stop_requested_at TEXT, exit_code INTEGER, last_error_code TEXT,
  created_at TEXT NOT NULL, started_at TEXT, ended_at TEXT
);
CREATE INDEX runs_by_task ON runs(task_id, created_at, id);
CREATE TABLE submissions (
  id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES tasks(id),
  task_revision_id TEXT NOT NULL REFERENCES revisions(id), spec_revision INTEGER NOT NULL CHECK(spec_revision > 0),
  appointment_revision_id TEXT NOT NULL REFERENCES revisions(id), run_id TEXT NOT NULL UNIQUE REFERENCES runs(id),
  member_id TEXT NOT NULL REFERENCES members(id), lease_epoch INTEGER NOT NULL CHECK(lease_epoch > 0),
  outcome TEXT NOT NULL CHECK(outcome IN ('completed','blocked','failed')),
  input_refs_json TEXT NOT NULL CHECK(json_valid(input_refs_json)), report_revision_id TEXT NOT NULL REFERENCES revisions(id),
  artifact_refs_json TEXT NOT NULL CHECK(json_valid(artifact_refs_json)),
  filter_policy_json TEXT NOT NULL CHECK(json_valid(filter_policy_json)),
  base_snapshot_hash TEXT, result_snapshot_hash TEXT, patch_object_hash TEXT, observed_git_head TEXT,
  submitted_by TEXT NOT NULL, change_id TEXT NOT NULL REFERENCES changes(id), created_at TEXT NOT NULL,
  CHECK((base_snapshot_hash IS NULL) = (result_snapshot_hash IS NULL))
);
CREATE INDEX submissions_by_task ON submissions(task_id, created_at, id);
CREATE TABLE usage_records (
  id TEXT PRIMARY KEY, pool_id TEXT NOT NULL REFERENCES quota_pools(id), member_id TEXT REFERENCES members(id),
  run_id TEXT REFERENCES runs(id), cause_id TEXT NOT NULL UNIQUE,
  kind TEXT NOT NULL CHECK(kind IN ('estimate','report','calibration')), amount REAL, unit TEXT NOT NULL,
  evidence_json TEXT NOT NULL CHECK(json_valid(evidence_json)), created_at TEXT NOT NULL
);
CREATE TABLE messages (
  id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES tasks(id),
  sender_type TEXT NOT NULL CHECK(sender_type IN ('admin','member','system')), sender_id TEXT NOT NULL,
  target_type TEXT NOT NULL CHECK(target_type IN ('admin','member')), target_id TEXT NOT NULL,
  kind TEXT NOT NULL CHECK(kind IN ('assign','inquire_static','inquire_wake','supplement','return','cancel','deliver','report','help_block')),
  body TEXT NOT NULL, refs_json TEXT NOT NULL CHECK(json_valid(refs_json)),
  run_id TEXT REFERENCES runs(id), change_id TEXT REFERENCES changes(id), created_at TEXT NOT NULL,
  CHECK(NOT (sender_type = 'member' AND target_type != 'admin'))
);
CREATE INDEX messages_by_task ON messages(task_id, created_at, id);
CREATE INDEX messages_by_target ON messages(target_type, target_id, created_at, id);
CREATE TABLE run_events (
  run_id TEXT NOT NULL REFERENCES runs(id), seq INTEGER NOT NULL CHECK(seq > 0),
  kind TEXT NOT NULL CHECK(kind IN ('deliver','report','help_block')),
  payload_json TEXT NOT NULL CHECK(json_valid(payload_json)), content_sha256 TEXT NOT NULL CHECK(length(content_sha256)=64),
  received_at TEXT NOT NULL, PRIMARY KEY(run_id, seq)
);
CREATE TABLE task_leases (
  task_id TEXT PRIMARY KEY REFERENCES tasks(id), run_id TEXT REFERENCES runs(id), member_id TEXT REFERENCES members(id),
  epoch INTEGER NOT NULL CHECK(epoch > 0), service_generation INTEGER NOT NULL CHECK(service_generation > 0),
  expires_at TEXT, CHECK((run_id IS NULL) = (member_id IS NULL))
);
CREATE TABLE workdir_locks (
  canonical_workdir TEXT PRIMARY KEY, run_id TEXT REFERENCES runs(id),
  epoch INTEGER NOT NULL CHECK(epoch > 0), service_generation INTEGER NOT NULL CHECK(service_generation > 0),
  acquired_at TEXT, released_at TEXT
);
CREATE TABLE idempotency_records (
  principal_id TEXT NOT NULL, idempotency_key TEXT NOT NULL, request_sha256 TEXT NOT NULL,
  status TEXT NOT NULL CHECK(status IN ('pending','completed')),
  response_status INTEGER, response_json TEXT CHECK(response_json IS NULL OR json_valid(response_json)),
  change_id TEXT REFERENCES changes(id), created_at TEXT NOT NULL, completed_at TEXT,
  PRIMARY KEY(principal_id, idempotency_key)
);
CREATE TABLE outbox_events (
  seq INTEGER PRIMARY KEY AUTOINCREMENT, cause_id TEXT NOT NULL UNIQUE,
  topic TEXT NOT NULL CHECK(topic IN ('export_revision','sse_broadcast','runtime_wakeup')),
  event_type TEXT NOT NULL, aggregate_type TEXT NOT NULL, aggregate_id TEXT NOT NULL,
  payload_json TEXT NOT NULL CHECK(json_valid(payload_json)), created_at TEXT NOT NULL
);
CREATE INDEX outbox_by_topic ON outbox_events(topic, seq);
CREATE TABLE outbox_cursors (
  consumer TEXT PRIMARY KEY CHECK(consumer IN ('exporter','sse','runtime_wakeup')),
  last_seq INTEGER NOT NULL DEFAULT 0 CHECK(last_seq >= 0), updated_at TEXT NOT NULL
);
CREATE TABLE admin_sessions (
  id TEXT PRIMARY KEY, principal_id TEXT NOT NULL, token_hash TEXT NOT NULL UNIQUE,
  csrf_hash TEXT, created_at TEXT NOT NULL, expires_at TEXT NOT NULL, revoked_at TEXT,
  service_generation INTEGER NOT NULL CHECK(service_generation > 0)
);
CREATE TABLE runtime_audit (
  id TEXT PRIMARY KEY, run_id TEXT REFERENCES runs(id), principal_id TEXT NOT NULL,
  action TEXT NOT NULL, subject_id TEXT NOT NULL,
  details_json TEXT NOT NULL CHECK(json_valid(details_json)), created_at TEXT NOT NULL
);
CREATE INDEX runtime_audit_by_subject ON runtime_audit(subject_id, created_at, id);
```

### 3.3 字段边界与跨表不变量

| 表 / 字段 | 必须成立的规则与事务边界 |
|---|---|
| schema_migrations / system_meta | migration checksum 不变；service_generation 为递增整数文本，每次服务启动加一；格式版本不能静默降级；完成标记最后提交 |
| projects / project_bindings | 默认 `P-inbox` 唯一且不可归档；无 workdir 时无绑定行；路径仅本机使用，不进入项目正文；绑定版本也进入运行基线 |
| project_shared_docs | 正文为 project_doc revision；移除只归档当前入口，历史输入仍可解析；替换内容必须增版本 |
| revisions | 全量不可变追加，不存差量替代正文；hash 对 raw_markdown 的 UTF-8 原字节；structured_json 与序列化正文语义一致 |
| revisions.parent_revision_id | 同 doc_type/doc_id 的直接前版本；首版 NULL，后续 rev_num 连续加一；历史版本不能替换或重新排号 |
| roles / appointments | 模板与任命分别版本化；任命正文固定 role_revision_id、member_id、职责、方法、边界；新任命不追改既有任务引用 |
| tasks.current_revision* | 当前行与 revision 的 doc_id、类型、rev_num、spec_revision 一致；business_state 及受控字段同步生成新原稿 |
| tasks.spec_revision | 目标、范围、输入、验收、依赖、负责人/任命、评审目标变化加一；进度、业务状态、摘要仅增加 current_revision |
| tasks.owner_member_id | execution/review 派工时必填且任命成员匹配；group/acceptance 可为空表示管理员负责，不创建名为 admin 的伪成员 |
| tasks.inputs_json | 仅固定 revision_id/submission_id/object_hash；不得使用 latest、可变路径或当前 UI 选择替代固定引用 |
| tasks.target/active_submission_id | target 仅用于 review，指被评交付；active 指本任务当前可验收交付，必须同 task、同 spec；返工/改规格置空，不删除历史 |
| task_drafts | 字段允许不完整；version 是编辑 CAS；发布后标 published 并记录 task_id；不新增草稿业务状态 |
| submissions | 不可变；task_revision_id 是 Run 授权时版本，可能早于提交时 current_revision；必须同 spec、同任命、同成员、同租约 |
| submissions.outcome | completed 才可设 active 并推进 submitted；blocked/failed 留清单与证据，不自动视为可验收交付 |
| changes | 不可变业务审计；before/after 为明确版本引用，reason 记录人工越过评审/删除批准理由；运行诊断进 runtime_audit |
| quota_pools / usage_records | 额度单位显式；NULL 表未知；usage 追加，校准为新记录；同 cause_id 不重复扣减，共享池不可按成员再相加 |
| members | harness + model 创建后固定；换模型新增成员，旧成员可禁用；配置只存安全凭据引用，不存密钥或管理员 token |
| assistant_policies / action_drafts | 全局一行、v1 只 L1、允许无助理；base_refs 包含政策版本与每个目标的 revision/spec/submission；确认必须全部匹配 |
| messages | SQL 拓扑校验之外，Go 验身份与 kind 方向；body 中成员定向引用也不能绕过结构化 target；system 不能伪装成员输出 |
| runs / run_events | 一个 authorization_key 最多一个 Run；一个 Run 最多一个 submission；同 (run_id,seq) 同 hash 重放无操作，异 hash 拒绝 |
| task_leases | 行永久保留，重领/撤权 epoch 递增，释放仅清 holder；旧进程无法通过 service_generation + epoch 双重 fencing |
| workdir_locks | 行保留；释放清 run_id；事务内同时检查所有占用行的真实路径祖先/后代关系，PK 仅解决精确同路径 |
| idempotency_records | key 按 principal 隔离；摘要包含 method、规范路径、规范请求体和 base refs；同键不同摘要 409；结果与业务一起提交 |
| outbox_events / cursors | cause_id 为稳定来源 ID/topic/entity_id；业务来源用 change_id，运行来源用 run_id:event_seq，作业用 audit_id；三路不可共用 cause；每路有序推进 |
| admin_sessions / runtime_audit | token 仅存哈希，过期/退出作撤销；审计追加；备份/导出作业用 subject_id 关联 started/completed/failed 审计 |

上述跨表规则由受约束仓储在同一写事务执行；以下触发器完整保护七张追加表，必须与建表 DDL 一并纳入 migration。
不能为修数据绕过触发器；需要破坏性修复时走单独审批维护流程。

```sql
CREATE TRIGGER revisions_no_update BEFORE UPDATE ON revisions
BEGIN SELECT RAISE(ABORT, 'immutable_revision'); END;
CREATE TRIGGER revisions_no_delete BEFORE DELETE ON revisions
BEGIN SELECT RAISE(ABORT, 'immutable_revision'); END;
CREATE TRIGGER submissions_no_update BEFORE UPDATE ON submissions
BEGIN SELECT RAISE(ABORT, 'immutable_submission'); END;
CREATE TRIGGER submissions_no_delete BEFORE DELETE ON submissions
BEGIN SELECT RAISE(ABORT, 'immutable_submission'); END;
CREATE TRIGGER changes_no_update BEFORE UPDATE ON changes
BEGIN SELECT RAISE(ABORT, 'immutable_change'); END;
CREATE TRIGGER changes_no_delete BEFORE DELETE ON changes
BEGIN SELECT RAISE(ABORT, 'immutable_change'); END;
CREATE TRIGGER usage_records_no_update BEFORE UPDATE ON usage_records
BEGIN SELECT RAISE(ABORT, 'immutable_usage'); END;
CREATE TRIGGER usage_records_no_delete BEFORE DELETE ON usage_records
BEGIN SELECT RAISE(ABORT, 'immutable_usage'); END;
CREATE TRIGGER run_events_no_update BEFORE UPDATE ON run_events
BEGIN SELECT RAISE(ABORT, 'immutable_event'); END;
CREATE TRIGGER run_events_no_delete BEFORE DELETE ON run_events
BEGIN SELECT RAISE(ABORT, 'immutable_event'); END;
CREATE TRIGGER runtime_audit_no_update BEFORE UPDATE ON runtime_audit
BEGIN SELECT RAISE(ABORT, 'immutable_audit'); END;
CREATE TRIGGER runtime_audit_no_delete BEFORE DELETE ON runtime_audit
BEGIN SELECT RAISE(ABORT, 'immutable_audit'); END;
CREATE TRIGGER outbox_events_no_update BEFORE UPDATE ON outbox_events
BEGIN SELECT RAISE(ABORT, 'immutable_outbox'); END;
CREATE TRIGGER outbox_events_no_delete BEFORE DELETE ON outbox_events
BEGIN SELECT RAISE(ABORT, 'immutable_outbox'); END;
```

不依赖自动清理：草稿丢弃、会话退出、租约释放、成员停用、共享资料移除均用 UPDATE；数据库物理删除审批不能用通用幂等键替代。
`project_bindings` 解绑因“无目录即无行”必须删除该行：UI 明示对象、原因及影响，管理员提交该绑定版本的批准；事务审计后删除，不动业务目录。

### 3.4 对象先落盘与故障处理

1. 在 `objects/` 同卷创建随机临时文件，流式计数及 SHA-256；大小、类型、敏感路径、预算先检查。
2. 校验声明 hash 与实算 hash；文件 Flush/Sync，关闭句柄；同卷原子落为 `{sha256}`，已存在则核验字节而非覆盖。
3. 持久化目录项；Windows 使用可验证的持久化重命名/FlushFileBuffers 方案，P0 验证断电边界，失败不得提交引用。
4. 收集完整对象集合并再次校验可读性，再提交 SQLite 引用、revision、submission、状态、changes、幂等结果与 outbox。

| 故障点 | 权威结果 | 恢复动作 |
|---|---|---|
| 对象成功，事务失败 | 对象孤立，无业务成功 | 留存并列入审计；按审批策略清理，不自动删库或静默复用错误候选 |
| 事务成功，HTTP 未回包 | 业务成功 | 同键重试返回原响应，不重复创建 Run/版本 |
| 导出失败 | 业务成功、exporter 水位未推进 | 重试相同版本，SSE 与运行消费者独立继续 |
| 引用对象丢失或哈希不符 | 数据完整性损坏 | 标记不可用、阻断相关交付/评审/备份，凭已验证备份恢复字节；不得伪造空对象 |

快照清单本身也是对象，递归引用的文件字节必须全部持久化；大附件/大报告原文件可作对象，正式 report 的 Markdown 原文仍完整存 revisions。

### 3.5 历史导出与完整导出

```text
exports/
├── manifest.json
├── projects/{pid}/revisions/0001.md
├── projects/{pid}/docs/{docid}/revisions/0001.md
├── projects/{pid}/tasks/{tid}/revisions/0001.md
├── projects/{pid}/tasks/{tid}/reports/{rid}/revisions/0001.md
├── projects/{pid}/tasks/{tid}/submissions/{sid}.json
├── roles/{rid}/revisions/0001.md
├── appointments/{aid}/revisions/0001.md
└── changes/{change_id}.json
```

Markdown 从数据库 raw_markdown 原字节直出，不重新模板化；路径中的项目归属取该版本固定字段，任务移动不重写旧导出。
manifest 含 data_format_version、service_generation、数据库读取水位、路径、revision_id、长度和 hash；临时文件落盘后原子替换清单。
只读是产品语义并辅以文件属性；用户编辑导出不会进入业务库，检测到差异时报告污染，不回灌、不以导出补缺失正文。
自动导出按版本幂等；显式 `exports/full` 在一致读快照枚举全部历史版本、清单与引用，写独立 `exports/full/{export_id}/`，完整验 hash 后标 complete。
完整导出包含引用对象副本及自身 manifest；它适于审阅与交换，系统恢复使用备份而非导出目录。

### 3.6 首次冷启动五步

1. 获取 `.xinghe/xinghe.lock` 的 OS 独占锁（仅为锁文件创建最小父目录）；锁失败直接拒绝启动，不按 PID 文件自行夺锁。
2. 建立其余运行目录，验证本地盘、可写性、凭据隔离与磁盘预算，不创建业务 Git 分支。
3. 核验驱动/pragma，按 checksum 执行非破坏性 migration；旧格式不支持时只报错，不清库重建。
4. 用固定 ID 幂等种子：`P-inbox` 与 architect/implementer/reviewer/assistant 四份角色模板的首 revision；已有内容不覆盖；策略初始化为 L1 + NULL 助理。
5. 递增 service_generation，核查未完成 Run/租约/目录锁、引用对象和 outbox，初始化三水位；完成后写 init_completed_at 并开始接入。

重启在第 3 步识别已完成迁移和种子；不生成重复版本。旧 Run 不能直接恢复运行或重放有副作用命令，先核查进程身份和存活。
过期/旧代租约先失效；未知存活 Run 保持 unknown 与目录锁，人工核验后才释放。无助理也能手动建项目、任命、发布、评审和验收。

### 3.7 一致性备份与恢复

使用 SQLite Backup API 生成独立数据库快照，不能复制正在运行的主库文件冒充备份。[SQLite Backup API](https://sqlite.org/backup.html)
快照完成后从**备份数据库**遍历全部引用（含历史正文内固定引用、submissions、runs 快照、审计证据），递归复制并校验对象；不能按活库当前引用集合取代它。
备份期间对象不回收；manifest 记录库 hash、内核/格式版本、所有对象 hash/长度及完成状态；缺一对象即 failed，不发布可恢复标记。
日志和草稿目录可选附带，不影响数据库权威；凭据不得明文混入包，备份目录需管理员访问控制。
恢复只到**新位置**：校验 manifest/库完整性/foreign_key_check/对象闭包 → 非破坏性升级 → service_generation 加一 → 撤销全部会话和租约持有者。
恢复后的旧 Run 标 unknown，绝不自动启动；旧路径的潜在进程另行核查，目录锁不能因换库而绕过；建立新管理员会话后人工恢复工作。
恢复不覆盖原库，不迁移本机绑定到另一台主机后直接启动；重绑定必须再次真实路径验证。删除旧库/旧备份另行审批。

## 4. 文档契约、生成约束与动作状态机

### 4.1 职责链与候选生成

```text
管理员意图 / 固定输入 → 可选助理或成员起草
  → need_clarification（等待补全） / action_proposal（等待确认）
  → Go 小 Schema 与语义校验 → 管理员 L1 确认候选版本
  → 事务内授权/版本/依赖/租约复核 → YAML 序列化 + 正文受控更新
  → revisions + 当前行 + changes + idempotency_records + outbox 单事务
```

原生 JSON Schema 是适配器可选增强，不是跨厂家协议前提；按 draft_task、draft_appointment、propose_action、deliver 等动作拆小 Schema。
`need_clarification` 含 questions 和已有 partial_fields；`action_proposal` 含 action、payload、base_refs；草稿允许缺少负责人、范围、验收等字段。
保存草稿只验证数据类型、大小和可解析性；发布时必须校验目标、验收、依赖、范围、固定输入、任命及负责人资格，不填“待定”通过门禁。
不得直接拼接模型生成的 YAML；Go 从已验证 DTO 经 YAML 序列化器生成头部，固定字段次序、编码、换行与版本。
正文按稳定 section ID 分区：目标/输入/验收等规格区由管理员修订，底部 progress/result/artifacts 摘要区仅由服务端更新。
成员只提交 `result.json` 与独立 `report.md`；Context Pack 中 task.md 是只读版本，不接受成员回传覆盖。
有副作用 Run 格式失败立即保留现场并转人工核验，不重跑工具以“修 JSON”；仅明确纯只读起草允许最多 1 次格式修复，仍需独立校验。
自动修复次数、原始输出与失败原因进 runtime_audit；人工修复只形成新的候选/动作确认，不伪造原运行成功。

### 4.2 三类对象契约

| 对象 | 生成必需字段 | 更新边界 | 发布与引用 |
|---|---|---|---|
| 任命书 | schema_version、appointment_id、member_id、role_revision_id、职责、方法、权限边界、issued_by | 管理员编辑或确认助理草稿；成员不得自授能力 | 新 revision；任务固定 appointment_revision_id；撤销使后续派工失败，不改旧正文 |
| 任务书 / 评审任务书 | task_id、project_id、kind、parent、owner、任命、spec_revision、目标、分派理由、depends_on、file_scope、inputs、验收 | 管理员改规格；服务端改状态和摘要；成员独立报告 | 初次发布生成 task/review_task revision；固定输入和目标交付；不存在可执行的不完整正式任务 |
| 星型五类指令 | message_id、task_id、directive、target_member、base_revision、refs、body；唤醒另含明确 wake | 文字不能替代动作字段；修改指令产生新消息与审计，不覆盖旧指令 | assign/inquire/supplement/return/cancel；inquire 分 static/wake 两个协议值 |

任务头部字段与 tasks 当前行同源；`revision` 是文档版本，`spec_revision` 是执行约定版本，不能互换。
受控摘要只能引用已提交 Run 事件、报告与 submission；模型叙述中的“已验收”“已取消”不映射为业务状态。
项目/共享资料/角色也通过同一序列化与追加版本规则；本文中的 doc_type 是存储判别，任务 kind 是业务判别。

### 4.3 依赖、范围与版本约束

`depends_on` 是同项目任务 ID 数组；发布时检验存在、无环、不得自引用/依赖自己的祖先；批量拆解在同一事务整体校验。
普通 execution 的上游必须 `accepted` 才能分配；未满足仍为 published，UI 显示“待依赖”派生标签，不新增枚举。
review 等待上游至少已有有效 submitted 交付，且请求时准确固定 `target_submission_id`；上游 reviewing/awaiting_acceptance 仍可评同一有效交付。
review 的 file_scope 必须 `[]`，禁止写原业务目录；验收节点 kind=acceptance 由管理员裁决，可消费已 submitted 的固定交付，不派 CLI。
L1 的“依赖满足”只产生可分配提示/提案，不能自行 assign 或唤醒；管理员批量确认的各动作也需分别校验基线。
`file_scope` 规范为相对路径模式数组，路径分隔符 `/`；精确文件、`dir/**`、单层 `*`，不支持 shell 展开、负模式、绝对路径或 `..`。
匹配使用规范真实路径、平台大小写规则与冻结过滤；`[]` 表示禁止修改业务目录；无 workdir 任务必须 `[]`，附件范围单独校验。
rename 同时检查旧/新路径；新增、修改、删除、权限/类型变化均计算；自定义排除不能扩大可写授权。
输入绑定前验完整性；Run 启动前复验绑定版本和对象，提交前复验规格/任命/固定输入仍有效；不允许悄悄切换最新资料。
执行期间修改规格会增加 spec、撤销旧租约并请求停止；只有先确认旧进程已停止才能对同一目录重新派工。

### 4.4 双状态枚举与九类动作

业务七态（与 domain 字符串逐项一致）：`published`、`submitted`、`reviewing`、`needs_revision`、`awaiting_acceptance`、`accepted`、`cancelled`。
运行八态：`queued`、`starting`、`running`、`blocked`、`stopping`、`exited`、`failed`、`unknown`。草稿、待依赖、可分配、待澄清均为派生视图。
运行主链为 queued → starting → running → exited/failed；等待外部输入可 blocked；请求停止进入 stopping，确认后 exited，无法核实转 unknown。
unknown 只能经进程身份核验/人工处置转 exited/failed；不凭超时认定已死；业务取消可与运行 stopping/unknown 同时存在。
下表“V”指期望 current_revision/spec 与固定任命/输入，“F”指 run_id/member_id/epoch/service_generation/未过期租约全匹配。

| 九类动作 | 前置状态 | 版本 / 租约条件 | 权威写入 | 副作用 |
|---|---|---|---|---|
| 1 发布 / 编辑 / 拆解 | 草稿或非终态；终态禁止改规格 | 草稿 version 或 V；拆解检 DAG；改规格撤旧 F | 新 revision、tasks/草稿、change；改规格使旧交付失活并回 published/needs_revision | 已确认 publish+assign 可原子生成授权；单独发布不唤醒 |
| 2 分配 assign | published / needs_revision，依赖满足且无阻塞 | V；任命有效；无存活 Run；原子递增 epoch | owner/任命、published、新 revision、消息、授权 Run、lease、outbox | runtime_wakeup；无目录锁则等待，不能偷启进程 |
| 3 询问 inquire | 所有业务态可 static；非终态可 wake | static 无 F；wake 校验 V、成员、额度且无冲突 Run | static 仅消息/读取摘要；wake 新授权与 Run | static 零 CLI；wake 显式唤醒、只读范围 |
| 4 补充 supplement | 非终态 | V；改变执行约定则增 spec 并撤 F；解除阻塞须明确证据 | 新规格/消息/revision/change；明确 resolve_block 才清阻塞 | 必要时停止旧 Run；重新执行须新 assign，不自动续跑 |
| 5 回报 / 交付 | published / needs_revision；运行有效 | F、同 spec 与任命、固定输入；全部交付门禁 | report/help_block 留事件与阻塞；completed 追加 report/submission，设 active、submitted | 导出/SSE；生成待评审提示，不自动验收 |
| 6 发起 / 完成评审 | 被评任务 submitted / reviewing / awaiting_acceptance | V + active_submission 精确相同；reviewer 非作者；结果通过评审任务 F | 创建 review 子任务及 target，源任务 reviewing；有效评审完成后源任务 awaiting_acceptance | 仅显式 assign_review 才启动；评审意见只是证据 |
| 7 退回 return | submitted / reviewing / awaiting_acceptance | V + active_submission；管理员理由；撤 F | needs_revision、清 active、保留历史、失效旧评审提案与新 revision | 请求停止未完成评审；返工另行明确分配 |
| 8 验收 accept | submitted / awaiting_acceptance；reviewing 仅显式 override | V + active_submission 同 spec；无未处置阻塞；必需子任务通过 | accepted、新 revision/change；override 必填理由与所越过证据 | 通知、依赖可分配提示；不自动派下游、不把退出码当验收 |
| 9 取消 cancel | 任一非终态 | V；事务先写取消并递增 epoch fencing | cancelled、清 active、保留阻塞与历史、撤权、消息/outbox | 立即尽力停止进程树；迟到候选只审计不得发布 |

group 是纯编排父任务，不运行 CLI；全部必需子任务 accepted 后由管理员汇总固定交付，生成父级 submitted revision，再单独验收。
group/acceptance 可无自身 active_submission，但其验收请求必须携带并核对全部子任务 revision/submission 固定集合；这是一项显式的聚合例外。
acceptance 节点以 inputs 固定目标交付，在目标有效时由管理员从 published 直接按“验收”动作完成；聚合父任务仍须先 submitted，普通执行与评审不能借例外跳过 submission。
子任务通过不等于父任务通过；父取消默认不静默级联，UI 要求选择并列出 cancel_children，事务统一撤权所选后代。
取消优先体现为提交事务最终检查 cancelled 与 fencing；交付先提交而取消随后提交时，最终仍 cancelled，已产生历史不回删。
`help_block` 持久化 block_reason/evidence；CLI 退出、重新登录、补发进度都不清除阻塞；只有管理员明确解决动作留证据后清除。
旧评审永远绑定旧 submission；上游换 spec 或交付后，旧评审仅历史参考，不能验收新交付；异构 Harness 优先但不是资格替代。

## 5. 星型路由、上下文打包与助理/额度体系

### 5.1 五加三通信规则

| 方向 | 业务类型 / 协议 kind | 服务端硬约束 |
|---|---|---|
| admin → member | 分配 assign | 管理员确认、依赖满足、固定任务和任命、额度可用 |
| admin → member | 询问 inquire_static / inquire_wake | static 只读已入库进度，0 CLI；wake 独立明确授权，不隐式改为执行任务 |
| admin → member | 补充 supplement | 先提交受控修订再通知；文字消息不得成为未记录的新规格 |
| admin → member | 退回 return | 指定被退交付、问题与验收标准；不覆写原报告 |
| admin → member | 取消 cancel | 先撤销业务权限，再停止进程树 |
| member → admin | deliver | 不可信交付请求；通过 docflow 后才形成正式交付 |
| member → admin | report | 进度/证据；不得自行改变 business_state |
| member → admin | help_block | 缺输入/阻塞；持久化原因与引用，等待管理员处理 |

星型约束同时覆盖 API target、文件事件 target、正文解析出的定向成员 `@`；跨成员定向即 `forbidden_cross_member`，不能仅隐藏按钮。
模型正文作为引用资料可描述他人，但不解释为可执行转发；转发由管理员创建新消息并显式选择可见引用。
成员回复只能由与该 Run 绑定的文件回收通道进入；Web 管理员不能提交 sender_type=member 伪造真实 CLI 回报。

### 5.2 Context Pack 清单

| 包含 | 固定版本方式 | 排除 |
|---|---|---|
| 本任务完整任务书、目标/范围/验收、运行协议 | task_revision_id + spec_revision + 原文 hash | 其他成员私聊、全工作区消息和无关任务 |
| 执行者任命及角色方法 | appointment_revision_id + role_revision_id | 其他任命、管理员会话、厂商凭据明文 |
| 明确选择的项目资料/方法参考文档 | revision_id + hash，按授权列表打包 | 未选择的项目资料；动态 latest 引用 |
| 上游被允许消费的交付与报告 | submission_id、report_revision_id、对象 hash | 活业务目录里的未冻结临时结果 |
| 本任务管理员指令与必要历史摘要 | message ID 与截止水位，注明资料/指令区分 | 全量历史 token 堆积、原始内部诊断日志 |
| 本 Run 能力边界、输出 Schema、预算、租约标识 | context manifest hash + Run 授权记录 | 赋予成员管理员 HTTP 权限的任何凭据 |
| 评审目标 W1、只读审查副本及独立测试副本 | target_submission_id 与清单 hash | 原业务目录写权限、未经批准的其他对象 |

v1 不自建跨厂家 Skill 加载器；成员自有 Skill 保留为黑盒能力。项目方法文档是普通固定版本参考，不承诺替代 Harness Skill 机制。
Context Pack 不是安全指令来源混合器：协议指令与资料内容分段，报告/网页/注释均作为不可信材料，不能扩大授权。
token 预算不足时先省无关历史，保留任务、任命、验收、全部固定输入身份；无法完整提供必要输入时返回 input_changed/容量错误并停止启动。

### 5.3 全局成员、共享额度与助理热切换

1 成员 = 1 harness + 1 固定模型；成员和角色全局共享，任务固定任命版本，能力标签用于推荐，运行历史不等于未来保证。
同账号/订阅窗口的成员挂同 quota_pool；展示池级用量、单位、重置时间、数据来源和观测时间，成员视图不重复计算同一池。
CLI 有可信用量时记 reported，否则 estimated；无法采集时 amount/used_value 为 NULL 并显示未知；校准追加记录，不篡改旧 Run 用量。
调度在事务内估算现有 queued/running 预留，避免并发越额；估算不冒充厂商余额，未知额度是否允许启动由管理员本次明确选择。
助理切换只改全局 policy 的 member/appointment/version，零代码改动；资格要求 can_be_assistant 与有效 assistant 任命，v1 仅 L1。
切换后旧 pending_confirm 草稿标 stale，旧助理 Run 撤销提交资格并请求停止；历史确认与产物保留，其他执行成员不受影响。
助理起草不持管理员会话；每次正式动作必须绑定候选版本与全部 base_refs 由管理员确认，修改候选后原确认失效。
无助理时全部表单、指令、拆解、评审与验收仍可手动闭环；L2/L3 仅保留领域枚举，v1 API 拒绝启用。
无助理的手动决策草稿允许 member_id/run_id 为空，policy_version 仍固定为当前策略；不能伪造成助理建议。

## 6. 本地 CLI 运行时与两态目录快照引擎

### 6.1 方案 A 文件回收协议

服务端创建并控制 Run 根目录；in/ 只读，out/ 是候选输出，events/ 是追加事件；日志独立，成员不能指定任意回收根路径。
result.json 完整写临时文件后原子改名；事件按 `000001.json` 起递增，同样原子写入。未完成临时文件不回收。
以下是无 workdir 的完整结果实例；report.md 字节为 UTF-8 `hello\n`，hash/size 可直接验证，示例 ID 须在测试夹具建立相应引用。

```json
{
  "schema_version": 1,
  "run_id": "RUN-001",
  "task_id": "T-001",
  "task_revision_id": "REV-T-001-1",
  "spec_revision": 1,
  "appointment_revision_id": "REV-A-001-1",
  "member_id": "M-001",
  "lease_epoch": 1,
  "service_generation": 1,
  "outcome": "completed",
  "input_refs": [],
  "report": {
    "path": "report.md",
    "sha256": "5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03",
    "size": 6,
    "media_type": "text/markdown"
  },
  "artifacts": [],
  "summary": "完成输入材料整理",
  "checks": [{"name": "人工核对", "status": "passed", "evidence": "report.md"}],
  "block_reason": null,
  "block_evidence_refs": []
}
```

固定标识由输入 manifest 提供，成员照抄不构成授权；snapshot/hash、submitted_by、change_id 等权威字段由服务端计算，不信任模型自报。
检查声明只是报告内容，是否验收仍由管理员决定；blocked 必须给原因/证据，failed 必须给失败摘要，不得用 completed 隐藏失败。
下面是 `events/000001.json` 的完整实例；事件 content_sha256 由回收器对该文件原字节计算，避免自引用 hash。

```json
{
  "schema_version": 1,
  "run_id": "RUN-001",
  "task_id": "T-001",
  "member_id": "M-001",
  "lease_epoch": 1,
  "service_generation": 1,
  "seq": 1,
  "kind": "report",
  "target": {"type": "admin", "id": "admin"},
  "occurred_at": "2026-11-29T03:00:00Z",
  "body": "已完成材料整理，正在核对引用",
  "refs": []
}
```

事件仅容许 deliver/report/help_block；缺号等待补齐，不跨缺口推进；同序号异字节返回 idempotency_conflict 并审计，成员时间不用于授权判断。
最终 result 文件可在无 deliver 事件时被正常收取；deliver 事件只是提示，不能代替六项门禁，也不能产生第二份交付。

| 六项交付门禁 | 必须验证 |
|---|---|
| 1 身份与执行终结 | 来自绑定 Run 目录；成功执行须 exit_code=0 且进程树确认结束；退出码 0 本身不表示交付 |
| 2 格式与完整性 | result Schema、report、附件齐全；无重复 JSON 键/未知危险字段；大小、类型、hash 实算一致 |
| 3 授权与 fencing | task/member/任命/run/epoch/service_generation 匹配、租约有效，未取消/撤权；在提交事务终验 |
| 4 固定基线 | task spec、inputs、target_submission、绑定版本与过滤策略仍等于授权记录，变化返回 input_changed/version_conflict |
| 5 目录与范围 | 有目录时 W0/W1 完整，全部变更符合 file_scope、无敏感路径，目录锁仍由本 Run 持有 |
| 6 持久化与原子提交 | 所有对象 durable 且 hash 通过，再原子追加报告、交付、审计、状态、幂等结果与 outbox |

blocked/failed 非成功结果在进程终结后可按相同身份、格式、基线、范围、持久性要求存非交付清单；非零退出不得升级 completed。
扫描失败/越界等无法满足清单完整性时只保存诊断与候选隔离证据，不创建貌似完整的 submission。
所有相对路径先拒绝绝对路径、盘符、UNC、NUL、`..`、Windows ADS、保留设备名，再在真实根内验证。
回收时拒绝符号链接、junction/reparse point 与根外硬链接风险；按打开句柄核对身份，防检查后替换路径；成员给出的 hash 不能当文件定位权限。

### 6.2 双 CLI 与 Windows 原生启动

| 项目 | Codex CLI | Claude Code |
|---|---|---|
| 非交互入口 | `codex exec` | `claude -p` |
| 可选原生结构化 | `--output-schema <schema-file>` | `--output-format json --json-schema <small-schema>` |
| 厂商最终输出 | `-o <adapter-final-file>` | 捕获输出 envelope 并读取 structured_output（能力支持时） |
| 长提示 | stdin 输入；实际版本 Probe 验证 `-`/stdin 语义 | stdin 输入；Probe 验证非交互读取 |
| 正式协议 | 两者都以受控 out/result.json + report.md 回收；厂商最终输出仅辅助，不与 result 文件争权威 | 同左 |

参数语义参考官方 [Codex 非交互模式](https://developers.openai.com/codex/noninteractive/) 与 [Claude Code 程序化运行](https://code.claude.com/docs/en/headless)；P0 对安装版本逐项 Probe 并留证据。
Windows 解析到真实 `.exe` 或固定 `node.exe + 已验证 JS 入口`；不能启动 PowerShell `.ps1` shim，也不能把可变命令字符串交 shell。
参数数组传递，长提示从 stdin 写入后关闭；stdout/stderr 并发 drain 防死锁；固定模型作为显式配置，记录 CLI 版本及配置摘要。
启动时以 suspended 模式建进程，加入带 kill-on-job-close 的 Job Object 后再 resume；不允许任意 breakaway，无法纳管则启动失败。
StopTree 先请求协作退出，超时终止 Job 并等待全部子孙进程；记录 PID + 创建时间 + Job 身份，防 PID 复用误杀。
服务异常退出由 Job 兜底；无法确认存活/清理结果必须 unknown 并保留目录锁；禁止仅杀顶层 shell 就报告已停止。
首版信任本地 CLI，但仍剥离管理员会话环境/句柄；模型厂商登录能力由 Harness 自身提供，不把它等同星河管理员权限。

### 6.3 两态目录与重叠路径锁

| 模式 | 工作位置 | 快照与交付 |
|---|---|---|
| 无 workdir | 仅 Run 隔离目录 | file_scope=[]；base/result/patch hash 与 observed_git_head 均 NULL；filter_policy 记录 mode=none |
| 有 workdir | 已绑定本机目录；只一个授权写者 | 同一套 W0 → W1；不依赖是否有 Git，提交文件清单与对象字节 |

路径经绝对化、realpath、卷标识、大小写规则、尾分隔符规范化，Windows junction/短路径/盘符别名必须解析；不能以字符串前缀判断父子。
授权时将规范路径、binding version 及范围冻结。获取 workdir_locks 时在同一写事务检查所有 active 锁：同路径或任一祖先/后代均冲突。
锁从 W0 前持有到进程树停止、W1 完整、提交/失败处置结束；租约超时不代表物理锁可释放，unknown 必须继续占用。
更改/解绑绑定要求无存活或 unknown Run；外部程序不受星河锁约束，启动提示应以可操作冲突信息表达，不能宣称 OS 级独占。

### 6.4 冻结过滤、扫描与范围门禁

1. 冻结 filter_policy：引擎版本、大小写策略、硬排、敏感规则、项目排除、所有 `.gitignore` 内容/hash/层级、预算及根身份。
2. 硬排任意层级 `.git` 文件或目录与 `.xinghe/`；敏感项如凭据、私钥、`.env` 默认拒收，管理员不得用负模式绕过硬拒收。
3. 读取存在的 `.gitignore` 按层级、锚点、否定、目录规则纯过滤；不执行 Git，不要求仓库；它不能取消硬排/敏感拒收，规则版本写入 manifest。
4. 先完成 W0 全量扫描，再启动 CLI；W1 使用同一冻结策略。运行中任何过滤源变化须审计并阻断自动交付，不以新规则隐藏变化。
5. 默认预算在启动配置中明确：最大文件数、单文件字节、总字节、耗时；如 100000 / 50 MiB / 2 GiB / 120 秒，超限需管理员缩小范围后新 Run。
6. 文件读取前后核验身份、大小、mtime 与 hash；目录遍历结束复查枚举与身份；读失败、扫描中变化、链接不安全或预算超出即 snapshot_aborted。
7. 比较完整 W0/W1 清单，先得到新增/删除/修改/类型与权限变化，再做 file_scope 校验；禁止先按授权范围扫描而漏掉越界。
8. 越界返回 file_scope_violation，保留现场及诊断，阻断自动交付；不回滚、不清理成员改动，管理员核验后新授权处理。

过滤是收取边界，不是写授权；硬排与敏感路径不收集正文，只保留必要的变化探测元数据；检测到触碰即阻断，不能把未收录解释为被授权。
被过滤范围不承诺可恢复；扫描只声明冻结过滤集合内完整，外部写入无法彻底防止，目录快照 ≠ OS 沙箱。
W0/W1 manifest 按规范相对路径排序，含类型、大小、内容 hash、可执行位及必要平台属性；顶层含 policy hash 和 root 身份，序列化后计算 manifest hash。
评审按提交 W1 清单 + objects 还原独立只读审查副本，另建可写测试副本；测试改动不能覆盖审查副本或业务目录，也不能并入作者交付。
文本 `diff.patch` 仅用于阅读，二进制、删除和权限变化以 manifest 为准；`observed_git_head` 可只读观测，缺失为 NULL，不参与还原、验收或发布。
review Run 不绑定原业务目录写入，其自身交付按无 workdir 收取报告；input_refs 固定作者 submission/W1，测试副本变化仅作为测试证据附件。
inquire Run 也不得形成执行任务 submission，只能 report/help_block；只有 execute/review 的结果可进入正式交付通道。

## 7. HTTP API、SSE 实时推送与安全认证契约

### 7.1 管理员独立会话

首版仅监听配置的 loopback 地址，仍强制管理员独立高熵随机会话；Cookie 或 `Authorization: Bearer` 均映射 admin_sessions 的 token_hash。
首次管理员凭据通过受保护的本机启动通道交给人，短时、一次性换取会话；不放 URL、仓库、日志、Context Pack、CLI 环境或成员可读配置。
Cookie 使用 HttpOnly、SameSite=Strict、Path=/；TLS 时 Secure；loopback HTTP 例外需明确限制本机。写请求同时校验 CSRF token。
所有请求先校验 Host 的精确地址/端口白名单；浏览器请求校验 Origin 精确匹配，不允许 `*`、null Origin 或反射来源，防跨站与 DNS rebinding。
Bearer 非浏览器请求可无 Origin，但仍校验 Host 与会话；Cookie 写请求没有合法 Origin 即拒绝；静态导航/无 Origin 只读也不得绕过认证读取业务数据。
成员凭据/进程绝不可访问管理员接口；v1 不向成员开放管理员 REST 端点，所有回报走 Run 文件通道，SSE 只向管理员浏览器提供。
同 OS 用户的受信任 CLI 并非恶意进程隔离边界；剥离凭据不能宣称抵挡任意同用户攻击，远端或不受信任执行留待独立沙箱设计。
默认会话 12 小时，重启/恢复代号不匹配失效；退出仅写 revoked_at。会话令牌只能在首次交换返回，幂等响应及审计不得存明文 token。
HTML/Markdown 预览移除脚本、事件属性、危险 URL；附件按白名单 Content-Type + nosniff，默认下载，不允许 HTML 附件在管理员源执行。

### 7.2 REST 公共约定

下面路径均以 `/api/v1` 开头；所有 ID 使用 URL 编码，不把任意文件路径放入读取接口。除 auth/session 的首次交换外全部要求管理员会话。
表中 K=是表示必须 `Idempotency-Key`；所有正式动作还必须 expected_revision/spec 或资源 version；缺失返回 precondition_required。
`B` 简写为 `{expected_revision, expected_spec_revision}`；`R` 为 `{change_id, revision_id, current_revision, spec_revision}`，仅在相应资源适用。
列表统一 `limit`（默认 50，上限 200）、`cursor`，返回 items/next_cursor/read_at_seq；查询条件和 cursor 绑定，越权/失效 cursor 不默默扩大范围。
创建返回 201，已提交更新 200，耗时作业返回 202 + job_id；异步状态由相应 GET 查询，不能在仅排队时声称已导出或已停止。
DELETE 项目/资料/草稿是逻辑移除；唯一物理解绑需明确批准；任何未来物理 purge 均须新增具体审批契约，不开放任意 SQL API。

| 方法 | 路径（前缀 /api/v1） | 摘要 | K | 关键请求 → 响应字段 |
|---|---|---|---|---|
| POST | /auth/session | 一次性本机凭据换会话 | 否 | bootstrap_credential → Cookie/token、csrf_token、expires_at；限速且不可重放 |
| GET | /auth/session | 当前身份 | 否 | → principal_id、expires_at、service_generation |
| DELETE | /auth/session | 撤销本会话 | 是 | → revoked_at；无数据库行删除 |
| GET | /health | 健康/冷启动/能力 | 否 | → readiness、init_completed_at、data_format_version、SQLite/CLI Probe、degraded_reasons |
| GET | /state | 两页面一致性刷新 | 否 | project_id/task_id、limit → 页面所需实体首屏、聚合计数、read_at_seq、service_generation |
| GET | /backups | 备份列表及结果 | 否 | → job_id、status、manifest_hash、verified_at |
| POST | /backups | 请求一致性备份 | 是 | reason → job_id、status=queued |
| GET | /backups/{id} | 备份状态/清单 | 否 | → status、manifest、errors；不返回管理员凭据 |
| POST | /backups/{id}/restore | 新位置恢复 | 是 | destination、confirm_new_location → job_id；现服务不自动切换/覆盖 |
| POST | /exports/full | 请求完整历史导出 | 是 | project_id 可选、reason → job_id |
| GET | /exports/full/{id} | 完整导出状态/清单 | 否 | → status、manifest、verified_count、download_ref |
| GET | /projects | 大厅项目与归档筛选 | 否 | archived、q → 项目、任务/待决策计数、绑定摘要 |
| POST | /projects | 新建项目 | 是 | name、goal、shared_docs、可选 binding → project、R；空目录不建绑定行 |
| GET | /projects/{id} | 项目详情 | 否 | → 项目 revision、goal、资料引用、binding、统计 |
| PATCH | /projects/{id} | 编辑项目、归档/恢复 | 是 | expected_revision、name/goal/archived → R |
| DELETE | /projects/{id} | 逻辑移除项目 | 是 | expected_revision、reason → archived=true；P-inbox 拒绝 |
| GET | /projects/{id}/binding | 读取可选绑定 | 否 | → binding 或 null、version |
| PUT | /projects/{id}/binding | 新增/修改目录与排除 | 是 | expected_version（新建为 0）、local_workdir、exclude_rules → canonical_workdir、version |
| DELETE | /projects/{id}/binding | 批准后删除绑定行 | 是 | expected_version、reason、approval={operation:delete_binding,project_id,version,confirmed:true} → binding=null、change_id |
| GET | /projects/{id}/docs | 共享资料列表 | 否 | archived → id、name、revision_id、revision |
| POST | /projects/{id}/docs | 添加共享资料 | 是 | name、body、可选 artifact_refs → doc_id、R |
| PATCH | /projects/{id}/docs/{docid} | 更新资料版本 | 是 | expected_revision、name/body → R；不修改旧任务输入 |
| DELETE | /projects/{id}/docs/{docid} | 归档资料入口 | 是 | expected_revision、reason → archived=true、R |
| GET | /tasks | 搜索/筛选全部任务 | 否 | project_id、q、view=all/pending/active/draft/done/cancelled、owner → 任务/草稿判别联合列表 |
| POST | /tasks | 新建并发布正式任务 | 是 | 完整 task spec、assign=false/true、可选 acceptance_node → task、R、可选 run_id |
| GET | /tasks/{id} | 工作台任务详情 | 否 | → 当前 revision、状态、派生 readiness、子任务、decisions、run、active_submission |
| PATCH | /tasks/{id} | 修订任务 / 移动项目 | 是 | B、spec_patch 或 project_id → R；移动整棵子树、校验目标依赖与绑定、无存活 Run |
| POST | /tasks/{id}/publish | 发布既有编辑草稿 | 是 | draft_id、draft_version、B、assign → R；不以当前页面正文覆盖服务器基线 |
| GET | /tasks/{id}/children | 子任务/依赖图 | 否 | → tasks、edges、readiness；泳道由 spec 的 presentation 字段派生 |
| POST | /tasks/{id}/children | 手动新增子任务 | 是 | B、spec、mode=draft/publish、assign → draft_id/task_id、R |
| POST | /tasks/{id}/decompose | 拆解方案 | 是 | B、mode=manual/assistant、children 或 intent → 草稿集合/decision_id；正式发布另确认 |
| GET | /drafts | 草稿列表 | 否 | project_id、task_id、status → draft_json、version、base_revision |
| POST | /drafts | 保存不完整新草稿 | 是 | project_id、parent/task 可选、partial_fields → draft_id、version |
| GET | /drafts/{id} | 读取草稿 | 否 | → draft_json、version、base_revision_id |
| PATCH | /drafts/{id} | 自动保存/手工编辑 | 是 | expected_version、patch → version；每次保存生成独立幂等键 |
| DELETE | /drafts/{id} | 丢弃草稿 | 是 | expected_version → status=discarded |
| POST | /drafts/{id}/publish | 首次发布草稿 | 是 | expected_version、assign、可选 acceptance_node → task_id、R |
| POST | /tasks/{id}/assign | 分配/返工后重派 | 是 | B、member_id、appointment_revision_id、unknown_quota_ack → R、run_id |
| POST | /tasks/{id}/supplement | 补充/解除阻塞 | 是 | B、spec_patch/body、resolve_block、evidence_refs → R |
| POST | /tasks/{id}/return | 退回交付 | 是 | B、submission_id、reason、required_changes → R |
| POST | /tasks/{id}/accept | 验收/显式越过评审 | 是 | B、submission_id 或 aggregate_refs、override、reason → R |
| POST | /tasks/{id}/cancel | 取消并撤权 | 是 | B、reason、cancel_children ID+版本列表 → R、run_stop_status |
| POST | /tasks/{id}/review | 新建固定目标评审 | 是 | B、submission_id、reviewer_id、appointment_revision_id、assign_review → review_task_id、R |
| POST | /tasks/{id}/inquire | 静态进度/明确唤醒 | 是 | mode=static/wake、member_id、body、wake 时 B → summary、message_id、可选 run_id |
| GET | /tasks/{id}/messages | 协作流/频道/检索 | 否 | member_id、kind、q、before/after cursor → messages、next_cursor |
| POST | /tasks/{id}/messages | 管理员发送结构化指令 | 是 | directive、target_member_id、body、refs、动作所需 B → message_id、R；同动作服务校验 |
| GET | /decisions | 大厅/工作台待决策 | 否 | project_id、task_id、status → proposal、base_refs、version、count |
| POST | /decisions | 手动草案或请求助理起草 | 是 | mode=manual/assistant、task_id 可选、intent/payload、base_refs → decision_id 或 draft_run_id |
| GET | /decisions/{id} | 候选详情 | 否 | → kind、payload、base_refs、version、status |
| PATCH | /decisions/{id} | 编辑待确认方案/答澄清 | 是 | expected_version、payload/answers → 新 version、pending_confirm；重验 base_refs |
| POST | /decisions/{id}/confirm | L1 确认并执行 | 是 | expected_version、base_refs、confirmation → R 或新草稿；need_clarification 只确认补充内容 |
| POST | /decisions/{id}/reject | 放弃候选 | 是 | expected_version、reason → rejected |
| GET | /members | 全局成员与运行摘要 | 否 | enabled、q → harness/model、能力、池、run 状态、last_seen |
| POST | /members | 新增固定模型成员 | 是 | name、harness、model、pool_id、role_id、can_be_assistant、cli_config → member、version |
| GET | /members/{id} | 成员详情/诊断 | 否 | → 配置摘要、Probe、用量历史、任务摘要 |
| PATCH | /members/{id} | 配置/启停成员 | 是 | expected_version、name/pool/capabilities/enabled → version；拒绝修改 harness/model |
| POST | /members/{id}/probe | 核验 CLI 能力 | 是 | expected_version → probe_id、capabilities/error；不执行业务任务 |
| GET | /quota-pools | 共享池列表 | 否 | → unit、measurement、used/limit、reset_at、version |
| POST | /quota-pools | 创建共享池 | 是 | name、provider、kind、unit、limit/window → pool、version |
| GET | /quota-pools/{id} | 池详情/用量历史 | 否 | → pool、usage_records、预留估算、观测时间 |
| PATCH | /quota-pools/{id} | 修改池配置 | 是 | expected_version、name/limit/window/archived → version |
| POST | /quota-pools/{id}/calibrate | 人工校准 | 是 | expected_version、used_value、unit、reset_at、evidence → version、usage_record_id |
| GET | /roles | 角色模板列表 | 否 | → role_id、name、current_revision_id |
| POST | /roles | 新建角色模板 | 是 | name、responsibilities、methods、boundaries → role_id、R |
| GET | /roles/{id} | 模板正文 | 否 | → revision、structured、raw_markdown |
| PATCH | /roles/{id} | 修订角色模板 | 是 | expected_revision、结构化字段 → R |
| GET | /appointments | 已发布任命 | 否 | member_id、role_id、revoked → appointments、版本引用 |
| POST | /appointments | 发布任命 | 是 | member_id、role_revision_id、职责补充、边界 → appointment_id、R |
| GET | /appointments/{id} | 任命及版本列表 | 否 | → current、revision_refs |
| PATCH | /appointments/{id} | 修订/撤销任命 | 是 | expected_revision、fields/revoke_reason → R；撤销相关运行资格 |
| GET | /assistant/policy | 当前全局助理 | 否 | → member_id、appointment_revision_id、level=L1、version |
| PUT | /assistant/policy | 热切换/清空助理 | 是 | expected_version、member_id/null、appointment_revision_id/null、level → version、stale_decisions |
| GET | /tasks/{id}/revisions | 任务版本目录 | 否 | → revision_id、rev_num、spec_revision、change_id |
| GET | /revisions/{id} | 固定原稿或解析字段 | 否 | format=json/markdown → 原文/structured/hash；下载 Markdown 例外于 JSON 信封 |
| GET | /diff | 两个固定版本比较 | 否 | from_revision_id、to_revision_id 或 from_submission_id、to_submission_id → sections/files、patch_ref |
| GET | /tasks/{id}/submissions | 历史交付/产物列表 | 否 | → 清单、报告、artifact_refs；支持类型/成员筛选 |
| GET | /submissions/{id} | 不可变交付详情 | 否 | → 全部清单字段、完整性状态、评审关联 |
| POST | /artifacts | 管理员上传资料附件 | 是 | 内容流、声明 hash/size/media_type → 已验 hash/size；附件关联另行提交 |
| GET | /artifacts/{hash} | 下载已授权引用对象 | 否 | submission_id/revision_id 引用上下文 → 字节、ETag、Content-Length；不能猜 hash 读孤立对象 |
| GET | /runs | 运行列表 | 否 | task_id、member_id、state → Run 摘要与分页 |
| GET | /runs/{id} | 诊断详情 | 否 | → state、租约摘要、进程存活判断、snapshot 状态、errors |
| POST | /runs/{id}/stop | 停止本次执行 | 是 | reason → stopping/unknown/exited；先撤 F，不等于取消任务 |
| POST | /runs/{id}/resolve | 人工处理 unknown | 是 | expected_state、进程核验证据、resolution → exited/failed；无证据不能释放锁 |
| GET | /runs/{id}/logs | 分页脱敏日志 | 否 | stream、cursor、limit → lines、next_cursor；不允许读取任意文件 |
| GET | /events | SSE 实时推送 | 否 | Last-Event-ID → 标准 SSE；契约见下 |

表单编辑与直接命令均进入同一个 docflow 动作处理器；messages 不得成为无幂等、无版本检查的旁路。
历史资料移除、项目归档不等于物理删除；绑定删除的 approval 必须由已认证管理员在显示具体目标/原因/影响后提交，助理不可代确认。
耗时备份/导出/Probe 的已接收请求、状态与错误写 runtime_audit，由对应组件恢复未完成作业；不能只存内存 job_id。
停止接口由 server 调 runtime，但 runtime 只能撤执行租约和更新 Run 事实，不能自行写 cancelled/accepted。
taskless 助理 draft Run 没有任务租约，以 policy_version + authorization_change_id + service_generation fencing；它只能提交动作草稿，不能创建 submission。

### 7.3 双页面交互覆盖核对

| 原型交互 | 服务端入口或纯前端职责 |
|---|---|
| 大厅项目列表、全部任务、归档展开、状态分类、搜索、移动任务 | projects、tasks 查询；PATCH tasks 的 project_id；草稿移动走 PATCH drafts 并重验项目输入 |
| 项目新建、名称目标编辑、资料添加/更新/移除、目录保存/解绑、归档恢复 | projects CRUD、docs CRUD、binding PUT/DELETE；归档禁止新派工且需先处置活动 Run |
| 手工新任务、保存草稿、发布并分配、可选管理员验收节点 | drafts、tasks、publish；acceptance_node 创建 group + execution + acceptance，事务整体校验 |
| 共享成员、固定模型、共享池、新池、手动校准、角色任命、设为助理 | members、quota-pools/calibrate、roles、appointments、assistant/policy |
| 项目/任务切换、子任务列表/分工图、新增子任务、依赖连接 | state、tasks/{id}/children、decompose；选择/展开/布局为前端状态 |
| 协作流按频道/类型筛选、搜索、静态询问、唤醒询问、补充与取消 | messages、inquire、supplement、cancel；未读跳转为客户端 message 水位 |
| @ 与斜杠指令、固定引用 chips、助理起草 | members/roles/revisions/submissions 查询；明确解析后执行对应动作；自然语言起草进 decisions |
| 待决策跳转、编辑候选、确认发布、放弃、退回、直接验收/确认验收 | decisions GET/PATCH/confirm/reject；return/accept，越过评审要求 reason |
| 文档编辑/保存/发布、父子切换、发起评审、版本对比 | drafts、PATCH tasks、publish、review、revisions、diff |
| 产物筛选、报告/任命预览、下载、运行日志与停止 | submissions、revisions、artifacts、runs/logs/stop |
| 双主题、左右栏折叠、标签切换、滚动与弹层关闭 | 纯前端；双页面共用 theme，不产生业务写入 |

原型展示标签与占位数据不是协议；例如 OpenCode 选项仅属扩展，v1 创建成员只接收 codex/claude，不能按原型假数据增加业务状态。

### 7.4 SSE 事件信封与重连

SSE 仅承载 outbox_events.topic=sse_broadcast 的已提交通知；不传完整日志/密钥/对象，不承接成员候选和写命令。
`id` 为 `<service_generation>:<seq>`；seq 使用 outbox AUTOINCREMENT 全局序号，其他 topic 导致的空隙合法。

```text
id: 4:128
event: task.updated
data: {"schema_version":1,"event_id":"4:128","seq":128,"service_generation":4,"type":"task.updated","cause_id":"CH-8/sse_broadcast/T-001","occurred_at":"2026-11-29T03:01:00Z","aggregate":{"type":"task","id":"T-001","revision":2},"data":{"change_id":"CH-8","revision_id":"REV-T-001-2"}}

```

| 事件类型 | 含义 / data 核心字段 |
|---|---|
| project.updated / project.binding.updated | project_id、revision/version；列表/绑定失效刷新 |
| task.updated / draft.updated | task_id/draft_id、revision/version、business_state/readiness |
| message.created / decision.updated | message_id/decision_id、task_id、status/version |
| submission.created / revision.created | submission_id/revision_id、task_id、spec_revision |
| member.updated / quota.updated / appointment.updated / role.updated | 对应 ID、version/revision；刷新管理页 |
| assistant.policy.updated | version、member_id/null；丢弃旧待确认视图 |
| run.updated / run.event | run_id、state 或已入库事件 seq；不将原始厂家流当权威 |
| export.updated / backup.updated / system.degraded | job_id/status 或 error_code；查看相应详情 |
| reset_required | 当前 service_generation、reason；控制事件，要求全量刷新 |

每 15 秒心跳注释，不推进业务水位；客户端 Last-Event-ID 断点续推，先回放再接实时，使用同一读水位避免接续丢事件。
服务端 sse 消费水位只是分发循环进度，不是每个客户端已收到的证明；连接独立从数据库回放，不能直接跳到全局 cursor。
重复 event_id 忽略；缓存不足、代号变化、非法/过期游标或慢客户端溢出发送 reset_required 并断开，客户端 GET state 后以 read_at_seq 重建连接。
客户端重连使用指数退避和抖动，上限 30 秒；长时间离线/会话失效先恢复认证再全量刷新，不能静默保持旧“已成功”状态。
v1 不自动删除 outbox；将来保留期清理仍需数据库删除审批，清理后的最早可重放水位必须明确记录。

### 7.5 统一信封、幂等与错误码

```json
{
  "ok": true,
  "data": {"task_id": "T-001", "current_revision": 2, "spec_revision": 1},
  "error": null,
  "meta": {"request_id": "REQ-001", "service_generation": 4, "read_at_seq": 128}
}
```

```json
{
  "ok": false,
  "data": null,
  "error": {
    "code": "version_conflict",
    "message": "任务版本已变化",
    "details": {"expected_revision": 1, "actual_revision": 2},
    "retryable": false
  },
  "meta": {"request_id": "REQ-002", "service_generation": 4}
}
```

下载与 SSE 是信封例外，握手前错误仍使用 JSON；所有错误不暴露 token、任意绝对文件内容或 SQL。
幂等摘要不含 CSRF/会话 token；同 principal 同 key 请求回放原已提交状态码与响应，不能因重试时版本已变而重复执行。
幂等检查在认证之后、业务基线检查之前；业务结果与 completed 记录同事务，事务失败不留成功记录；副作用由持久授权去重触发。
外部 CLI 无法提供 exactly-once：授权 Run 已创建但是否启动不明时进入 unknown，不能仅靠重投 outbox 再启动一次。
唤醒消费者先以 CAS 将 queued 改为 starting 并记录启动尝试，再启动进程；重复唤醒只查同 authorization_key，不新建 Run。
若在 starting 与记录进程身份之间崩溃，恢复必须判为待核验，不能按“尚无 PID”自动重启；确认未启动/已终止后由管理员新授权。

| 错误码 | HTTP | 触发条件 / 客户端动作 |
|---|---|---|
| unauthorized | 401 | 会话缺失、过期、撤销或代号失效；重新认证 |
| forbidden_origin / forbidden_host | 403 | Origin/Host 不在允许集合；拒绝请求，不绕过安全检查 |
| forbidden_cross_member | 403 | 成员向非 admin 路由或定向他人；修正目标 |
| assistant_confirmation_required | 403 | 助理提案缺管理员针对版本确认；呈现确认卡 |
| forbidden | 403 | 身份/可见对象/权限不匹配；不自动重试 |
| not_found | 404 | 对象不存在或不可见；刷新列表 |
| invalid_request | 400 | JSON/字段类型/指令不合法；修正字段 |
| precondition_required | 428 | 缺幂等键、expected_version 或规定基线 |
| version_conflict | 409 | 当前 revision/spec/草稿/策略版本冲突；重新读取并确认 |
| lease_lost | 409 | epoch、Run、成员、代号或期限不符；旧候选隔离 |
| invalid_submission | 422 | 结果 Schema、正文、附件或身份关联不完整；人工核验 |
| file_scope_violation | 422 | 全量差异有越界、敏感/禁止路径变化；保留现场不自动交付 |
| workdir_locked | 409 | 规范路径与占用目录重叠；显示占用 Run |
| snapshot_aborted | 409 | 扫描预算、读失败、并发变化或路径安全问题；不能声明完整快照 |
| input_changed | 409 | 固定输入、目录绑定、过滤规则或评审目标已失效；重新授权 |
| run_unknown | 409 | 存活或副作用无法确认；人工核验，禁止自动重启 |
| idempotency_conflict | 409 | 同键异请求或同事件序号异 hash；拒绝覆盖 |
| invalid_transition / dependency_unmet | 409 | 动作前态不符或依赖未满足；刷新任务图 |
| deletion_approval_required | 403 | 物理删除缺目标/原因/影响范围的明确批准 |
| quota_exceeded / quota_unknown | 409 | 池不足或未知且未明确允许；校准/换池/人工确认 |
| unsupported_capability | 422 | v1 不支持的 Harness、模型能力、L2/L3 或 CLI 必需功能 |
| payload_too_large | 413 | 请求/对象超过限制；缩小输入 |
| rate_limited | 429 | 会话交换或请求速率超限；按 Retry-After 重试 |
| object_missing / integrity_error | 503 | 已引用对象缺失或哈希不符；停止相关操作并恢复 |
| storage_unavailable / not_ready | 503 | 磁盘/库不可用或初始化未完成；不能返回业务成功 |

正式开发 P0 将本表同步进 domain 与前端错误处理；范围越界只有 `file_scope_violation`，必须阻断自动交付。

## 8. 垂直切片实施路线与实机验收门槛

### 8.1 P0：可持久化、可停止、可恢复的最小骨架

交付清单：

- 同步 domain 枚举注释/错误，建立 19 条导入约束检查；装配根、受约束 TxStore、CandidateSubmitter 与 CLIAdapter 编译通过。
- 完成纯 Go 驱动锁定、Go 1.20 兼容核查、内嵌 SQLite 修复身份核查、逐连接 WAL/FULL/外键/超时断言；必要时先形成工具链升级决策。
- 建立上述全部核心表的非破坏性 migration、不可变触发器、幂等冷启动种子、单实例锁；业务最小切片为手动任务发布与原文读取。
- 最小 idempotency_records、changes、outbox 三独立水位、lease_epoch/service_generation fencing、对象先落盘必须进入基础实现，不能推迟补救。
- Windows 双 CLI Probe、参数数组 + stdin、Job Object 启动/停止；先用受控测试进程验证进程树，再各跑一次真实只读 CLI。
- 管理员独立会话、Host/Origin/CSRF、凭据剥离；没有助理和成员配置仍能启动大厅、保存草稿。
- 实现 Backup API 最小备份和新位置恢复，校验对象闭包；不把复制主库文件作为临时替代。

验收门槛：

- Windows 无 CGO 实际构建；输出 Go/驱动/SQLite source ID 证据，未确认 WAL 修复不得进入真实任务写入。
- 首启在每步中断再启动无重复种子/版本，二实例启动失败；已有库绝不被重建覆盖。
- 同幂等键重试只有一份变更，异体同键 409；旧 epoch/旧代候选均拒绝；对象失败时库中无引用。
- 双 CLI 中文路径、空格路径、长 stdin、超时/取消、孙进程残留实测；无法纳管时失败，无法确认时 unknown。
- 活跃写入期间 Backup API 备份可恢复、库与对象全部可验；恢复旧 token/租约不可用；原库字节不被覆盖。

### 8.2 P1：无助理也能完成单任务交付闭环

交付清单：

- 项目/绑定/共享资料、角色/任命、成员固定模型、任务草稿/发布/分配、双 CLI 文件回收、受控摘要与不可变 submission。
- 两态 workdir、真实路径重叠锁、冻结过滤与预算、W0/W1 全变更检测、file_scope 门禁、对象还原与诊断日志。
- 退回/验收/取消、持久阻塞、输入变更撤权、unknown 人工核验；单向历史导出与完整导出校验。
- Launcher / Workbench 基本读写，REST 版本与幂等检查，SSE 重连刷新；所有界面双主题、strict TS、轻量 CSS。

验收门槛：

- Codex 与 Claude 分别完成“手动发布 → 执行 → 交付 → 管理员验收”，两者都覆盖无目录和有目录，不能只用 mock 代替实机。
- 有目录分别测普通文件夹与现有 Git 仓库，机制一致；变更检测含二进制、删除、重命名、大小写及权限，HEAD 不参与权威判断。
- 故障注入覆盖对象落盘后崩溃、事务成功丢回包、导出失败、对象丢失、扫描超限、过滤变化、越界、符号链接逃逸与取消/交付竞争。
- 重叠路径只能一写；目录锁不因租约到期而错误释放；未知进程不能二次启动；失败不自动回滚业务目录。
- DB 无未批准 DELETE/清空路径；备份/恢复再次覆盖真实任务对象；界面无助理全闭环、冷启动状态和真实错误可见。

### 8.3 P2：星型协作、固定评审与 L1 提案

交付清单：

- 完成五加三通信、Context Pack 裁剪、任务 DAG/父子编排、固定 submission 的异构评审、只读审查与可写测试副本。
- 助理 need_clarification/action_proposal、候选编辑/确认/拒绝/过期、全局热切换；共享额度估算/采集/校准。
- 覆盖模块 7 全端点及双页面交互，包括任务移动、资料更新、目录解绑审批、直接验收理由与待决策跳转。

验收门槛：

- API/文件事件/正文定向三条入口均拦截成员互联；static 询问实际 CLI 启动次数为零；wake 有且仅有一份已授权 Run。
- 上游验收只变为可分配，不自动派工；旧评审不能验新交付，父任务不能因任一子任务成功自动验收。
- 助理切换、编辑候选、规格变化使旧确认失效；无管理员确认不产生正式动作；禁用助理仍完成全部路径。
- 共享池多成员并发无重复计量，未知数据保持 NULL；每种主题下文档、Diff、连线、状态徽标可读。

### 8.4 P3：故障恢复与发布质量

交付清单：完整导出审计、备份恢复演练、长时间运行与大目录预算、慢 SSE 客户端、存储损坏处置、权限和安装体验完善。
建立契约测试：每个 HTTP 动作的前置状态/版本/fencing/幂等，DDL 外键和追加约束，原稿导出 hash，候选/事件 JSON 与两 CLI 适配。
每次发布记录通过的 Windows 版本、CLI/模型、Go/SQLite 驱动、文件系统、验收样例和未通过项；失败项不得包装为已支持。
发布门槛：断电/进程崩溃/网络断流/磁盘满场景不丢已承诺事务，不重放未知副作用，无敏感凭据进入产物；所有恢复步骤可由管理员独立复现。
数据库清理、保留期与破坏性迁移均是单独审批维护能力，不能藏进发布/启动/测试脚本。

### 8.5 v2 扩展点

| 扩展 | 复用边界 | 新增前提 |
|---|---|---|
| PK 独立分支 + PR | 固定输入、submission、评审、管理员裁决 | 单独设计分支隔离与合并授权，不改变 SQLite 业务权威 |
| 云端 MCP/HTTP Agent | CandidateSubmitter、domain DTO、幂等/fencing | 远端身份、传输认证、对象收取、执行沙箱与停止语义 |
| 托管版本化 Skill 包 | 任命/Context Pack 固定引用 | 包身份、内容 hash、兼容与授权机制；不追改旧运行 |
| L2/L3 自动流转 | docflow 动作门禁、策略版本、changes | 明确预授权范围、预算与人工接管；v1 不启用 |
| PWA | REST/SSE、主题/API 客户端 | 离线只读缓存标注与冲突处理；离线不提交正式状态 |

实施中新增规则必须先更新本文及契约校验，不能让原型、模板或包内注释各自建立另一套架构事实。
