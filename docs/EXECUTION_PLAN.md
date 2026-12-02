# 星河（Xinghe）v1 详细执行计划（P0–P2）

> 本文档为星河 v1 的研发落地执行计划，所有架构边界、模块分层、表语义与接口契约严格遵循唯一事实真相 [ARCHITECTURE.md](./ARCHITECTURE.md) 与工程规范 [AGENTS.md](../AGENTS.md)。本文聚焦 **P0 → P1 → P2** 逐项可执行任务包、实机验收门槛，以及工程落地所需的 SQLite Migration DDL、Go 接口签名与协议 JSON 测试夹具。

---

## 1. 阶段总览与通用交付红线

| 阶段 | 核心目标 | 里程碑可运行形态 | 前置阶段 |
|---|---|---|---|
| **P0：最小安全底座** | 可持久化、可停止、可恢复的 Go + SQLite + Windows 双 CLI 核心骨架 | 单实例启动、纯 Go SQLite 建表、手动任务发布、Windows 双 CLI 进程树安全启停、Backup API 备份恢复全部实机跑通 | 无 |
| **P1：无助理单任务全闭环** | 完整支持项目/目录绑定、成员/任命、两态目录快照、方案 A 文件回收、只读导出与双页面基础 Web UI | 不依赖任何助理，分别用 Codex CLI 与 Antigravity CLI (agy) 实机走通「无目录」与「有目录」单任务发布 → 执行 → 交付 → 验收全闭环 | P0 全部过关 |
| **P2：星型协作、异构评审与 L1 助理** | 完整 5+3 星型硬拦截、Context Pack 裁剪、任务 DAG、独立副本异构评审、L1 助理澄清/提案/热切换、共享额度池与全量前端交互 | 实机跑通「助理起草 → L1 确认 → 方案 → 实现 → 冻结副本异构评审 → 退回/验收」完整多 Harness 协同闭环 | P1 全部过关 |
| **P3（后续衔接）** | 发布质量加固：长稳与大目录压测、慢 SSE 客户端、全量故障演练与安装体验（不在 P0–P2 范围展开） | 达到对外发布质量基线 | P2 全部过关 |

### 通用交付红线（每个任务包收尾必查）
1. **依赖红线**：Go 包导入严格符合 `ARCHITECTURE.md §2.2` 19 条无环依赖，由自动化测试强拦截反向或跨层 import。
2. **代码精简红线**：遵守 `AGENTS.md §8`，每次提交前清理因改动产生的死代码、过期注释与临时文件，通过 `go build ./...`、`go vet ./...`、`go test ./...` 与前端 `tsc --noEmit` / `vite build`。
3. **删库审批红线**：遵守 `AGENTS.md §4`，严禁在迁移、初始化、测试清理或业务代码中暗含未批准的删库/删表/清空行为。
4. **实机验证红线**：Windows 环境下的纯 Go SQLite、Codex CLI、Antigravity CLI (agy)、Job Object 与目录快照必须实机跑通，不得仅用 mock 替代。

---

## 2. P0 详细执行计划：可持久化、可停止、可恢复的最小底座

### 2.1 任务包拆解

