# 星河（Xinghe）架构事实真相

> 本文为星河（Xinghe）的唯一架构事实真相，统一仲裁产品定位、双层会话模型、三要素留痕契约、协议与模块边界、数据与接口契约；与历史需求、旧设计文档或旧代码冲突时，一律以本文为准。工程协作、界面规范与数据库审批红线见根目录 [AGENTS.md](../AGENTS.md)。

---

## 1. 产品定位与核心价值

没有星河，用一台 Harness（如 Antigravity）直接指挥另一台 Harness（如 Codex）也已经可以完成任务；但纯命令行/单对话框存在黑盒等待、过程不可见、角色与模型反复手敲、额度难掌握、长对话与任务上下文混杂、结果散落难追溯的问题。

**星河不是审批型 ERP，而是叠加在现有 Harness 之上的透明协作驾驶舱**，专注做好三件事：

1. **让 Harness 协同交互更友好**：定制桌面界面、项目级聊天组与助理编排、成员角色/模型/思考强度预设、自动周期额度看板；人与助理自然长对话打磨需求，审批任务卡片后派发执行。
2. **让 Harness 交互打破黑屏**：原生 CLI 执行任务时实时流式展示进展，并完整呈现由任务卡片编译出的实际 CLI 指令与 Prompt，告别 `Worked for 1m` 黑盒。
3. **让 Harness 工作结果以文件形式交付留痕**：不论代码变更/提交还是研究/评审报告，每次任务交付均产出正式结果说明文档（`report.md`），与对话记录、任务卡片、生成的 CLI 指令串联成不可变可追溯链条。

> **演进主线**：第一版把「双层会话协同 + 三要素留痕闭环 + 实时额度/模型/角色 + 顺畅工作流转」跑稳；第一版之后，后续核心工作聚焦两大持续优化方向——**优化 CLI 指令生成** 与 **优化交付结果质量**。

---

## 2. 核心架构：双层会话模型 + 三要素留痕闭环

星河从根本上区分两种截然不同的交互形态：**「我 ↔ 助理」是常驻长会话**，**「助理 ↔ 成员」是单次干净上下文的任务卡执行**，二者解耦而又通过任务卡片与 `report.md` 回流闭环。

```text
[你]
  ↕  层 1：常驻长会话（ACP / App-Server JSON-RPC）
     · 项目级聊天组唯一对话入口 = 本项目助理（无助理禁止聊天，绝不静默直连执行者）
     · 闲聊、问能力、看代码、讨论方案、反复打磨需求（不污染任务表）
     · @成员 仅作自然语言线索；助理润色后在流中生成/修订「任务卡片」（可分配任意成员，含助理自己）
     · 你可在卡片微调或继续对话让助理修订，确认后点击「批准发放」（或启用自动流转）
[助理（总控）]
  │  审批通过 → 冻结任务卡片（要素 ①）
  ▼  [指令生成层 — 后续持续优化方向 A]
     编译为精准 CLI 指令与完整 Prompt（要素 ②）
  ▼  层 2：单次干净上下文执行（原生 CLI + 实时过程流打破黑屏）
[执行成员（Codex / Antigravity / 含助理自己）]
  │  强制以文件形式交付：report.md + 代码 git diff / 可选 Commit SHA（要素 ③）
  │  [交付质量层 — 后续持续优化方向 B]
  └─▶ 交付摘要与变更统计自动回流至本项目助理长会话，由助理简报并衔接验收/返工/下一步
```

### 2.1 两层交互形态对比

