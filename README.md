# jas-agent

[![CI](https://github.com/jasonli0226/jas-agent/actions/workflows/ci.yml/badge.svg)](https://github.com/jasonli0226/jas-agent/actions/workflows/ci.yml)
[![Docs](https://img.shields.io/badge/Docs-GitHub%20Pages-0969da?logo=githubpages&logoColor=white)](https://jasonli0226.github.io/jas-agent/)
[![Release](https://img.shields.io/github/v/release/jasonli0226/jas-agent)](https://github.com/jasonli0226/jas-agent/releases)
[![Go 1.27+](https://img.shields.io/badge/Go-1.27%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

> **jas-agent** (`jas`) is a single-binary coding agent in Go — inline terminal chat for pair programming and scriptable `jas run` for CI, scripts, and other agents. Every run leaves a verifiable JSONL receipt.

English | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md) · [Docs site](https://jasonli0226.github.io/jas-agent/)

*The repository is `jas-agent`; the CLI command it installs is `jas`.*

---

## One harness, two doors

Most coding agents optimize for either interactive terminal UI or ad-hoc scripting. `jas-agent` (`jas`) puts both on the same small Go binary—sharing one toolset, approval ladder, secret redaction layer, and versioned JSONL event log:

- **Inline chat (`jas`)** when **you** are driving — replies and diffs stream directly into your terminal's own scrollback (no fullscreen TUI takeover, so native scroll, copy/paste, and tmux keep working).
- **One-shot jobs (`jas run`)** when a **script, CI pipeline, or another agent** is driving — deterministic exit codes, streaming `--json` events, `--output-schema` validation, and an auditable receipt at the end.

[![jas film: one task fixed in inline chat and with jas run, each ending in a verified receipt](docs/assets/jas-two-doors.svg)](https://jasonli0226.github.io/jas-agent/#film)

**[▶ Watch with sound](https://jasonli0226.github.io/jas-agent/#film)**

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/architecture-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/architecture-light.svg">
  <img alt="jas-agent architecture: one harness, two doors" src="docs/assets/architecture-light.svg" width="100%">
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

## Why jas-agent?

| | |
|---|---|
| **Inline, not fullscreen** | Streams straight into your terminal scrollback with inline diffs, mid-run steering, queued follow-ups, and background tasks. |
| **Built for CI & delegation** | Stable exit codes (`0` done, `6` check/schema failed, `7` budget cap), streaming `--json` JSONL, `--read-only` audits, opt-in `--subagents`, and `--output-schema` JSON validation with automatic repair. |
| **Verifiable receipts** | Every model turn, tool call, approval, and token count is logged to `~/.jas/sessions/<id>/events.jsonl` (secrets redacted). Summarize or chain-verify any run with `jas receipt`. |
| **Repo guardrails as code** | Commit `.jas/scenario.yaml` to enforce end-of-run checks, per-file `edit_check` hooks, and protected paths. `jas bootstrap` scans a repo to draft one (and optionally `AGENTS.md`). |
| **Defense in depth** | Layered approvals (`--approve never\|shell\|mutating`), secret deny-floor & redaction, project trust prompts, and opt-in OS sandboxing (`--sandbox` via bubblewrap, Landlock, or Seatbelt). |
| **Model-agnostic & extensible** | Works with OpenRouter, OpenAI, Ollama, vLLM, DeepSeek, Groq, native Anthropic (experimental), and more. Compatible with [Agent Skills](https://agentskills.io) (Claude Code, opencode, pi), named profiles, and reviewed memory cleanup (`jas dream`). |

## Install

**Homebrew (macOS & Linux):**

```sh
brew install jasonli0226/tap/jas
```

**Prebuilt binaries** — static (`CGO_ENABLED=0`) builds for Linux (amd64, arm64), macOS (amd64, arm64), and Windows (amd64), with `checksums.txt`, are published on [GitHub Releases](https://github.com/jasonli0226/jas-agent/releases).

**With Go 1.27+:**

```sh
go install github.com/jasonli0226/jas-agent/cmd/jas@latest
```

**From source:**

```sh
git clone https://github.com/jasonli0226/jas-agent
cd jas-agent
make build            # -> ./bin/jas
```

## Quick start

### Interactive setup + chat

Run `jas` in any project directory. On first run, it walks you through picking a provider, storing your API key without echo, choosing a default model, and how careful jas should be (and whether it may use the web)—then checks the setup and opens inline chat:

```sh
jas
```

### Configure from the command line

```sh
jas auth add openrouter                            # stored in ~/.jas/auth.json (0600), no echo
jas config set provider openrouter
jas config set model z-ai/glm-5.3

jas                                                # open inline chat
jas run "add a table-driven test for parseConfig"  # run a one-shot task
```

### Local models with Ollama (no API key)

```sh
jas config set provider ollama
jas config set model qwen2.5-coder
jas
```

See [docs/providers.md](docs/providers.md) for OpenAI, DeepSeek, Groq, vLLM, LM Studio, llama.cpp, Microsoft Foundry, and native Anthropic setup.

## Chat

`jas` runs inline above a compact input box and status bar (directory/branch, context left, profile, model, approval level, token counts):

- **Steer or queue mid-run** — press **Enter** while the model is working to steer its next step, **Ctrl+Q** to queue a follow-up for when the turn ends, or **Esc** to stop.
- **Run shell yourself** — `!cmd` runs a command and includes its output with your next message; `!!cmd` keeps the output private.
- **Background work** — `/bg ! go test ./...` runs a shell command in the background; `/bg <question>` starts a read-only subagent; `/tasks` manages both.
- **Subagents** — the agent can delegate a self-contained lookup or edit to a subagent with its own context window, optionally on another profile; **Ctrl+T** opens an inline inspector to watch, steer, or stop it. Off by default in `jas run` (`--subagents`).
- **Inline diffs & slash commands** — file writes/edits render diffs inline; press `/` for the command menu (`/model`, `/provider`, `/resume`, `/compact`, `/profile`, `/settings`, `/reload`, `/help`).
- **Resume anytime** — `jas --continue` reopens the project's latest session with crash-safe replay.

Full keybindings and chat commands: [manual → Chat](docs/manual.md#chat).

## In CI, scripts & agent delegation

`jas run` needs no TTY and no `~/.jas/` directory—configure it via `JAS_*` environment variables, enforce token/time budgets (exit `7`), and gate pipelines on exit codes or validated JSON output.

### Example: GitHub Actions read-only security audit

```yaml
- name: Security audit
  env:
    JAS_PROVIDER: openrouter
    JAS_MODEL: z-ai/glm-5.3
    JAS_API_KEY: ${{ secrets.OPENROUTER_API_KEY }}
  run: |
    jas run --read-only --trust-project --timeout 20m \
      --output-schema .jas/audit-schema.json -o audit.json \
      "security audit of this repository"
    jq -e '.verdict == "pass"' audit.json
```

> **Note for fork PRs:** leave `--trust-project` off on pull requests from forks, since fork authors control `AGENTS.md`, project skills, and `.jas/scenario.yaml`.

### Useful `jas run` patterns

```sh
jas run --approve=mutating "upgrade deprecated calls in pkg/"   # confirm shell + edits
jas run --json --max-tokens 200000 --timeout 20m "..."          # JSONL event stream + hard caps
jas run --read-only "review pr.diff; cite file:line"            # read, ls, grep only
jas run --wrap-up --max-turns 40 "..."                          # summarize at cap instead of failing
jas run --resume latest                                         # continue a stopped run
jas skill install                                               # install jas-run skill for Claude Code / other agents
```

More recipes (Docker isolation, PR reviews, agent-to-agent delegation, exit code contract): [docs/use-cases.md](docs/use-cases.md) and [manual → Exit codes](docs/manual.md#exit-codes).

## Commands

| Command | Description |
|---|---|
| `jas` | Inline chat in the current project (first run onboards) |
| `jas run "task"` | One-shot task for scripts, CI, and other agents (`--json`, `--output-schema`, `--subagents`, exit codes) |
| `jas bootstrap` | Scan the repo and draft `.jas/scenario.yaml` (and optionally `AGENTS.md`) |
| `jas receipt [verify] <id\|latest\|path>` | Summarize a session's outcome, export Markdown, or verify its event chain |
| `jas export [--content] <id\|latest\|path>` | Send one session as an OpenTelemetry trace, without message text by default |
| `jas config set\|get\|unset\|list\|init\|doctor` | Manage layered settings; `doctor` finds broken or ignored ones |
| `jas auth add\|list\|rm\|rotate` | Store API keys (`0600`) or `$ENV_VAR` references |
| `jas profile list\|use\|new\|show` | Named bundles of skills, `AGENTS.md`, and settings (supports `extends`) |
| `jas skill install\|remove\|list` | Install the `jas-run` delegation skill for other agents, or a skill pack into a profile |
| `jas sessions` | List other active `jas` sessions in this repo (worktrees included) |
| `jas memory` | Inspect per-profile and per-project memory |
| `jas dream` | Propose a reviewed memory cleanup (`list\|diff\|apply\|discard\|undo`) |
| `jas sandbox check` | Show which shell sandbox backend this machine supports |

All flags and subcommands: [manual → Commands](docs/manual.md#commands).

## Configuration & skills

Most users only need a handful of settings (set via `jas config set`, `JAS_<KEY>` env vars, or `/settings` in chat):

| Key | Purpose |
|---|---|
| `provider` | Vendor preset (`openrouter`, `ollama`, `openai`, …) or custom provider |
| `model` | Default model for every session |
| `approve` | Prompt before shell calls (`shell`) or also file edits (`mutating`) |
| `sandbox` | Confine model shell commands (`off` \| `auto` \| `required` \| `strict`) |
| `web_tools` | Opt-in `web_fetch` and `web_search` (off by default) |
| `reasoning_effort` | Cap thinking depth on reasoning models (`low`, `medium`, `high`, `off`) |
| `profile` | Active bundle of skills, instructions, and settings |

Settings layer in order: **CLI flag > `JAS_*` env > `.jas/config.local.json` > `.jas/config.json` > profile > `~/.jas/config.json` > default**. Project-level settings and `AGENTS.md` apply only after you trust the project, and API endpoints (`base_url`, `providers.*`) can never be overridden by a cloned repo.

**Skills:** `jas` discovers [Agent Skills](https://agentskills.io) (`SKILL.md`) from `.agents/skills/`, `.claude/skills/`, and `~/.jas/profiles/<name>/skills/`, plus built-in skills (`jas`, `skill-creator`, `security-audit`, and `jas-run`). Trigger any skill directly with `/skill:<name>`.

Full reference: [manual → Settings](docs/manual.md#settings) · [manual → Project context and skills](docs/manual.md#project-context-and-skills).

## Shell safety

**By default, the `shell` tool is not sandboxed.** File-tool path confinement and the secret deny-floor apply to `read`/`write`/`edit`, whereas `shell` runs with your user permissions (with an allowlisted environment). Use `--approve=shell` or `--approve=mutating` to review commands interactively.

For unattended or tighter runs, opt in to the built-in OS sandbox (`--sandbox=auto|required|strict`):

- **Linux:** bubblewrap (preferred) or Landlock
- **macOS:** Seatbelt (`sandbox-exec`)
- **Windows:** run `jas` inside WSL2

Sandboxed commands get a read-only filesystem outside the project, a private temp dir, and hidden home credential directories (`~/.ssh`, `~/.aws`, `~/.kube`, `~/.jas`, etc.), while keeping network access open. Run `jas sandbox check` to see what your machine supports. For full network and `$HOME` isolation, run `jas` inside Docker or `bubblewrap`—see [manual → Shell sandbox](docs/manual.md#shell-sandbox) and [docs/use-cases.md](docs/use-cases.md#10-unattended-runs-with-a-shell-sandbox---sandbox) for recipes.

## Documentation

Browse the rendered docs at **[jasonli0226.github.io/jas-agent](https://jasonli0226.github.io/jas-agent/)**, or read the source Markdown directly:

| Guide | What's inside |
|---|---|
| **[Docs Index](docs/README.md)** | Map of user guides, contracts, and architecture docs |
| **[Manual](docs/manual.md)** | Complete reference: every command, flag, setting, chat key, exit code, and event |
| **[Providers](docs/providers.md)** | Setup recipes for OpenRouter, Ollama, vLLM, OpenAI, Anthropic, Foundry, and more |
| **[Use Cases & Recipes](docs/use-cases.md)** | Pair programming, CI pipelines, Docker sandboxing, audits, scenarios, and delegation |
| **[Event Log Contract](docs/event-log.md)** | Versioned v1 JSONL schema behind `--json`, resume, and `jas receipt` |
| **[Design](docs/design.md)** | Architecture (6 core interfaces), trade-offs, and roadmap |
| **[Changelog](CHANGELOG.md)** · **[Contributing](CONTRIBUTING.md)** · **[Security](SECURITY.md)** | Releases, development setup, and vulnerability reporting |

## Contributing

Pull requests are welcome, from one-line fixes to new features. Pick an issue labelled [`good first issue`](https://github.com/jasonli0226/jas-agent/labels/good%20first%20issue) or [`help wanted`](https://github.com/jasonli0226/jas-agent/labels/help%20wanted), or open one to discuss a larger change first. [CONTRIBUTING.md](CONTRIBUTING.md) covers setup and what a mergeable PR needs.

Thanks to everyone who has contributed:

<a href="https://github.com/jasonli0226/jas-agent/graphs/contributors"><img src="https://contrib.rocks/image?repo=jasonli0226/jas-agent" alt="Contributors" /></a>

## License

[MIT](LICENSE)