| 编号 | 任务包 | 涉及目录 / 文件 | 具体实施动作 | 依赖 | 验收标准 |
|---|---|---|---|---|---|
| **P0-1** | `domain` 对齐与依赖防环测试 | `internal/domain/`、`internal/*_test.go` | ① 同步更新 `internal/domain/types.go`：将 BusinessState 权威存储注释改为 SQLite，保留 7 个 BusinessState、8 个 RunState、L1/L2/L3、DirectiveKind、ReportKind 的现有字符串值；将 `ErrFileScopeWarning` 替换为 `ErrFileScopeViolation = "file_scope_violation"` 并清理引用，移除无契约的 `ErrPublicationPending = "publication_pending"`，补齐 `ARCHITECTURE.md §7.4` 全部标准错误码及核心 DTO（`Candidate`、`CommandContext`、`CommitResult`、`Fence`、`ObjectRef` 等命名字段结构体）；② 新增 `go/parser` 包依赖测试，强校验 19 条单向依赖，拦截任何越权导入 | 无 | `go test ./internal/domain/...` 及依赖门禁测试全绿；构造违规 import 必报错 |
| **P0-2** | 纯 Go SQLite 驱动与内核核查 | `go.mod`、`internal/store/`、`scripts/` | ① Go 1.26 基线，锁定纯 Go `modernc.org/sqlite v1.63.0`（内嵌 SQLite 3.54.1）与 `modernc.org/libc v1.80.1`；② 通过 `runtime.Version()` / `debug.ReadBuildInfo()` 记录工具链与模块版本，实测 `sqlite_version()` / `sqlite_source_id()`；③ WAL-reset 修复门禁先验版本再精确匹配受审完整源码身份白名单，未知版本默认拒绝；④ Connector 逐连接设置并读回 WAL/FULL/外键/5000ms 超时，读池另验 query_only；⑤ 私有 Online Backup API 分批备份、取消与有界 BUSY/LOCKED 重试，目标必须不存在，失败产物保留 | P0-1 | Windows Go 1.27.4、`CGO_ENABLED=0` 离线构建及测试；完整 SQLiteProbeReport 记录 Go/模块版本、3.54.1/source_id、真实备份完整性探测与 PRAGMA；活跃 WAL 写入与打开读快照下备份数据一致；伪造/未审源码身份 fail-closed |
| **P0-3** | 非破坏性 Migration、单实例锁与冷启动 | `internal/store/migrations/0001_init.sql`、`internal/store/init.go`、`cmd/xinghe/main.go` | ① 将**附录 A** 完整 27 张表 + 12 索引 + 14 不可变触发器写入 `0001_init.sql` 并校验 checksum；② 实现 Windows/POSIX OS 独占锁 `.xinghe/xinghe.lock`；③ 实现冷启动 5 步（锁 → 建目录 → 非破坏性迁移 → 幂等种子 `P-inbox` 与 4 份角色模板 + L1 无助理策略 → 递增 `service_generation`、初始化 `outbox_cursors` 三水位、落 `init_completed_at`） | P0-2 | 任意步骤中断重启无重复种子/版本；双实例同开必拒绝第二个；触发器成功拦截对 7 张只追加表的 UPDATE/DELETE |
| **P0-4** | 受约束 `TxStore`、`ObjectStore` 与最小幂等/Fencing | `internal/store/`、`internal/docflow/` | ① 实现**附录 B** 的 `TxStore`、`ReadRepository`、`TxRepository`、`ObjectStore`、`OutboxStore`（严禁向上层暴露 `*sql.DB`）；② 实现 `objects/{sha256}` 同卷临时文件 → 流式 SHA-256 → `Flush`/`Sync` → 原子落位（含 Windows 持久化落盘验证）；③ 实现 `idempotency_records` 与 `lease_epoch` + `service_generation` 双重 fencing；④ 编写最小 `docflow` 手动发布任务与读原稿单元测试 | P0-3 | 同键重试返回原结果，异体同键返回 `409 idempotency_conflict`；旧 epoch/旧代候选被拒；对象落盘失败时库内零引用 |
| **P0-5** | Windows 双 CLI 原生适配与 Job Object 进程树 | `internal/runtime/adapter_*.go`、`internal/runtime/job_windows.go` | ① 实现**附录 B** `CLIAdapter` 的 Codex CLI 与 Antigravity CLI (agy) 适配器；② Windows 解析真实 `.exe` 或固定 `node.exe + JS`（跳过 `.ps1` shim），参数数组 + `stdin` 传长提示 + 并发 drain 双流；③ `suspended` 创建进程加入 `kill-on-job-close` Job Object 后 `resume`，记录 PID + 创建时间 + Job 身份；④ 先用多级子孙测试进程实测超时强杀，再分别对真实 Codex CLI 与 Antigravity CLI (agy) 跑通只读 `Probe` 与短调用 | P0-1 | 中文/空格路径、长 `stdin`、超时取消、孙进程零残留全部实机通过；无法纳管即启动失败，无法确认即置 `unknown` |
| **P0-6** | 管理员独立会话、安全中间件与最小 HTTP 切片 | `internal/server/`、`cmd/xinghe/main.go`、`web/src/` | ① 实现一次性受保护本机启动凭据交换 `POST /api/v1/auth/session`、`GET/DELETE /auth/session`（Cookie `HttpOnly; SameSite=Strict; Path=/` + CSRF，或 Bearer；TLS 使用 Secure）；② 强制精确 `Host` 白名单与 `Origin` 校验（防跨站与 DNS rebinding）；③ 暴露受认证的 `GET /api/v1/health`、最小草稿保存/手动发布/原稿读取接口；提供 `web/src/` 无成员/无助理配置的最小大厅和草稿保存入口；④ `cmd/xinghe` 完成装配根组装 | P0-4, P0-5 | 无会话访问返回 `401`；非法 `Host`/`Origin`/缺失 CSRF 返回 `403`；未配置助理和成员可启动大厅、保存不完整草稿；受控预置身份可验证发布/读取；测试一次性凭据重放、Cookie 无 Origin/CSRF、非法 Host、换代失效与 CLI 环境/句柄无管理员凭据 |
| **P0-7** | SQLite Backup API 一致性备份与新位置恢复 | `internal/store/backup.go`、`internal/server/backup.go` | ① 使用 SQLite Backup API 生成独立数据库快照，**基于备份库**遍历全部对象引用递归复制并验哈希，写出 `manifest.json`；② 实现恢复至**新位置**（校验库完整性/`foreign_key_check`/对象闭包 → 非破坏性升级 → 递增 `service_generation` → 撤销旧会话与旧租约 → 旧 Run 标 `unknown`） | P0-4, P0-6 | 活跃写入期间备份可成功恢复到新目录；旧 token 与旧租约立即失效；原库文件字节零改动 |

P0-2 受审源码身份（版本号本身不足以放行）：
- `3.54.1` → `2026-10-16 14:45:20 555e07ef33f69a0957d24d8e555b702464a131d6f1607f4c3c1e4551e8e6ca76`
- `3.51.3` → `2026-03-13 10:38:09 737ae4a34738ffa0c3ff7f9bb18df914dd1cad163f28fd6b6e114a344fe6d618`

`OpenOptions.BackupProbePath` 可指定启动探测的新文件位置；不指定时 `BackupAPIAvailable=false`，调用 `ProbeBackupAPI` 完成真实备份及 integrity_check 后才标为 true。所有探测文件保留供审阅。

P0-2 本次实机记录：Go `go1.27.4 windows/amd64`，`CGO_ENABLED=0`，`GOTOOLCHAIN=local`；驱动 `modernc.org/sqlite v1.63.0`（`modernc.org/libc v1.80.1`），内核 `3.54.1` 与上述完整 `source_id` 精确一致；`WALResetFixVerified=true`、真实探测后 `BackupAPIAvailable=true`；PRAGMA 实测 `journal_mode=wal`、`synchronous=2`、`foreign_keys=1`、`busy_timeout=5000`，读连接 `query_only=1`。主机实测 `go mod tidy`、`go build ./...`、`go vet ./...`、`internal/store` 详细测试与全仓测试（含 19 条 DAG 门禁）全部通过。

P0-4 已实现（2026-11-29）：`store.DB` 实现附录 B 的 `TxStore`、`OutboxStore`，仓储仅在回调期间有效；写事务内执行 principal 隔离的幂等门禁、期望版本核查、任务租约/无任务助理 fencing，并汇总提交结果。`store.NewObjectStore(dataDir)` 使用同卷临时文件、SHA-256 校验和不覆盖原子落位；Windows 使用 `MoveFileEx(MOVEFILE_WRITE_THROUGH)`，POSIX 使用硬链接发布及目录同步。`docflow.NewService(tx, objects)` 提供 `SaveTaskDraft`、`PublishManualTask`、`ReadRevision`、`ReadTask`，附件 I/O 在事务前完成。草稿保存的 `TaskDraft.Version` 表示目标新版本（创建为 1）；关联发布使用 `DraftID + DraftVersion` CAS，任务 ID 与正式版本 ID 在事务内生成。非文档版本通过 `VersionExpectation.Target/Version` 表达，`Version=0` 要求目标尚不存在；草稿只读查询使用 `AuthorityQuery.TaskDraftID`。完整 YAML 受控分区编辑仍属 P1-1。

