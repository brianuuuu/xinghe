# 星河（Xinghe）架构事实真相

> 本文为星河（Xinghe）的唯一架构事实真相，统一仲裁产品定位、三要素留痕模型、模块边界、数据与接口契约；与历史需求、旧设计文档或旧代码冲突时，一律以本文为准。工程协作、界面规范与数据库审批红线见根目录 [AGENTS.md](../AGENTS.md)。

---

## 1. 产品定位与核心价值

没有星河，用一台 Harness（如 Antigravity）直接指挥另一台 Harness（如 Codex）也已经可以完成任务；但纯命令行/单对话框存在黑盒等待、过程不可见、角色与模型反复手敲、额度难掌握、结果散落难追溯的问题。

**星河不是审批型 ERP，而是叠加在现有 Harness 之上的透明协作驾驶舱**，专注做好三件事：

1. **让 Harness 协同交互更友好**：定制桌面界面、成员角色预设、最新模型与思考强度选择、自动周期额度看板，一句话即可开启单步或自动流转。
2. **让 Harness 交互打破黑屏**：运行原生 CLI 时实时流式展示进展，并完整呈现由聊天生成的实际 CLI 指令与 Prompt，告别 `Worked for 1m` 黑盒。
3. **让 Harness 工作结果以文件形式交付留痕**：不论代码变更/提交还是研究/评审报告，每次交付均产出正式结果说明文档（`report.md`），与聊天记录、生成的 CLI 指令串联成不可变可追溯链条。

> **演进主线**：第一版把「三要素留痕闭环 + 实时额度/模型/角色 + 顺畅工作流转」跑稳；第一版之后，后续核心工作聚焦两大持续优化方向——**优化 CLI 指令生成** 与 **优化交付结果质量**。

---

## 2. 核心模型：三要素留痕闭环

星河中每一轮执行与协作，都严格沉淀以下**不可变、可串联的三要素**：

```text
① 聊天记录（你的意图 / 总控拆解 / 审核与退回意见）
        │
        ▼  [指令生成层 — 后续持续优化方向 A]
② 生成的 CLI 指令（目标成员 Harness · 模型 · 思考强度 · 完整参数与 Prompt 原文 · 关联输入文件）
        │
        ▼  [原生 CLI 执行 + 实时过程流打破黑屏]
③ CLI 输出的交付说明文件（report.md + 代码 git diff / Commit SHA / 附带产物）
        │
        └─▶ 作为下一棒（审核 / 下一步骤）的明确输入，形成闭环
```

### 2.1 三要素契约

| 要素 | 必须留痕的内容 | 约束与边界 |
|---|---|---|
| **① 聊天记录** | 发送者（管理员 / 总控 / 成员）、目标成员、时间、消息正文、关联步骤与引用文件 | 按时间序只追加留痕，不覆盖历史消息；成员汇报由服务端通道回写，不伪造身份 |
| **② 生成的 CLI 指令** | 触发消息 ID、目标成员快照（`harness`、`model`、`reasoning_effort`、角色设定）、实际可执行入口与参数数组、完整下发 Prompt 原文、注入的上下文文件引用 | 脱敏存储（严禁写入管理员密码、会话 Token 或厂家 OAuth 密钥）；界面可随时展开复核「实际发了什么指令」 |
| **③ 交付说明文件** | 正式 Markdown 结果说明文件（`report.md`）+ 变更摘要（代码任务含 `git diff` / 变更文件清单 / 可选 Commit SHA；报告/审核任务含结论与附带产物） | **文件交付不可妥协**：成员写入受控路径的说明文件优先纳管；若原生 CLI 仅输出最终答复文本，由 Go 服务端补齐元信息与变更摘要自动封装落盘为正式 `report.md`，入库不可变版本并单向导出可读 `.md` |

---

## 3. 精简后的业务与流转模型

### 3.1 概念瘦身（去除审批仪式感）