| 维度 | 层 1：我 ↔ 助理（常驻长会话） | 层 2：助理 ↔ 成员（任务卡执行） |
|---|---|---|
| **定位** | 持续沟通的指挥、澄清与需求打磨窗口 | 聚焦交付的独立工作单元（含助理自己承接任务） |
| **底层协议** | **常驻 JSON-RPC 长连接**：`agy acp --stdio`（ACP） / `codex app-server --stdio` | **单次干净原生 CLI**：`codex exec --json` / `agy -p --output-format stream-json` |
| **生命周期** | 项目内常驻存在，支持随时「新建会话 / 回看历史」；绝不制造垃圾任务 | 从一张「批准发放的任务卡片」诞生，到产出 `report.md` 并验收结束 |
| **上下文策略** | **连续记忆**：记住项目背景、历史讨论、已派发任务与已交付的 `report.md` | **干净隔离**：只注入润色后的任务卡说明 + 指定引用文件/上游 `report.md`，**零闲聊噪音** |
| **权限边界** | 默认**只读**（可查代码、读文档、读 `report.md`），严禁在聊天中直接改代码 | 按任务范围在受控工作目录读写执行，受单写锁保护，**严禁 `git push`** |
| **结果衔接** | 接收成员交付的 `report.md` 摘要自动回流，主动向用户汇报并建议下一步 | 评审、退回返工、补测全部收敛在本任务卡内多轮沉淀，不打断主长会话 |

### 2.2 三要素留痕契约

| 要素 | 必须留痕的内容 | 约束与边界 |
|---|---|---|
| **① 聊天记录与任务卡片** | 长会话原文（用户自然语言 / 助理回复 / 交付回流简报）+ 审批冻结的任务卡片（标题、目标、验收点、分配成员、关联引用） | 按时间序只追加留痕，不覆盖历史消息；长会话消息不混入正式任务表，只有审批发放的任务卡进入任务执行链 |
| **② 生成的 CLI 指令** | 关联任务卡与触发记录、目标成员快照（`harness`、`model`、`reasoning_effort`、角色设定）、实际可执行入口与参数数组、完整下发 Prompt 原文、注入的上下文文件引用 | 脱敏存储（严禁写入管理员密码、会话 Token 或厂家 OAuth 密钥）；界面可随时展开复核「实际发了什么指令」 |
| **③ 交付说明文件** | 正式 Markdown 结果说明文件（`report.md`）+ 变更摘要（代码任务含 `git diff` / 变更文件清单 / 可选 Commit SHA；报告/审核任务含结论与附带产物） | **文件交付不可妥协**：成员写入受控路径的说明文件优先纳管；若原生 CLI 仅输出最终答复文本，由 Go 服务端补齐元信息与变更摘要自动封装落盘为正式 `report.md`，入库不可变版本并单向导出可读 `.md` |

---

## 3. 业务模型、项目聊天组与工作流转

### 3.1 核心实体（长会话与任务解耦）

- **全局成员池（Member）= 名字 + Harness + 固定模型 + 思考强度 + 角色设定**：
  - 首版支持本地 **Codex CLI (`codex`)** 与 **Antigravity CLI (`agy`)**。
  - 模型与支持的思考强度由 Go 周期采集自动提供下拉选择；角色设定（职责、风格、边界）直接维护在成员上（可从预设模板填充），前台无独立「任命书」流程。
  - 可标记 1 位成员作为**全局默认助理**，新建项目时自动继承，减少重复配置。
- **项目（Project）与项目聊天组**：
  - 轻量工作容器（默认内置 `P-inbox` 收件箱），可选绑定本机工作目录（`workdir`）及项目共享参考文档；无目录项目仅在隔离区做纯文档/分析工作。
  - **项目级编组与助理绑定**：每个项目维护自己的参与成员列表与 **本项目助理**（从全局成员池选取，支持在项目左栏一键切换）。
  - **强拦截铁律**：无论消息中是否带有 `@成员`，用户的唯一对话对象始终是**本项目助理**；若当前项目未指定已启用的助理，前后端均禁止发起聊天并引导指定助理，**绝不静默转交给执行成员**。
- **长会话（ChatSession）**：
  - 每个项目默认拥有 1 个常驻助理长会话，进项目即可继续沟通；支持随时点击「＋ 新会话」归档当前话题并开启干净长会话，历史会话可随时回看。
  - 持久化绑定底层原生协议会话标识（ACP `sessionId` / App-Server `threadId`）及会话摘要。