P0-5 实现记录（2026-11-30）：`runtime.NewAdapter(harness, pm)` 提供 Codex / Antigravity 适配器，其他 Harness 返回 `unsupported_capability`。`ProcessManager` 原生启动、并发 drain、上下文取消和 `StopTree` 共用 Windows Job Object；`Wait` 等待主进程与整棵树结束，单流超过 8 MiB 继续 drain 并返回 `payload_too_large`，`Forget` 仅释放已确认停止的结果。`NormalizeResult` 校验调用方提供的协议 `CLIOutput.ResultJSON`，不会把厂商 stdout 自动当成交付，也不会持久化对象或授予权限；文件回收与对象验证继续由 P1 完成。Windows 自举测试覆盖三级子孙强杀、中文空格目录、长 stdin、双流、凭据及非标准句柄隔离。主机侧实测 `XINGHE_LIVE_CLI_TEST=1` 通过：`codex`（`codex-cli 0.172.0`，解析原生 `node.exe + codex.js` 入口，`SupportsSchema=true`、`SupportsStdin=true`）Probe 与短只读调用实机通过；本机尚未安装 `agy`（日志显式跳过，待安装 `agy` 后补跑双 CLI 勾选）。

P0-4 实机验证：Go `go1.27.4 windows/amd64`、`GOTOOLCHAIN=local`、`CGO_ENABLED=0` 下，`go build ./...`、`go vet ./...`、`go test -v -count=1 ./internal/store/... ./internal/docflow/...`、`go test -count=1 ./...` 全部通过，包含 19 条 DAG 门禁。新增数据库测试使用独立临时目录并保留数据库，日志记录位置，不自动删库；没有修改初始迁移或新增删除路径。

任务包中的新路径是计划交付位置，不表示已有文件；每包同时交付对应目录的 `*_test.go` 或前端测试。P0-4 的事务提交必须包含 changes、幂等结果和 outbox，并验证 exporter/sse/runtime_wakeup 三个独立 CAS 连续水位；失败整体回滚。删除拒绝测试仅在明确审批的隔离测试对象上执行，不对运行库试删，也不自动清理数据库。

P0-7 已实现（2026-11-30）：`store.BackupManager` 复用 Online Backup API，只读打开备份库完成完整性、外键与递归对象闭包核验，按 SHA-256 排序生成并持久化完成清单；失败产物保留。Windows 备份目录使用当前服务账号独占的可继承 DACL。恢复仅接受独立的新位置或空目录，解析 Windows junction/大小写别名后拒绝双向目录重叠；先验库及对象，再持有目标独占锁复制并复用 Bootstrap 换代、撤会话/租约、保留未知 Run 的目录锁，现服务不切换。备份请求返回 `202 queued`，审计和接受响应原子持久化；恢复请求在本次核验执行结束后返回 `202 completed` 及新代号，同键精确重放，未决恢复不自动重做。备份查询结合审计与磁盘清单，旧代中断作业显示失败。所有接口经管理员认证和既有 Host/Origin/CSRF/幂等门禁。新增测试数据库与失败备份保留在测试日志记录的临时目录，不自动删除。

P0-7 实机验证：Go `go1.27.4 windows/amd64`、`GOTOOLCHAIN=local`、`CGO_ENABLED=0`；SQLite `3.54.1`、驱动 `modernc.org/sqlite v1.63.0`，完整 source_id 与 P0-2 受审值一致。`go build ./...`、`go vet ./...`、store/server 详细测试及全仓测试（含 19 条 DAG 门禁）通过；本次修改文件 gofmt 干净，未改动的 `internal/runtime/doc.go` 保留原格式差异。Windows junction 与大小写别名用例通过；普通 symlink 创建因系统权限不可用，测试已记录。其余 P0 退出项仍须按各自实机证据单独确认。

### 2.2 P0 退出门槛
- [ ] Windows 无 CGO 构建通过，且留存 `go version`、驱动版本、`sqlite_source_id()` 的 WAL-reset 修复核验记录。
- [ ] 冷启动中断重入测试、双实例锁互斥测试、7 张不可变表触发器测试、19 条依赖 DAG 测试全部通过。
- [ ] 同键重放、异体冲突 409、对象落盘失败零脏引用、旧代/旧 epoch 拒绝测试全部通过。
- [ ] Windows 实机验证 Codex CLI 与 Antigravity CLI (agy) 原生入口、中文空格路径、长 `stdin` 与 Job Object 孙进程清理。
- [x] 一致性备份与新位置恢复演练实机通过（P0-7；活跃 WAL、递归闭包、换代失效、保锁、原主库文件哈希不变及 HTTP 幂等已验证）。

---

## 3. P1 详细执行计划：无助理完整单任务交付闭环

### 3.1 任务包拆解

