# jas-agent

> 一个用 Go 编写的小巧、快速的编程代理（coding-agent）框架。内联聊天、JSONL
> 审计日志，以及适合 CI 的 `jas run`。

English | 简体中文 | [繁體中文](README.zh-TW.md)

> 本文是英文版的摘要翻译，以[英文版](README.md)为准（基于 `e89d49e`）。

项目名为 jas-agent，安装后的命令是 `jas`。

## 目录

- [简介](#简介)
- [命令](#命令)
- [安装](#安装)
- [快速上手](#快速上手)
- [聊天](#聊天)
- [配置、技能、Web 工具、CI、审批、Shell 安全](#配置技能web-工具ci审批shell-安全)
- [文档](#文档)
- [许可证](#许可证)

## 简介

jas 是一个单一静态 Go 二进制，用于日常编程，并自带"回执"（receipt）。一套框架，两扇门：

- **chat** — 终端里的内联结对编程（`jas`），由你来主导。滚动历史留在你的终端里
  （Bubble Tea `Println`），没有全屏 TUI。
- **`jas run`** — 可被调用的编程任务，由其他东西主导：脚本、CI 或另一个代理。
  `jas run "task"` 返回稳定的退出码（0 完成、6 项目检查仍失败、7 预算上限，……），
  `--json` 以 JSONL 流式输出与聊天相同的事件日志：每一次模型步骤、工具调用和审批的
  回执。

两扇门共享同一套工具、审批、拒绝/脱敏规则和事件日志。围绕它们：

- **场景（scenarios）** — 提交到仓库的 `.jas/scenario.yaml` 描述这个仓库是什么，
  以及 jas 强制执行哪些规则：`jas run` 结束时运行的 `check`、`write` 和 `edit`
  不得触碰的路径、按文件的 `edit_check`，以及命名项目命令（见[手册](docs/manual.md#scenarios)，英文）。
  场景会运行命令，因此需要项目信任。`jas bootstrap` 通过只读扫描仓库起草一份场景，
  配置了模型时还会用一次简短的只读模型研究来打磨；研究也可能起草 `AGENTS.md`，
  只有在你确认后才写入（[手册](docs/manual.md#jas-bootstrap)，英文）。
- **配置档（profiles）** — `~/.jas/profiles/<name>/` 下按名组织的技能、`AGENTS.md`
  和设置集合；用 `--profile` 或 `JAS_PROFILE` 选择，或在聊天里用 `/profile` 实时切换。
  配置档可以 `extends` 父配置档，继承其指令、技能和设置（见[手册](docs/manual.md#profiles)，英文）。
- **梦境（dreams）** — `jas dream` 读取最近的会话和配置档的记忆库，提出一次清理；
  用 `jas dream diff` 审查，在 `jas dream apply` 之前什么都不会改
  （见[手册](docs/manual.md#dreams)，英文）。
- **可见** — 每一步都是带版本号的 JSONL 事件（审计 + 恢复）
- **CI 就绪** — `jas run --json`、稳定退出码、密钥拒绝/脱敏
- **有防护** — 审批阶梯、拒绝底线和脱敏，可选的 shell 沙箱（`--sandbox`），以及用于审计和评审的 `jas run --read-only`
- **精简** — 缓存友好的提示词、并行读取、有上限且省略的工具输出

支持 OpenAI 兼容端点（OpenRouter、OpenAI、DeepSeek、Groq 及其他预设、vLLM、
ollama）和原生 Anthropic Messages（实验性）；MCP 客户端*（计划中）*。模型是大脑；
jas 是神经系统。

jas 和 pi 各司其职：pi 深耕交互式编程产品界面；jas 让聊天和项目初始化跑在
CI 级的框架上（事件日志、退出码），可供脚本或另一个代理调用。按任务选用即可 ——
见 [design §14](docs/design.md#14-jas-vs-pi) 和 [docs/use-cases.md](docs/use-cases.md)（英文）。

## 命令

| 命令 | 作用 |
|---|---|
| `jas` | 在本项目里打开内联聊天；第一次运行会引导配置 |
| `jas run "task"` | 一次性任务，供脚本、CI 和其他代理调用（`--json`、退出码） |
| `jas config set\|get\|unset\|list\|init` | 分层设置 |
| `jas auth add\|list\|rm\|rotate` | API key（以 0600 保存，或保存环境变量引用） |
| `jas profile list\|use\|new\|show` | 按名组织的技能、`AGENTS.md` 和设置 |
| `jas skill install\|remove\|list` | 把 `jas-run` 技能安装到其他代理能找到的位置，或把技能包（git URL 或文件夹）安装到 jas 配置档 |
| `jas sessions` | 本仓库里的其他 jas 会话，包括 worktree |
| `jas receipt [verify] <id\|latest\|path>` | 会话日志的结果摘要，或检查其链条 |
| `jas memory` | 代理按配置档和项目记住的内容 |
| `jas dream` | 提出一次记忆清理；用 `list\|diff\|apply\|discard\|undo` 审查 |
| `jas bootstrap` | 从仓库起草 `.jas/scenario.yaml`（也可起草 `AGENTS.md`） |
| `jas sandbox check` | 本机能给会话提供的 shell 沙箱 |

各命令的 flag：[手册 → Commands](docs/manual.md#commands)（英文）。

## 安装

需要 Go 1.27+：

```sh
go install github.com/jasonli0226/jas-agent/cmd/jas@latest
```

从克隆的仓库构建：

```sh
go install ./cmd/jas            # 在仓库根目录；或：make build  ->  ./bin/jas
make chat                       # 重新构建并对当前代码打开聊天
make chat ARGS=--continue       # 同上，恢复上一个会话（DIR=... 指定项目）
```

二进制是静态的（`CGO_ENABLED=0`）；大小取决于目标平台、Go 版本和构建参数。
`make build` 和发布构建使用 `-ldflags="-s -w"` 去除符号和调试信息；普通
`go install ./cmd/jas` 不会。`jas --version`（以及聊天横幅）显示发布 tag，
`make build`/`make install` 显示 `git describe`，普通的 `go install`/`go build`
显示 Go 打上的模块版本（带提交的伪版本）；`go run` 显示 `dev`。

每个 `v*` tag 的 GitHub release 附带 Linux（amd64、arm64）、macOS（amd64、
arm64）和 Windows（amd64）的发布构建，以及 `checksums.txt`。`shell` 工具在
Linux 和 macOS 上运行 `sh -c`，在 Windows 上运行 `cmd /d /s /c`；在所有平台上，
调用结束时子进程的整棵进程树（进程组，Windows 上是 job object）都会被杀掉。

## 快速上手

第一次运行不带参数的 `jas`，会进入交互式引导（选择 provider、无回显读取 API key、
默认模型），然后打开聊天。或者手动配置。全局设置在 `~/.jas/`（可用 `JAS_HOME`
覆盖）；项目偏好放在 `<root>/.jas/config.json`，个人覆盖放在
`<root>/.jas/config.local.json`：

```sh
jas auth add openrouter                            # key -> ~/.jas/auth.json (0600)，无回显
jas auth add openrouter --env OPENROUTER_API_KEY   # 存引用，不存 key 本身
jas config set base_url https://openrouter.ai/api/v1
jas config set model z-ai/glm-5.3
jas config list                                    # 生效值 + 每个值来自哪里
```

然后：

```sh
jas                                                 # 在本项目里打开内联聊天
jas --continue                                      # 恢复本项目的上一个会话
jas run "add a header comment to main.go"           # 一次性任务
jas run --approve=mutating "..."                    # 确认 shell 和文件编辑
jas run --model z-ai/glm-5.3 "..."                  # 单次运行覆盖模型
jas run --json "..."                                # stdout 上以 JSONL 输出事件流
jas run --trust-project "..."                       # 不询问直接加载 AGENTS.md
jas run --max-tokens 200000 --timeout 30m "..."     # CI 硬上限（退出码 7）
jas run --compact "..."                             # 像聊天一样压缩长运行
jas run --wrap-up --max-turns 40 "..."              # 到达上限时给出回答而不是停下
jas run --read-only "audit ..."                     # 只读、列目录和 grep：不编辑、不执行命令
jas run --resume latest                             # 从上次 jas run 停下的地方继续
jas sessions                                        # 本仓库里的其他 jas 会话
jas receipt --json latest                           # 最近一次会话的结果，一个 JSON 对象
```

每条命令、flag、按键、聊天命令、设置、退出码和事件类型都列在**[手册](docs/manual.md)**（英文）里。

## 聊天

`jas` 打开内联聊天。回复流式输出到终端自身的滚动历史里（没有全屏模式），
位于输入框和状态行之上；状态行显示目录和分支、剩余上下文、配置档、模型、
审批级别和 token 计数。

- **Enter** 发送；回复运行时，Enter 用于**引导**（文字在模型下一步时送达），
  **Ctrl+Q** 排队一个**后续消息**，等这轮结束后发出。**Esc** 停止本轮。
- **`!cmd`** 你自己运行一条 shell 命令；其输出随你的下一条消息一起给代理。
  **`!!cmd`** 输出只留给你自己。两者都在结束时保存到会话日志。
- **后台任务**：`/bg ! cmd`（或代理的 `task_shell`）在后台运行命令；`/tasks`
  列出、查看或停止它们，完成的任务结果会送达代理一次 —— `auto_continue_tasks`
  决定方式：挂起的 `y/N` 提示（默认）、自动回合，或留到你的下一条消息。
- **后台研究员**：`/bg <question>`（或代理的 `task_research`）启动一个只读
  研究员，结束时其报告送达代理；它的审批提示等到聊天空闲时出现。
- **`/`** 打开命令菜单；`/help` 列出所有命令和按键。
- `/model` 切换模型，`/resume` 或 `jas --continue` 重开会话，`/compact` 释放
  上下文，`/reload` 重新读取修改过的 `AGENTS.md` 和技能。
- 编辑和写入在审批提示里以及工具行下方显示 diff。

首次会帮上忙时显示一行 `tip:` 提示来教一条命令（`hints=false` 关闭）。
所有按键和命令：[手册 → Chat](docs/manual.md#chat)（英文）。

## 配置、技能、Web 工具、CI、审批、Shell 安全

以下主题细节较多且更新频繁，未翻译；请阅读英文[手册](docs/manual.md)与
[providers 指南](docs/providers.md)：

- **配置** — 分层 JSON 设置、优先级、环境变量、API key 来源、上下文压缩
  （[手册 → Settings](docs/manual.md#settings)）
- **技能（Skills）** — Agent Skills 的加载、信任与内建技能
  （[手册 → Project context and skills](docs/manual.md#project-context-and-skills)）
- **Web 工具（默认关闭）** — `web_fetch` / `web_search` 的开启方式与安全影响
- **CI** — 无终端运行、预算上限、`--read-only` 安全审计与 PR 审查
  （[In CI](README.md#in-ci)）
- **审批与退出码** — `--approve never|shell|mutating`、`always` 授权规则、
  `jas run` 的完整退出码表（[手册 → Approvals](docs/manual.md#approvals)、
  [Exit codes](docs/manual.md#exit-codes)）
- **Shell 安全** — `shell` 工具默认不沙箱；`--sandbox` 级别、bubblewrap /
  Landlock / Seatbelt、Docker 加固方案

## 文档

以下文档均为英文：

- **[手册](docs/manual.md)** — 每条命令、flag、设置、聊天命令、退出码和事件类型
- **[Providers](docs/providers.md)** — OpenRouter、ollama、本地服务、OpenAI 及其他预设、
  原生 Anthropic、Microsoft Foundry
- **[使用场景](docs/use-cases.md)** — 结对编程、一次性和 CI 运行、由其他代理委派、
  只读审计、项目初始化与 `jas bootstrap`，以及 jas 刻意不做的事
- **[事件日志](docs/event-log.md)** — `--json` 背后带版本号的 JSONL 约定
- **[设计](docs/design.md)** — 架构与范围；jas 与 pi 的对比见
  [§14](docs/design.md#14-jas-vs-pi)。设计评审决定：
  [#1](https://github.com/jasonli0226/jas-agent/issues/1)–[#13](https://github.com/jasonli0226/jas-agent/issues/13)
- **[更新日志](CHANGELOG.md)** · **[贡献指南](CONTRIBUTING.md)** · **[安全](SECURITY.md)**

核心理念：

1. 小核心，一切可插拔 —— 共 6 个接口（[design §3](docs/design.md#3-architecture)）
2. 内联聊天和 `jas run` 共享同一套框架（工具、审批、事件日志）
3. JSONL 事件日志 = 检查点/恢复 + 审计，无需额外机制

## 许可证

MIT