- **任务卡片（TaskCard → Task）**：
  - 助理在长会话中完成自然语言理解、润色、澄清后，生成结构化任务卡片（单任务或有序多步计划）嵌入会话流，状态为 `待审批`。
  - 卡片默认呈现 4 项核心要素：**标题、分配成员（可选本项目任意成员，含助理自己，带模型/思考强度）、润色后的执行目标与验收点、交付说明要求（`report.md`）**；即将下发的 CLI 指令与引用文件默认折叠，按需预览。
  - **双通道打磨**：小改可直接在卡片上编辑后点「批准发放」；大改或拆步可直接继续与助理自然语言沟通，由助理在长会话中刷新该待审批卡片。
  - **批准即建任务**：审批通过后冻结卡片内容并正式创建任务（进入右栏任务列表），同时长会话中的卡片就地转为实时状态卡（点击下钻查看该卡的三要素白盒详情）。
  - 正式任务保留 **5 个直觉状态**：`待开始` / `执行中` / `审核中` / `已完成` / `需介入`（另含 `已取消`）。

### 3.2 两档审批与流转节奏

| 模式 | 适用场景 | 流转行为 |
|---|---|---|
| **单步审批（默认）** | 关键改造、探索性任务、需求边聊边定 | 助理在长会话中产出「任务卡片 · 待审批」→ 你审核/微调并点「批准发放」后才拉起 CLI 执行 → 产出 `report.md` + Diff 后自动将摘要回流至助理长会话并暂停，由助理简报、等你点「通过 / 退回 / 派下一张卡」 |
| **自动流转 / 自动+提交** | 已有清晰计划的分步开发（如助理拆步 → 成员编码 → 审核提交） | 你批准整体分步计划卡片（或开启自动发放）后，系统按序派发各步任务卡 → 执行产出 `report.md` 与 `git diff` → 自动送独立审核成员审查说明文件、Diff 与测试（禁止自审）→ **通过则推进下一步**（仅 `auto_commit` 模式允许审核通过后本地 `git commit`，**严禁自动 `git push`**）；**不通过则附审核意见自动打回返工**（设最大返工次数防死循环，超限或阻塞即停下标 `需介入` 叫人）；各关键节点摘要同步回流助理长会话 |

---

## 4. 协议双轨适配与 Harness 周期采集

### 4.1 双轨通信协议（Go 原生实现，零 Python 运行时依赖）

#### 轨道 A：长会话桥接（`AssistantBridge`，用于「你 ↔ 助理」）

| Harness | 协议与启动方式 | 核心能力与边界 |
|---|---|---|
| **Antigravity (`agy`)** | **原生 ACP**：`agy acp --stdio`（标准 Agent Client Protocol JSON-RPC 2.0） | `initialize` → `session/new` / `session/load` → `session/prompt` / `session/cancel`；实时接收 `session/update` 流式思考、工具调用与回复文本；未来其他支持 ACP 的 Agent 可直接复用同一客户端 |
| **Codex (`codex`)** | **原生 App-Server**：`codex app-server --stdio`（Codex 官方桌面端与 VS Code 插件同源 JSON-RPC 2.0 协议） | 持久 `thread` / `turn` 多轮长会话、流式事件推送、随时中断与续聊 |

- **进程保活与恢复**：按项目活跃长会话常驻保活（避免每发一句「你好」都冷启动 CLI），空闲超时自动回收；进程重启、切换模型或换助理时，由星河基于已持久化的对话摘要 + 项目已交付 `report.md` 索引自动重建上下文无缝续接。
- **只读与安全约束**：助理长会话以只读模式运行，严禁直接修改业务工作区代码或执行 `git push`；长会话子进程同样纳入 Windows Job Object 管控，随服务停机可靠回收。
- **交付回流机制**：任意任务卡片完成并落盘 `report.md` 后，Go 服务端自动向所属项目的当前长会话写入一条结构化交付回执（含任务标题、执行成员、变更统计与 `report.md` 摘要），并触发助理输出简明汇报，保持长会话全局上下文始终同步。

#### 轨道 B：单次任务执行（Native CLI，用于「助理 → 成员」含助理自己）