| 编号 | 任务包 | 涉及目录 / 文件 | 具体实施动作 | 依赖 | 验收标准 |
|---|---|---|---|---|---|
| **P1-1** | 项目、目录绑定、角色任命与受控文档序列化 | `internal/docflow/`、`internal/store/` | ① 实现项目 CRUD/归档（护住 `P-inbox`）、共享资料版本管理、`project_bindings` 读写与**显式审批解绑**（校验 `approval` 载荷并写审计）；② 实现角色模板与任命发布/撤销；③ 引入正式 Go YAML 序列化器，实现 `task.md` 规格区/受控摘要区分区渲染与修订 Diff 计算 | P0-6 | 带引号/换行的字段经 YAML 往返解析无损；资料升版不改变已发布任务固定输入；无批准解绑返回 `403 deletion_approval_required` |
| **P1-2** | 成员固定模型、任务草稿与 `outbox` 唤醒调度 | `internal/member/`、`internal/docflow/`、`internal/runtime/scheduler.go` | ① 实现成员注册/启停/`Probe`（拒绝修改既有 `harness`/`model`）；② 实现 `task_drafts` 不完整保存、校验发布与 `assign`（递增 `epoch` 写 `task_leases` 与 `runtime_wakeup` `outbox`）；③ 实现 `runtime` 唤醒消费循环（CAS `queued → starting` 防重复启动，按 `authorization_key` 去重） | P1-1 | 重投同一 `outbox` 事件不新建第二个 Run；`starting` 崩溃重启标 `unknown` 绝不盲目重跑 |
| **P1-3** | 两态业务目录快照引擎与重叠路径单写锁 | `internal/runtime/snapshot.go`、`internal/runtime/lock.go` | ① 实现 Windows 路径规范化（realpath/短路径/junction/大小写）与事务内祖先/后代重叠路径 `workdir_locks`；② 实现冻结过滤策略（硬排任意层级 `.git` 与 `.xinghe/` + 敏感路径拒收 + 项目自定义排除 + 成熟匹配库纯文件解析 `.gitignore`）；③ 实现预算护栏（文件数/单文件/总量/耗时）与读取前后一致性复查；④ 实现 `W0 → W1` 全量对比（增/删/改/重命名/权限/二进制）+ `file_scope` 越界门禁 + 文本 `diff.patch` 生成与对象持久化 | P1-2 | 嵌套父子目录并发写被 `409 workdir_locked` 拦截；普通文件夹与 Git 仓库走同一套快照；越界改动阻断交付且不自动回滚现场；symlink 逃逸与超预算均返 `snapshot_aborted` |
| **P1-4** | 方案 A 文件回收协议与六项交付门禁 | `internal/runtime/collector.go`、`internal/docflow/delivery.go` | ① 实现 Run 隔离目录 `drafts/{run_id}/{in,out,events}/` 初始化与路径安全校验；② 轮询原子事件 `events/{seq}.json`（缺号等待、同号异字节 409、`help_block` 即停进程树并持久留证）；③ 进程树结束后回收 `out/result.json` + `out/report.md`（使用**附录 C.1/C.2** 结果/事件夹具，先建立样例 ID 的任务、任命、Run、租约引用，逐字节核验 UTF-8 `hello\n` 报告；负例见 §3.3），经注入的 `CandidateSubmitter` 交 `docflow` 跑完六项交付门禁；④ 有副作用 Run 格式损坏直转人工核验不重跑；实现 `POST /runs/{id}/resolve` 处置 `unknown` | P1-3 | 退出码 0 但缺报告/哈希错/租约过期均被拒；`help_block` 退出后阻塞标记不被 `exited` 清除；`unknown` 未给核验证据不得释放目录锁 |
| **P1-5** | 退回、验收、取消、补充与单向历史导出 | `internal/docflow/actions.go`、`internal/store/exporter.go` | ① 完整实现 `supplement`（改规格增 `spec_revision` 撤旧租约）、`return`、`accept`、`cancel`（取消优先 + `cancel_children`）；② 实现 `store` `outbox` 单向导出器（原字节写 `exports/` + 原子替换 `manifest.json`）与 `POST /exports/full` 完整导出作业 | P1-4 | 取消与交付并发竞争最终一致且不删已存历史；导出目录外部篡改被检测但不回灌；完整导出对象哈希全核验通过 |
| **P1-6** | REST 核心接口与 SSE 断点续推 | `internal/server/` | ① 对齐 `ARCHITECTURE.md §7.2` 补齐 P1 全部 REST 端点，以附录 C.3 验证成功/错误信封和 SSE 帧、统一 JSON 信封与错误码映射；② 实现 `GET /api/v1/events` SSE（`<service_generation>:<seq>`、`Last-Event-ID` 独立回放后接实时、15s 心跳、过期/换代下发 `reset_required`）；③ 实现脱敏分页 `GET /runs/{id}/logs` 与受权 `GET /artifacts/{hash}` | P1-5 | SSE 断线重连零漏事件；换代发 `reset_required`；未提供有效引用上下文猜对象哈希返回 `403` |
| **P1-7** | `web/` 双页面基础前端闭环 | `web/src/` | ① 按 `prototype/launcher.html` 与 `prototype/workbench.html` 拆建 React + strict TS 组件与浅/深/跟随系统语义 Token；② 实现 `api` 客户端（会话/CSRF/幂等键）与 `events` SSE 客户端；③ 打通大厅建项目/绑目录/建成员/发任命与工作台单任务新建/发布/协作/文档/交付/验收/取消闭环 | P1-6 | `tsc --noEmit` 与 `vite build` 零错；无助理时浏览器可端到端操作并实时收到 SSE 刷新；浅/深模式无硬编码色值 |

P1-1 已实现（2026-11-30）：`docflow` 提供项目归档/恢复、目录绑定与显式审批解绑、共享资料、角色和任命版本服务；绑定门禁在事务内拒绝活跃/unknown Run，Windows junction/大小写别名复用真实路径解析并拒绝与运行数据目录重叠。`yaml.v3` 生成五类正式文档，任务发布统一重建受保护头部与规格/摘要分区；草稿原稿不再绕过正式序列化。`ComputeRevisionDiff` 对固定版本计算字段、分区与 unified diff。共享资料和任命更新不追改任务的固定引用；旧种子以只读方式兼容，历史原文与哈希不改写。REST 端点接入仍属于 P1-6。

P1-2 已实现（2026-11-30）：`member` 提供固定 harness/model、CLI 配置及额度纯策略；`docflow` 提供成员创建/查询/版本 CAS 更新、独立 assign 与原子 Publish+Assign，复用已有任务草稿服务。分配在单事务内裁决依赖、任命、额度与存活 Run，写新 revision、消息、租约、queued Run 和独立 cause_id 的三路 outbox。`WakeupScheduler` 通过注入的 `RunLauncher` 在 queued→starting CAS 提交后启动，持久化进程身份；明确未启动记 failed，无法确认记 unknown，不释放目录锁。Ack 重投、starting 崩溃换代、取消/失效租约延迟唤醒均有 SQLite 集成测试；目录快照与回收器接入仍属于 P1-3/P1-4，REST 装配仍属于 P1-6。CLI 凭据仅允许 `env:NAME` / `keyring:NAME` 符号引用，不允许管理员凭据引用或参数覆盖固定模型。

