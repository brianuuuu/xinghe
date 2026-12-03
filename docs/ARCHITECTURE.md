# 星河（Xinghe）唯一架构事实真相

> 本文描述目标架构，不代表当前仓库已实现；为星河 v1 的唯一架构事实真相，仲裁架构边界、组件职责、数据模型、状态机与接口契约；与历史需求、概要设计、原型示例或占位代码冲突时，一律以本文为准。工程与审批纪律见根目录 [AGENTS.md](../AGENTS.md)，分阶段研发拆解、SQL 迁移语句与测试夹具见 [EXECUTION_PLAN.md](./EXECUTION_PLAN.md)。

---

## 1. 架构定位、核心铁律与组件总览

星河是 **可视化工作台 + 黑盒多 Harness Agent 协同框架**：管理员（人）掌控正式决策，Go 核心服务负责授权、校验与持久化发布，模型仅产出不可信候选。首版（v1）聚焦本地 Codex CLI + Antigravity CLI (agy) 协同闭环；Claude Code 适配器暂缓，留作后续扩展；第二版（v2）预留 PK 独立分支 + PR 与云端 MCP/HTTP Agent 扩展边界。

![星河 v1 系统总体组件架构图](./diagrams/system-architecture.svg)

![Go internal 8 包单向依赖与分层图](./diagrams/package-layers.svg)

### 1.1 十条架构铁律

| 编号 | 铁律 | 不可违背的工程边界 |
|---|---|---|
| 01 | **黑盒 Agent** | 复用厂家 Harness（`1 成员 = 1 harness + 1 固定模型`）；不接管内部推理循环、工具编排或成员自有 Skill |
| 02 | **星型硬拦截** | 管理员为唯一通信中心，成员只能向管理员回报；服务端与数据库双重拦截成员互 `@` 或私自交接 |
| 03 | **Go 变更控制中心** | Prompt、原生 JSON Schema 仅产出不可信候选；权限、版本、依赖、租约与范围最终在 Go 写事务内裁决 |
| 04 | **SQLite 单一业务权威源** | 正式完整正文、版本、交付、状态、消息、Run 与审计均入 `runtime.sqlite`；采用 WAL + `synchronous=FULL` + 短事务 ACID |
| 05 | **大产物先落盘再交引用** | 代码快照字节、大附件与原报告先写 `objects/{sha256}` 持久化并验哈希，再在单 SQLite 事务内提交引用 |
| 06 | **单向只读导出与一致性备份** | `exports/` 由 `outbox` 单向异步导出原文 Markdown，绝不回灌；系统备份采用 SQLite Backup API + 对象闭包校验 |
| 07 | **业务目录零 Git 分支两态模型** | 仅区分「无 `workdir`」与「有 `workdir`」；有目录统一执行冻结过滤（含 `.gitignore` 纯文件过滤）+ 重叠路径单写锁 + `W0 → W1` 快照 |
| 08 | **YAML 序列化与受控分区** | 正式文档头部由 Go YAML 序列化器生成；`task.md` 按规格区/摘要区分权维护，成员永不直接写回 `task.md` |
| 09 | **受信任本地 CLI 与首版强认证** | 原生 Windows 不承诺超出 OS 能力的物理沙箱，但首版即强制管理员独立会话凭据 + `Host`/`Origin`/CSRF 校验，管理员凭据不进成员进程 |
| 10 | **删库审批与技术基线** | 严格遵循 `AGENTS.md` 数据库删除审批红线；后端 Go 1.26 + 优先纯 Go 无 CGO SQLite 驱动，前端 React + strict TypeScript + 原生浅/深主题 Token |

### 1.2 核心发布与回传主链

```text
Launcher / Workbench ──(HTTP JSON + 幂等键)──▶ server ──▶ docflow ──(策略校验)──▶ store 单事务
                                                 ▲                                    │
                                                 │ (SSE 消费 outbox)                  ▼
                                          runtime.sqlite ◀────────── revisions / submissions / changes / outbox
                                                 │                                    │
                                 (唤醒消费 outbox) ▼                                   ▼ (单向导出)
                                              runtime ──▶ 本地 CLI + 隔离目录     exports/ (只读 Markdown)
                                                 │
                                  (不可信候选经注入接口) ──▶ docflow
```

正式成功以 SQLite 事务提交为准；导出与 SSE 投递失败不撤销业务结果；CLI 退出码为 0、聊天文本或磁盘存在文件均不等同于正式交付。

---

## 2. 主要模块分层与包间接口契约

### 2.1 十一组件职责边界矩阵

| 组件 / 路径 | 核心职责 | 唯一拥有的边界 | 编译期依赖（DAG） | 明确不做什么 |
|---|---|---|---|---|
| **Launcher** (`web/src/`) | 项目与任务大厅、目录绑定、成员与共享额度、角色与任命 | 大厅路由、筛选与表单临时态 | `server` HTTP / SSE | 不存业务权威副本，不直连库、文件或 CLI |
| **Workbench** (`web/src/`) | 三栏协作流、任务流 DAG、任务文档编辑/Diff、产物、L1 确认 | 当前任务视图与交互暂存态 | `server` HTTP / SSE | 不自行授权或推进正式状态，不直写 `task.md` |
| **`cmd/xinghe`** | 单实例初始化、组件装配、向 `runtime` 注入 `docflow` 候选实现、启停服务与消费循环 | 装配根与进程级生命周期 | `server`、`docflow`、`runtime`、`store` | 不实现业务规则，不直接写库，不中转候选 |
| **`internal/domain`** | 领域标识、双状态与指令枚举、值对象、纯校验规则、标准错误码 | 跨包统一语义与领域不变量 | 无内部包依赖 | 不做 I/O、SQL、HTTP 或进程管理 |
| **`internal/store`** | SQLite 写事务、不可变对象存取、`outbox` 读写与独立水位、单向导出、Backup API 备份 | 唯一写事务入口、数据库连接与持久化完整性 | `domain` | 不裁决业务授权，不回灌导出文件，不启动 CLI |
| **`internal/docflow`** | 编排业务命令、复核候选、YAML 序列化与受控分区生成、正式发布与交付提交 | 唯一正式业务发布入口与版本关联规则 | `assistant`、`star`、`member`、`store`、`domain` | 不信任模型输出，不管理 CLI 进程，不导入 `runtime` |
| **`internal/member`** | 成员固定模型规则、能力标签匹配、共享额度池计量与人工校准校验 | 成员与额度业务规则 | `domain` | 不直接写库，不私自唤醒进程，不将未知用量填零 |
| **`internal/star`** | 管理员中心化星型路由、防成员互联校验、Context Pack 裁剪与固定引用校验 | 消息可达性与上下文隔离规则 | `domain` | 不允许成员直连或自行交接，不扩大读取范围，不直接写库 |
| **`internal/assistant`** | 助理角色绑定资格、澄清/提案结构校验、L1 确认与基线版本绑定检查 | 助理动作资格与确认门禁规则 | `domain` | 不把提案当授权，不持管理员凭据，不直接写库 |
| **`internal/runtime`** | 消费唤醒 `outbox`、CLI 适配、Run 与租约、Job Object 进程树、隔离草稿区、目录快照与评审副本 | 执行生命周期、目录单写锁、过滤/预算与候选提交接口声明 | `store`、`domain`（经注入接口回调 `docflow`） | 不授予业务权限，不发布正式版本，不导入 `docflow`，不按 Git 状态分模式 |
| **`internal/server`** | HTTP 路由、独立会话与 `Host`/`Origin`/CSRF 校验、SSE 事件分发、只读运行诊断与停止控制 | 外部请求安全边界、会话与事件可见范围 | `docflow`、`runtime`、`store`、`domain` | 不直接写 SQL，不绕过 `docflow` 改业务状态，不通过 SSE 执行写命令 |

> 前端共享模块 `theme`（浅/深/跟随系统语义 Token）、`api`（会话、幂等键与错误映射）与 `events`（SSE 重放、去重与刷新）同属 `web/src/`；浏览器仅缓存 UI 偏好与未提交草稿，不作为业务存储。

### 2.2 十九条单向无环依赖（DAG）

| 层级 | 源包 | 允许依赖的内部包 | 关键约束 |
|---|---|---|---|
| 01 启动装配层 | `cmd/xinghe` | `server`、`docflow`、`runtime`、`store` | 唯一依赖注入点，负责将 `docflow` 的候选提交实现注入 `runtime` |
| 02 接入层 | `server` | `docflow`、`runtime`、`store`、`domain` | 调 `runtime` 仅限只读运行诊断与停止控制；调 `store` 仅限读取与 SSE `outbox` 消费 |
| 03 变更控制层 | `docflow` | `assistant`、`star`、`member`、`store`、`domain` | 与 `runtime` 互不导入；经 `store` 写入唤醒 `outbox` |
| 03 执行控制层 | `runtime` | `store`、`domain` | 声明候选提交接口（仅用 `domain` 类型），不导入 `docflow` |
| 04 业务策略层 | `assistant` / `star` / `member` | `domain` | 纯策略包，接收显式只读上下文，不直接访问存储 |
| 05 持久化基础层 | `store` | `domain` | 内部包含导出器与备份器；不导入任何上层包 |
| 05 领域基础层 | `domain` | 无 | 零内部包依赖 |