1. **原生进程管控**：通过 `ResolveEntrypoint` 解析原生 `.exe` 或 `node.exe + JS`（避开 `.ps1` shim），使用参数数组 + `stdin` 传完整 Prompt，严禁拼 Shell 字符串；Windows 下以 `suspended` 启动并绑定 `kill-on-job-close` **Job Object**，停机时终止整棵进程树并记录进程身份（PID + 创建时间 + Job ID）。
2. **实时流式白盒**：
   - 执行 `codex exec --json` / `agy -p --input-format stream-json --output-format stream-json --disable-slash-commands` 时，并发读取 `stdout`/`stderr`，实时脱敏落盘并经 SSE 推送过程事件（思考、命令、文件、工具、输出片段），打破黑屏。
   - 不强迫外部 CLI 必须写出私有协议 JSON 才算交付；退出后结合成员写出的说明文件（或最终回复文本）与工作目录 `git diff`（非 Git 目录回退轻量目录快照）自动封装并持久化本次正式 `report.md` 交付文件与变更清单。
3. **目录并发保护**：对同一业务目录（及父子重叠真实路径）保持事务内单写锁，同一时刻不并发写同一工作目录；运行日志与上下文包严格剥离管理员会话、密码与敏感凭据。

### 4.2 Harness 周期采集（额度、最新模型与思考强度）

额度与模型目录不由用户手动录入或校准，而是由 Go 服务端后台 **`HarnessMonitor`** 周期自动采集（默认每 **2 分钟** 刷新，支持环境变量 `XINGHE_HARNESS_SYNC_INTERVAL` 与前端一键「刷新」）：

| Harness | 额度采集方式 | 最新模型与思考强度采集方式 | 任务执行 CLI 参数映射 |
|---|---|---|---|
| **Codex (`codex`)** | 同源 `CodexPulse`：只读 `%CODEX_HOME%`（默认 `~/.codex`）的 `auth.json` 与 Windows 凭据管理器（`cli\|<sha256[:16]>.Codex Auth`，不刷新、不修改、不持久化 OAuth Token），经环境/Windows 系统代理请求 `https://chatgpt.com/backend-api/wham/usage`，获取 5 小时/每周/附加模型/代码审查窗口剩余百分比与重置时间（429 自动退避）；离线自动回退扫描 `sessions/*.jsonl` 最新 `rate_limits` 本地快照 | 优先在线请求 `https://chatgpt.com/backend-api/codex/models?client_version=...`，离线回退 `%CODEX_HOME%/models_cache.json`，提取可见模型、默认强度与支持的 `reasoning_efforts`（如 `low / medium / high / xhigh / max / ultra`） | `codex exec --json` + `-m <model>` + 可选 `-c model_reasoning_effort="<effort>"` |
| **Antigravity (`agy`)** | 当前官方 CLI 未开放额度接口，界面诚实标注 `暂不支持自动采集`，绝不伪造数值 | 周期执行 `agy models` 与 `agy --help` 解析最新模型清单及 `--effort` 枚举（`low / medium / high / xhigh / max`） | `agy -p --input-format stream-json --output-format stream-json --disable-slash-commands` + `--model <model>` + 可选 `--effort <effort>` |

---

## 5. 模块分层、存储与安全基线

### 5.1 模块分层与 19 条单向依赖（DAG）

保持现有无环分层，确保后续持续迭代「CLI 指令生成」与「交付质量」时低耦合：

```text
web/src/ (React + strict TypeScript 桌面工作台，HTTP + SSE)
   │
   ▼
cmd/xinghe (唯一装配根：注入 docflow / runtime / server / store 生命周期)
   ├─▶ internal/server   (HTTP 路由、认证/CSRF/Origin/Host、SSE 分发)
   ├─▶ internal/docflow  (项目长会话编排、任务卡片审批流、工作流引擎、三要素留痕、交付回流)
   ├─▶ internal/runtime  (AssistantBridge[ACP/App-Server]、单次 CLI 适配、Harness 周期采集、Job Object、实时流、Diff 采集)
   └─▶ internal/store    (SQLite 单写事务、不可变对象 objects/、outbox、单向导出 exports/、备份)
            ▲
            └── internal/domain (纯领域类型与错误码，零内部依赖)
            └── internal/member / internal/star / internal/assistant (纯策略校验，仅依赖 domain)
```

### 5.2 存储与不可变留痕（`.xinghe/`）