P1-3 已实现（2026-11-30）：`store.ApplyRuntime` 在写事务内检查所有占用目录的父子重叠，并以持有 Run、epoch、service_generation 和终态校验释放；`runtime` 提供目录锁管理器、纯文件冻结过滤、双遍完整性快照、全量 Diff 与双路径 `file_scope` 门禁。敏感及排除文件仅存变化指纹；过滤源变化返回 `input_changed`，越界保留现场。Windows 实测覆盖 junction/大小写别名并发锁、unknown/过期租约持锁、普通/Git 目录同管道、预算与扫描中增删改故障注入；普通 symlink 用例因主机权限不足跳过，junction 逃逸与硬链接拒收已通过。对象与清单接口供后续 P1-4 回收流程接入，不代表 P1 全部退出门槛已满足。

P1-4 已实现（2026-11-30）：方案 A 回收器绑定服务端 Run 草稿根，校验祖先 reparse point 与根内目录句柄身份；连续回收事件，缺号等待、原字节重放去重、冲突/跨成员拒收并审计，`help_block` 经注入回调持久阻塞并停止进程树。最终结果逐字节验证报告/附件并落对象，有目录时验证冻结过滤源、采集 W1、检查全量范围后交 `docflow`；有副作用 Run 回收失败进入 `unknown`，保留锁、审计与现场，不自动重跑。交付事务终验六门禁，原子写报告、submission、受控摘要、状态与 outbox；重放不重复交付，blocked/failed 不激活交付，完成后释放租约与目录锁。`ResolveUnknownRun` 要求管理员、unknown 期望态及可读核验证据，未通过不放锁。测试直接读取附录 C.1/C.2，报告原字节为 UTF-8 `hello\n`（6 字节）；包含六门禁、失败回滚、重放、Windows junction、替换文件身份与有 workdir 的 W0→Run→W1→回收→docflow 装配闭环；Windows 实机 build、vet、专项及全仓测试（含 19 条 DAG 门禁）、diff 检查通过；gofmt 仅保留未改动的 `runtime/doc.go` 例外，普通 symlink 因权限不足跳过，真实 CLI 探针未启用。HTTP resolve 路由与常驻回收调度装配随 P1-6 接入，此记录不代表 P1 全部完成。

P1-5 已实现（2026-11-30）：`docflow/actions.go` 提供 supplement/return/accept/cancel 管理员动作，事务内复核 revision/spec、追加历史、消息与独立导出/SSE outbox；改规格撤租约并标停 Run，解阻须显式证据，退回保留交付并停旧评审，验收核对固定交付/聚合集合及递归对象，override 理由入 changes。取消仅处理显式列出的后代，各任务独立 change 同事务提交；unknown 保留目录锁，停机经可选接口在提交后尽力通知，失败不撤销业务结果，停机诊断随幂等结果保存。`store/exporter.go` 实现按固定版本归属的原字节增量导出、原子 manifest 与成功落盘后 CAS 水位；篡改/缺失写审计且不回灌。完整导出以单个 SQLite 读快照收集历史与递归固定引用，复制并核验对象，支持全库/项目范围及异步作业；项目包包含其引用的固定外部材料。测试覆盖故障注入③④⑧、显式子任务取消、阻塞保持、override 留证、导出路径阻断恢复、篡改、对象缺失/损坏及作业生命周期。Windows build、vet、指定包及全仓测试、19 条 DAG、改动文件 gofmt 与 diff 检查通过；未新增依赖或数据库删除操作。HTTP 路由及常驻导出消费循环装配仍由 P1-6 接入；未勾选 P1 退出门槛，不代表真实 CLI/断电演练已完成。

P1-6 已实现（2026-12-01）：补齐 P1 全部 REST 端点（`/state`、`/health`、`/exports/full*`、`/projects*` 含绑定显式审批解绑与共享资料、`/roles*`、`/appointments*`、`/members*` 含不可变模型校验与受控 `/probe`、`/tasks*`、`/drafts*`、`/revisions*`、`/diff`、`/submissions*`、`/artifacts*` 与 `/runs*`），保持统一 JSON 信封、幂等与 `read_at_seq`/`service_generation` 一致快照元数据。`GET /artifacts/{hash}` 强制经 `ReferenceClosure` 核验 `submission_id`/`revision_id` 引用上下文，无上下文或猜未引用哈希返 `403 forbidden`，响应降级为 `application/octet-stream` + `nosniff` + `attachment`。`GET /runs/{id}/logs` 经路径安全与重解析点核验只读受控日志目录并逐行脱敏分页；`GET /api/v1/events` SSE 严格对齐附录 C.3，先注册有界订阅再从数据库独立回放无隙接实时，覆盖跨 topic 空隙、慢客户端隔离溢出、非法/过期/换代游标 `reset_required`、心跳不推进水位与会话撤销断开。`runtime/executor.go` 与 `cmd/xinghe/wiring.go` 完成 `docflow`/`runtime`/`store`/`server` 组合根装配与后台三路 outbox 消费循环。Windows build、vet、全仓测试（含 19 条 DAG、SSE 契约与全端点测试）、gofmt 与 diff 检查通过；未新增依赖或未批准 DB 删除操作，前端闭环与实机双 CLI 退出门槛随 P1-7 推进。

