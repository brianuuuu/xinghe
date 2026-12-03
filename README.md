<p align="center">
  <img src="web/public/logo.svg" alt="星河 Logo" width="72" height="72" />
</p>

<h1 align="center">星河 Xinghe</h1>

<p align="center"><strong>多 Harness 协同工作台</strong></p>

<p align="center">
  让 Harness 协同交互更友好，打破黑屏执行过程，以结果说明文件留痕可追溯。
</p>

<p align="center">
  <kbd>Go 1.26</kbd> &nbsp;
  <kbd>React + TypeScript</kbd> &nbsp;
  <kbd>Codex CLI + Antigravity CLI</kbd> &nbsp;
  <a href="LICENSE"><kbd>GPL-2.0</kbd></a>
</p>

<p align="center">
  <a href="#产品定位">产品定位</a> ·
  <a href="#核心能力">核心能力</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="#文档与规范">文档与规范</a>
</p>

---

## 产品定位

没有星河，用一个 Harness（如 Antigravity）直接指挥另一个 Harness（如 Codex）也已经可以干活；但黑屏等待、不知发了什么指令、模型与角色反复手敲、额度难随时掌握、产出结果散落难复盘。

**星河叠加在现有 Harness 之上，做一层轻量、透明、可追溯的协同驾驶舱**，围绕一条清晰的**三要素留痕闭环**组织工作：

1. **聊天记录**：你的指令、总控拆解步骤、审核与退回意见按时间序留痕；
2. **生成的 CLI 指令**：记录触发目标成员（`Harness + 模型 + 思考强度 + 角色设定`）及实际下发的命令与完整 Prompt；
3. **交付说明文件**：不论代码变更/提交还是分析/评审报告，每次执行均产出对应的正式结果说明文件（`report.md`）并关联 `git diff` / Commit 留痕。

第一版将三要素闭环、成员/额度看板与工作流转跑稳后，后续持续聚焦两大方向：**优化 CLI 指令生成**与**优化交付结果质量**。

## 核心能力

<table>
  <tr>
    <td width="50%" valign="top">
      <h3>友好协同界面</h3>
      <p>VS Code 风格浅/深双模式桌面工作台，统一管理成员角色、模型、思考强度与项目工作目录，告别命令行反复拼接参数。</p>
    </td>
    <td width="50%" valign="top">
      <h3>自动周期额度与模型同步</h3>
      <p>Go 后台周期自动采集 Codex 实时额度窗口（含重置倒计时、离线本地快照回退）与 Codex / Antigravity 最新模型列表及对应思考强度。</p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>打破黑屏执行过程</h3>
      <p>原生运行 Codex / Antigravity CLI，实时展示执行流与下发指令原文，清楚看见每一步是谁在干、发了什么、干到哪一步。</p>
    </td>
    <td width="50%" valign="top">
      <h3>文件形式交付留痕</h3>
      <p>每次代码修改或报告输出均沉淀对应的 Markdown 结果说明文件与 Diff 留痕，入库 SQLite 不可变记录并单向导出可读文档。</p>
    </td>
  </tr>
</table>

## 快速开始

### Windows 一键启停（推荐）

```bat
:: 启动 Go 后端 (127.0.0.1:8787) 与 Web 工作台 (127.0.0.1:8173)
scripts\start.bat

:: 精准停止前后端进程树（保留 .xinghe/ 全部运行期数据）
scripts\stop.bat
```

启动后访问 `http://127.0.0.1:8173/`，默认本机登录账号密码为 `admin` / `admin`（可通过 `XINGHE_ADMIN_USER`、`XINGHE_ADMIN_PASSWORD` 覆盖）。

### 手动启动开发

```powershell
# 1. 检查本机 Go / Node / Git / Codex CLI / Antigravity CLI
.\scripts\check-env.ps1

# 2. 启动 Go 后端（默认 127.0.0.1:8787）
go run ./cmd/xinghe

# 3. 启动前端工作台（默认 127.0.0.1:8173）
cd web && npm install && npm run dev
```

常用环境变量：`XINGHE_ADDR`（后端监听地址）、`XINGHE_WEB_PORT`（前端端口，默认 `8173`）、`XINGHE_DATA_DIR`（数据目录，默认 `.xinghe`）、`XINGHE_ADMIN_USER` / `XINGHE_ADMIN_PASSWORD`、`XINGHE_HARNESS_SYNC_INTERVAL`（Harness 采集周期，默认 `2m`）。

## 目录结构

```text
xinghe/
├── cmd/          # Go 主程序入口（cmd/xinghe）
├── internal/     # Go 核心业务模块（domain / star / assistant / member / docflow / store / runtime / server）
├── web/          # React + TypeScript 桌面 Web 工作台（Vite）
├── templates/    # 角色与交付默认 Markdown 模板
├── scripts/      # 环境检查与 Windows 一键启停脚本（check-env.ps1 / start.bat / stop.bat / xinghe-ctl.ps1）
├── docs/         # 唯一架构事实真相 ARCHITECTURE.md 及过程设计资料
├── prototype/    # 交互式 HTML 桌面界面原型（launcher.html / workbench.html）
├── AGENTS.md     # 仓库工程规范、界面视觉约束与数据库审批红线
└── .xinghe/      # [gitignored] 本地运行期数据（runtime.sqlite、对象、单向导出、草稿、日志与备份）
```

## 文档与规范

| 入口 | 内容 |
| --- | --- |
| [架构事实真相](docs/ARCHITECTURE.md) | 产品定位、三要素留痕模型、Harness 采集、存储与 API 契约 |
| [工程与协作规范](AGENTS.md) | 提交格式、双模式视觉基准、零啰嗦提示文案与删库审批红线 |
| [工作台原型](prototype/workbench.html) | 桌面三栏工作台 HTML 原型 |
| [启动大厅原型](prototype/launcher.html) | 项目大厅与成员管理 HTML 原型 |

<p align="center"><sub>开源许可证：<a href="LICENSE">GPL-2.0</a></sub></p>
