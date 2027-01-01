# jas-agent

[![CI](https://github.com/jasonli0226/jas-agent/actions/workflows/ci.yml/badge.svg)](https://github.com/jasonli0226/jas-agent/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/jasonli0226/jas-agent)](https://github.com/jasonli0226/jas-agent/releases)
[![Go 1.27+](https://img.shields.io/badge/Go-1.27%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

> 单一静态二进制的 Go 编程代理 —— 终端内联聊天用于结对编程，`jas run` 用于脚本、CI 与其他代理调用。每次运行都会留下可验证的 JSONL 回执（receipt）。

[English](README.md) | 简体中文 | [繁體中文](README.zh-TW.md) · [文档站点](https://jasonli0226.github.io/jas-agent/)

> 本文是英文版的摘要翻译，以[英文版](README.md)为准（基于 `550fd03`）。

*仓库名为 `jas-agent`，安装后的命令行工具是 `jas`。*

---

## 一套框架，两扇门

`jas` 将交互式终端编程与 CI 级自动化放在同一个小巧的 Go 二进制里，共享同一套工具、审批阶梯、密钥脱敏和带版本号的 JSONL 事件日志：

- **内联聊天（`jas`）** — 由**你**主导时使用。回复与 diff 直接流式输出到终端自身的滚动历史（非全屏 TUI，原生滚动、复制粘贴与 tmux 照常工作）。
- **一次性任务（`jas run`）** — 由**脚本、CI 或其他代理**调用时使用。提供稳定退出码、流式 `--json` 事件、`--output-schema` JSON 校验，以及可审计的运行回执。

[![jas 短片：同一任务分别由内联聊天与 jas run 完成，并各自留下通过校验的回执](docs/assets/jas-two-doors.svg)](https://jasonli0226.github.io/jas-agent/#film)

**[▶ 观看有声版](https://jasonli0226.github.io/jas-agent/#film)**

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/architecture-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/architecture-light.svg">
  <img alt="jas-agent 架构：一套框架，两扇门" src="docs/assets/architecture-light.svg" width="100%">
</picture>

```text
$ jas run --trust-project --max-tokens 200000 "fix the retry backoff test in pkg/client"
...
jas: session 20261225T101500-a1b2c3

$ jas receipt latest
path: ~/.jas/sessions/20261225T101500-a1b2c3/events.jsonl
session: 20261225T101500-a1b2c3
ended: ok, exit 0
opens: 1, turns: 4, duration: 18420ms
tokens: prompt 14200, completion 1180, cached 9600
tool calls: 5 (ok 5)
tool time: shell 2.1s (2), read 0.1s (2), edit 0.1s (1)
approvals: granted 1, denied 0, unavailable 0; protect denied: 0
check round 1: go test ./... → exit 0
```

## 为什么选择 jas？

| | |
|---|---|
| **内联，而非全屏** | 直接输出到终端滚动历史，支持内联 diff、运行中引导、排队后续消息与后台任务。 |
| **专为 CI 与委派打造** | 稳定退出码（`0` 完成、`6` 检查/schema 失败、`7` 预算上限）、流式 `--json`、`--read-only` 审计、可选的 `--subagents`，以及带自动修复的 `--output-schema` 结构化输出。 |
| **可验证的回执** | 每一次模型回合、工具调用、审批和 token 计数都记录在 `~/.jas/sessions/<id>/events.jsonl`（密钥已脱敏），可用 `jas receipt` 汇总或校验链条。 |
| **仓库级规则即代码** | 提交 `.jas/scenario.yaml` 定义结束检查、按文件 `edit_check` 和受保护路径；`jas bootstrap` 可扫描仓库自动起草（并可选生成 `AGENTS.md`）。 |
| **纵深防护** | 分层审批（`--approve never\|shell\|mutating`）、敏感文件拒绝底线与脱敏、项目信任提示，以及可选的系统级沙箱（`--sandbox`：bubblewrap、Landlock、Seatbelt）。 |
| **模型无关且可扩展** | 支持 OpenRouter、OpenAI、Ollama、vLLM、DeepSeek、Groq、原生 Anthropic（实验性）等；兼容 [Agent Skills](https://agentskills.io)（Claude Code / opencode / pi 技能直接使用）、命名配置档与可审查的记忆清理（`jas dream`）。 |

## 安装

**Homebrew（macOS 与 Linux）：**

```sh
brew install jasonli0226/tap/jas
```

**预编译二进制** — Linux（amd64、arm64）、macOS（amd64、arm64）与 Windows（amd64）的静态构建（`CGO_ENABLED=0`）及 `checksums.txt` 发布在 [GitHub Releases](https://github.com/jasonli0226/jas-agent/releases)。

**使用 Go 1.27+：**

```sh
go install github.com/jasonli0226/jas-agent/cmd/jas@latest
```

**从源码构建：**

```sh
git clone https://github.com/jasonli0226/jas-agent
cd jas-agent
make build            # -> ./bin/jas
```

## 快速上手

### 交互式引导 + 聊天

在任意项目目录直接运行 `jas`。首次运行会引导选择 provider、无回显保存 API key、设定默认模型，并选择 jas 的谨慎程度（以及是否允许联网），检查配置后直接进入内联聊天：

```sh
jas
```

### 命令行配置

```sh
jas auth add openrouter                            # 保存到 ~/.jas/auth.json (0600)，无回显
jas config set provider openrouter
jas config set model z-ai/glm-5.3

jas                                                # 打开内联聊天
jas run "add a table-driven test for parseConfig"  # 运行一次性任务
```

### 通过 Ollama 使用本地模型（无需 API key）

```sh
jas config set provider ollama
jas config set model qwen2.5-coder
jas
```

OpenAI、DeepSeek、Groq、vLLM、LM Studio、llama.cpp、Microsoft Foundry 与原生 Anthropic 的配置见 [docs/providers.md](docs/providers.md)（英文）。

## 聊天

`jas` 运行在终端滚动历史底部，上方是回复与 diff，下方是输入框和状态行（目录/分支、剩余上下文、配置档、模型、审批级别、token 计数）：

- **运行中引导或排队** — 回复进行时按 **Enter** 引导下一步，**Ctrl+Q** 排队后续消息，**Esc** 停止当前回合。
- **自己执行 shell** — `!cmd` 执行命令并把输出附带给下一条消息；`!!cmd` 输出仅留给自己。
- **后台任务** — `/bg ! go test ./...` 在后台运行命令；`/bg <问题>` 启动只读子代理；`/tasks` 统一管理。
- **子代理** — 代理可把独立的查询或编辑任务委派给拥有独立上下文窗口的子代理，并可指定其他 profile；按 **Ctrl+T** 打开内联检查面板，查看、引导或停止它。`jas run` 默认关闭（用 `--subagents` 启用）。
- **内联 diff 与斜杠命令** — 文件写入与编辑直接展示 diff；按 `/` 打开命令菜单（`/model`、`/provider`、`/resume`、`/compact`、`/profile`、`/settings`、`/reload`、`/help`）。
- **随时续接** — `jas --continue` 以崩溃安全回放恢复本项目最近一次会话。

完整按键与聊天命令：[手册 → Chat](docs/manual.md#chat)（英文）。

## 命令

| 命令 | 作用 |
|---|---|
| `jas` | 在当前项目打开内联聊天（首次运行进入引导） |
| `jas run "task"` | 供脚本、CI 和其他代理调用的一次性任务（`--json`、`--output-schema`、`--subagents`、退出码） |
| `jas bootstrap` | 扫描仓库并起草 `.jas/scenario.yaml`（可选起草 `AGENTS.md`） |
| `jas receipt [verify] <id\|latest\|path>` | 汇总会话结果、导出 Markdown 或校验事件链 |
| `jas export [--content] <id\|latest\|path>` | 将一次会话作为 OpenTelemetry 追踪（trace）发送，默认不含消息文本 |
| `jas config set\|get\|unset\|list\|init\|doctor` | 管理分层设置；`doctor` 找出无效或被忽略的设置 |
| `jas auth add\|list\|rm\|rotate` | 保存 API key（`0600`）或 `$ENV_VAR` 引用 |
| `jas profile list\|use\|new\|show` | 按名组织的技能、`AGENTS.md` 和设置（支持 `extends`） |
| `jas skill install\|remove\|list` | 为其他代理安装 `jas-run` 委派技能，或将技能包安装到配置档 |
| `jas sessions` | 列出本仓库中其他活跃的 `jas` 会话（含 worktree） |
| `jas memory` | 查看按配置档和项目保存的记忆 |
| `jas dream` | 提出可审查的记忆清理方案（`list\|diff\|apply\|discard\|undo`） |
| `jas sandbox check` | 查看本机支持的 shell 沙箱后端 |

各命令完整参数：[手册 → Commands](docs/manual.md#commands)（英文）。

## 配置、CI 与 Shell 安全

以下主题细节较多且更新频繁，请直接参阅英文文档：

- **CI、脚本与代理委派** — GitHub Actions 示例、`--output-schema`、`--read-only` 审计与预算上限（[README → In CI](README.md#in-ci-scripts--agent-delegation)、[使用场景](docs/use-cases.md)）
- **配置与技能** — 7 个常用基础配置项、分层优先级与 Agent Skills 发现（[README → Configuration & skills](README.md#configuration--skills)、[手册 → Settings](docs/manual.md#settings)）
- **Shell 安全** — `shell` 工具默认不沙箱；`--sandbox` 级别（bubblewrap / Landlock / Seatbelt）及容器隔离方案（[README → Shell safety](README.md#shell-safety)、[手册 → Shell sandbox](docs/manual.md#shell-sandbox)）

## 文档

以下文档均为英文：

- **[文档索引](docs/README.md)** — 用户指南、协议契约与架构文档导航
- **[手册](docs/manual.md)** — 完整参考：每条命令、flag、设置、聊天命令、退出码与事件类型
- **[Providers](docs/providers.md)** — OpenRouter、Ollama、vLLM、OpenAI、Anthropic、Foundry 等配置示例
- **[使用场景与实践](docs/use-cases.md)** — 结对编程、CI 流水线、Docker 沙箱、只读审计、场景与代理委派
- **[事件日志契约](docs/event-log.md)** — `--json`、会话恢复与 `jas receipt` 背后的 v1 JSONL 规范
- **[设计文档](docs/design.md)** — 架构（6 个核心接口）、权衡与路线图
- **[更新日志](CHANGELOG.md)** · **[贡献指南](CONTRIBUTING.md)** · **[安全政策](SECURITY.md)**

## 许可证

[MIT](LICENSE)
