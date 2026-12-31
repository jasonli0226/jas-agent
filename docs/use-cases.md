# Use cases & recipes

Practical workflows for `jas` — from day-to-day inline pair programming to CI pipelines, Docker sandboxing, and agent-to-agent delegation. For the full flag and settings reference, see the [manual](manual.md).

## Contents

1. [Interactive pair programming (`jas`)](#1-interactive-pair-programming-jas)
2. [One-shot coding tasks (`jas run`)](#2-one-shot-coding-tasks-jas-run)
   - [2a. Starting a new project from instructions](#2a-starting-a-new-project-from-instructions)
   - [2b. Adopting jas on an existing repo (`jas bootstrap`)](#2b-adopting-jas-on-an-existing-repo-jas-bootstrap)
   - [2c. Personal context across repos (profiles, memory, dreams)](#2c-personal-context-across-repos-profiles-memory-dreams)
3. [Batch work, crash-resume & budget caps](#3-batch-work-crash-resume--budget-caps)
4. [CI & scripted pipelines (`jas run --json`)](#4-ci--scripted-pipelines-jas-run---json)
5. [Research with opt-in web tools](#5-research-with-opt-in-web-tools)
6. [Turning solved workflows into reusable skills](#6-turning-solved-workflows-into-reusable-skills)
7. [Per-project operating rules (`.jas/scenario.yaml`)](#7-per-project-operating-rules-jasscenarioyaml)
8. [Delegation from another agent (`jas-run` skill)](#8-delegation-from-another-agent-jas-run-skill)
9. [Read-only audits and PR reviews (`--read-only`, `security-audit`)](#9-read-only-audits-and-pr-reviews---read-only-security-audit)
10. [Unattended runs with a shell sandbox (`--sandbox`)](#10-unattended-runs-with-a-shell-sandbox---sandbox)
11. [Long work while you keep pairing (background tasks)](#11-long-work-while-you-keep-pairing-background-tasks)
12. [Running several sessions in one repo (`jas sessions`)](#12-running-several-sessions-in-one-repo-jas-sessions)
13. [Choosing the model per job (providers & profiles)](#13-choosing-the-model-per-job-providers--profiles)
14. [Recurring jobs (skills + `jas run`)](#14-recurring-jobs-skills--jas-run)
- [What jas deliberately isn't](#what-jas-deliberately-isnt)

---

## 1. Interactive pair programming (`jas`)

**Goal:** Pair with an agent in your terminal—ask, steer, review diffs, and keep moving—without a fullscreen TUI taking over your terminal.

```sh
jas                         # inline chat in this project
jas --continue              # resume this project's last session
jas --approve=mutating      # confirm shell + file edits as you go
```

- Replies and diffs stream into your terminal's native scrollback (copy/paste, terminal search, and tmux keep working).
- Shares the exact same tools, approval ladder, secret redaction, and JSONL event log as `jas run`.
- Type while a reply is streaming and press **Enter** to steer it, **Ctrl+Q** to queue a follow-up, or **Esc** to stop.
- Switch models (`/model`), profiles (`/profile`), or settings (`/settings`) inline, and resume any session with `/resume` or `jas --continue`.

## 2. One-shot coding tasks (`jas run`)

**Goal:** Hand off a focused task from the command line, inspect `git diff`, and keep an audit trail.

```sh
jas run "add a header comment to main.go explaining the retry logic"
jas run "write a table-driven test for parseConfig covering bad env vars"
jas run --approve=mutating "upgrade the deprecated io/ioutil calls in pkg/"
```

- `--approve` is a ladder: `never` (default) → `shell` (confirm every shell command) → `mutating` (confirm shell *and* file edits). A denied call returns a `denied` result to the model and the run continues.
- Every run writes a versioned JSONL event log to `~/.jas/sessions/<id>/events.jsonl`—summarize or verify it anytime with `jas receipt latest`.
- Project instructions in `AGENTS.md` / `CLAUDE.md` load automatically after a one-time per-project trust prompt.
- Prompt assembly is cache-friendly (stable prefix order, chunked elision of older tool results) with parallel read-only tool execution.

### 2a. Starting a new project from instructions

Open `jas` in an empty or newly initialized directory, describe the layout and conventions you want, and have it write `AGENTS.md` alongside the code:

```sh
jas    # "scaffold a Go module with cmd/, internal/, Makefile, and AGENTS.md"
```

Add a `check:` to `.jas/scenario.yaml` (or run `jas bootstrap` once there is code) so future `jas run` invocations verify the project builds and passes tests before exiting `0`.

### 2b. Adopting jas on an existing repo (`jas bootstrap`)

`jas bootstrap` inspects a repository in read-only mode to draft `.jas/scenario.yaml` from existing project files (`go.mod`, `package.json`, `pyproject.toml`, `Cargo.toml`, `Makefile`, lockfiles, and tool configs). Every proposed line cites the file it came from, and `bootstrap` never executes repo commands or reads deny-floor files such as `.env`.

When a model is configured, a short read-only study refines the draft from READMEs and docs (each added line is tagged `# model:` with a file/line citation) and can optionally draft `AGENTS.md`, shown in full and written only after you confirm.

```sh
jas bootstrap                      # draft .jas/scenario.yaml from the repo
jas bootstrap --dry-run --json     # scan only, print draft + report, write nothing
jas bootstrap --no-llm             # deterministic scan only, no model call
```

An existing `.jas/scenario.yaml` is never overwritten: a new draft goes to `.jas/scenario.draft.yaml` alongside a diff.

### 2c. Personal context across repos (profiles, memory, dreams)

Keep your personal instructions, skills, and preferences across repositories without checking them into every project:

```sh
jas profile new ds --extends default    # a profile for data-science work
jas --profile ds                        # or: /profile ds in chat
jas memory                              # inspect remembered notes here
jas dream && jas dream diff             # propose a memory cleanup, review it
jas dream apply                         # nothing changes until you apply
```

- A **profile** bundles skills, `AGENTS.md`, and settings under `~/.jas/profiles/<name>/` and can `extends` a parent profile.
- **Memory** stores per-profile and per-project notes; every write asks before saving.
- **`jas dream`** reviews recent sessions and proposes merged, updated, or pruned notes—citing the exact session events behind each change.

Reference: [manual → Profiles](manual.md#profiles) · [Memory](manual.md#memory) · [Dreams](manual.md#dreams).

## 3. Batch work, crash-resume & budget caps

Each `jas run` is an isolated session with no background daemon and no shared state to corrupt:

```sh
jas run --approve=mutating "rename function foo to bar in pkg/api/, update all callers"
jas run "list every exported function in pkg/api with its signature"
```

### Crash-safe resume

A mutating tool call runs **at most once**: `jas` fsyncs `tool_started` *before* executing the tool. If a process dies before `tool_result` is written, replaying the log marks that call `interrupted` rather than re-running it, and file writes use atomic temp-file + rename.

Continue a chat with `jas --continue` or `/resume`, or resume a headless run with `jas run --resume <id>` (or `latest`). To inspect any in-flight tool calls from a crashed log:

```sh
jq -s 'map(select(.type == "tool_result") | .call_id) as $done
       | map(select(.type == "tool_started" and (.call_id | IN($done[]) | not)))' \
  ~/.jas/sessions/<id>/events.jsonl
```

### Context-full and turn-cap stops

`jas` tracks prompt tokens against the model's context window (built-in catalog or `jas config set models.<name>.context_window ...`), elides older tool results in chunks to keep prompt caches warm, and compacts history on demand (`--compact`). `max_turns` (default `50`) prevents runaway loops, and `--wrap-up` asks for a final summary at the cap instead of stopping empty-handed.

## 4. CI & scripted pipelines (`jas run --json`)

In CI there is no TTY and usually no `~/.jas/` directory. Configure `jas` with `JAS_*` environment variables from your secret store, set hard budgets with `--max-tokens` and `--timeout`, and treat the job container as your isolation boundary.

```sh
# Bind-mount the static Linux binary into your existing toolchain image.
# Run as yourself so edited files keep your ownership, and omit the Docker socket.
JAS_DIR="$(mktemp -d)"
docker run --rm --user "$(id -u):$(id -g)" \
  -e JAS_PROVIDER -e JAS_MODEL -e JAS_API_KEY -e JAS_HOME=/jas-home \
  -v /path/to/jas:/usr/local/bin/jas:ro \
  -v "$PWD":/work -v "$JAS_DIR":/jas-home -w /work \
  golang:1.27 \
  jas run --json --max-tokens 200000 --timeout 20m \
    "check all TODO comments in src/ and list them with file:line" \
  | jq -c 'select(.type == "tool_result")'
```

On a Linux host (or inside a container whose seccomp profile permits Landlock syscalls), you can also add `--sandbox=required` to confine model shell commands.

### Exit-code contract

| Exit | Meaning |
|---|---|
| `0` | Completed with a final answer (and passed scenario `check` / `--output-schema`, if set) |
| `1` | Provider, config, or internal error |
| `2` | CLI usage, schema, or sandbox-requirement error |
| `3` | Context window full |
| `4` | Turn cap (`max_turns`) reached |
| `5` | Approval required, but no TTY is attached |
| `6` | Scenario `check` or `--output-schema` validation still failed after its repair round |
| `7` | `--max-tokens` or `--timeout` budget reached |
| `9` | Final reply truncated at `max_output_tokens` |
| `130` | Interrupted (SIGINT/SIGTERM) |

Tool errors alone never fail the run: the model sees them as tool results and can recover. The final `session_ended` event carries the same exit code. Full table: [manual → Exit codes](manual.md#exit-codes); JSONL format: [event-log.md](event-log.md).

> **Untrusted PRs:** Project context (`AGENTS.md`, project skills, `.jas/scenario.yaml`) is skipped in CI unless `--trust-project` is passed. Keep `--trust-project` **off** on pull requests from external forks.

## 5. Research with opt-in web tools

`web_fetch` (HTTP GET with HTML-to-text conversion) and `web_search` (SearXNG when `search_base_url` is configured, else DuckDuckGo lite) are off by default. Enable them per project or session when you need up-to-date docs:

```sh
jas config set --local web_tools true
# optional self-hosted search:
# jas config set --local search_base_url http://localhost:8080

jas run "read the Go iterator docs and summarize range-over-func semantics for our guide"
```

Because fetched pages are untrusted input that may contain prompt injection, enabling `web_tools` automatically raises the default approval level to `shell` (unless you explicitly configured `never`) and marks web results as untrusted. Add `guard_model` for an automated prompt-injection classifier on unattended runs ([manual → Guard](manual.md#guard)). All fetched text still passes through secret redaction.

## 6. Turning solved workflows into reusable skills

When you solve a recurring task once (release checklists, migration patterns, internal style rules), use the built-in `skill-creator` skill to capture it as a reusable [Agent Skill](https://agentskills.io):

```sh
jas    # "make a skill for our release steps"
```

The agent drafts the skill into your active profile's `skills/` directory (always asking for confirmation before writing). Future sessions see only the skill's name and description in the prompt and load its full `SKILL.md` on demand—or immediately when you run `/skill:<name>`.

## 7. Per-project operating rules (`.jas/scenario.yaml`)

Version your repository's agent guardrails alongside the code:

```yaml
# .jas/scenario.yaml
types: [web, server]
stacks: [typescript, postgres]
check: npm test                     # runs at the end of a mutating `jas run`
edit_check:                         # fast per-file check after write/edit
  - {glob: "**/*.ts", run: "npx tsc --noEmit {file}"}
protect:                            # write and edit refuse these paths
  - prisma/migrations/**
generated:                          # files maintained by a tool (lockfiles)
  - {path: package-lock.json, regenerate: npm install --package-lock-only}
tools:                              # named commands exposed via the project tool
  build: {run: npm run build, description: build the app}
```

The first time `jas` opens a repo with a scenario, it asks for trust—the same startup gate used for `AGENTS.md`. Review `.jas/scenario.yaml` the way you review CI config: its commands run with your user permissions. When `jas run` modifies files and `check` fails, the model gets one repair round; a second failure exits `6`.

Full schema: [manual → Scenarios](manual.md#scenarios). Draft one automatically with `jas bootstrap`.

## 8. Delegation from another agent (`jas-run` skill)

If your primary coding assistant is Claude Code, opencode, pi, or another `jas` session, you can delegate bounded coding jobs to a cheaper or specialized model and branch on exit codes instead of parsing prose:

```sh
jas skill install                  # installs the jas-run skill where other agents discover it
jas skill list                     # checks installed / stale copies per target
```

The parent agent learns the `jas run` contract (flags, exit codes, receipts) and runs bounded jobs like:

```sh
jas run --json --max-tokens 300000 --timeout 20m \
  "make TestParseConfig pass without changing its assertions"
```

It checks the exit code (`0` done, `6` check failed, `7` budget cap) and only inspects the JSONL event log or `jas receipt` when something fails. Reference: [manual → jas skill](manual.md#jas-skill).

## 9. Read-only audits and PR reviews (`--read-only`, `security-audit`)

`--read-only` restricts the session to `read`, `ls`, and `grep` (plus web tools if explicitly enabled): no `write`, `edit`, `shell`, or scenario project tools, and the end-of-run `check` is skipped.

```sh
jas run --read-only "security audit of this repository"
jas run --read-only "review the error handling in pkg/store and list gaps"
```

### CI security audit with structured JSON gating

The built-in `security-audit` skill runs a checklist audit (an OWASP ASVS Level 1 subset, or your repo's `.jas/audit-checklist.md`). Combine `--read-only` with `--output-schema` and `-o` to gate CI on validated JSON:

```json
{
  "type": "object",
  "required": ["verdict", "findings"],
  "properties": {
    "verdict": {"enum": ["pass", "fail"]},
    "findings": {"type": "array", "items": {"type": "string"}}
  }
}
```

```yaml
- run: osv-scanner scan --format json -r . > osv.json || true
- run: |
    jas run --read-only --trust-project --timeout 20m \
      --output-schema audit-schema.json -o audit.json \
      "security audit of this repository; scanner report in osv.json"
    jq -e '.verdict == "pass"' audit.json
```

If the model's reply does not match the schema, `jas` runs one automatic repair turn; a second mismatch exits `6` and leaves `audit.json` unwritten.

### Pull-request review job

```yaml
- uses: actions/checkout@v7
  with:
    fetch-depth: 0
- run: git diff origin/${{ github.base_ref }}...HEAD > pr.diff
- run: |
    jas run --read-only --timeout 15m \
      "review the change in pr.diff: bugs, missing tests, security issues; cite file:line" \
      > review.md
```

Leave `--trust-project` off for pull requests from forks (fork authors control `AGENTS.md`, project skills, and `.jas/scenario.yaml`), and keep `web_tools` off for local-only reviews. Reference: [manual → Security audit](manual.md#security-audit).

### Parallel audits, context-isolated fixes, and self-review (`--subagents`)

`jas run` keeps subagents off by default so ordinary CI jobs stay flat and cheap. Pass `--subagents` when a larger job benefits from foreground depth-1 delegation sharing the run's `--max-tokens`, `--timeout`, safety floor, scenario `check:`, and JSONL receipt:

```sh
# 1. Parallel read-only subsystem audit -> validated JSON synthesis
jas run --read-only --subagents --output-schema audit.json --max-tokens 400000 \
  "audit auth/, storage/, and api/ in parallel and synthesize findings"

# 2. Context-isolated large-repo fix (subagent absorbs noisy test logs)
jas run --subagents --trust-project --max-tokens 500000 --timeout 20m \
  "fix failing integration tests in pkg/sync"

# 3. Implement and delegate a read-only self-review before exiting
jas run --subagents --trust-project \
  "implement X, then delegate a read-only review to profile reviewer and fix blocking issues"
```

Background tasks (`background: true`, `task_*`) remain chat-only, and cross-provider profiles are refused by default in non-interactive runs.

## 10. Unattended runs with a shell sandbox (`--sandbox`)

Keep the model's shell commands away from `~/.ssh`, `~/.aws`, `~/.kube`, and the rest of your home directory without building a container:

```sh
jas sandbox check                   # inspect supported backend and setup hints
jas run --sandbox=required "..."    # confine, or exit 2 before the session opens
jas config set sandbox auto         # confine whenever a backend is available
```

Linux uses **bubblewrap** (preferred) or **Landlock**; macOS uses **Seatbelt**. Commands get a read-only filesystem outside the project, a private temp directory, and a build cache; `strict` additionally requires a backend that hides project secrets and blocks reachable IPC. Network access stays open, and `!cmd` commands you run yourself are not sandboxed. Reference: [manual → Shell sandbox](manual.md#shell-sandbox).

## 11. Long work while you keep pairing (background tasks)

Keep talking to the agent while a slow test suite runs or a read-only researcher investigates a question:

```text
/bg ! go test -race ./...                                  # background shell command
/bg how does the retry logic in pkg/client handle 429s?    # background read-only subagent
/tasks                                                     # list, inspect, or stop (Ctrl+T panel)
```

The agent can also launch these directly (`task_shell`, `subagent`, where `subagent` supports foreground `read_only`/`edit`, background `read_only`, and monotonic profile delegation). Each finished background task's result is delivered once; `auto_continue_tasks` controls whether the chat prompts before continuing (default), starts a turn automatically, or holds the result until your next message. Background tasks are chat-only; foreground subagents can also be opted into headless runs via `jas run --subagents`. Reference: [manual → Background tasks](manual.md#background-tasks).

## 12. Running several sessions in one repo (`jas sessions`)

When working across multiple terminals or git worktrees in the same repository:

```sh
jas sessions                        # title, branch, files touched, heartbeat
jas sessions --prune                # remove records of exited sessions
```

Each session writes a status file under `.jas/sessions/` (git-excluded). `write` refuses to overwrite any file whose contents changed after the session read it—whether modified by another session, an editor, or a tool—forcing the model to re-read before editing.

## 13. Choosing the model per job (providers & profiles)

Use a frontier model for architecture, a fast model for mechanical edits, and a local model for private code without reconfiguring every time:

```sh
jas config set provider ollama      # local model, no API key
jas run --model z-ai/glm-5.3 "..."  # one-run override
jas --profile client-a              # separate model, skills, and AGENTS.md
```

OpenAI-compatible providers (OpenRouter, OpenAI, DeepSeek, Groq, vLLM, Ollama, etc.) and native Anthropic Messages (experimental) share one config, with per-provider credentials in `~/.jas/auth.json`. Use `reasoning_effort` to cap thinking depth on reasoning models. API endpoints (`base_url`, `providers.*`) are restricted to global config, flags, and env vars so a cloned repository cannot redirect your API keys. Reference: [providers.md](providers.md) · [manual → Profiles](manual.md#profiles).

## 14. Recurring jobs (skills + `jas run`)

Avoid retyping long prompts by saving them as a skill with `disable-model-invocation: true` so only explicit invocation triggers it. `jas run` expands `/skill:<name>` and appends any extra text:

```markdown
<!-- .agents/skills/review/SKILL.md -->
---
name: review
description: review the diff against HEAD
disable-model-invocation: true
---
Review the diff against HEAD. Do not modify files. Report findings with
severity, file and line.
```

```sh
jas run --read-only --timeout 15m "/skill:review"
jas run --read-only --timeout 15m "/skill:review focus on the auth package"
```

- **Project-scoped:** commit under `.agents/skills/` (pass `--trust-project` in CI on trusted branches; keep it off for fork PRs).
- **User-scoped:** save under `~/.jas/profiles/<name>/skills/` to reuse across every repository with no trust prompt (just like the built-in `/skill:security-audit`).

---

## What jas deliberately isn't

- **Not a fullscreen TUI or IDE plugin.** Chat stays inline in your terminal's scrollback; there is no LSP or editor integration.
- **Not a general chatbot.** Interactive chat is task-shaped pair programming over the same audited coding harness as `jas run`.
- **Not an agent orchestrator or multi-tenant server.** `jas` runs one bounded job cleanly and leaves a verifiable receipt; coordinating multiple agents or tenants belongs to the caller.
- **Not a secret vault.** Secrets are blocked from file tools and redacted from logs and outputs, but `jas` does not manage production credentials or deploy infrastructure.
