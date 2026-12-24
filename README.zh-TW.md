# jas-agent

> 一個用 Go 編寫的小巧、快速的程式設計代理（coding-agent）框架。內聯聊天、JSONL
> 審計日誌，以及適合 CI 的 `jas run`。

English | [简体中文](README.zh-CN.md) | 繁體中文

> 本文是英文版的摘要翻譯，以[英文版](README.md)為準（基於 `e89d49e`）。

專案名為 jas-agent，安裝後的命令是 `jas`。

## 目錄

- [簡介](#簡介)
- [命令](#命令)
- [安裝](#安裝)
- [快速上手](#快速上手)
- [聊天](#聊天)
- [配置、技能、Web 工具、CI、審批、Shell 安全](#配置技能web-工具ci審批shell-安全)
- [文件](#文件)
- [許可證](#許可證)

## 簡介

jas 是一個單一靜態 Go 二進位制，用於日常程式設計，並自帶"回執"（receipt）。一套框架，兩扇門：

- **chat** — 終端裡的內聯結對程式設計（`jas`），由你來主導。滾動歷史留在你的終端裡
  （Bubble Tea `Println`），沒有全屏 TUI。
- **`jas run`** — 可被呼叫的程式設計任務，由其他東西主導：指令碼、CI 或另一個代理。
  `jas run "task"` 返回穩定的退出碼（0 完成、6 專案檢查仍失敗、7 預算上限，……），
  `--json` 以 JSONL 流式輸出與聊天相同的事件日誌：每一次模型步驟、工具呼叫和審批的
  回執。

兩扇門共享同一套工具、審批、拒絕/脫敏規則和事件日誌。圍繞它們：

- **場景（scenarios）** — 提交到倉庫的 `.jas/scenario.yaml` 描述這個倉庫是什麼，
  以及 jas 強制執行哪些規則：`jas run` 結束時執行的 `check`、`write` 和 `edit`
  不得觸碰的路徑、按檔案的 `edit_check`，以及命名專案命令（見[手冊](docs/manual.md#scenarios)，英文）。
  場景會執行命令，因此需要專案信任。`jas bootstrap` 透過只讀掃描倉庫起草一份場景，
  配置了模型時還會用一次簡短的只讀模型研究來打磨；研究也可能起草 `AGENTS.md`，
  只有在你確認後才寫入（[手冊](docs/manual.md#jas-bootstrap)，英文）。
- **配置檔（profiles）** — `~/.jas/profiles/<name>/` 下按名組織的技能、`AGENTS.md`
  和設定集合；用 `--profile` 或 `JAS_PROFILE` 選擇，或在聊天裡用 `/profile` 實時切換。
  配置檔可以 `extends` 父配置檔，繼承其指令、技能和設定（見[手冊](docs/manual.md#profiles)，英文）。
- **夢境（dreams）** — `jas dream` 讀取最近的會話和配置檔的記憶庫，提出一次清理；
  用 `jas dream diff` 審查，在 `jas dream apply` 之前什麼都不會改
  （見[手冊](docs/manual.md#dreams)，英文）。
- **可見** — 每一步都是帶版本號的 JSONL 事件（審計 + 恢復）
- **CI 就緒** — `jas run --json`、穩定退出碼、金鑰拒絕/脫敏
- **有防護** — 審批階梯、拒絕底線和脫敏，可選的 shell 沙箱（`--sandbox`），以及用於審計和審查的 `jas run --read-only`
- **精簡** — 快取友好的提示詞、並行讀取、有上限且省略的工具輸出

支援 OpenAI 相容端點（OpenRouter、OpenAI、DeepSeek、Groq 及其他預設、vLLM、
ollama）和原生 Anthropic Messages（實驗性）；MCP 客戶端*（計劃中）*。模型是大腦；
jas 是神經系統。

jas 和 pi 各司其職：pi 深耕互動式程式設計產品介面；jas 讓聊天和專案初始化跑在
CI 級的框架上（事件日誌、退出碼），可供指令碼或另一個代理呼叫。按任務選用即可 ——
見 [design §14](docs/design.md#14-jas-vs-pi) 和 [docs/use-cases.md](docs/use-cases.md)（英文）。

## 命令

| 命令 | 作用 |
|---|---|
| `jas` | 在本專案裡打開內聯聊天；第一次執行會引導設定 |
| `jas run "task"` | 一次性任務，供指令碼、CI 和其他代理呼叫（`--json`、退出碼） |
| `jas config set\|get\|unset\|list\|init` | 分層設定 |
| `jas auth add\|list\|rm\|rotate` | API key（以 0600 儲存，或儲存環境變數引用） |
| `jas profile list\|use\|new\|show` | 按名組織的技能、`AGENTS.md` 和設定 |
| `jas skill install\|remove\|list` | 把 `jas-run` 技能安裝到其他代理能找到的位置，或把技能包（git URL 或資料夾）安裝到 jas 設定檔 |
| `jas sessions` | 本倉庫裡的其他 jas 會話，包括 worktree |
| `jas receipt [verify] <id\|latest\|path>` | 會話日誌的結果摘要，或檢查其鏈條 |
| `jas memory` | 代理按配置檔和專案記住的內容 |
| `jas dream` | 提出一次記憶清理；用 `list\|diff\|apply\|discard\|undo` 審查 |
| `jas bootstrap` | 從倉庫起草 `.jas/scenario.yaml`（也可起草 `AGENTS.md`） |
| `jas sandbox check` | 本機能給會話提供的 shell 沙箱 |

各命令的 flag：[手冊 → Commands](docs/manual.md#commands)（英文）。

## 安裝

需要 Go 1.27+：

```sh
go install github.com/jasonli0226/jas-agent/cmd/jas@latest
```

從克隆的倉庫構建：

```sh
go install ./cmd/jas            # 在倉庫根目錄；或：make build  ->  ./bin/jas
make chat                       # 重新構建並對當前程式碼開啟聊天
make chat ARGS=--continue       # 同上，恢復上一個會話（DIR=... 指定專案）
```

二進位制是靜態的（`CGO_ENABLED=0`）；大小取決於目標平臺、Go 版本和構建引數。
`make build` 和釋出構建使用 `-ldflags="-s -w"` 去除符號和除錯資訊；普通
`go install ./cmd/jas` 不會。`jas --version`（以及聊天橫幅）顯示釋出 tag，
`make build`/`make install` 顯示 `git describe`，普通的 `go install`/`go build`
顯示 Go 打上的模組版本（帶提交的偽版本）；`go run` 顯示 `dev`。

每個 `v*` tag 的 GitHub release 附帶 Linux（amd64、arm64）、macOS（amd64、
arm64）和 Windows（amd64）的釋出構建，以及 `checksums.txt`。`shell` 工具在
Linux 和 macOS 上執行 `sh -c`，在 Windows 上執行 `cmd /d /s /c`；在所有平臺上，
呼叫結束時子程序的整棵程序樹（程序組，Windows 上是 job object）都會被殺掉。

## 快速上手

第一次執行不帶引數的 `jas`，會進入互動式引導（選擇 provider、無回顯讀取 API key、
預設模型），然後開啟聊天。或者手動配置。全域性設定在 `~/.jas/`（可用 `JAS_HOME`
覆蓋）；專案偏好放在 `<root>/.jas/config.json`，個人覆蓋放在
`<root>/.jas/config.local.json`：

```sh
jas auth add openrouter                            # key -> ~/.jas/auth.json (0600)，無回顯
jas auth add openrouter --env OPENROUTER_API_KEY   # 存引用，不存 key 本身
jas config set base_url https://openrouter.ai/api/v1
jas config set model z-ai/glm-5.3
jas config list                                    # 生效值 + 每個值來自哪裡
```

然後：

```sh
jas                                                 # 在本專案裡開啟內聯聊天
jas --continue                                      # 恢復本專案的上一個會話
jas run "add a header comment to main.go"           # 一次性任務
jas run --approve=mutating "..."                    # 確認 shell 和檔案編輯
jas run --model z-ai/glm-5.3 "..."                  # 單次執行覆蓋模型
jas run --json "..."                                # stdout 上以 JSONL 輸出事件流
jas run --trust-project "..."                       # 不詢問直接載入 AGENTS.md
jas run --max-tokens 200000 --timeout 30m "..."     # CI 硬上限（退出碼 7）
jas run --compact "..."                             # 像聊天一樣壓縮長執行
jas run --wrap-up --max-turns 40 "..."              # 到達上限時給出回答而不是停下
jas run --read-only "audit ..."                     # 只讀、列目錄和 grep：不編輯、不執行命令
jas run --resume latest                             # 從上次 jas run 停下的地方繼續
jas sessions                                        # 本倉庫裡的其他 jas 會話
jas receipt --json latest                           # 最近一次會話的結果，一個 JSON 物件
```

每條命令、flag、按鍵、聊天命令、設定、退出碼和事件型別都列在**[手冊](docs/manual.md)**（英文）裡。

## 聊天

`jas` 開啟內聯聊天。回覆流式輸出到終端自身的滾動歷史裡（沒有全屏模式），
位於輸入框和狀態行之上；狀態行顯示目錄和分支、剩餘上下文、配置檔、模型、
審批級別和 token 計數。

- **Enter** 傳送；回覆執行時，Enter 用於**引導**（文字在模型下一步時送達），
  **Ctrl+Q** 排隊一個**後續訊息**，等這輪結束後發出。**Esc** 停止本輪。
- **`!cmd`** 你自己執行一條 shell 命令；其輸出隨你的下一條訊息一起給代理。
  **`!!cmd`** 輸出只留給你自己。兩者都在結束時儲存到會話日誌。
- **後臺任務**：`/bg ! cmd`（或代理的 `task_shell`）在後臺執行命令；`/tasks`
  列出、檢視或停止它們，完成的任務結果會送達代理一次 —— `auto_continue_tasks`
  決定方式：掛起的 `y/N` 提示（預設）、自動回合，或留到你的下一條訊息。
- **後臺研究員**：`/bg <question>`（或代理的 `task_research`）啟動一個只讀
  研究員，結束時其報告送達代理；它的審批提示等到聊天空閒時出現。
- **`/`** 開啟命令選單；`/help` 列出所有命令和按鍵。
- `/model` 切換模型，`/resume` 或 `jas --continue` 重開會話，`/compact` 釋放
  上下文，`/reload` 重新讀取修改過的 `AGENTS.md` 和技能。
- 編輯和寫入在審批提示裡以及工具行下方顯示 diff。

首次會幫上忙時顯示一行 `tip:` 提示來教一條命令（`hints=false` 關閉）。
所有按鍵和命令：[手冊 → Chat](docs/manual.md#chat)（英文）。

## 配置、技能、Web 工具、CI、審批、Shell 安全

以下主題細節較多且更新頻繁，未翻譯；請閱讀英文[手冊](docs/manual.md)與
[providers 指南](docs/providers.md)：

- **配置** — 分層 JSON 設定、優先順序、環境變數、API key 來源、上下文壓縮
  （[手冊 → Settings](docs/manual.md#settings)）
- **技能（Skills）** — Agent Skills 的載入、信任與內建技能
  （[手冊 → Project context and skills](docs/manual.md#project-context-and-skills)）
- **Web 工具（預設關閉）** — `web_fetch` / `web_search` 的開啟方式與安全影響
- **CI** — 無終端執行、預算上限、`--read-only` 安全稽核與 PR 審查
  （[In CI](README.md#in-ci)）
- **審批與退出碼** — `--approve never|shell|mutating`、`always` 授權規則、
  `jas run` 的完整退出碼表（[手冊 → Approvals](docs/manual.md#approvals)、
  [Exit codes](docs/manual.md#exit-codes)）
- **Shell 安全** — `shell` 工具預設不沙箱；`--sandbox` 級別、bubblewrap /
  Landlock / Seatbelt、Docker 加固方案

## 文件

以下文件均為英文：

- **[手冊](docs/manual.md)** — 每條命令、flag、設定、聊天命令、退出碼和事件類型
- **[Providers](docs/providers.md)** — OpenRouter、ollama、本地服務、OpenAI 及其他預設、
  原生 Anthropic、Microsoft Foundry
- **[使用場景](docs/use-cases.md)** — 結對程式設計、一次性和 CI 執行、由其他代理委派、
  唯讀稽核、專案初始化與 `jas bootstrap`，以及 jas 刻意不做的事
- **[事件日誌](docs/event-log.md)** — `--json` 背後帶版本號的 JSONL 約定
- **[設計](docs/design.md)** — 架構與範圍；jas 與 pi 的對比見
  [§14](docs/design.md#14-jas-vs-pi)。設計評審決定：
  [#1](https://github.com/jasonli0226/jas-agent/issues/1)–[#13](https://github.com/jasonli0226/jas-agent/issues/13)
- **[更新日誌](CHANGELOG.md)** · **[貢獻指南](CONTRIBUTING.md)** · **[安全](SECURITY.md)**

核心理念：

1. 小核心，一切可插拔 —— 共 6 個介面（[design §3](docs/design.md#3-architecture)）
2. 內聯聊天和 `jas run` 共享同一套框架（工具、審批、事件日誌）
3. JSONL 事件日誌 = 檢查點/恢復 + 審計，無需額外機制

## 許可證

MIT