P1-7 已实现（2026-12-01）：`web/src/` 拆分大厅、三栏工作台及共用组件，接入项目与目录、共享资料、成员与任命、草稿发布、任务动作、文档 Diff、交付与运行诊断、备份和完整历史导出。双页共享 Cookie 会话、CSRF 与幂等写入、哈希路由、单一 SSE 连接和 `/state` 重建，支持浅色、深色和跟随系统。解绑提交前要求确认目录、原因和版本。预览只渲染消毒后的 Markdown，附件下载绑定固定引用。TypeScript、Vite 构建、Node 10 项测试、Go 全仓测试及主题色静态检查通过。本机通过 Vite 代理对真实后端验证了无助理草稿发布、SSE、补充与取消、版本冲突、受权附件下载及备份导出。当前环境的浏览器访问审批拦截了实际页面交互、布局与浏览器交付验收验证。

### 3.2 P1 退出门槛与故障注入验收矩阵
- [ ] **双 CLI 实机双态闭环**：分别用真实 Codex CLI 与 Antigravity CLI (agy) 完成「无目录」和「有目录（含普通目录与既有 Git 仓各 1 次）」的 `发布 → 执行 → 交付 → 验收`，禁止仅用 mock 替代。
- [ ] **8 类必测故障注入全绿**：① 对象落盘后崩溃；② 事务成功后断连丢回包；③ 导出目录失败重试；④ 已引用对象缺失阻断；⑤ 扫描超预算/扫中文件变化；⑥ 运行中修改 `.gitignore`；⑦ `file_scope` 越界与 symlink 逃逸；⑧ 取消与交付并发竞争。
- [ ] **零未批准 DB 删除**：审查全仓 SQL 无暗含 `DELETE`/`TRUNCATE`/`DROP`（除经显式审批的目录解绑）。
- [ ] **备份恢复复测**：含真实任务对象与交付快照的备份在新位置完整恢复通过。


### 3.3 P1 可派发契约测试补充

| 责任包 / 测试位置 | 输入与步骤 | 必须断言 |
|---|---|---|
| P1-3 · `internal/runtime/*_test.go` | 普通目录/Git 仓各构造二进制、删除、重命名（含大小写）、权限/类型变化；冻结策略后修改排除源；租约超时及 unknown 后尝试同/父/子目录启动 | 全量清单准确，HEAD 不参与裁决；策略变更阻断；未确认停止不释放锁、不二次启动、不自动回滚现场 |
| P1-4 · `internal/runtime/*_test.go`、`internal/docflow/*_test.go` | 从 C.1/C.2 派生缺报告、重复 JSON 键、错误 hash/size、旧 epoch/代号、过期租约、非零退出 completed、事件缺号/同号同字节/异字节、无 deliver 最终结果、blocked/failed、根外路径与替换句柄负例 | 六门禁独立阻断；重放无第二 submission；缺号不越过；help_block 在退出/登录/进度后仍保留，只有显式解阻清除 |
| P1-6 · `internal/server/*_test.go`、`web/src/` 测试 | C.3 信封/SSE；回放接实时同时提交新事件，重复 event_id、topic 序号空隙、非法/过期游标、慢客户端溢出、换代及会话失效 | 不漏事件；客户端独立水位、去重、reset 后以 state.read_at_seq 接续；指数退避抖动上限 30s；错误可见且不保留虚假成功态 |
| P1-7 · `web/src/` 测试 | 无助理冷启动、草稿/发布/交付/验收，展示缺对象/锁冲突/存储错误 | 两页面浅深主题可读；HTML/Markdown 脚本、事件属性和危险 URL 被消毒，HTML 附件不能同源执行 |

---

## 4. P2 详细执行计划：星型协作、固定评审与 L1 助理闭环

### 4.1 任务包拆解

| 编号 | 任务包 | 涉及目录 / 文件 | 具体实施动作 | 依赖 | 验收标准 |
|---|---|---|---|---|---|
| **P2-1** | `star` 5+3 通信硬拦截与静态/唤醒询问 | `internal/star/`、`internal/docflow/messages.go` | ① 落地 5 类指令 + 3 类回报的完整方向与身份校验；② 在 API `target`、文件事件 `target`、消息正文定向 `@` 解析三处统一拦截跨成员互联（返 `forbidden_cross_member` 并写 `runtime_audit`）；③ 实现 `inquire_static`（直读库内状态/进度，0 CLI 唤醒）与 `inquire_wake`（独立只读唤醒 Run，禁生成交付） | P1-6 | 三条入口成员互 `@` 100% 拦截；`inquire_static` 实测 CLI 进程启动数为 `0`；Web 管理员不可伪造 `sender_type=member` |
| **P2-2** | Context Pack 严格打包器 | `internal/star/context_pack.go`、`internal/runtime/context.go` | ① 按 `ARCHITECTURE.md §5.2` 精确打包固定版任务、任命/角色、显式选定共享资料与方法文档、授权上游交付与本成员往来摘要；② 强制剥离其他成员私聊、无关任务、管理员会话与凭据；③ 实现 token 预算裁剪（优先省无关历史，必备固定输入不足则拒启返 `input_changed`）；④ 校验协议指令与不可信资料分段隔离 | P2-1 | 成员隔离目录内不含其他成员消息或未授权项目资料；凭据扫描检查零泄露 |
| **P2-3** | 任务 DAG、父子编排与跨项目移动 | `internal/docflow/dag.go`、`internal/docflow/tasks.go` | ① 实现 `depends_on` 存在性/防环/禁祖先校验与批量拆解事务；② 落地 `group`（纯编排汇总父任务）、`acceptance`（管理员裁决节点）与子任务规则（`execution` 等上游 `accepted`，`review` 等上游 `submitted`）；③ 实现 `PATCH /tasks/{id}` 整棵子树跨项目移动（校验无存活 Run、重检依赖与目标绑定） | P2-1 | 构造自环/间接环/祖先依赖均被拒；子任务完成不自动验收父任务；L1 下上游验收只标可分配不自动派工 |
| **P2-4** | 固定快照异构评审与独立副本引擎 | `internal/runtime/review_copy.go`、`internal/docflow/review.go` | ① 实现 `POST /tasks/{id}/review`（强制评审人非作者、`file_scope: []`、绑定 `target_submission_id`）；② 从已提交 `W1` 清单 + `objects/{sha256}` 在 Run 输入区重建**只读审查副本**与**独立可写测试副本**并核验哈希；③ 确保新交付或改规格后旧评审失效（不可用于新版验收）；④ 实现 `accept` 的显式 `override + reason` 越过评审留证 | P1-3, P2-3 | 评审 Run 绝不写原业务目录；原目录在评审期间被人为改动不影响评审副本哈希；新交付后尝试凭旧评审验收被拒绝 |
| **P2-5** | L1 助理澄清/提案、热切换与共享额度池 | `internal/assistant/`、`internal/member/quota.go` | ① 实现 `POST /decisions`、`PATCH /decisions/{id}`、`POST /decisions/{id}/confirm` 与 `/reject` 与无 `task_id` 助理起草 Run（`policy_version` + `authorization_change_id` + `service_generation` fencing，纯只读起草允许最多 1 次无副作用格式修复）；② 确认前重验 `expected_version` 与全量 `base_refs`，变更即标 `stale`；③ 实现 `PUT /assistant/policy` 热切换与清空（即时失效旧草稿并停旧助理 Run，API 拒启 L2/L3）；④ 实现共享额度池并发预留估算、`usage_records` 采集与人工校准（未知保持 `NULL`） | P2-2, P2-4 | 切换助理零代码改动且旧待确认立即失效；无确认不触发正式发布/唤醒；同池多成员不重复计量；禁用助理后全功能仍可手动闭环 |
| **P2-6** | `web/` 双页面全量交互对齐与体验验收 | `web/src/` | ① 补齐 `ARCHITECTURE.md §7.6` 全部双页面交互：任务流 DAG 泳道与自适应连线、文档版本 Diff、协作流频道/搜索/`@` 与 `/` 联想（带池余量与 IME 保护）、固定引用 chips、全局待决策跳转、额度校准、目录解绑审批确认弹窗与直接验收理由输入；② 浅/深双模式全界面对比度（WCAG AA ≥ 4.5:1）与 1280/1366 窄屏折叠验收 | P1-7, P2-5 | 双页面全路径端到端实测通过；零啰嗦提示文案；浅/深双模式无对比度与布局缺陷 |