- **项目（Project）**：轻量工作容器（默认内置 `P-inbox` 收件箱），可选绑定一个本机工作目录（`workdir`）及若干项目共享参考文档；无目录项目仅在隔离区做纯文档/分析工作。
- **成员（Member）= 名字 + Harness + 固定模型 + 思考强度 + 角色设定**：
  - 首版支持本地 **Codex CLI (`codex`)** 与 **Antigravity CLI (`agy`)**。
  - 模型与支持的思考强度由 Go 周期采集自动提供下拉选择；角色设定（职责、风格、边界）直接维护在成员上（可从预设角色模板一键填充），**前台取消独立的「任命书」发放与每次派工手选 `appointment_revision_id` 流程**（底层历史表与版本快照兼容保留，不删库）。
  - 可将 1 位成员标记为默认 **总控 / 审核者**（如 Antigravity），同时随时允许用户 `@任意成员` 直接下发指令。
- **对话即任务 & 计划步骤**：
  - 进入项目直接发一句话或贴一段计划文档即可开始工作；验收标准、文件范围（`file_scope`）等高级字段降级为可选配置，不再作为发任务前置门槛。
  - 界面只保留 **5 个直觉状态**：`待开始` / `执行中` / `审核中` / `已完成` / `需介入`（另含 `已取消`）。

### 3.2 两档工作流转节奏

| 模式 | 适用场景 | 流转行为 |
|---|---|---|
| **单步确认** | 关键改造、探索性任务 | 每一步执行或审核完成后暂停，展示本次三要素留痕（指令 + `report.md` + Diff），等你点「通过 / 退回 / 下一步」 |
| **自动流转** | 已有清晰计划文档的分步开发（如总控拆步 → Codex 编码 → 总控审核提交） | 总控拆解步骤后自动逐棒派给执行成员 → 执行产出 `report.md` 与 `git diff` → 自动送审核成员审查说明文件、Diff 与测试 → **通过则推进下一步**（可按计划开关是否允许审核通过后自动 `git commit`，**严禁自动 `git push`**）；**不通过则附审核意见文件自动打回返工**（设最大返工次数防死循环，触发阻塞或超限即停下标 `需介入` 叫人） |

---

## 4. Harness 周期采集（额度、最新模型与思考强度）

额度与模型目录不由用户手动录入或校准，而是由 Go 服务端后台 **`HarnessMonitor`** 周期自动采集（默认每 **2 分钟** 刷新，支持环境变量 `XINGHE_HARNESS_SYNC_INTERVAL` 与前端一键「刷新」）：

| Harness | 额度采集方式 | 最新模型与思考强度采集方式 | 执行参数映射 |
|---|---|---|---|
| **Codex (`codex`)** | 同源 `CodexPulse`：只读 `%CODEX_HOME%`（默认 `~/.codex`）的 `auth.json` 与 Windows 凭据管理器（`cli\|<sha256[:16]>.Codex Auth`，不刷新、不修改、不持久化 OAuth Token），经环境/Windows 系统代理请求 `https://chatgpt.com/backend-api/wham/usage`，获取 5 小时/每周/附加模型/代码审查窗口剩余百分比与重置时间（429 自动退避）；离线自动回退扫描 `sessions/*.jsonl` 最新 `rate_limits` 本地快照 | 优先在线请求 `https://chatgpt.com/backend-api/codex/models?client_version=...`，离线回退 `%CODEX_HOME%/models_cache.json`，提取可见模型、默认强度与支持的 `reasoning_efforts`（如 `low / medium / high / xhigh / max / ultra`） | `codex exec` + `-m <model>` + 可选 `-c model_reasoning_effort="<effort>"` |
| **Antigravity (`agy`)** | 当前官方 CLI 未开放额度接口，界面诚实标注 `暂不支持自动采集`，绝不伪造数值 | 周期执行 `agy models` 与 `agy --help` 解析最新模型清单及 `--effort` 枚举（`low / medium / high / xhigh / max`） | `agy --input-format stream-json --output-format stream-json --disable-slash-commands` + `--model <model>` + 可选 `--effort <effort>` |

> 历史 `quota_pools` / `usage_records` 表保留用于兼容与不可变审计，前台不再暴露「手动建额度池 / 手动校准」表单。

---

## 5. 本地 CLI 执行与打破黑屏机制（Windows 优先）