```text
.xinghe/
├── xinghe.lock            # OS 独占单实例锁
├── runtime.sqlite         # 唯一业务与三要素留痕权威库（WAL + synchronous=FULL + foreign_keys=ON）
├── objects/{sha256}       # 不可变大对象（Diff、附件、完整上下文与快照字节）
├── exports/               # 单向只读导出 Markdown（含各步 report.md，绝不回灌）
├── drafts/{run_id}/       # 单次任务执行隔离工作区（下发的指令/Prompt、产出的说明文件）
├── logs/{run_id}/         # 脱敏实时运行日志
└── backups/{backup_id}/   # SQLite Backup API 快照 + 引用对象闭包
```

- **核心持久化数据组**：
  - **长会话与编组**：`project_members`（项目聊天组成员与本项目助理绑定）、`chat_sessions`（项目长会话、归档状态、原生 ACP/App-Server 会话句柄与摘要）、`chat_messages`（长会话消息、流式片段落地与交付回流简报）、`task_cards`（待审批/修订/已发放/已驳回任务卡片，发放后关联正式 `tasks`）。
  - **任务执行与三要素留痕**：`tasks`、`task_workflows`、`runs`、`run_traces`、`revisions`、`submissions`、`changes`、`run_events`、`runtime_audit`、`outbox_events`（关键留痕表只追加不可变）。
- **驱动与演进纪律**：Go 1.26 + 纯 Go 无 CGO `modernc.org/sqlite`；Demo 阶段可按 `AGENTS.md §4` 大胆重构表结构不背历史兼容，Demo 定型后仅做非破坏性增量迁移，严禁未经用户审批的删表或清库操作。

### 5.3 本机认证与安全边界

- 仅监听本机回环地址（默认后端 `127.0.0.1:8787`，前端 `127.0.0.1:8173`）。
- 内置管理员账号密码登录（默认 `admin` / `admin`，支持 `XINGHE_ADMIN_USER` / `XINGHE_ADMIN_PASSWORD` 覆盖），常量时间校验 + 速率限制；会话通过 `HttpOnly`、`SameSite=Strict` Cookie 或 Bearer Token 传递，写请求强制校验 `Host`、`Origin`、`X-CSRF-Token` 与 `Idempotency-Key`。
- 管理员密码/会话 Token 与厂家登录凭据严禁写入日志、Prompt、导出文件或前端存储；HTML/Markdown 预览强制 XSS 净化。

---

## 6. 核心 HTTP API 与桌面界面基准

### 6.1 核心接口分组（前缀 `/api/v1`，统一 `{ok, data, error, meta}` 信封）

| 分组 | 核心端点 | 说明 |
|---|---|---|
| **认证与状态** | `POST/GET/DELETE /auth/session`、`GET /health`、`GET /state`、`GET /events` (SSE) | 账号密码换会话、工作台一致快照、SSE 实时推送（含长会话流式片段与任务流事件） |
| **Harness 采集** | `GET /harnesses`、`POST /harnesses/refresh` | 获取与立即刷新 Codex / Antigravity 实时额度、最新模型及思考强度 |
| **项目与聊天组** | `GET/POST /projects`、`GET/PATCH/DELETE /projects/{id}`、`GET/PUT/DELETE /projects/{id}/binding`、`GET/PUT /projects/{id}/team`、`GET/POST/PATCH/DELETE /projects/{id}/docs` | 项目管理、本机目录绑定、项目参与成员与助理指定、项目参考文档 |
| **长会话与任务卡片** | `GET/POST /projects/{id}/sessions`、`GET/POST /sessions/{id}/messages`、`POST /sessions/{id}/cancel`、`PATCH /task-cards/{id}`、`POST /task-cards/{id}/approve`、`POST /task-cards/{id}/dismiss` | 助理长会话新建/切换/流式对话/中断、待审批任务卡片微调/批准发放/驳回 |
| **全局成员与角色** | `GET/POST/PATCH /members`、`POST /members/{id}/probe`、`GET/POST/PATCH /roles` | 全局成员池（模型/思考强度/角色设定/默认助理）、CLI 检测、角色预设 |
| **任务执行与三要素留痕** | `GET/PATCH /tasks/{id}`、`GET /tasks/{id}/traces`、`PATCH /tasks/{id}/workflow`、`POST /tasks/{id}/approve`、`POST /tasks/{id}/send-review`、`GET /tasks/{id}/children`、`GET /tasks/{id}/submissions`、`GET /tasks/{id}/revisions`、`GET /diff` | 正式任务卡片执行流转、三要素留痕查询、交付报告 `report.md` 与 Diff 对比 |
| **运行与白盒观测** | `GET /runs`、`GET /runs/{id}`、`GET /runs/{id}/stream`、`GET /runs/{id}/logs`、`POST /runs/{id}/stop`、`POST /runs/{id}/resolve` | 单次 CLI 实时过程流、指令与 Prompt 追溯、可靠停机 |
| **附件与备份导出** | `POST /artifacts`、`GET /artifacts/{hash}`、`GET/POST /backups`、`POST/GET /exports/full` | 不可变附件下载、一致性备份与完整导出 |