**P2-1 实现记录**

已接入结构化指令、Run 文件事件与交付正文的定向拦截，拒绝记录独立提交至 `runtime_audit`。静态询问从事务快照汇总进展，覆盖全部业务状态。唤醒询问使用固定任命与独立只读授权，复用版本、额度与租约检查。自动化测试覆盖静态询问启动 0 次、唤醒重投启动 1 次，以及询问 Run 回收进展、释放租约且无目录锁、快照或交付。进程测试使用本机测试 CLI。

**P2-2 实现记录**

Run 启动前从同一读取快照解析固定任务、任命、角色、显式资料、上游交付与本成员消息。`star` 分离受信任协议与不可信原稿，扫描并脱敏凭据，按 UTF-8 字节估算 token 并优先裁剪最旧历史。必备输入超预算返回 `input_changed`。运行时将只读文件写入 `drafts/{run_id}/in/`，以清单原字节的 SHA-256 保存对象并记录审计。自动化测试使用 SQLite、对象库和本机测试 CLI，覆盖消息隔离、凭据扫描、围栏转义、清单与备份校验，以及预算失败时 CLI 零启动且无目录锁。评审预留固定交付与 W1 摘要，独立副本由 P2-4 实现。

**P2-3 实现记录**

任务发布、规格修订、拆解与跨项目移动共用事务内 DAG 校验。子任务图派生依赖就绪态与泳道，验收上游不会创建下游 Run。手动拆解原子保存草稿及预留任务 ID，可按依赖顺序逐个确认发布。助理拆解记录绑定策略与父任务基线的 L1 待确认提案。可选验收节点原子创建 group、execution 与 acceptance，显式分配只授权 execution。管理员固定执行交付后裁决 acceptance，并在全部必需子任务通过后固定汇总集合，再单独验收 group。整树移动重验 Run、依赖与目标目录绑定，迁移编辑草稿并追加新版本，保留旧项目历史。自动化测试覆盖上述事务、HTTP 入口及 400/409/428 边界。评审独立副本与助理确认执行分别由 P2-4、P2-5 衔接。

**P2-4 实现记录**

管理员按当前交付与规格发起固定评审，评审人与作者须为不同成员。评审子任务以目标交付绑定上游，显式分配时才创建 Run、租约与唤醒事件。运行时从对象库核验冻结 W1 与文件字节，在 Run 隔离区分别重建只读审查副本与可写测试副本，进程树停止后复核审查副本。评审按无目录模式交付，源任务仍匹配目标时推进待验收。退回、改规格及替换交付会停止旧评审 Run，旧评审保留在历史中。验收核对当前评审证据，显式越过时在变更记录保留管理员理由。自动化测试覆盖对象缺失与篡改、原目录与测试副本隔离、HTTP 发起与验收、过期评审拒收和越过评审留证。

**P2-5 实现记录**

L1 澄清确认只保存补充内容，可生成编辑草稿。动作提案须显式确认，并在同一事务内重验策略、候选版本和目标基线后执行，确认结果支持幂等重放。热切换或清空助理立即失效待确认决策并停止旧起草 Run。助理起草支持无任务场景，通过策略版本、授权变更和服务代号校验权限，格式错误最多只读修复一次并记录审计。任务分配、唤醒询问和助理起草共用池级预留。用量按原因 ID 去重，校准追加历史流水，未知值保留 `NULL`，池详情返回预留与最新观测时间。自动化测试覆盖上述边界、停用助理后的手动闭环及 HTTP 契约，CLI 进程使用本机测试替身。

**P2-6 实现记录**

大厅补齐任务和独立草稿跨项目移动、发布分配、管理员验收节点、共享池校准与 L1 策略切换。工作台补齐父子导航、按 `presentation` 派生的子任务泳道、拆解与汇总、协作流筛选和未读跳转、带输入法保护的联想与固定引用、异构评审和显式直接验收、交付筛选与任命预览。两页共用待决策入口、三态主题及弹层。确认使用候选版本与固定基线，目录解绑保留具体对象、影响和审批理由。