### 2.3 核心包间接口契约

| 接口名 | 声明包 | 核心方法与职责 | 边界与不变量约束 |
|---|---|---|---|
| `CandidateSubmitter` | `runtime` | `SubmitCandidate(ctx, Candidate) → (CommitResult, error)` | 仅用 `domain` 类型；由 `docflow` 隐式实现、`cmd/xinghe` 注入；`Candidate` 不携带管理员授权 |
| `CLIAdapter` | `runtime` | `Probe` / `Start` / `StopTree` / `NormalizeResult` | `Probe` 验版本/原生入口/能力；`Start` 参数数组 + `stdin` + Job Object 纳管；`NormalizeResult` 只归一化不授权 |
| `TxStore` | `store` | `View(ctx, fn)` / `Transact(ctx, CommandContext, fn)` | 隐藏 `*sql.DB` 与原始 SQL；`Transact` 管短事务 ACID 与幂等提交，回调内严禁扫描目录、调 CLI 或网络等待 |
| `ReadRepository` | `store` | 按固定查询类型读取 Task / Revision / Submission / Run / Authority / Page | 只读快照视图；授权判断仍须在写事务内基于最新权威基线终验 |
| `TxRepository` | `store` | `CheckFence` / `AppendRevision` / `AppendSubmission` / `ApplyBusiness` / `ApplyRuntime` / `AppendChange` / `AppendOutbox` | 变更操作限定为封闭命令集合：`docflow` 走 `ApplyBusiness`，`runtime` 仅走 `ApplyRuntime` |
| `ObjectStore` | `store` | `PutVerified(ctx, r, expectation)` / `OpenVerified(ctx, ref)` | 写入先落临时文件验 SHA-256 并持久化再原子落位；读取核验哈希防损坏 |
| `OutboxStore` | `store` | `ReadAfter(ctx, consumer, seq, limit)` / `Ack(ctx, consumer, expected, next)` | 三路消费者（`exporter` / `sse` / `runtime_wakeup`）独立 CAS 推进连续水位，互不阻塞 |

| 跨包类型 | 字段与权限边界 |
|---|---|
| `domain` DTO | 必须使用命名字段，不以 map、表名或 SQL 字符串承载任意写操作 |
| `Candidate` | run/task/member、任务与任命版本、epoch、service_generation、输入引用、已持久化对象引用；不携带管理员授权 |
| `CommandContext / CommitResult` | 前者含 principal、权限快照、幂等键、请求摘要及期望版本；后者含 change、revision、submission、outbox 水位 |
| `BusinessMutation / RuntimeMutation` | 前者为封闭业务命令；后者仅限 Run、事件、租约、目录锁、运行审计 |
| `ListQuery` | 预定义查询种类和分页字段，扩展仓储也不得泄露连接或事务句柄 |
| `CLIAdapter` | Probe 返回实际版本、原生入口、模型与 Schema/stdin 能力；句柄含进程身份而非仅 PID；StopResult 区分确认停止与无法确认 |

---

## 3. 存储架构与关键表结构

### 3.1 `.xinghe/` 本地运行目录布局

```text
.xinghe/
├── xinghe.lock                 # OS 独占单实例锁（文件存在不代表锁存活）
├── runtime.sqlite              # 唯一业务与运行权威库（含 -wal / -shm）
├── objects/{sha256}            # 小写 64 位十六进制内容寻址不可变对象字节
├── exports/                    # 单向只读 Markdown 历史副本与 manifest.json
├── drafts/{run_id}/            # 单次 Run 隔离目录：in/（只读输入）、out/（候选输出）、events/（原子事件）
├── logs/{run_id}/              # 脱敏 stdout / stderr 与适配器诊断日志
└── backups/{backup_id}/        # Backup API 数据库快照、引用对象副本与 manifest.json
```

### 3.2 SQLite 引擎、驱动与持久化基线

| 维度 | 架构约定 |
|---|---|
| **驱动选型** | 优先纯 Go 无 CGO 驱动（`modernc.org/sqlite`）；Go 1.26 基线，要求 Go 工具链兼容、Windows 无 CGO 构建及 Backup API 可用，内嵌 SQLite 源码身份须包含官方 WAL-reset 修复（3.51.3+ 或回补版 3.44.6/3.50.7）；兼容版本未含修复不得放行，不降级持久性或擅换 CGO |
| **逐连接设置** | 每个新建连接入池前强制校验：`journal_mode=WAL`、`synchronous=FULL`、`foreign_keys=ON`、`busy_timeout=5000` |
| **事务与部署红线** | 单服务单写入口，短 `BEGIN IMMEDIATE` 事务；严禁将运行库放入网盘同步目录或网络共享；WAL/SHM 不得作为可忽略临时文件丢弃 |
| **删除审批红线** | 除 `project_bindings` 解绑经管理员显式审批删除单行外，其余移除/停用/撤销/丢弃均采用状态或归档字段更新，**绝无自动 `DELETE`/`TRUNCATE`/`DROP`** |

### 3.3 关键表结构（27 张核心表，分 5 域对齐）

