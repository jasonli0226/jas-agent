# jas-agent

> A tiny, fast coding-agent harness in Go. Inline chat, a JSONL audit trail,
> and CI-friendly `jas run`.

English | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

The project is jas-agent; the command it installs is `jas`.

## Contents

- [What it does](#what-it-does)
- [Commands](#commands)
- [Install](#install)
- [Quick start](#quick-start)
- [Chat](#chat)
- [Configuration](#configuration)
- [Skills](#skills)
- [Web tools (opt-in)](#web-tools-opt-in)
- [In CI](#in-ci)
- [Approvals and exit codes](#approvals-and-exit-codes)
- [Shell safety](#shell-safety)
- [Benchmarks](#benchmarks)
- [Documentation](#documentation)
- [License](#license)

## What it does

jas is a single static Go binary for day-to-day coding with a receipt. One
harness, two doors:

- **chat** — inline pair programming in the terminal (`jas`), when you are
  driving. Scrollback stays in your terminal (Bubble Tea `Println`); no
  fullscreen TUI.
- **`jas run`** — an invocable coding job, when something else is driving:
  a script, CI, or another agent. `jas run "task"` returns a stable exit code
  (0 done, 6 the project check still fails, 7 a budget cap, …), and
  `--json` streams the same JSONL event log the chat writes: the receipt of
  every model step, tool call and approval.

Both doors share the tools, approvals, deny/redact rules and event log. Around
them:

- **scenarios** — a checked-in `.jas/scenario.yaml` says what the repo is and
  which rules jas enforces: a `check` that `jas run` runs at the end, paths
  `write` and `edit` must not touch, a per-file `edit_check`, and named
  project commands (see the [manual](docs/manual.md#scenarios)). It runs
  commands, so it needs project trust. `jas bootstrap` drafts one from a
  read-only scan of the repo, refined by a short read-only model study when
  a model is configured; the study may also draft `AGENTS.md`, written only
  after you say yes ([manual](docs/manual.md#jas-bootstrap)).
- **profiles** — named bundles of skills, `AGENTS.md` and settings under
  `~/.jas/profiles/<name>/`; pick one with `--profile` or `JAS_PROFILE`, or
  switch live in the chat with `/profile`. A profile may `extends` a parent to
  inherit its instructions, skills and settings (see the [manual](docs/manual.md#profiles)).
- **dreams** — `jas dream` reads recent sessions and the profile's memory
  store and proposes a cleanup; you review it with `jas dream diff` and
  nothing changes until `jas dream apply` (see the [manual](docs/manual.md#dreams)).
- **visible** — every step is a versioned JSONL event (audit + resume)
- **CI-ready** — `jas run --json`, stable exit codes, secrets deny/redact
- **guarded** — approval ladder, deny floor and redaction, an opt-in shell
  sandbox (`--sandbox`) and `jas run --read-only` for audits and reviews
- **lean** — cache-friendly prompts, parallel reads, capped and elided tool
  output

OpenAI-compatible endpoints (OpenRouter, OpenAI, DeepSeek, Groq and other
presets, vLLM, ollama) and native Anthropic Messages (experimental); MCP client
*(planned)*. The model is the brain; jas is the nervous system.

jas and pi do different jobs: pi goes deep on interactive coding product
surface; jas keeps chat and project setup on a CI-grade harness (event log,
exit codes) that a script or another agent can call. Use whichever fits the
job — see [design §14](docs/design.md#14-jas-vs-pi) and
[docs/use-cases.md](docs/use-cases.md).

## Commands

| command | does |
|---|---|
| `jas` | inline chat in this project; the first run onboards you |
| `jas run "task"` | one-shot task for scripts, CI and other agents (`--json`, exit codes) |
| `jas config set\|get\|unset\|list\|init` | layered settings |
| `jas auth add\|list\|rm\|rotate` | API keys (stored 0600, or as an env-var reference) |
| `jas profile list\|use\|new\|show` | named bundles of skills, `AGENTS.md` and settings |
| `jas skill install\|remove\|list` | install the `jas-run` skill where other agents find it, or a skill pack (git URL or folder) into a jas profile |
| `jas sessions` | other jas sessions in this repo, worktrees included |
| `jas receipt [verify] <id\|latest\|path>` | outcome summary of a session log, or a check of its chain |
| `jas memory` | what the agent remembers, per profile and project |
| `jas dream` | propose a memory cleanup; `list\|diff\|apply\|discard\|undo` to review it |
| `jas bootstrap` | draft `.jas/scenario.yaml` (and optionally `AGENTS.md`) from the repo |
| `jas sandbox check` | the shell sandbox this machine would give a session |

Flags for each: [manual → Commands](docs/manual.md#commands).

## Install

With Go 1.27+:

```sh
go install github.com/jasonli0226/jas-agent/cmd/jas@latest
```

To build from a clone:

```sh
go install ./cmd/jas            # from the repo root; or: make build  ->  ./bin/jas
make chat                       # rebuild and open the chat on the current code
make chat ARGS=--continue       # same, resuming the last session (DIR=... picks the project)
```

The binary is static (`CGO_ENABLED=0`); its size depends on the target platform, Go
version and build flags. `make build` and release builds use `-ldflags="-s -w"`
to strip symbol and debug information; plain `go install ./cmd/jas` does not.
`jas --version` (and the chat banner) shows the release tag, `git describe`
for `make build`/`make install`, or the module version Go stamps for a plain
`go install`/`go build` (a pseudo-version with the commit); `go run` shows `dev`.

Release builds for Linux (amd64, arm64), macOS (amd64, arm64) and Windows
(amd64) are attached to each `v*` tag's GitHub release, with
`checksums.txt`. The `shell` tool runs `sh -c` on Linux and macOS and
`cmd /d /s /c` on Windows; on every platform the child's whole process tree
(process group, or a job object on Windows) is killed when the call ends.

## Quick start

Run `jas` with no arguments the first time for interactive onboarding
(provider, API key read without echo, default model); it then opens the chat.
Or configure by hand. Global settings live in `~/.jas/` (`JAS_HOME`
overrides); project prefs go in `<root>/.jas/config.json` and personal
overrides in `<root>/.jas/config.local.json`:

```sh
jas auth add openrouter                            # key -> ~/.jas/auth.json (0600), no echo
jas auth add openrouter --env OPENROUTER_API_KEY   # store a reference, not the key
jas config set provider openrouter
jas config set model z-ai/glm-5.3
jas config list                                    # effective values + where each came from
```

Then:

```sh
jas                                                 # inline chat in this project
jas --continue                                      # resume this project's last session
jas run "add a header comment to main.go"           # one-shot task
jas run --approve=mutating "..."                    # confirm shell + file edits
jas run --model z-ai/glm-5.3 "..."                  # one-run override
jas run --json "..."                                # event stream on stdout as JSONL
jas run --trust-project "..."                       # load AGENTS.md without asking
jas run --max-tokens 200000 --timeout 30m "..."     # hard caps for CI (exit 7)
jas run --compact "..."                             # compact long runs like the chat
jas run --wrap-up --max-turns 40 "..."              # answer at the cap instead of stopping
jas run --read-only "audit ..."                     # read, ls and grep only: no edits or commands
jas run --resume latest                             # continue the last jas run where it stopped
jas sessions                                        # other jas sessions in this repo
jas receipt --json latest                           # outcome of the last session, one JSON object
```

Every command, flag, key, chat command, setting, exit code and event type
is listed in the **[manual](docs/manual.md)**.

## Chat

`jas` opens an inline chat. Replies stream into the terminal's own scrollback
(no full-screen mode), above the input box and a status line showing the folder
and branch, context left, profile, model, approval level and token counts.

- **Enter** sends; while a reply runs, Enter **steers** it (the text reaches
  the model at its next step) and **Ctrl+Q** queues a **follow-up** for when
  it ends. **Esc** stops the run.
- **`!cmd`** runs a shell command yourself; its output goes to the agent with
  your next message. **`!!cmd`** keeps the output to yourself. Both are saved
  to the session log as soon as they finish.
- **Background tasks**: `/bg ! cmd` (or the agent's `task_shell`) runs a
  command in the background; `/tasks` lists, shows or stops them, and a
  finished task's result reaches the agent once — `auto_continue_tasks`
  picks how: a parked `y/N` prompt (default), an automatic turn, or held
  for your next message.
- **Background researchers**: `/bg <question>` (or the agent's
  `task_research`) starts a read-only researcher whose report reaches the
  agent when it ends; its approval prompts wait until the chat is idle.
- **`/`** opens the command menu; `/help` lists every command and key.
- `/model` switches models, `/resume` or `jas --continue` reopens a session,
  `/compact` frees context, `/reload` picks up edited `AGENTS.md` and skills.
- Edits and writes show a diff in the approval prompt and under the tool row.

One-line `tip:` hints teach a command the first time it would help
(`hints=false` turns them off). All keys and commands:
[manual → Chat](docs/manual.md#chat).

## Configuration

Settings are prefs in layered JSON files; runtime policy (the end-of-run
check, edit checks) lives in the checked-in `.jas/scenario.yaml`
([manual → Scenarios](docs/manual.md#scenarios)). `auth.json` and
`trust.json` stay global-only.

Most people set these:

| key | what |
|---|---|
| `provider` | the vendor preset (`openrouter`, `ollama`, `openai`, …) |
| `model` | the model every session uses |
| `approve` | prompt before shell commands (`shell`) or also edits (`mutating`) |
| `sandbox` | confine the model's shell commands (`auto`) |
| `web_tools` | let the agent fetch pages and search |
| `reasoning_effort` | cap a reasoning model's thinking (`low`, …) |
| `profile` | a named bundle of skills, instructions and settings |

Every other key, by group: [manual → Settings](docs/manual.md#settings).

```
~/.jas/config.json                    # global defaults
~/.jas/profiles/<name>/config.json    # the active profile's settings
<project>/.jas/config.json            # shared team prefs (commit)
<project>/.jas/config.local.json      # personal override (gitignore)
```

Precedence: flag > `JAS_*` env var > local > project > profile > global >
built-in default. Every plain key `k` has a `JAS_<K>` env var (the `models.*` and
`providers.*` keys have none). The key comes from the provider's
`auth.json` entry, then its vendor variable (`OPENROUTER_API_KEY`,
`OPENAI_API_KEY`, …), then `JAS_API_KEY` (use these in CI and containers,
where there is no `~/.jas/`). `jas config list`
and chat `/settings` (picker or typed) show each effective value and its source.
Project and local files live in the repository, so they apply only once the
project is trusted (the same prompt as `AGENTS.md`), and endpoints (`base_url`,
`search_base_url`, every `providers.<name>` key) come only from the global file,
flags or env: a cloned repo cannot point your API key at another server.

```sh
jas config set model z-ai/glm-5.3                 # → ~/.jas/config.json (default)
jas config set --project approve shell             # → <root>/.jas/config.json
jas config set --local max_turns 80                # → <root>/.jas/config.local.json
jas config set --in-profile model z-ai/glm-5.3     # → ~/.jas/profiles/<active>/config.json
jas config set base_url https://openrouter.ai/api/v1
jas config set models.my-local.context_window 32768
jas config get model                               # effective value
jas config get --project approve                   # value stored in that layer
jas config unset --local max_turns
jas config list                                    # basic + changed keys, with sources (--all: every key)
```

In chat, bare `/settings` opens a filterable picker; typed
`/settings <key> <value>` writes to **local** by default (scope with
`--local` / `--project` / `--in-profile` / `--global`). `approve`, `model`,
`hints`, `scenario_check` and `auto_continue_tasks` apply to the current session; other keys take effect
on `/new`. Add `.jas/config.local.json` to `.gitignore` so personal overrides
stay local.

The chat compacts its context when it fills (`/compact [focus]` on demand;
`jas run` only with `--compact`). Trimming and compaction (`elide_at`,
`compact_*`, `context_max_tokens`): [manual → Context and
compaction](docs/manual.md#context-and-compaction).

API keys come from `auth.json` (literal, mode 0600), a `$ENV_NAME` reference
stored there, or `JAS_API_KEY`. `jas auth list` shows names and sources,
never values.

Which providers work, and how to set each up (OpenRouter, ollama, local
servers, OpenAI and the other presets, Microsoft Foundry), is in [docs/providers.md](docs/providers.md).

A local model through ollama needs no key:

```sh
jas config set provider ollama
jas config set base_url http://localhost:11434/v1
jas config set model qwen2.5-coder
```

Project instructions: `AGENTS.md` (or `CLAUDE.md`) in the project root is
loaded into the system prompt after a one-time trust prompt (answers are
stored in `~/.jas/trust.json`; `--trust-project` skips the prompt). The
content is redacted and size-capped first.

## Skills

jas loads [Agent Skills](https://agentskills.io): a directory holding a
`SKILL.md` whose frontmatter has a `name` and a `description`. Skills from
pi, Claude Code and opencode work as they are. jas scans, in order (the first
skill of a name wins):

| Scope | Directories |
|---|---|
| project | `.agents/skills/`, `.claude/skills/` from the start folder up to `<root>`, nearest first |
| user | `~/.jas/profiles/<name>/skills/` (the active profile), then each parent it `extends` up to the root, then the built-in skills under `<UserCacheDir>/jas/manual/` |

Only each skill's name, description and path go in the system prompt; the
model reads the full `SKILL.md` (and any `references/` or `scripts/`) with
the `read` tool when a task matches. `/skill:<name>` runs one directly.

- **Trust.** Project skills are project-authored instructions, like
  `AGENTS.md`, and share its trust prompt; until the project is trusted they
  are ignored. Only `SKILL.md` is hashed, so review a skill's `scripts/` and
  `references/` before trusting.
- **Writes.** `write` and `edit` stay confined to the project, except that
  they may add or change skills in the active profile's `skills/` folder,
  always after a prompt.
- **Built-in.** jas installs `jas` (its own manual), `skill-creator`
  (writes, improves and tests a skill: ask "make a skill for our release
  steps") and `security-audit` (a read-only vulnerability audit for any
  language: `jas run --read-only "security audit of this repository"`),
  refreshed from the binary at every start. A same-named profile or project
  skill shadows any of them. A third, `jas-run`, teaches *other* agents
  how to delegate a bounded job to `jas run`: run
  `jas skill install` to put it where Claude Code, pi and other Agent Skills
  clients discover it.

Nesting, caps, symlinks and validation rules:
[manual → Project context and skills](docs/manual.md#project-context-and-skills).

## Web tools (opt-in)

`web_fetch` and `web_search` are off by default. Turn them on with
`web_tools=true` (layered settings / `JAS_WEB_TOOLS` / `/settings`). Chat and
`jas run` then offer both tools.

```sh
jas config set --local web_tools true
jas config set --local search_base_url http://localhost:8080   # optional SearXNG
```

Without `search_base_url`, search uses DuckDuckGo lite (no API key). Fetched
pages are untrusted: when `web_tools` is on and `approve` is still the
built-in default, the session approve level rises to `shell` (an explicit
`never` is kept). Every web result is labelled untrusted for the model; at
`shell` and `mutating` the chat also lets you review it before the model
reads it; a terminal `jas run` at `shell` or above asks too. Set `guard_model` to add a
classifier that checks each page first and decides for unattended runs (see
the manual's Guard section). Tool output still goes through redaction. `git_clone` is
not shipped yet.

## In CI

`jas run` needs no terminal and no `~/.jas/`: configure it with `JAS_*` env
vars from the CI secret store, cap it with `--max-tokens` and `--timeout`
(exit 7), and read the exit code. `--read-only` makes review jobs safe to
run on every push, since the model gets only `read`, `ls` and `grep`:

```sh
# security audit: fails the job on a critical or high finding
jas run --read-only --trust-project --timeout 20m \
  "security audit of this repository" | tee audit.md
! grep -q '^AUDIT: FAIL' audit.md

# pull-request review, kept as an artifact or posted as a comment
git diff origin/main...HEAD > pr.diff
jas run --read-only --timeout 15m "review the change in pr.diff; cite file:line" > review.md

# a fix job: exit 6 if the scenario check still fails after one fix round
jas run --json --trust-project --max-tokens 300000 \
  "make the failing tests in pkg/api pass" > events.jsonl
```

Leave `--trust-project` off for pull requests from forks, whose authors
control `AGENTS.md` and the scenario. Recipes, the container setup and the
full exit contract: [use cases → CI](docs/use-cases.md#4-ci--scripted-use-jas-run---json--shipped)
and [read-only audits and reviews](docs/use-cases.md#9-read-only-audits-and-reviews---read-only-security-audit--shipped).

## Approvals and exit codes

`--approve never|shell|mutating` (or `jas config set approve`) gates tool
calls: `never` (default) asks nothing, `shell` asks before every `shell`
call, `mutating` also before `write` and `edit`. In the chat, answering
`always` grants matching calls until jas quits; the prompt offers it only
for calls that can keep a grant. With no terminal, a gated
call exits 5. `jas run` exits 0 on a final answer and non-zero for usage
errors, a full context, the turn cap, budgets and interrupts.

Rules for always grants, every exit code and the `--json` event types:
[manual → Approvals](docs/manual.md#approvals),
[Exit codes](docs/manual.md#exit-codes), [Event log](docs/manual.md#event-log).

Each session writes a small status record to
`<repo>/.jas/sessions/<id>.json` (git-excluded), so `jas sessions` lists the
other jas sessions working in the same repo, including linked worktrees.
Every run that gets past setup appends a versioned JSONL event log at
`~/.jas/sessions/<id>/events.jsonl`.

## Shell safety

**By default the `shell` tool is not sandboxed.** Path confinement and the deny
floor apply to the file tools only. `shell` gets an allowlisted environment
(`PATH`, `HOME`, `USER`, `LANG`, `TERM`, `TMPDIR`) but can still reach
anything your user can: `cat ~/.aws/credentials`, `curl`, `python -c`. jas
does not pretend to filter command lines. Use `--approve=shell` or
`--approve=mutating` to review calls.

To confine the commands the model runs, opt in with `--sandbox` or
`jas config set sandbox auto`:

| level | does |
|---|---|
| `off` | default |
| `auto` | confine when a backend exists; otherwise print a notice and run unconfined |
| `required` | confine, or exit 2 before the session opens |
| `strict` | like `required`, but only with a backend that hides home and project secrets and blocks the IPC it can (bwrap on a kernel with Landlock ABI 6, or Seatbelt) |

Linux uses bubblewrap when installed, else Landlock; macOS uses Seatbelt; there
is no native backend on Windows (run jas inside WSL2). Commands get a
read-only filesystem except the project, a private temp folder and a build
cache; `~/.ssh`, `~/.aws`, the jas home and other home credential stores
(`~/.netrc`, `~/.kube`, `~/.config/gcloud`, shell history, …) are hidden. The network is open.
Landlock does not hide project files such as `.env`; bwrap leaves the D-Bus
system bus reachable; Seatbelt leaves the macOS login Keychain reachable. `jas sandbox check` shows what this machine would give
you and how to fix a missing backend. Full limits:
[manual: Shell sandbox](docs/manual.md#shell-sandbox). `!` commands you type
yourself are not sandboxed.

Without the sandbox setting, or for a tighter fence (no network, hidden
`$HOME`), run jas itself inside bubblewrap or Docker.

bubblewrap (read-only root, writable project, network kept for the API):

```sh
bwrap --ro-bind / / --bind "$PWD" "$PWD" --dev /dev --proc /proc \
  --unshare-all --share-net jas run "..."
```

The root is still readable, including `~/.aws` and `~/.ssh`. To hide `$HOME`,
add `--tmpfs "$HOME"` before the `--bind` (if the project is under `$HOME`,
the later bind re-exposes it) and pass the key through `JAS_API_KEY`, since
`~/.jas` will be hidden. The jas binary must live outside `$HOME` (for
example `/usr/local/bin`; `go install` puts it in `~/go/bin`, which the tmpfs
hides) or be bound in with `--ro-bind ~/go/bin/jas /usr/local/bin/jas`:

```sh
JAS_API_KEY="$OPENROUTER_API_KEY" bwrap --ro-bind / / --tmpfs "$HOME" \
  --bind "$PWD" "$PWD" --dev /dev --proc /proc --unshare-all --share-net \
  jas run --model z-ai/glm-5.3 "..."
```

Docker: mount only the project and a jas home, run as yourself, and leave the
Docker socket out; see [use cases](docs/use-cases.md)
(CI / scripted use) for a recipe that bind-mounts a static Linux jas binary into a toolchain
image.

## Benchmarks

`make bench` runs the cold-start check (`bench/coldstart.sh`); it makes no
model calls and needs no API key. `make perf` runs the gated cold-start test
(`JAS_PERF_TESTS=1`).

## Documentation

- **[Manual](docs/manual.md)** — every command, flag, setting, chat command,
  exit code and event type
- **[Providers](docs/providers.md)** — OpenRouter, ollama, local servers,
  OpenAI and other presets, native Anthropic, Microsoft Foundry
- **[Use cases](docs/use-cases.md)** — pair programming, one-shot and CI runs,
  delegation from another agent, read-only audits, project init and
  `jas bootstrap`, and what jas deliberately isn't
- **[Event log](docs/event-log.md)** — the versioned JSONL contract behind
  `--json`
- **[Design](docs/design.md)** — architecture and scope; how jas compares
  with pi is [§14](docs/design.md#14-jas-vs-pi). Design-review decisions:
  [#1](https://github.com/jasonli0226/jas-agent/issues/1)–[#13](https://github.com/jasonli0226/jas-agent/issues/13)
- **[Changelog](CHANGELOG.md)** · **[Contributing](CONTRIBUTING.md)** ·
  **[Security](SECURITY.md)**

Core bets:

1. Small core, pluggable everything — 6 interfaces total
   ([design §3](docs/design.md#3-architecture))
2. Inline chat and `jas run` share one harness (tools, approvals, event log)
3. JSONL event log = checkpoint/resume + audit, no extra machinery

## License

MIT