TypeScript 检查、21 项 Web 单测、生产构建和 Go 全量构建、静态检查、测试均通过。跨端测试覆盖信封、幂等重放、版本冲突、固定引用和合成凭据脱敏。颜色扫描通过，核查的 76 组浅深主题配色最低对比度为 5.41:1。浏览器自动化权限限制阻塞 1280px／1366px 实屏与双页面端到端验收。

### 4.2 P2 退出门槛
- [ ] **完整多 Harness 协同实机跑通**：`Codex-助理 (L1 起草)` → `管理员确认` → `Antigravity (agy)-方案 (固定模型)` → `Codex-实现 (编码交付)` → `Antigravity (agy)-评审 (与 Codex 实现不同模型，独立冻结副本)` → `退回返工 / 验收` 全链路真机跑通且历史可追溯。
- [ ] **星型与 L1 门禁实测**：跨成员 `@` 三入口全拦截；`inquire_static` 零 CLI 唤醒；未确认草稿零生效；助理热切换与无助理全手动闭环均通过。
- [ ] **共享额度与双主题验收**：多成员同池计量准确、未知态不填零；双页面浅/深主题与 1280px 窄屏可用。

### 4.3 P2 可派发契约测试补充

| 责任包 / 测试位置 | 夹具与验收步骤 | 必须断言 |
|---|---|---|
| P2-1/2 · `internal/star/*_test.go`、`internal/server/*_test.go` | 从 C.2 派生跨成员 target/正文定向；分别调用 static/wake，重投同一授权；构造 token 预算不足与混入不可信指令 | 三入口全拦截；static 启动 0 次，wake 恰 1 个授权 Run；inquire 无 submission；必要输入不足拒启 |
| P2-3/4 · `internal/docflow/*_test.go`、`internal/runtime/*_test.go` | C.1 建作者交付与 review 引用链；交付升版/改规格后提交旧评审；父子集合缺失或过期后验收；构造 acceptance published 直接裁决 | 旧评审不验新交付；group 先汇总 submitted，全部必需子任务通过再人工验收；acceptance 精确核固定 inputs，普通任务不得绕过 submission |
| P2-5 · `internal/assistant/*_test.go`、`internal/member/*_test.go` | 建 need_clarification(questions/partial_fields) 与 action_proposal(action/payload/base_refs)；编辑候选、切换策略、改目标 spec/submission 后重放确认；taskless Run 换代；多成员同池并发与重复 cause_id | 旧确认失效；澄清确认只补内容；无确认零正式动作；旧代 taskless 草稿被拒；预留防越额、采集不重复、未知为 NULL、校准只追加 |
| P2-6 · `internal/server/*_test.go`、`web/src/` 测试 | 按架构 §7.2 每个方法/路径建前态、版本、fencing、幂等正反例（C.3 信封）；按 §7.6 逐行走页面；检查上下文/产物/日志凭据 | 全端点及双页面无漏项；解绑审批展示具体对象/原因/影响，直接验收留理由；文档、Diff、连线、徽标两主题可读，零凭据泄露 |

### 4.4 P3 后续衔接摘要（本计划外，P2 结束后另行细化）

P3 聚焦发布级可靠性与运维打磨，保留全部发布门槛并在 P2 完成后单独拆包：
- **全量契约与压测**：补全 HTTP 前态/版本/fencing/幂等、DDL 外键/追加保护、原稿导出哈希、候选/事件与双 CLI 全部契约测试，覆盖长稳运行、大目录预算压测与慢 SSE 客户端演练。
- **极端故障与安全恢复**：演练断电、进程崩溃、网络断流与磁盘满场景，验证不丢已承诺事务、不重放未知副作用、零敏感凭据进入产物，且管理员可独立复现完整导出与备份恢复。
- **实测矩阵与审批红线**：发布清单须记录实测 Windows 版本、CLI/模型版本、Go/驱动/SQLite 版本、文件系统、验收样例与已知未通过项（未通过项不得宣称支持）；任何数据库清理、保留期维护工具与破坏性迁移仍须单独审批，严禁藏入发布、启动或测试脚本。

---

## 附录 A：SQLite 初始非破坏性 Migration DDL

> 本附录为 `internal/store/migrations/0001_init.sql` 的直接落地蓝本，已对齐 `ARCHITECTURE.md §3.3` 全部 27 张核心表、12 个索引与 14 个不可变触发器；任何修改须先更新 `ARCHITECTURE.md`。

### A.1 逐连接强制 PRAGMA（入池前核验返回值）

```sql
PRAGMA journal_mode=WAL;
PRAGMA synchronous=FULL;
PRAGMA foreign_keys=ON;
PRAGMA busy_timeout=5000;
```

### A.2 建表与索引 DDL（27 表 + 12 索引）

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
  id TEXT PRIMARY KEY, name TEXT NOT NULL, harness TEXT NOT NULL CHECK(harness IN ('codex','antigravity')),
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

### A.3 不可变追加表保护触发器（14 个）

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

---

## 附录 B：Go 核心包间接口签名参考（P0 实施蓝本）

```go
// package runtime；跨包 DTO 仅来自 domain，严禁引入 docflow。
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

```go
// package store；隐藏 *sql.DB 与原始 SQL，对外仅暴露封闭命令集合。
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

---

## 附录 C：协议 JSON 测试夹具样例

### C.1 `drafts/{run_id}/out/result.json`（无目录最小样例，`report.md` 原字节为 UTF-8 `hello\n`）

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

### C.2 `drafts/{run_id}/events/000001.json`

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

### C.3 HTTP 响应信封与 SSE 帧样例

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

```text
id: 4:128
event: task.updated
data: {"schema_version":1,"event_id":"4:128","seq":128,"service_generation":4,"type":"task.updated","cause_id":"CH-8/sse_broadcast/T-001","occurred_at":"2026-11-29T03:01:00Z","aggregate":{"type":"task","id":"T-001","revision":2},"data":{"change_id":"CH-8","revision_id":"REV-T-001-2"}}
```