1. **原生进程管控**：通过 `ResolveEntrypoint` 解析原生 `.exe` 或 `node.exe + JS`（避开 `.ps1` shim），使用参数数组 + `stdin` 传长提示词，严禁拼 Shell 字符串；Windows 下以 `suspended` 启动并绑定 `kill-on-job-close` **Job Object**，停机时终止整棵进程树并记录进程身份（PID + 创建时间 + Job ID）。
2. **实时流式白盒**：
   - 执行原生 `codex exec --json` / `agy --output-format stream-json` 时，并发读取 `stdout`/`stderr` 并实时脱敏入库与经 SSE 推送过程事件（命令调用、阶段进展、输出片段），工作台直接呈现实时过程流，打破黑屏。
   - 不再强迫外部 CLI 必须写出私有 `result.json` 才算交付；退出后结合成员写出的说明文件（或最终回复文本）与工作目录 `git diff`（非 Git 目录回退轻量目录快照）生成本次正式 `report.md` 交付文件与变动清单。
3. **目录并发保护**：对同一业务目录（及父子重叠真实路径）保持事务内单写锁，同一时刻不并发写同一工作目录；运行日志与上下文包严格剥离管理员会话、密码与敏感凭据。

---

## 6. 模块分层、存储与安全基线

### 6.1 模块分层与 19 条单向依赖（DAG）

保持现有清晰的无环分层，确保后续迭代指令生成与交付质量时低耦合：

```text
web/src/ (React + strict TypeScript 桌面工作台，HTTP + SSE)
   │
   ▼
cmd/xinghe (唯一装配根：注入 docflow / runtime / server / store 生命周期)
   ├─▶ internal/server   (HTTP 路由、认证/CSRF/Origin/Host、SSE 分发)
   ├─▶ internal/docflow  (任务/步骤/交付编排、三要素留痕写入、Markdown 规范化)
   ├─▶ internal/runtime  (CLI 适配、Harness 周期采集、Job Object 进程树、实时流、Diff 采集)
   └─▶ internal/store    (SQLite 单写事务、不可变对象 objects/、outbox、单向导出 exports/、备份)
            ▲
            └── internal/domain (纯领域类型与错误码，零内部依赖)
            └── internal/member / internal/star / internal/assistant (纯策略校验，仅依赖 domain)
```

### 6.2 存储与不可变留痕（`.xinghe/`）

```text
.xinghe/
├── xinghe.lock            # OS 独占单实例锁
├── runtime.sqlite         # 唯一业务与三要素留痕权威库（WAL + synchronous=FULL + foreign_keys=ON）
├── objects/{sha256}       # 不可变大对象（Diff、附件、完整上下文与快照字节）
├── exports/               # 单向只读导出 Markdown（含各步 report.md，绝不回灌）
├── drafts/{run_id}/       # 单次执行隔离工作区（下发的指令/Prompt、产出的说明文件）
├── logs/{run_id}/         # 脱敏实时运行日志
└── backups/{backup_id}/   # SQLite Backup API 快照 + 引用对象闭包
```

- **驱动与迁移**：Go 1.26 + 纯 Go 无 CGO `modernc.org/sqlite`；只做非破坏性增量迁移，**严禁未经用户审批的 `DELETE` / `TRUNCATE` / `DROP` 或清库重建**（`AGENTS.md §4`）。
- **只追加留痕表**：`revisions`、`submissions`、`changes`、`usage_records`、`run_events`、`runtime_audit`、`outbox_events` 由触发器保护只追加不可变。

### 6.3 本机认证与安全边界

- 仅监听本机回环地址（默认后端 `127.0.0.1:8787`，前端 `127.0.0.1:8173`）。
- 内置管理员账号密码登录（默认 `admin` / `admin`，支持 `XINGHE_ADMIN_USER` / `XINGHE_ADMIN_PASSWORD` 覆盖），常量时间校验 + 速率限制；会话通过 `HttpOnly`、`SameSite=Strict` Cookie 或 Bearer Token 传递，写请求强制校验 `Host`、`Origin`、`X-CSRF-Token` 与 `Idempotency-Key`。
- 管理员密码/会话 Token 与厂家登录凭据严禁写入日志、Prompt、导出文件或前端存储；HTML/Markdown 预览强制 XSS 净化。