### 6.2 桌面界面与视觉基准（保持当前风格不变）

- **视觉风格锁定**：延续当前已落地的 **VS Code One Dark Pro Darker（深色）+ Light Modern（浅色）** 语义变量体系、星河星空登录页、42px 单顶栏（独立展示连接状态、备份/导出、主题切换、当前用户名与登出）、桌面三栏工作台与零啰嗦提示文案原则。
- **三栏信息分工**：
  - **左栏（248px）**：本项目「聊天组」成员（置顶高亮当前助理并提供一键切换入口，展示角色、模型/思考强度与实时状态灯）+ Harness 实时额度卡片。
  - **中栏（弹性主区）**：
    - **默认视图（助理长会话）**：顶部支持切换/新建长会话与 `单步审批 / 自动流转 / 自动+提交` 切换；主时间线呈现你与助理的长对话、嵌在流中的「任务卡片 · 待审批 / 实时状态卡」以及成员交付后的助理简报；底部为纯助理输入框（`@成员` 自动补全仅作自然语言线索，无助理时明确禁用并引导指定）。
    - **任务下钻视图（三要素白盒）**：点击长会话中的任务卡片或右栏任务项后切入，顶部提供「← 返回助理长会话」，完整展示该任务卡的 `① 冻结任务卡片 → ② 生成的 CLI 指令与实时过程流 → ③ 交付说明文件 report.md + Diff` 以及通过/退回/送审操作。
  - **右栏（280px）**：上半为本项目**正式任务卡片列表**（只收录已生成/发放的任务卡片，绝不混入闲聊）；下半为**交付留痕索引**（汇总全项目 `report.md`、评审报告与 CLI 记录，点击滑出 440px 抽屉阅览全文与 Diff）。

### 6.3 实施路线

1. **已就绪底座**：`admin/admin` 认证、浅/深双模式三栏界面与星河登录页、Windows 一键启停、`CodexPulse` 同源 Go 周期额度与模型/思考强度采集、SQLite 持久化、Job Object 进程管理与单次 CLI 三要素实时流闭环。
2. **阶段 A（长会话协议桥接）**：在 `internal/runtime` 实测并落地 `AssistantBridge`，Go 原生接入 `agy acp --stdio` 与 `codex app-server --stdio`，支持常驻保活、流式输出、中断、只读约束与会话恢复。
3. **阶段 B（长会话与任务卡片编排）**：在 `internal/store` 与 `internal/docflow` 落地 `project_members` / `chat_sessions` / `chat_messages` / `task_cards` 模型，实现审批发放转单次干净 CLI 任务执行，以及 `report.md` 交付摘要自动回流助理长会话并触发简报。
4. **阶段 C（三栏工作台升级与真机闭环）**：保持当前视觉语言升级工作台为「中栏长会话 + 任务卡下钻白盒 + 右栏清爽任务列表与交付留痕」，验证「自然语言长聊 → 润色出卡 → 审批发放 → 实时流打破黑屏 → `report.md` 落盘 → 助理自动汇报」端到端体验。
5. **持续主航道**：持续打磨 **CLI 指令生成质量** 与 **交付说明文件质量**。