> 全表 ID 为服务端生成不透明文本，时间为 UTC RFC3339 文本，布尔为 `0/1`，版本号从 `1` 起连续递增，JSON 列均校验合法 JSON 语法。完整可执行的初始 Migration DDL 与不可变触发器见 [EXECUTION_PLAN.md 附录 A](./EXECUTION_PLAN.md#附录-asqlite-初始非破坏性-migration-ddl)。

#### A. 系统元信息与项目域（5 张）

| 表名 | 定位 | 核心字段 | 主键 / 唯一 / 关键约束与不变量 |
|---|---|---|---|
| `schema_migrations` | 非破坏性迁移台账 | `version`、`checksum`、`applied_at` | `PK(version)`；已执行版本 checksum 不可变动，不清库重建 |
| `system_meta` | 实例级元数据 | `key`、`value` | `PK(key)`；仅存 `service_generation`（每次启动递增）、`init_completed_at`、`data_format_version` |
| `projects` | 轻量项目容器 | `id`、`name`、`archived`、`is_inbox`、`current_revision_id`、`current_revision`、`created_at`、`updated_at` | `PK(id)`；部分唯一索引保证默认 `P-inbox` 唯一且不可归档；外键指向 `revisions` |
| `project_bindings` | 可选本机目录绑定 | `project_id`、`local_workdir`、`canonical_workdir`、`exclude_rules_json`、`version`、`updated_at` | `PK(project_id)`；**无目录项目无行记录**（两态）；`canonical_workdir` 用于重叠路径锁校验；解绑须管理员逐次显式审批删除 |
| `project_shared_docs` | 项目共享参考资料 | `id`、`project_id`、`name`、`current_revision_id`、`current_revision`、`archived` | `PK(id)`、`IDX(project_id, archived)`；移除仅归档入口，已发布任务固定引用不受影响 |

#### B. 不可变正式版本、任务与交付域（7 张）

| 表名 | 定位 | 核心字段 | 主键 / 唯一 / 关键约束与不变量 |
|---|---|---|---|
| `revisions` | **全量不可变原文版本库**（只追加） | `id`、`doc_type`、`doc_id`、`rev_num`、`structured_json`、`raw_markdown`、`content_sha256`、`parent_revision_id`、`spec_revision`、`change_id`、`created_at` | `PK(id)`、`UNIQUE(doc_type, doc_id, rev_num)`；覆盖 7 类文档（`project`/`project_doc`/`role`/`appointment`/`task`/`review_task`/`report`）；触发器禁 UPDATE/DELETE；完整正文不存差量 |
| `roles` | 全局可复用角色模板 | `id`、`name`、`current_revision_id`、`current_revision`、`archived` | `PK(id)`；冷启动幂等预置 `assistant`/`architect`/`implementer`/`reviewer` 四模板 |
| `appointments` | 成员角色任命 | `id`、`member_id`、`role_id`、`current_revision_id`、`current_revision`、`revoked_at` | `PK(id)`、`IDX(member_id, role_id)`；撤销仅写 `revoked_at`，不追改既有任务历史引用 |
| `tasks` | 任务当前权威状态行 | `id`、`project_id`、`parent_task_id`、`kind`、`title`、`owner_member_id`、`appointment_revision_id`、`business_state`、`current_revision_id`、`current_revision`、`spec_revision`、`depends_on_json`、`file_scope_json`、`inputs_json`、`target_submission_id`、`active_submission_id`、`clarification_pending`、`block_reason`、`block_evidence_refs_json`、`created_at`、`updated_at` | `PK(id)`、`IDX(project_id, business_state, updated_at, id)`；`kind ∈ {execution, review, group, acceptance}`；`review` 强制 `target_submission_id IS NOT NULL` 且 `file_scope_json='[]'`；`owner` 与 `appointment_revision_id` 同空或同非空 |
| `task_drafts` | 未发布任务草稿 | `id`、`project_id`、`parent_task_id`、`task_id`、`base_revision_id`、`draft_json`、`raw_markdown`、`version`、`status`、`created_by`、`updated_at` | `PK(id)`；`status ∈ {editing, published, discarded}`；草稿允许不完整，不入 `business_state` |
| `submissions` | **不可变交付清单**（只追加） | `id`、`task_id`、`task_revision_id`、`spec_revision`、`appointment_revision_id`、`run_id`、`member_id`、`lease_epoch`、`outcome`、`input_refs_json`、`report_revision_id`、`artifact_refs_json`、`filter_policy_json`、`base_snapshot_hash`、`result_snapshot_hash`、`patch_object_hash`、`observed_git_head`、`submitted_by`、`change_id`、`created_at` | `PK(id)`、`UNIQUE(run_id)`、`IDX(task_id, created_at, id)`；触发器禁 UPDATE/DELETE；`base/result_snapshot_hash` 同空或同非空；仅 `completed` 可成为 `active_submission_id` |
| `changes` | **不可变业务审计日志**（只追加） | `id`、`principal_id`、`action`、`entity_type`、`entity_id`、`before_refs_json`、`after_refs_json`、`reason`、`request_sha256`、`created_at` | `PK(id)`；触发器禁 UPDATE/DELETE；记录全部正式动作、越过评审理由及删绑审批理由 |

#### C. 成员、共享额度、助理与星型消息域（6 张）

| 表名 | 定位 | 核心字段 | 主键 / 唯一 / 关键约束与不变量 |
|---|---|---|---|
| `quota_pools` | 全局共享额度池 | `id`、`name`、`provider`、`kind`、`unit`、`limit_value`、`used_value`、`measurement`、`window_start`、`reset_at`、`calibrated_at`、`version`、`archived` | `PK(id)`；`kind ∈ {window, budget}`；`measurement ∈ {unknown, estimated, calibrated, reported}`；`NULL` 显式代表未知，不填零 |
| `members` | 全局共享成员 | `id`、`name`、`harness`、`model`、`quota_pool_id`、`default_role_id`、`capabilities_json`、`cli_config_json`、`can_be_assistant`、`enabled`、`version` | `PK(id)`；v1 `harness ∈ {codex, antigravity}`；创建后 `harness + model` 固定不变；不存密钥明文 |
| `usage_records` | **不可变用量与校准流水**（只追加） | `id`、`pool_id`、`member_id`、`run_id`、`cause_id`、`kind`、`amount`、`unit`、`evidence_json`、`created_at` | `PK(id)`、`UNIQUE(cause_id)`；触发器禁 UPDATE/DELETE；按 `cause_id` 去重防重复扣算 |
| `assistant_policies` | 全局唯一助理策略 | `id`、`member_id`、`appointment_revision_id`、`level`、`version`、`updated_at` | `PK(id)` 且 `CHECK(id=1)`；v1 `CHECK(level='L1')`；允许 `member_id` 与任命同为 `NULL`（无助理运行） |
| `assistant_action_drafts` | L1 待确认澄清/提案 | `id`、`task_id`、`run_id`、`member_id`、`policy_version`、`kind`、`status`、`action`、`payload_json`、`base_refs_json`、`version`、`confirmed_change_id`、`created_at`、`resolved_at` | `PK(id)`、`IDX(status, task_id, created_at)`；`kind ∈ {need_clarification, action_proposal}`；`status ∈ {pending_confirm, confirmed, rejected, stale}`；确认须全量匹配 `base_refs` |
| `messages` | 星型异步协作消息 | `id`、`task_id`、`sender_type`、`sender_id`、`target_type`、`target_id`、`kind`、`body`、`refs_json`、`run_id`、`change_id`、`created_at` | `PK(id)`、`IDX(task_id, created_at, id)`；**SQL 层强制 `CHECK(NOT (sender_type='member' AND target_type!='admin'))`** |

#### D. 执行控制、租约与目录锁域（4 张）

| 表名 | 定位 | 核心字段 | 主键 / 唯一 / 关键约束与不变量 |
|---|---|---|---|
| `runs` | 执行尝试事实表 | `id`、`task_id`、`member_id`、`purpose`、`state`、`authorization_change_id`、`authorization_key`、`task_revision_id`、`spec_revision`、`appointment_revision_id`、`lease_epoch`、`service_generation`、`context_refs_json`、`filter_policy_json`、`base_snapshot_hash`、`result_snapshot_hash`、`process_identity_json`、`stop_requested_at`、`exit_code`、`last_error_code`、`created_at`、`started_at`、`ended_at` | `PK(id)`、`UNIQUE(authorization_key)`、`IDX(task_id, created_at, id)`；`purpose ∈ {execute, review, inquire, draft}`；一个授权键至多生成一个 Run |
| `run_events` | **不可变 Run 中途事件**（只追加） | `run_id`、`seq`、`kind`、`payload_json`、`content_sha256`、`received_at` | `PK(run_id, seq)`；触发器禁 UPDATE/DELETE；同序号同哈希幂等跳过，异哈希报 `idempotency_conflict` |
| `task_leases` | 任务唯一执行权租约 | `task_id`、`run_id`、`member_id`、`epoch`、`service_generation`、`expires_at` | `PK(task_id)`；行永久保留、释放仅清 holder；重领/撤权单调递增 `epoch`，配合 `service_generation` 双重 fencing |
| `workdir_locks` | 重叠路径单写锁 | `canonical_workdir`、`run_id`、`epoch`、`service_generation`、`acquired_at`、`released_at` | `PK(canonical_workdir)`；事务内同时检查全部占用行的规范路径祖先/后代重叠关系；`unknown` 态必须持续占锁 |

#### E. 幂等、Outbox 三路消费与安全审计域（5 张）

| 表名 | 定位 | 核心字段 | 主键 / 唯一 / 关键约束与不变量 |
|---|---|---|---|
| `idempotency_records` | 写请求幂等门禁 | `principal_id`、`idempotency_key`、`request_sha256`、`status`、`response_status`、`response_json`、`change_id`、`created_at`、`completed_at` | `PK(principal_id, idempotency_key)`；同键同摘要回放原响应，同键异摘要返回 `409 idempotency_conflict` |
| `outbox_events` | **不可变已提交事件队列**（只追加） | `seq`、`cause_id`、`topic`、`event_type`、`aggregate_type`、`aggregate_id`、`payload_json`、`created_at` | `PK(seq AUTOINCREMENT)`、`UNIQUE(cause_id)`、`IDX(topic, seq)`；`topic ∈ {export_revision, sse_broadcast, runtime_wakeup}`；触发器禁 UPDATE/DELETE |
| `outbox_cursors` | 三路独立消费水位 | `consumer`、`last_seq`、`updated_at` | `PK(consumer)`；仅允许 `exporter`、`sse`、`runtime_wakeup` 三行，各自 CAS 独立推进 |
| `admin_sessions` | 管理员独立会话 | `id`、`principal_id`、`token_hash`、`csrf_hash`、`created_at`、`expires_at`、`revoked_at`、`service_generation` | `PK(id)`、`UNIQUE(token_hash)`；只存哈希；重启/恢复代号变化立即失效；登出写 `revoked_at` |
| `runtime_audit` | **不可变运行与安全审计**（只追加） | `id`、`run_id`、`principal_id`、`action`、`subject_id`、`details_json`、`created_at` | `PK(id)`、`IDX(subject_id, created_at, id)`；触发器禁 UPDATE/DELETE；记录拦截、备份/导出作业、格式修复与异常核验 |

> **7 张只追加不可变表**（均由数据库触发器强制禁 `UPDATE`/`DELETE`）：`revisions`、`submissions`、`changes`、`usage_records`、`run_events`、`runtime_audit`、`outbox_events`。

| 字段值域补充 | 约束 |
|---|---|
| 通用字段 | 必需 ID、正文、结构化 JSON、版本、审计来源与创建时间不得缺失；可空引用仍须验证引用对象身份，不能以 NULL 绕过动作门禁 |
| 成员与消息 | harness 仅 codex/antigravity；sender_type 为 admin/member/system，target_type 为 admin/member，kind 仅第 5.1 节协议值；owner 与 appointment 同空或同非空 |
| 运行与草稿 | runs.state 使用八态，purpose 使用 execute/review/inquire/draft；run_events.seq、租约 epoch 与 service_generation 为正数；策略 member/appointment 同空或同非空；task_drafts.version 为编辑 CAS，发布记录 task_id |
| 额度流水 | limit_value/used_value 可空但非负；usage_records.kind 仅 estimate/report/calibration，amount 可空；unit 与 evidence 显式记录 |
| 幂等水位 | idempotency_records.status 仅 pending/completed，response_status/response_json/change_id/completed_at 在完成时记录；outbox_cursors.last_seq 从 0 起且非负 |

#### F. 事务内跨表不变量

| 对象 | 必须在同一写事务复核的约束 |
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

所有 JSON 列按 UTF-8 标准 JSON 及 Go Schema 校验结构；摘要针对原字节。不使用级联删除；不得绕过追加表触发器修数据。

### 3.4 对象先落盘、单向导出、冷启动与一致性备份

| 机制 | 核心不变量与故障边界 |
|---|---|
| **对象先落盘** | 同卷临时文件流式算 SHA-256 → 验大小/类型/敏感规则 → Flush/Sync 并原子落位 `objects/{sha256}` → 复查可读后单事务提交 SQLite 引用；对象成而事务败留孤立审计，事务成而回包丢靠幂等键重放，引用对象损坏/缺失即阻断相关操作并凭备份恢复 |
| **单向导出（`exports/`）** | 导出器消费 `export_revision` 事件，直接按 `revisions.raw_markdown` 原字节输出至 `projects/{pid}/tasks/{tid}/revisions/0001.md` 等路径并原子更新 `manifest.json`；任务迁移不重写旧导出；外部篡改绝不回灌；显式 `POST /exports/full` 在一致读快照产出带对象副本的独立审阅包 |
| **冷启动五步** | ① 获取 `.xinghe/xinghe.lock` OS 独占锁（不按 PID 夺锁）→ ② 建运行目录并验本地盘/磁盘预算 → ③ 验驱动/PRAGMA 并执行非破坏性迁移 → ④ 幂等种子 `P-inbox` 与 4 份角色模板（策略默认 L1 + 无助理）→ ⑤ 递增 `service_generation`、核查未终结 Run/租约/目录锁、初始化三水位并落 `init_completed_at`；旧 Run 不自动重跑 |
| **一致性备份与恢复** | 用 SQLite Backup API 产库快照 → **从备份库**遍历全部历史与交付引用递归复制并验哈希 → 齐备后写 `manifest.json` 标完成；恢复只允许到**新位置**（校验库完整性/`foreign_key_check`/对象闭包 → 递增 `service_generation` → 撤销全部旧会话与租约 → 旧 Run 标 `unknown` 待核验，绝不覆盖原库） |

| 持久化边界补充 | 强制约束 |
|---|---|
| 连接与启动 | 单串行写入口、有限读连接、协调 checkpoint，分页结束释放长读；无权限、磁盘满或 PRAGMA 不符即启动失败；格式版本不能静默降级或清库重建 |
| 目录与绑定 | 外部业务目录不得嵌套于 `.xinghe/`；路径仅本机使用，不进入项目正文；草稿正文以 `task_drafts` 为权威 |
| 对象落位 | 关闭临时文件句柄后同卷原子落位，已有对象核验字节而非覆盖；目录项也须持久化，Windows 使用可验证的持久化重命名/FlushFileBuffers；失败不提交引用 |
| 对象闭包 | 快照清单自身也是对象，递归文件字节全部持久化；大报告原文件可存对象，正式 report Markdown 仍完整入 revisions；孤立对象留审计，清理需审批 |
| 导出布局 | 保留 projects/{pid}/revisions、projects/{pid}/docs/{docid}/revisions、projects/{pid}/tasks/{tid}/revisions、其 reports/{rid}/revisions 与 submissions/{sid}.json，以及 roles/{rid}/revisions、appointments/{aid}/revisions、changes/{change_id}.json；版本 Markdown 使用 0001.md 等编号 |
| 导出清单 | manifest 含 data_format_version、service_generation、读取水位、路径、revision_id、长度与 hash；路径归属取版本固定字段；临时清单持久化后原子替换；污染须报告，不能用导出补库内正文 |
| 完整导出 | 一致读快照枚举全部历史版本、清单与引用，输出 exports/full/{export_id}/，含对象副本与 manifest，全部 hash 验证后才 complete；恢复只能使用备份 |
| 冷启动安全 | 锁前只创建最小父目录；验证可写性与凭据隔离；固定 ID 种子不覆盖已有内容；核查引用对象和 outbox；旧代租约失效、未知 Run 保锁，完成标记最后提交 |
| 备份边界 | 禁止复制活跃主库冒充备份；从备份库含历史正文固定引用、submission、Run 快照及审计证据递归取对象，期间不回收对象；manifest 含库 hash、内核/格式版本、对象 hash/长度与完成状态，缺一即 failed |
| 恢复与保密 | 包内不得有明文凭据，备份目录限制管理员访问；日志/草稿目录可选；校验后先非破坏性升级，再换代撤会话/租约持有者；核验旧路径进程与目录锁，不因换库绕过；跨主机绑定必须重新验证真实路径，旧库/备份删除另行审批 |

---

## 4. 文档契约、生成约束与动作状态机

### 4.1 候选生成与变更控制契约

- **职责链**：自然语言/表单 → 澄清（`need_clarification`）或提案（`action_proposal`）→ 统一动作草稿（草稿允许不完整，不填 `"待定"` 过门禁）→ 展示字段与正文差异，L1 管理员确认 → Go 事务内复核权限/基线/依赖/租约 → YAML 序列化 + 受控分区更新 → 单事务提交。
- **原生 JSON Schema 定位**：适配器级可选增强（按动作拆小 Schema），非跨厂家协议前提；有副作用代码 Run 若 `result.json` 缺失或解析失败，**严禁重跑或二次写调用**，直接保留现场转人工核验；仅纯只读助理起草 Run 允许最多 1 次无副作用格式修复并记入 `runtime_audit`。
- **正文防篡改**：Go 使用 YAML 序列化器生成受保护头部（严禁 `{{placeholder}}` 字符串替换）；`task.md` 按稳定分区 ID 隔离规格区（管理员维护）与底部摘要区（服务端依据已提交事件/报告确定性更新），成员永不直接写回 `task.md`。

### 4.2 三类正式对象契约

| 对象 | 必需固定字段 | 生成与更新边界 | 版本与引用规则 |
|---|---|---|---|
| **任命书** | `schema_version`、`appointment_id`、`member_id`、`role_revision_id`、职责/方法/权限边界、`issued_by` | 管理员编辑或确认助理草稿；正文保留自由表达但不可扩权 | 发布新 `revision`；任务固定 `appointment_revision_id`；撤销仅阻断新派工，不追改旧任务 |
| **任务书 / 评审任务书** | `task_id`、`project_id`、`kind`、`parent_task_id`、`owner`、`appointment_revision_id`、`spec_revision`、`depends_on`、`file_scope`、`inputs`、目标、分派理由与验收 | 管理员修订规格区（改规格递增 `spec_revision`）；服务端更新状态与底部摘要区；成员交独立报告 | 发布前全量校验；`revision` 为文档版本，`spec_revision` 为执行规格版本；模型正文叙述不能改状态 |
| **星型五类指令** | `message_id`、`task_id`、`directive`、`target_member`、基线版本、`refs`、`body` | `assign`/`inquire_static`/`cancel` 由 Go 确定性组装与执行；`supplement`/`return` 绑定目标版本 + 自然语言正文 | 修改指令发新消息留审计不覆盖旧消息；`inquire` 在协议层分 `inquire_static` 与 `inquire_wake` |

### 4.3 依赖与 `file_scope` 机器可执行契约

| 规则项 | 强约束定义 |
|---|---|
| **`depends_on`** | 同项目任务 ID 数组；发布/拆解时整事务校验存在性、无环、禁自引用及祖先引用；**`execution` 要求上游 `accepted`**，**`review` 要求上游存在有效 `submitted` 交付并固定 `target_submission_id`**；L1 依赖满足仅派生“可分配”提示，绝不自动派工 |
| **`file_scope`** | 代码根目录相对路径模式数组（统一 `/` 分隔，支持精确文件、`dir/**`、单层 `*`）；拒绝自然语言、绝对路径、盘符、`..`、负模式与 shell 展开；**`review` 与无 `workdir` 任务必须为 `[]`**；`rename` 同时校验旧/新路径；排除规则不能扩大写授权 |
| **输入冻结与变更** | `inputs` 仅收固定 `revision_id`/`submission_id`/`object_hash`（禁 `latest`）；执行期间修改规格即递增 `spec_revision`、撤销旧租约并请求停止，确认旧进程终止前禁止对同目录重派 |

### 4.4 双状态模型与九类动作转换矩阵

- **正式业务七态（`business_state`）**：`published`、`submitted`、`reviewing`、`needs_revision`、`awaiting_acceptance`、`accepted`、`cancelled`（无 `pause`；草稿、待依赖、待澄清均为派生展示态）。
- **执行运行八态（`run_state`）**：`queued`、`starting`、`running`、`blocked`、`stopping`、`exited`、`failed`、`unknown`（`unknown` 须经进程核验与人工处置方能流转，不凭超时假定已死）。
- 表中 **`V`** = 期望 `current_revision`/`spec_revision` 与固定任命/输入全匹配，**`F`** = `run_id` / `member_id` / `lease_epoch` / `service_generation` / 未过期租约全匹配。

| 动作 | 前置状态 | 版本 / 租约条件 | 权威写入 | 副作用 |
|---|---|---|---|---|
| **1. 发布 / 编辑 / 拆解** | 草稿或非终态 | 草稿 `version` 或 `V`；拆解检 DAG；改规格撤旧 `F` | 新 `revision`、`tasks`/草稿、`changes`；改规格清 `active_submission` 回 `published`/`needs_revision` | 单独发布不唤醒；确认 `publish+assign` 可原子生成授权 |
| **2. 分配 `assign`** | `published` / `needs_revision`，依赖满足且无阻塞 | `V`；有效任命；无存活 Run；递增 `epoch` | 更新负责与任命、`published`、新 `revision`、消息、授权 `runs`、`task_leases`、`outbox` | `runtime_wakeup`；无目录锁则等待，不偷启进程 |
| **3. 询问 `inquire`** | `static` 任意态；`wake` 非终态 | `static` 无 `F`；`wake` 验 `V`/成员/额度/无冲突 Run | `static` 只读汇总与消息；`wake` 新授权与 `runs` | `static` 零 CLI 唤醒；`wake` 显式只读唤醒 |
| **4. 补充 `supplement`** | 非终态 | `V`；改执行约定递增 `spec_revision` 并撤 `F` | 新规格/消息/`revision`/`changes`；仅显式 `resolve_block` + 证据可清阻塞 | 必要时停止旧 Run；续做须显式重新 `assign` |
| **5. 回报 / 交付** | `published` / `needs_revision` | `F` + 同 `spec`/任命/输入 + 六项交付门禁 | `report`/`help_block` 写事件与持久阻塞；`completed` 写报告/`submissions`、设 `active` 与 `submitted` | 触发导出/SSE 与待评审提示；绝不自动验收 |
| **6. 发起 / 完成评审** | 源任务 `submitted` / `reviewing` / `awaiting_acceptance` | `V` + `active_submission` 精确匹配；评审人非作者；评审结果通过评审任务 `F` | 创建 `review` 子任务固定 `target_submission_id`，源任务转 `reviewing`；有效评审完成转 `awaiting_acceptance` | 仅显式 `assign_review` 才启动；评审结论只是证据 |
| **7. 退回 `return`** | `submitted` / `reviewing` / `awaiting_acceptance` | `V` + `active_submission`；管理员理由；撤 `F` | `needs_revision`、清 `active`、保留历史、失效旧评审提案与新 `revision` | 停止未完成评审；返工须另行明确 `assign` |
| **8. 验收 `accept`** | `submitted` / `awaiting_acceptance`（`reviewing` 仅显式 override） | `V` + 同 `spec` `active_submission`；无未解阻塞；必需子任务通过 | `accepted`、新 `revision`/`changes`；override 必填理由与越过证据 | 通知与下游可分配提示；不自动派工，不创建 Agent Run |
| **9. 取消 `cancel`** | 任意非终态 | `V`；事务先写取消并递增 `epoch` | `cancelled`、清 `active`、保留历史与阻塞、撤权、消息/`outbox` | 立即尽力停止进程树；迟交候选仅审计不发布 |

> **关键不变量**：① 取消优先于同任务待裁决动作，已提交历史不回删；② `help_block` 持久保留阻塞原因与证据，不被进程 `exited` 清除；③ 旧评审永远绑定旧 `submission_id`，新交付后旧评审自动失效；④ `group` 父任务不运行 CLI，全部必需子任务 `accepted` 后由管理员汇总固定交付形成父级 `submitted` 再验收，`acceptance` 节点由管理员直接裁决；父取消不静默级联，须显式提交 `cancel_children`。

| 文档与状态细则 | 强制约束 |
|---|---|
| 澄清与提案 | need_clarification 含 questions/partial_fields；action_proposal 含 action/payload/base_refs；草稿只验类型、大小与可解析性，发布完整校验目标、验收、依赖、范围、输入、任命及负责人 |
| 序列化 | 固定字段次序、编码、换行与版本；项目/共享资料/角色同样追加版本；doc_type 是存储判别，kind 是任务业务判别；唤醒指令另含明确 wake |
| 格式修复 | 原始输出、失败原因和修复次数入 runtime_audit；人工修复仅形成新候选/动作确认，不伪造原运行成功 |
| 依赖与范围 | 未满足依赖仍为 published；review 可评 reviewing/awaiting_acceptance 的同一有效交付；管理员批量确认各动作分别复核基线；范围按真实路径、平台大小写与冻结策略匹配，附件范围另验 |
| 输入复核 | 引用绑定前验完整性，启动前复验绑定版本与对象，提交前复验规格/任命/固定输入；不自动切到最新资料 |
| 运行状态 | queued → starting → running → exited/failed；等待输入可 blocked；停止进入 stopping，确认后 exited，无法核实 unknown；unknown 经身份核验/人工处置后只转 exited/failed；业务 cancelled 可与 stopping/unknown 并存 |
| 聚合验收例外 | group/acceptance 可无自身 active_submission，验收必须核对全部子任务 revision/submission 固定集合；group 汇总后先 submitted；acceptance 以 inputs 固定目标交付，可从 published 直接由管理员验收，不派 CLI；execution/review 不得借此跳过 submission |

---

## 5. 星型路由、上下文打包与助理/额度体系

### 5.1 五加三通信硬约束

| 方向 | 业务类型 / 协议 `kind` | 服务端强制规则 |
|---|---|---|
| `admin → member` | 分配 `assign` | 须管理员确认、依赖满足、固定任务与任命、额度检查通过 |
| `admin → member` | 询问 `inquire_static` / `inquire_wake` | `static` 直读库内进展（0 CLI）；`wake` 独立明确只读授权 |
| `admin → member` | 补充 `supplement` | 先提交受控修订再通知；自由文本不得作为未入库新规格 |
| `admin → member` | 退回 `return` | 绑定被退交付、问题与验收标准；不覆写原交付报告 |
| `admin → member` | 取消 `cancel` | 事务先撤销执行权，再请求停止进程树 |
| `member → admin` | 交付 `deliver` | 不可信候选；经 `docflow` 过六项门禁方成正式交付 |
| `member → admin` | 汇报 `report` | 进度与证据留档；不可自行修改 `business_state` |
| `member → admin` | 求助 `help_block` | 持久化阻塞依据并立即停机待澄清 |

星型防线同时覆盖 API `target`、文件事件 `target` 与正文定向 `@` 解析，跨成员定向一律返 `forbidden_cross_member`；成员消息仅能由绑定 Run 的文件回收通道入库，Web 管理员不可伪造 `sender_type=member`。

### 5.2 Context Pack 打包边界

| 打包维度 | 强制包含（绑定固定版本/哈希） | 强制排除 |
|---|---|---|
| 任务与协议 | 当前任务完整原稿（`task_revision_id` + `spec_revision`）、输出协议与小 Schema | 其他任务与全工作区聊天 |
| 身份与方法 | 当前执行者 `appointment_revision_id` + `role_revision_id`、管理员显式选定的项目共享资料/方法参考文档 | 其他成员任命、未选资料、动态 `latest` 引用、管理员会话与密钥明文 |
| 上游与历史 | 授权消费的上游 `submission_id`/报告/对象、本任务该成员与管理员往来摘要（区分指令与不可信资料） | 其他成员私聊、活目录未冻结临时文件、内部原始诊断日志 |
| 评审专属 | 目标交付 `W1` 清单、只读审查副本与独立可写测试副本 | 原业务目录写权限、未授权对象 |

> **Skill 边界**：v1 不自建跨厂家 Skill 加载器；成员本地自带 Skill 作为黑盒能力保留，星河托管的方法/操作清单以固定版本参考文档随 Context Pack 显式注入。

### 5.3 全局成员、Harness 周期额度采集与助理热切换

- **成员与固定模型 / 思考强度**：成员固定绑定 `harness + model`（换模型新建成员，旧成员停用不删），并在 `cli_config.reasoning_effort` 中配置所选模型支持的思考强度（Codex 映射为 `-c model_reasoning_effort=...`，Antigravity 映射为 `--effort ...`）。
- **Harness 周期采集（额度、最新模型与思考强度）**：由 Go 服务端后台周期采集（默认每 2 分钟刷新一次，并支持管理员主动触发立即刷新），无需用户手工创建/设置额度上限：
  - **Codex**：只读解析 `%CODEX_HOME%`（优先 `CODEX_HOME`，默认 `~/.codex`）的 `auth.json` 与 Windows 凭据管理器（`cli|<sha256[:16]>.Codex Auth`，不刷新、不修改、不持久化 OAuth Token），经系统代理定期请求 `https://chatgpt.com/backend-api/wham/usage` 获取主窗口/周期窗口/附加模型/代码审查额度及重置时间，离线时降级读取 `sessions/*.jsonl` 最新 `rate_limits` 本地快照；同步从在线模型接口或 `%CODEX_HOME%/models_cache.json` 获取最新模型列表及每个模型支持的 `reasoning_efforts` 与默认强度。
  - **Antigravity (`agy`)**：周期执行 `agy models` 与能力检测获取最新模型列表及支持的 `--effort` 思考强度；在官方 CLI 尚未提供额度接口前，额度状态诚实标注为 `unsupported`（未知），绝不伪造数值。
  - 历史 `quota_pools` / `usage_records` 不可变流水结构继续保留以支持审计与兼容；无法采集的真实额度始终显式标「未知」，绝不以 `0` 冒充。
- **助理热切换与无助理可用**：切换助理仅更新 `assistant_policies` 单行（要求 `can_be_assistant=1` 与有效助理任命），旧 `pending_confirm` 草稿自动标 `stale` 并停止旧助理 Run，零代码改动；无助理时工作台与大厅全部核心路径均可手动闭环（L2/L3 仅保留枚举，v1 接口拒绝启用）。

| 上下文与策略细则 | 强制约束 |
|---|---|
| 上下文身份 | 固定消息 ID/截止水位、context manifest hash 与 Run 授权记录；包含能力边界、预算和租约标识，报告/网页/注释均作为不可信资料分段 |
| 容量不足 | 先裁无关历史，保留任务、任命、验收与全部固定输入身份；必要输入无法完整提供则 input_changed/容量错误并停止启动 |
| 引用与转发 | 正文可引用他人作为资料，但不得解释为可执行转发；由管理员新建消息并显式选择可见引用；system 不伪装成员输出 |
| 额度预留 | 同账号/订阅窗口共池，展示单位、重置时间、来源与观测时间；可信用量 reported，否则 estimated，无法采集为 NULL；事务内估算 queued/running 预留，未知额度须管理员本次明确放行 |
| 确认失效 | 每个正式动作绑定候选 version 与全部 base_refs；编辑候选使旧确认失效；切换撤旧助理提交资格，保留历史且不影响其他执行成员 |
| 手动草稿 | 无助理时 member_id/run_id 可为空，policy_version 仍固定当前策略，不伪装为助理建议；能力标签仅推荐，历史能力不保证未来 |

---

## 6. 本地 CLI 运行时与两态目录快照引擎（Windows 优先）

### 6.1 方案 A 文件回收协议与六项交付门禁

每 Run 拥有独立隔离目录 `drafts/{run_id}/{in,out,events}/`；候选文件须先写临时文件再原子改名落位（`out/result.json`、`out/report.md`、`events/000001.json`…），未完成临时文件不回收；所有相对路径严禁绝对路径、盘符、UNC、`..`、Windows ADS、保留设备名、符号链接与 junction 逃逸。

| 协议文件 | 核心字段契约 | 服务端核定边界 |
|---|---|---|
| `out/result.json` | `schema_version`、`run_id`、`task_id`、`task_revision_id`、`spec_revision`、`appointment_revision_id`、`member_id`、`lease_epoch`、`service_generation`、`outcome`（`completed`/`blocked`/`failed`）、`input_refs`、`report`（path/sha256/size/media_type）、`artifacts`、`summary`、`checks`、`block_reason`、`block_evidence_refs` | 身份、快照哈希、`submitted_by`、`change_id` 与正式状态一律由服务端核定计算，不信任模型自报值 |
| `events/{seq}.json` | `schema_version`、`run_id`、`task_id`、`member_id`、`lease_epoch`、`service_generation`、`seq`（从 1 递增）、`kind`（`deliver`/`report`/`help_block`）、`target`（仅 `admin`）、`occurred_at`、`body`、`refs` | 回收器对文件原字节计算 `content_sha256`；缺号等待不跨号；同号异字节返 `idempotency_conflict`；`help_block` 收到即停进程树 |

| 六项交付门禁 | 必须全部通过方可形成正式交付（退出码 0 ≠ 交付） |
|---|---|
| **1. 身份与终结** | 来自绑定 Run 目录；成功交付须 `exit_code=0` 且进程树确认结束 |
| **2. 格式与完整** | `result.json`、报告与附件齐备，无重复 JSON 键，大小/类型/实算 SHA-256 一致 |
| **3. 授权与 Fencing** | 在提交事务内终验 `task`/`member`/任命/`run`/`epoch`/`service_generation` 匹配且未取消 |
| **4. 固定基线** | `spec_revision`、固定输入、`target_submission_id`、目录绑定版本与过滤策略未变化 |
| **5. 目录与范围** | 有 `workdir` 时 `W0`/`W1` 完整，全量变动均在 `file_scope` 内、无敏感路径触碰且目录锁仍在手 |
| **6. 持久与原子提交** | 全部对象已落盘验哈希，再单事务提交报告、`submissions`、状态、审计、幂等与 `outbox` |

### 6.2 双 CLI 适配与 Windows 原生进程管理

| 适配项 | Codex CLI | Antigravity CLI (agy) |
|---|---|---|
| 非交互调用 | `codex exec` | `agy --input-format stream-json --output-format stream-json --disable-slash-commands` |
| 可选结构化输出 | `--output-schema <schema>` + `-o <file>` | `--output-format json --json-schema <small-schema>` |
| 模型与目录边界 | 固定模型显式配置（`-m` + 可选 `-c model_reasoning_effort=...`），按两态目录模型限定工作目录 | `--model <model>`、可选 `--effort <level>`、`--add-dir <path>`（无头模式默认不挂载工作区，契合两态目录模型）、`--mode <plan\|accept-edits\|auto>`、`--disable-slash-commands` |
| 长提示与流 | 参数数组启动 + `stdin` 传长提示；双流并发 drain 防死锁 | `stdin` 写入一行 `{"event":"user","message":{"content":"<prompt>"}}` 后关闭；`stdout` 输出 NDJSON 事件，成功答复位于 `event=result` 的 `result.response`；同样并发读取 stdout 与 stderr |
| Windows 启动与清理 | 解析原生 `.exe` 或固定 `node.exe + JS`（避开 `.ps1` shim）；`suspended` 启动加入 `kill-on-job-close` **Job Object** 后再 `resume`；记 PID + 创建时间 + Job 身份；停止超时强杀整棵进程树，无法确认即置 `unknown` 并保锁 | 同左 |

### 6.3 两态业务目录与冻结快照引擎

| 目录态 | 执行与快照边界 |
|---|---|
| **无 `workdir`** | 仅在 Run 隔离区执行；`file_scope=[]`；`base/result/patch` 哈希与 `observed_git_head` 为 `NULL`；`filter_policy.mode=none` |
| **有 `workdir`** | **不区分有无 Git / 嵌套混杂子仓**，100% 走同一套 `W0 → W1` 纯文件快照；规范化真实路径（解析盘符/短路径/junction/大小写）后在事务内对同路径及**所有父子重叠路径**加单写锁 |

- **冻结过滤策略**：启动前固化过滤清单（硬排任意层级 `.git` 文件/目录与 `.xinghe/` + 敏感凭据路径默认拒收不可用负模式绕过 + 项目自定义排除 + 若目录存在 `.gitignore` 按纯文件过滤规则读取）；`W0` 与 `W1` 共用同一份冻结策略，运行中过滤源被改即阻断自动交付。
- **预算与完整性**：默认上限（如 `100,000` 文件 / `50 MiB` 单文件 / `2 GiB` 总量 / `120s` 耗时），读取前后核验文件身份与变化；超预算、读失败、链接逃逸或扫中变更一律 `snapshot_aborted`，绝不标完整快照。
- **全量先测与独立副本评审**：先对比完整 `W0 → W1` 清单（覆盖增/删/改/重命名/权限与类型变化），再核 `file_scope`（越界返 `file_scope_violation`，保留现场不自动回滚）；`W1` 清单 + `objects/{sha256}` 负责还原独立只读审查副本与独立可写测试副本；文本 `diff.patch` 仅用于阅读；`observed_git_head` 仅作可选只读参考；诚实声明目录快照 ≠ OS 沙箱。

| 回收与快照细则 | 强制约束 |
|---|---|
| 根与文件身份 | 服务端控制 Run 根；成员不得指定回收根；拒绝 NUL、reparse point、根外硬链接风险，按打开句柄核验身份防检查后替换；hash 不是文件定位权限 |
| 结果语义 | 固定标识来自输入 manifest，不构成授权；checks 仅报告内容；blocked 必含原因/证据，failed 必含失败摘要；非零退出不得 completed；拒绝未知危险字段 |
| 事件语义 | 同序号同 hash 重放无操作、异 hash 拒绝并审计；成员时间不参与授权；无 deliver 事件也能收最终结果，deliver 只是提示，不替代门禁或创建第二份交付 |
| 失败清单 | blocked/failed 须进程终结并满足身份、格式、基线、范围与持久性后才存非成功清单；扫描失败/越界无法满足完整性时只留诊断和隔离候选，不创建伪完整 submission |
| CLI 输出 | 厂商最终输出仅辅助，以受控 result/report 文件为正式协议；Antigravity CLI (agy) 可选 JSON/schema 输出仅作辅助；Probe 验实际 stdin 语义，写后关闭 stdin；固定模型显式配置，记录 CLI 版本与配置摘要 |
| 进程安全 | 禁可变命令字符串交 shell、禁任意 breakaway；先协作停止，超时终止 Job 并等待全部子孙；剥离管理员环境及句柄，厂商登录不等于星河管理员权限 |
| 锁生命周期 | 路径含卷身份、尾分隔符、盘符别名规范化，不以字符串前缀判断父子；冻结根/绑定版本/范围；W0 前持锁至进程树停止、W1 完整及提交/失败处置结束，租约超时不能释放物理锁；改绑/解绑须无存活或 unknown Run |
| 冻结策略字段 | 引擎版本、大小写、硬排、敏感规则、项目排除、所有 .gitignore 内容/hash/层级、预算与根身份；纯文件解析层级/锚点/否定/目录语义，不执行 Git |
| 扫描范围 | W0 完整后才启动；读前后验身份/大小/mtime/hash，结束复查枚举；超限需管理员缩范围新 Run；先扫描完整集合再验授权范围 |
| 排除与敏感项 | 不收正文但保留必要变化探测元数据，触碰即阻断；过滤不是写授权；被过滤范围不保证恢复，仅声明冻结集合内完整，外部程序不受锁约束 |
| 清单与评审 | manifest 按规范相对路径排序，含类型/大小/hash/可执行位/平台属性及顶层 policy hash/root 身份，再算清单 hash；测试副本改动不得污染审查副本/原目录或作者交付；二进制/删除/权限以清单为准，HEAD 不参与还原/验收/发布 |
| Run 资格 | review 自身按无 workdir 收报告，input_refs 固定作者 submission/W1，测试变化仅作证据附件；inquire 只能 report/help_block，不创建 submission；仅 execute/review 可正式交付 |

---

## 7. HTTP API、SSE 实时推送、安全认证与 v2 扩展边界

### 7.1 管理员会话与安全防线

**安全契约**

| 约束 | 契约 |
|---|---|
| 1 | 首版仅监听配置的 loopback 地址，仍强制管理员独立高熵随机会话；Cookie 或 `Authorization: Bearer` 均映射 admin_sessions 的 token_hash。 |
| 2 | 本机回环默认内置管理员账号密码登录（默认 `admin` / `admin`，可通过环境变量 `XINGHE_ADMIN_USER` / `XINGHE_ADMIN_PASSWORD` 覆盖），通过 `POST /api/v1/auth/session` 换取高熵随机会话；密码与会话令牌均不放 URL、仓库、日志、Context Pack、CLI 环境或成员可读配置。 |
| 3 | Cookie 使用 HttpOnly、SameSite=Strict、Path=/；TLS 时 Secure；loopback HTTP 例外需明确限制本机。写请求同时校验 CSRF token。 |
| 4 | 所有请求先校验 Host 的精确地址/端口白名单；浏览器请求校验 Origin 精确匹配，不允许 `*`、null Origin 或反射来源，防跨站与 DNS rebinding。 |
| 5 | Bearer 非浏览器请求可无 Origin，但仍校验 Host 与会话；Cookie 写请求没有合法 Origin 即拒绝；静态导航/无 Origin 只读也不得绕过认证读取业务数据。 |
| 6 | 成员凭据/进程绝不可访问管理员接口；v1 不向成员开放管理员 REST 端点，所有回报走 Run 文件通道，SSE 只向管理员浏览器提供。 |
| 7 | 同 OS 用户的受信任 CLI 并非恶意进程隔离边界；剥离凭据不能宣称抵挡任意同用户攻击，远端或不受信任执行留待独立沙箱设计。 |
| 8 | 默认会话 12 小时，重启/恢复代号不匹配失效；退出仅写 revoked_at。会话令牌只能在首次交换返回，幂等响应及审计不得存明文 token。 |
| 9 | HTML/Markdown 预览移除脚本、事件属性、危险 URL；附件按白名单 Content-Type + nosniff，默认下载，不允许 HTML 附件在管理员源执行。 |

### 7.2 REST API 端点总表（前缀 `/api/v1`）

**公共约定**

| 约束 | 契约 |
|---|---|
| 1 | 下面路径均以 `/api/v1` 开头；所有 ID 使用 URL 编码，不把任意文件路径放入读取接口。除 auth/session 的首次交换外全部要求管理员会话。 |
| 2 | 表中 K=是表示必须 `Idempotency-Key`；所有正式动作还必须 expected_revision/spec 或资源 version；缺失返回 precondition_required。 |
| 3 | `B` 简写为 `{expected_revision, expected_spec_revision}`；`R` 为 `{change_id, revision_id, current_revision, spec_revision}`，仅在相应资源适用。 |
| 4 | 列表统一 `limit`（默认 50，上限 200）、`cursor`，返回 items/next_cursor/read_at_seq；查询条件和 cursor 绑定，越权/失效 cursor 不默默扩大范围。 |
| 5 | 创建返回 201，已提交更新 200，耗时作业返回 202 + job_id；异步状态由相应 GET 查询，不能在仅排队时声称已导出或已停止。 |
| 6 | DELETE 项目/资料/草稿是逻辑移除；唯一物理解绑需明确批准；任何未来物理 purge 均须新增具体审批契约，不开放任意 SQL API。 |

| 方法 | 路径（前缀 /api/v1） | 摘要 | K | 关键请求 → 响应字段 |
|---|---|---|---|---|
| POST | /auth/session | 用户名密码登录换会话 | 否 | username、password（默认内置 admin / admin）→ principal_id、Cookie/token、csrf_token、expires_at；常量时间校验并限速 |
| GET | /auth/session | 当前身份 | 否 | → principal_id、expires_at、service_generation |
| DELETE | /auth/session | 撤销本会话 | 是 | → revoked_at；无数据库行删除 |
| GET | /health | 健康/冷启动/能力 | 否 | → readiness、init_completed_at、data_format_version、SQLite/CLI Probe、degraded_reasons |
| GET | /state | 两页面一致性刷新 | 否 | project_id/task_id、limit → 页面所需实体首屏、聚合计数、harnesses 周期采集快照、read_at_seq、service_generation |
| GET | /harnesses | 获取各 Harness 最新额度与模型快照 | 否 | → items（含 harness、cli_version、available、models 含 reasoning_efforts、quota 含 windows/reset_at/source/plan_type/credits/observed_at） |
| POST | /harnesses/refresh | 立即触发 Harness 额度与模型同步 | 是 | → 刷新后的 items 快照（受会话、Origin、CSRF 与幂等键保护） |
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
| POST | /tasks/{id}/summarize | 汇总组任务的固定子任务交付 | 是 | B、summary、aggregate_refs → R |
| POST | /tasks/{id}/return | 退回交付 | 是 | B、submission_id、reason、required_changes → R |
| POST | /tasks/{id}/accept | 验收/显式越过评审 | 是 | B、submission_id 或 aggregate_refs、override、reason → R |
| POST | /tasks/{id}/cancel | 取消并撤权 | 是 | B、reason、cancel_children ID+版本列表 → R、run_stop_status |
| POST | /tasks/{id}/review | 新建固定目标评审 | 是 | B、submission_id、reviewer_id、appointment_revision_id、assign_review → review_task_id、R |
| POST | /tasks/{id}/inquire | 静态进度/明确唤醒 | 是 | mode=static/wake、member_id、body、wake 时 B → summary、message_id、可选 run_id |
| GET | /tasks/{id}/messages | 协作流/频道/检索 | 否 | member_id、kind、q、before/after cursor → messages、next_cursor |
| POST | /tasks/{id}/messages | 管理员发送结构化指令 | 是 | directive、target_member_id、body、refs、动作所需 B → message_id、R；同动作服务校验 |
| GET | /decisions | 大厅/工作台待决策 | 否 | project_id、task_id、status → proposal、base_refs、version、count |
| POST | /decisions | 手动草案或请求助理起草 | 是 | mode=manual/assistant、task_id 可选、intent/payload、base_refs、assistant 模式可传固定引用 refs → decision_id 或 draft_run_id |
| GET | /decisions/{id} | 候选详情 | 否 | → kind、payload、base_refs、version、status |
| PATCH | /decisions/{id} | 编辑待确认方案/答澄清 | 是 | expected_version、payload/answers → 新 version、pending_confirm；重验 base_refs |
| POST | /decisions/{id}/confirm | L1 确认并执行 | 是 | expected_version、base_refs、confirmation → R 或新草稿；need_clarification 只确认补充内容 |
| POST | /decisions/{id}/reject | 放弃候选 | 是 | expected_version、reason → rejected |
| GET | /members | 全局成员与运行摘要 | 否 | enabled、q → harness/model、能力、池、run 状态、last_seen |
| POST | /members | 新增固定模型成员 | 是 | name、harness、model、pool_id、role_id、can_be_assistant、cli_config → member、version |
| GET | /members/{id} | 成员详情/诊断 | 否 | → 配置摘要、Probe、用量历史、任务摘要 |
| PATCH | /members/{id} | 配置/启停成员 | 是 | expected_version、name/pool/capabilities/enabled → version；拒绝修改 harness/model |
| POST | /members/{id}/probe | 核验 CLI 能力 | 是 | expected_version → probe_id、capabilities/error；不执行业务任务 |
| GET | /quota-pools | 共享池列表 | 否 | → unit、measurement、used/limit、reserved_estimate、reset_at、version |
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

**动作与作业边界**

| 约束 | 契约 |
|---|---|
| 1 | 表单编辑与直接命令均进入同一个 docflow 动作处理器；messages 不得成为无幂等、无版本检查的旁路。 |
| 2 | 历史资料移除、项目归档不等于物理删除；绑定删除的 approval 必须由已认证管理员在显示具体目标/原因/影响后提交，助理不可代确认。 |
| 3 | 耗时备份/导出/Probe 的已接收请求、状态与错误写 runtime_audit，由对应组件恢复未完成作业；不能只存内存 job_id。 |
| 4 | 停止接口由 server 调 runtime，但 runtime 只能撤执行租约和更新 Run 事实，不能自行写 cancelled/accepted。 |
| 5 | taskless 助理 draft Run 没有任务租约，以 policy_version + authorization_change_id + service_generation fencing；它只能提交动作草稿，不能创建 submission。 |

### 7.3 响应信封与 SSE 实时推送契约

| 通道 | 契约约定 |
|---|---|
| **HTTP JSON 统一信封** | 顶层固定 `{ok, data, error, meta}`：`meta` 含 `request_id`、`service_generation` 及查询时的 `read_at_seq`；`error` 含 `code`、`message`、`details`、`retryable`（流式下载、Markdown 原稿下载与 SSE 除外；错误绝不泄露 token、任意绝对文件内容或 SQL） |
| **SSE (`GET /api/v1/events`)** | 仅推送 `outbox_events.topic=sse_broadcast` 的已提交变更，帧 `id` 为 `<service_generation>:<seq>`；每 15s 发送心跳注释；客户端凭 `Last-Event-ID` 断点回放后接实时；代号变化、游标过期或慢客户端溢出下发 `reset_required` 触发前端 `GET /state` 全量重建 |
| **SSE 事件家族** | `project.updated` / `project.binding.updated`、`task.updated` / `draft.updated`、`message.created` / `decision.updated`、`submission.created` / `revision.created`、`member.updated` / `quota.updated` / `role.updated` / `appointment.updated`、`assistant.policy.updated`、`run.updated` / `run.event`、`export.updated` / `backup.updated` / `system.degraded`、`reset_required` |

**SSE 投递与恢复边界**

| 约束 | 契约 |
|---|---|
| 1 | SSE 仅承载 outbox_events.topic=sse_broadcast 的已提交通知；不传完整日志/密钥/对象，不承接成员候选和写命令。 |
| 2 | `id` 为 `<service_generation>:<seq>`；seq 使用 outbox AUTOINCREMENT 全局序号，其他 topic 导致的空隙合法。 |
| 3 | 每 15 秒心跳注释，不推进业务水位；客户端 Last-Event-ID 断点续推，先回放再接实时，使用同一读水位避免接续丢事件。 |
| 4 | 服务端 sse 消费水位只是分发循环进度，不是每个客户端已收到的证明；连接独立从数据库回放，不能直接跳到全局 cursor。 |
| 5 | 重复 event_id 忽略；缓存不足、代号变化、非法/过期游标或慢客户端溢出发送 reset_required 并断开，客户端 GET state 后以 read_at_seq 重建连接。 |
| 6 | 客户端重连使用指数退避和抖动，上限 30 秒；长时间离线/会话失效先恢复认证再全量刷新，不能静默保持旧“已成功”状态。 |
| 7 | v1 不自动删除 outbox；将来保留期清理仍需数据库删除审批，清理后的最早可重放水位必须明确记录。 |

| 信封字段 | 含义 |
|---|---|
| `schema_version / event_id / seq / service_generation / type / cause_id / occurred_at` | 协议版本、全局事件身份与顺序、实例代号、类型、稳定来源及发生时间 |
| `aggregate / data` | `aggregate` 含 type/id/revision；`data` 仅承载下表刷新所需字段与固定引用 |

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

**幂等提交与未知副作用**

| 约束 | 契约 |
|---|---|
| 1 | 下载与 SSE 是信封例外，握手前错误仍使用 JSON；所有错误不暴露 token、任意绝对文件内容或 SQL。 |
| 2 | 幂等摘要不含 CSRF/会话 token；同 principal 同 key 请求回放原已提交状态码与响应，不能因重试时版本已变而重复执行。 |
| 3 | 幂等检查在认证之后、业务基线检查之前；业务结果与 completed 记录同事务，事务失败不留成功记录；副作用由持久授权去重触发。 |
| 4 | 外部 CLI 无法提供 exactly-once：授权 Run 已创建但是否启动不明时进入 unknown，不能仅靠重投 outbox 再启动一次。 |
| 5 | 唤醒消费者先以 CAS 将 queued 改为 starting 并记录启动尝试，再启动进程；重复唤醒只查同 authorization_key，不新建 Run。 |
| 6 | 若在 starting 与记录进程身份之间崩溃，恢复必须判为待核验，不能按“尚无 PID”自动重启；确认未启动/已终止后由管理员新授权。 |

### 7.4 标准错误码映射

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

### 7.5 v2 预留扩展边界

| v2 扩展方向 | 复用的 v1 架构底座 | 必须另行设计的新增前提 |
|---|---|---|
| **PK 独立分支 + PR 对比** | 固定输入、`submissions`、异构评审与管理员裁决 | 业务仓 Git 分支隔离与合并授权，不改变 SQLite 内部业务权威 |
| **云端 MCP/HTTP Agent** | `CandidateSubmitter`、`domain` DTO、幂等与 fencing | 远端身份认证、传输加密、大对象上传、云端沙箱与停止语义 |
| **托管版本化 Skill 包** | 任命与 Context Pack 固定版本引用 | Skill 包身份、内容哈希、跨 Harness 加载兼容与授权 |
| **L2/L3 自动流转** | `docflow` 动作门禁、`assistant_policies`、`changes` | 明确预授权边界、预算上限与人工接管，v1 严禁启用 |
| **移动端 / PWA** | REST API、SSE 事件、主题与会话客户端 | 离线只读缓存标注与冲突处理，离线不提交正式状态 |

### 7.6 双页面交互覆盖契约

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

原型展示标签与占位数据不是协议；v1 创建成员只接收 `codex`/`antigravity`，`claude`（Claude Code，暂缓）、OpenCode 等仅留作后续扩展，不能按原型假数据增加业务状态。
