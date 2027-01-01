# jas-agent

[![CI](https://github.com/jasonli0226/jas-agent/actions/workflows/ci.yml/badge.svg)](https://github.com/jasonli0226/jas-agent/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/jasonli0226/jas-agent)](https://github.com/jasonli0226/jas-agent/releases)
[![Go 1.27+](https://img.shields.io/badge/Go-1.27%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

> 單一靜態二進位制的 Go 程式設計代理 —— 終端內聯聊天用於結對程式設計，`jas run` 用於腳本、CI 與其他代理呼叫。每次執行都會留下可驗證的 JSONL 回執（receipt）。

[English](README.md) | [简体中文](README.zh-CN.md) | 繁體中文 · [文件網站](https://jasonli0226.github.io/jas-agent/)

> 本文是英文版的摘要翻譯，以[英文版](README.md)為準（基於 `550fd03`）。

*儲存庫名為 `jas-agent`，安裝後的命令列工具是 `jas`。*

---

## 一套框架，兩扇門

`jas` 將互動式終端程式設計與 CI 級自動化放在同一個小巧的 Go 二進位制裡，共享同一套工具、審批階梯、金鑰脫敏與帶版本號的 JSONL 事件日誌：

- **內聯聊天（`jas`）** — 由**你**主導時使用。回覆與 diff 直接串流輸出到終端自身的捲動歷史（非全螢幕 TUI，原生捲動、複製貼上與 tmux 照常運作）。
- **一次性任務（`jas run`）** — 由**腳本、CI 或其他代理**呼叫時使用。提供穩定退出碼、串流 `--json` 事件、`--output-schema` JSON 驗證，以及可稽核的執行回執。

[![jas 短片：同一任務分別由內聯聊天與 jas run 完成，並各自留下通過驗證的回執](docs/assets/jas-two-doors.svg)](https://jasonli0226.github.io/jas-agent/#film)

**[▶ 觀看有聲版](https://jasonli0226.github.io/jas-agent/#film)**

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/architecture-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/architecture-light.svg">
  <img alt="jas-agent 架構：一套框架，兩扇門" src="docs/assets/architecture-light.svg" width="100%">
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

## 為什麼選擇 jas？

| | |
|---|---|
| **內聯，而非全螢幕** | 直接輸出到終端捲動歷史，支援內聯 diff、執行中引導、排隊後續訊息與背景任務。 |
| **專為 CI 與委派打造** | 穩定退出碼（`0` 完成、`6` 檢查/schema 失敗、`7` 預算上限）、串流 `--json`、`--read-only` 稽核、可選的 `--subagents`，以及帶自動修復的 `--output-schema` 結構化輸出。 |
| **可驗證的回執** | 每一次模型回合、工具呼叫、審批和 token 計數都記錄在 `~/.jas/sessions/<id>/events.jsonl`（金鑰已脫敏），可用 `jas receipt` 彙總或驗證鏈條。 |
| **專案級規則即程式碼** | 提交 `.jas/scenario.yaml` 定義結束檢查、按檔案 `edit_check` 與受保護路徑；`jas bootstrap` 可掃描專案自動起草（並可選產生 `AGENTS.md`）。 |
| **縱深防護** | 分層審批（`--approve never\|shell\|mutating`）、敏感檔案拒絕底線與脫敏、專案信任提示，以及可選的系統級沙箱（`--sandbox`：bubblewrap、Landlock、Seatbelt）。 |
| **模型無關且可擴展** | 支援 OpenRouter、OpenAI、Ollama、vLLM、DeepSeek、Groq、原生 Anthropic（實驗性）等；相容 [Agent Skills](https://agentskills.io)（Claude Code / opencode / pi 技能直接使用）、命名配置檔與可審查的記憶清理（`jas dream`）。 |

## 安裝

**Homebrew（macOS 與 Linux）：**

```sh
brew install jasonli0226/tap/jas
```

**預編譯二進位制** — Linux（amd64、arm64）、macOS（amd64、arm64）與 Windows（amd64）的靜態建置（`CGO_ENABLED=0`）及 `checksums.txt` 發佈在 [GitHub Releases](https://github.com/jasonli0226/jas-agent/releases)。

**使用 Go 1.27+：**

```sh
go install github.com/jasonli0226/jas-agent/cmd/jas@latest
```

**從原始碼建置：**

```sh
git clone https://github.com/jasonli0226/jas-agent
cd jas-agent
make build            # -> ./bin/jas
```

## 快速上手

### 互動式引導 + 聊天

在任意專案目錄直接執行 `jas`。首次執行會引導選擇 provider、無回顯儲存 API key、設定預設模型，並選擇 jas 的謹慎程度（以及是否允許連網），檢查設定後直接進入內聯聊天：

```sh
jas
```

### 命令列設定

```sh
jas auth add openrouter                            # 儲存到 ~/.jas/auth.json (0600)，無回顯
jas config set provider openrouter
jas config set model z-ai/glm-5.3

jas                                                # 開啟內聯聊天
jas run "add a table-driven test for parseConfig"  # 執行一次性任務
```

### 透過 Ollama 使用本地模型（無需 API key）

```sh
jas config set provider ollama
jas config set model qwen2.5-coder
jas
```

OpenAI、DeepSeek、Groq、vLLM、LM Studio、llama.cpp、Microsoft Foundry 與原生 Anthropic 的設定見 [docs/providers.md](docs/providers.md)（英文）。

## 聊天

`jas` 執行在終端捲動歷史底部，上方是回覆與 diff，下方是輸入框和狀態列（目錄/分支、剩餘上下文、配置檔、模型、審批層級、token 計數）：

- **執行中引導或排隊** — 回覆進行時按 **Enter** 引導下一步，**Ctrl+Q** 排隊後續訊息，**Esc** 停止目前回合。
- **自己執行 shell** — `!cmd` 執行指令並把輸出附帶給下一則訊息；`!!cmd` 輸出只留給自己。
- **背景任務** — `/bg ! go test ./...` 在背景執行指令；`/bg <問題>` 啟動唯讀子代理；`/tasks` 統一管理。
- **子代理** — 代理可把獨立的查詢或編輯任務委派給擁有獨立上下文視窗的子代理，並可指定其他 profile；按 **Ctrl+T** 開啟內聯檢查面板，查看、引導或停止它。`jas run` 預設關閉（用 `--subagents` 啟用）。
- **內聯 diff 與斜線命令** — 檔案寫入與編輯直接展示 diff；按 `/` 開啟命令選單（`/model`、`/provider`、`/resume`、`/compact`、`/profile`、`/settings`、`/reload`、`/help`）。
- **隨時續接** — `jas --continue` 以當機安全重播恢復本專案最近一次工作階段。

完整按鍵與聊天命令：[手冊 → Chat](docs/manual.md#chat)（英文）。

## 命令

| 命令 | 作用 |
|---|---|
| `jas` | 在目前專案開啟內聯聊天（首次執行進入引導） |
| `jas run "task"` | 供腳本、CI 和其他代理呼叫的一次性任務（`--json`、`--output-schema`、`--subagents`、退出碼） |
| `jas bootstrap` | 掃描專案並起草 `.jas/scenario.yaml`（可選起草 `AGENTS.md`） |
| `jas receipt [verify] <id\|latest\|path>` | 彙總工作階段結果、匯出 Markdown 或驗證事件鏈 |
| `jas export [--content] <id\|latest\|path>` | 將一個工作階段作為 OpenTelemetry 追蹤（trace）傳送，預設不含訊息文字 |
| `jas config set\|get\|unset\|list\|init\|doctor` | 管理分層設定；`doctor` 找出無效或被忽略的設定 |
| `jas auth add\|list\|rm\|rotate` | 儲存 API key（`0600`）或 `$ENV_VAR` 參照 |
| `jas profile list\|use\|new\|show` | 按名組織的技能、`AGENTS.md` 與設定（支援 `extends`） |
| `jas skill install\|remove\|list` | 為其他代理安裝 `jas-run` 委派技能，或將技能包安裝到配置檔 |
| `jas sessions` | 列出本儲存庫中其他活躍的 `jas` 工作階段（含 worktree） |
| `jas memory` | 查看按配置檔與專案儲存的記憶 |
| `jas dream` | 提出可審查的記憶清理方案（`list\|diff\|apply\|discard\|undo`） |
| `jas sandbox check` | 查看本機支援的 shell 沙箱後端 |

各命令完整參數：[手冊 → Commands](docs/manual.md#commands)（英文）。

## 設定、CI 與 Shell 安全

以下主題細節較多且更新頻繁，請直接參閱英文文件：

- **CI、腳本與代理委派** — GitHub Actions 範例、`--output-schema`、`--read-only` 稽核與預算上限（[README → In CI](README.md#in-ci-scripts--agent-delegation)、[使用情境](docs/use-cases.md)）
- **設定與技能** — 7 個常用基礎設定項、分層優先順序與 Agent Skills 探索（[README → Configuration & skills](README.md#configuration--skills)、[手冊 → Settings](docs/manual.md#settings)）
- **Shell 安全** — `shell` 工具預設不沙箱；`--sandbox` 層級（bubblewrap / Landlock / Seatbelt）及容器隔離方案（[README → Shell safety](README.md#shell-safety)、[手冊 → Shell sandbox](docs/manual.md#shell-sandbox)）

## 文件

以下文件均為英文：

- **[文件索引](docs/README.md)** — 使用者指南、協定契約與架構文件導覽
- **[手冊](docs/manual.md)** — 完整參考：每條命令、flag、設定、聊天命令、退出碼與事件類型
- **[Providers](docs/providers.md)** — OpenRouter、Ollama、vLLM、OpenAI、Anthropic、Foundry 等設定範例
- **[使用情境與實務](docs/use-cases.md)** — 結對程式設計、CI 管線、Docker 沙箱、唯讀稽核、情境與代理委派
- **[事件日誌契約](docs/event-log.md)** — `--json`、工作階段恢復與 `jas receipt` 背後的 v1 JSONL 規範
- **[設計文件](docs/design.md)** — 架構（6 個核心介面）、權衡與路線圖
- **[更新日誌](CHANGELOG.md)** · **[貢獻指南](CONTRIBUTING.md)** · **[安全政策](SECURITY.md)**

## 許可證

[MIT](LICENSE)