---

## 7. 核心 HTTP API 与界面基准

### 7.1 核心接口分组（前缀 `/api/v1`，统一 `{ok, data, error, meta}` 信封）

| 分组 | 核心端点 | 说明 |
|---|---|---|
| **认证与状态** | `POST/GET/DELETE /auth/session`、`GET /health`、`GET /state`、`GET /events` (SSE) | 账号密码换会话、工作台一致快照、SSE 实时推送 |
| **Harness 采集** | `GET /harnesses`、`POST /harnesses/refresh` | 获取与立即刷新 Codex / Antigravity 实时额度、最新模型及思考强度 |
| **项目与资料** | `GET/POST /projects`、`GET/PATCH/DELETE /projects/{id}`、`GET/PUT/DELETE /projects/{id}/binding`、`GET/POST/PATCH/DELETE /projects/{id}/docs` | 项目管理、本机目录绑定（解绑需审批）、项目参考文档 |
| **成员与角色** | `GET/POST/PATCH /members`、`POST /members/{id}/probe`、`GET/POST/PATCH /roles`、`GET/PUT /assistant/policy` | 成员（模型/思考强度/角色设定）、CLI 检测、角色预设、总控切换 |
| **任务、指令与留痕** | `GET/POST/PATCH /tasks`、`GET/POST /tasks/{id}/messages`、`GET /tasks/{id}/children`、`POST /tasks/{id}/decompose`、`GET /tasks/{id}/submissions`、`GET /tasks/{id}/revisions`、`GET /diff` | 对话与步骤流转、三要素留痕查询、交付报告 `.md` 与 Diff 对比 |
| **运行与白盒观测** | `GET /runs`、`GET /runs/{id}`、`GET /runs/{id}/logs`、`POST /runs/{id}/stop`、`POST /runs/{id}/resolve` | 实时日志/事件查看、指令与 Prompt 追溯、可靠停机 |
| **附件与备份导出** | `POST /artifacts`、`GET /artifacts/{hash}`、`GET/POST /backups`、`POST/GET /exports/full` | 不可变附件下载、一致性备份与完整导出 |

### 7.2 桌面界面与视觉基准（保持当前风格不变）

- **视觉风格锁定**：保持当前已落地的 **VS Code One Dark Pro Darker（深色）+ Light Modern（浅色）** 语义变量体系、星河星空登录页、42px 单顶栏（独立展示连接状态、备份/导出、主题切换、当前用户名与登出）、桌面三栏工作台与零啰嗦提示文案原则。
- **三栏信息分工**：
  - **左栏（248px）**：团队成员（角色、模型与思考强度、实时状态灯）+ Harness 实时额度卡片。
  - **中栏（弹性主区）**：白盒三要素时间线（① 聊天记录 → ② 生成的 CLI 指令与实时过程流 → ③ 交付说明文件 `report.md` + Diff）+ 底部极简输入框（支持 `@成员` 与单步/自动流转切换）。
  - **右栏（280px）**：计划步骤进度列表 + 交付说明文件/产物留痕索引（点击滑出 440px 抽屉阅览全文与 Diff）。

### 7.3 渐进重构实施路线（不破坏现网数据）

1. **已就绪底座**：`admin/admin` 认证、浅/深双模式三栏界面与星河登录页、Windows 一键启停、`CodexPulse` 同源 Go 周期额度与模型/思考强度采集、SQLite 持久化与 Job Object 进程管理。
2. **阶段 1（极简交互 + 打破黑屏 + 三要素留痕闭环）**：成员内嵌角色设定、去前台「任命书」与 7 项必填表；原生 CLI 实时流式推送；每轮执行落盘「聊天记录 + 生成的 CLI 指令 + `report.md` 交付说明文件 + Diff」。
3. **阶段 2（总控自动流转）**：总控拆解计划 → 自动派执行成员 → 审核成员审 Diff 与 `report.md` → 通过推进下一步（可选自动 `git commit`，禁 `push`）/ 不通过自动打回返工（带返工上限）。
4. **持续主航道**：持续打磨 **CLI 指令生成质量** 与 **交付说明文件质量**。
