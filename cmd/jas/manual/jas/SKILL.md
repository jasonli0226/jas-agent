---
name: jas
description: Manual for jas, the coding-agent harness this session runs in. Use when the user asks about jas itself — CLI subcommands and flags, chat commands and keys, config keys, auth, approval levels, the deny floor, exit codes, skills, memory and dreams — or when a task needs jas configured (jas config set, jas auth add).
---

# jas manual

jas is a tiny, fast coding-agent harness in Go: an inline chat (replies
stream into the terminal's own scrollback, no full-screen mode) plus a
CI-friendly one-shot runner. This file is the stable surface. For exact
flags, keys, defaults, exit codes and event fields, read
`references/manual.md` next to this file (the full manual, also
`docs/manual.md` in a jas checkout).

## CLI

| command | what it does |
|---|---|
| `jas` | inline chat in the project root |
| `jas run "<task>"` | one-shot agent run (the CI path) |
| `jas --continue`, `jas --name <title>` | reopen, name a saved session |
| `jas sessions` | list this repo's sessions, across worktrees |
| `jas receipt [verify] [--json\|--md] <id\|latest\|path>` | one outcome summary of a session log, or a Markdown transcript (`--md`); `verify` checks its `parent_id` chain, prints its SHA-256 and each open's sandbox; `--require-sandbox` fails it when an open had no sandbox backend |
| `jas export [--content] <id\|latest\|path>` | send one session as an OpenTelemetry trace to `OTEL_EXPORTER_OTLP_ENDPOINT`; no message text unless `--content` |
| `jas config get/set/unset/list [--all]`, `jas config get --explain <key>`, `jas config init`, `jas config doctor [--json]` | settings in `~/.jas/config.json` (`--in-profile`: the active profile's `config.json`) |
| `jas profile list/use/new/show` | profiles: skills, `AGENTS.md`, settings under `~/.jas/profiles/<name>/` |
| `jas auth add <provider>` | store a key in `~/.jas/auth.json` (0600); any preset or `providers.<name>` name |
| `jas skill install\|remove\|list` | install the bundled `jas-run` skill (how another agent invokes `jas run`) into other agents' skill dirs, or copy a skill pack (git URL or folder) into a jas profile's `skills/` |
| `jas memory [--path]` | memory report: mode, profile and project memory dirs, index size, note counts |
| `jas sandbox check [--json]` | the shell sandbox a session here would get: backend, what it hides, the fix for a missing backend; exit 0 when `strict` would pass, 1 when not |
| `jas bootstrap [--json] [--dry-run] [--no-llm] [--trust-project] [--max-tokens N] [--timeout D]` | draft `.jas/scenario.yaml` from a read-only scan of the repo, refined by a short read-only model study when a model is configured (`--no-llm` and `--dry-run` skip it; `--json` does not, so CI passes `--no-llm`; `--dry-run` writes nothing, not even a session log); the study may draft `AGENTS.md`, written only after a `y`; an existing scenario is never touched (the draft goes to `.jas/scenario.draft.yaml` with a diff); nothing applies until the project is trusted |
| `jas bootstrap --check [--json]` | validate `.jas/scenario.yaml` as `jas run` would, without a model, trust or running any command it names; exit 0 when valid or absent, 2 when invalid (run it after editing the file) |
| `jas dream [list\|diff\|apply\|discard\|undo]` | propose a cleanup of the profile's memory from recent sessions; the live store changes only on `apply` (`undo` reverts) |

Shared flags: `--model <ref>` (`provider/model`; with OpenRouter as the
default, a provider named like a vendor such as `qwen` takes `qwen/…` refs and
jas warns, so write `openrouter/qwen/…` to stay on OpenRouter), `--provider`, `--base-url`,
`--approve <level>`, `--profile`, `--max-turns`, `--max-output-tokens`,
`--trust-project`; `jas run` adds `--json`, `--max-tokens`, `--timeout`,
`--compact`, `--wrap-up`, `--no-check`, `--read-only`, `--subagents`, `--output-schema`, `-o`,
`--resume <id|latest|path>` (continue a stopped or finished `jas run` from its
log; an interrupted call is never re-run, and the model repeating a cut-off
`shell` command asks; with no terminal it is denied at `never`, else exit 5),
`--allow-drift` and `--allow-rerun` (skips that rerun check). `JAS_*` env vars
override stored config; `JAS_HOME` moves `~/.jas`.

## Chat

Keys: Enter sends (typing while a reply runs steers it), Ctrl+Q while a reply
runs queues a follow-up sent only after the run ends ok, Alt+Up pulls queued
messages back into the input (one-time `tip:` hints teach these; setting
`hints=false` hides them), Esc stops the run,
Ctrl-L clears the screen (keeps the session), Ctrl-O expands the latest tool
output, Ctrl-T shows the background tasks, Ctrl-C clears the input (on an
empty box it stops a running `!` command, else twice quits), `!cmd` runs a
shell command whose output goes to the agent with the next message (`!!cmd`
keeps it local; no approval, output redacted), Alt/Shift+Enter or Ctrl+J is a newline (native
Windows also probes Shift so Shift+Enter works when the terminal drops the
modifier), a paste over 10 lines or 1000 chars shows as one
`[paste #N +L lines]` marker (Backspace/Delete removes it whole; sent in
full), Up/Down recalls input, `/` opens the command menu (Tab completes).
While a reply runs, a dim spinner line above the input shows the run in
progress (the running tool call, else `working…`, or `thinking…` while the
model reasons), the elapsed
time, and the prompt tokens the reply has sent so far (`↑1.2M`).
A start banner (version, key hints, the active `[Profile]`, loaded context files and skills; a
context file the trust decision declined is marked `not loaded`; the active
profile's `AGENTS.md`, loaded before the project's, is listed first) shows
when the chat opens fresh, again on `/new`, and on `/resume` (which, like
`/new`, clears the screen and scrollback first); `--continue` does not
show it.

| command | what it does |
|---|---|
| `/help` | list commands and keys |
| `/model [name]` | switch model (bare form: picker over every configured provider; Ctrl+S also sets the default). A model on another provider starts a new session |
| `/provider [name]` | add a provider or change its key at a masked prompt, then pick one of its models (bare form: searchable picker). The user types the key; never ask for it in chat |
| `/profile [name]` | switch profile (bare form: picker; Ctrl+S also sets the default profile); `/profile new <name>` creates a profile's directory (no switch) |
| `/new` | fresh conversation and clear the screen; reloads skills and context like `/reload` first (model, thinking, approval level and grants kept; reprints the start banner) |
| `/name [title]` | name this session, for `/resume` |
| `/resume` | continue a session here (grants and level reset) |
| `/compact [focus]` | summarize older messages to free context |
| `/reload` | reload `AGENTS.md` / `CLAUDE.md`, skills and project context into this session |
| `/memory` | memory mode, memory dirs, index size and note counts (same as `jas memory`) |
| `/check` | run the scenario `check` now (again, or Esc, stops it); on failure, offer to send its output to the model |
| `/bg <prompt>`, `/bg ! <command>` | start a read-only background subagent on the prompt (its report goes to the agent), or run a shell command as a background task (no approval, like `!`) |
| `/tasks [n \| steer n <text> \| stop n]` | list tasks and subagents, show a running subagent's live activity or finished report / shell log tail, steer a running subagent, or stop a task (`Ctrl+T` opens the inline live inspector) |
| `/session` | session file, tokens used, context use |
| `/cost` | token breakdown (cached, cache write, reasoning) for the session and last turn |
| `/thinking` | show or hide thinking |
| `/approve [level]` | `never` / `shell` / `mutating` |
| `/allowed` | list and remove always-grants |
| `/copy` | copy the last reply |
| `/settings [--global\|--in-profile\|--project\|--local] [unset] <key> [value]` | show, set or unset a setting (bare: picker, basic keys first; default global; `--in-profile`: the active profile's `config.json`) |
| `/skill:<name> [text]` | run a skill |
| `/quit` | save the session and quit |

## Config

Layers, highest first: flag > `JAS_<KEY>` env > local > project > profile >
global > default. Basic keys: `provider`, `model`, `approve`, `sandbox`,
`web_tools`, `reasoning_effort`, `profile`. Every other key (model and
provider, safety, tools and web, chat and memory, limits, context and
compaction, guard) and its default: manual → Settings
(`references/manual.md`), grouped. Per-model `models.<name>.context_window`
and named endpoints `providers.<name>.base_url` and `providers.<name>.api`
(`openai-completions`, or `anthropic-messages` for the native Anthropic
Messages API, experimental) are listed there too. Presets: `openrouter`, `ollama`,
`custom`, `openai`, `anthropic`, `deepseek`, `groq`, `cerebras`, `together`,
`fireworks`, `xai`, `mistral`, `moonshotai`, `kimi-coding`, `zai`, `nvidia`,
`huggingface`, `minimax`; each reads its vendor's key variable
(`OPENAI_API_KEY`, …). A newer preset (not openrouter/ollama/custom) takes
`<name>/…` refs only while it is the default provider or has a
`providers.<name>` entry. Key order: the `auth.json` entry, the preset's key
variable, then `JAS_API_KEY`. Project (`<root>/.jas/config.json`) and local
(`config.local.json`) files apply only in a trusted project; endpoint keys
(`base_url`, `search_base_url`, every `providers.<name>` key) are global-only
and are never read from them; nor is a `provider` there that names a vendor
preset other than openrouter/ollama/custom.

Profiles: `--profile <name>` / `JAS_PROFILE` / the `profile` key pick
`~/.jas/profiles/<name>/` (default `default`). Its `config.json` sits between
global and project config (no endpoint keys, no `profile`), and its
`AGENTS.md` goes into the prompt before the project's. An unknown name from
the flag or env is a usage error; from config it warns and uses `default`.
`/resume` stays on the chat's active profile (the notice names the recorded
one when it differs); a profile may `extends` one parent through
`profile.yaml` (chain of at most 3; settings child-wins, skills child first,
`AGENTS.md` merged by `## ` section with a child's same-heading section
replacing the parent's; optional `description` up to 100 chars, monotonic
`read_only: true`, and own-profile `subagent: false`; see
`jas profile show --resolved`).

### Configuring jas for the user

Rules: change settings with `jas config set` and keys with
`jas auth add --env NAME`, never by hand-editing JSON; never lower `approve`
or `sandbox` unless the user asked; use `--local` for a setting tied to one
repository and the global default for personal ones.

- use OpenRouter: `jas auth add openrouter --env OPENROUTER_API_KEY` (the user exports the key; to store it instead, the user runs auth add without `--env` in their own terminal), then `jas config set provider openrouter`
- pick a model: `jas config set model <id>`
- ask before shell commands: `jas config set approve shell`
- confine shell commands: `jas config set sandbox auto`
- let the agent search and fetch: `jas config set web_tools true`
- cap thinking tokens: `jas config set reasoning_effort low`. For `kimi-*` models on Moonshot’s Messages endpoints, `off` requests disabled thinking.
- a local model's window: `jas config set models.<id>.context_window <n>`
- a self-hosted endpoint: `jas config set providers.<name>.base_url <url>`
- where a value comes from: `jas config get --explain <key>` (every layer, the winner marked; `redact_env` merges them), `jas config list`
- is the config broken or ignored: `jas config doctor` (exit 2 on a failure)

## Approval and safety

- `--approve`: `never` (default) prompts nothing; `shell` prompts every shell
  call; `mutating` also prompts `write`/`edit`. A denied call returns
  `status: denied` to the model and the run continues. A gated call with no
  TTY exits 5.
- Web results (`web_tools=true`) carry an untrusted label. At `shell` and
  `mutating` the chat asks `[y/N/always/view]` before the model reads a
  fetched page (`always` trusts the host until quit, `view` opens it in
  `$VISUAL`/`$EDITOR`); a terminal `jas run` at `shell`+ asks y/N.
- Guard: `guard_model` (with `web_tools=true`) classifies each fetched page as
  clean, unsure, flagged or unavailable. Clean passes; others prompt in the
  chat and a terminal `jas run` at `shell`+, and are denied at `never` or
  with no terminal. Logged as
  `guard_checked`; not a sandbox. With a guard, `shell` output of `curl`,
  `wget`, `gh api`, `gh issue view`/`gh pr view` and similar fetches gets the
  same review and label (`web content via shell`) and taints the session.
- Guard actions: `guard_actions=true` (needs `guard_model` and
  `web_tools=true`) also scores `shell`, `task_shell`, `project`, `write`,
  `edit`, `web_fetch`, `web_search` and `subagent` calls that would run
  without a prompt, once the session has read untrusted content (taint clears
  only on a prompt you type at an idle chat input; a `jas run` stays tainted).
  Non-clean actions ask `[y/N]` in the chat at `shell`/`mutating` and a
  terminal `jas run` at `shell`+, and are denied otherwise; six denials in a
  row trigger the loop stop (`stuck:`). Costs one guard call per check.
  Subagents' calls are scored too (`[subagent#N] review` inline for foreground
  or parked until idle for background; denied at `never`), and taint flows
  bidirectionally between parent and child.
- Deny floor, always on for file tools: `.env*` (except the templates
  `.env.example`, `.env.sample`, `.env.template`), `secrets/**`, `*.pem`,
  `id_rsa*`, `*.p12`, `.git-credentials`, `~/.aws/**`, `~/.ssh/**`,
  `~/.jas/**`, and in `$HOME` `.netrc` (Windows: `_netrc`), `.git-credentials`,
  `.config/gh/hosts.yml` (Windows: `AppData/Roaming/GitHub CLI/hosts.yml`),
  `.gnupg/`, `.kube/`, `.docker/config.json`,
  `.config/gcloud/` (Windows: `AppData/Roaming/gcloud/`), `.azure/` and shell history (`.bash_history`,
  `.zsh_history`, fish's `fish_history`). Openings: the active profile's `skills/` and `memory/`
  folders may be read, through symlinks too, and written with
  `write`/`edit` — always after a prompt, at every level. In the chat,
  `always` on a skill write covers that one skill folder until jas quits; a
  memory write is asked every time and refused where no one can be asked. A
  `skills/` or `memory/` linked into the jas home is ignored with a warning.
  `write`/`edit` may also write anywhere under any `~/.jas/profiles/<name>/`
  (active or not) — not just `AGENTS.md`, `profile.yaml`, `config.json`,
  `skills/**` or `memory/**` — each change behind the same prompt, so the
  agent can create and fill a profile; the floor still applies inside the
  profile directory and
  `auth.json`, `trust.json` and the sessions stay refused, as do reads of
  another profile's files and shell commands mentioning `~/.jas` paths.
  Create the directory with `jas profile new <name>` or `/profile new <name>`
  (chat) first, or let the gated `write` mkdir its way. Install a personal
  skill in `skills/`; a project-only skill goes in `.agents/skills/`.
- The `shell` tool is not sandboxed by default: confinement and the deny floor
  do not filter it. Set `sandbox` (`off|auto|required|strict`, `--sandbox`) to
  confine the model's shell commands with bwrap or Landlock (Linux) or Seatbelt
  (macOS); `jas sandbox check` shows what this machine gives. Landlock does
  not hide project files, bwrap leaves the D-Bus system bus reachable,
  Seatbelt leaves the macOS login Keychain reachable, the network stays open, and `!` commands are never sandboxed. Secrets (API
  keys, secret-named env vars, URL passwords, names in `redact_env`) are
  redacted from tool output and logs. Review untrusted work with
  `--approve=shell`, or run jas under bubblewrap/Docker.

## Exit codes

| code | meaning |
|---|---|
| 0 | model gave a final answer |
| 1 | provider failure after retries, corrupt config/auth, internal error |
| 2 | usage error (bad flags, invalid value, missing model/key, a profile chain that does not resolve; `jas run`: a model the endpoint refused in the last 7 days or that OpenRouter does not list — see `~/.jas/provider-rejects.json`) |
| 3 | context full |
| 4 | turn cap (`max_turns`) hit, or stopped as stuck: the same failing call with the same error 5 times, 6 denied calls in a row, or 30 re-reads of results elided to fit the context (`reason` starts `stuck:`) |
| 5 | approval required but no TTY to ask |
| 6 | a check run by jas failed (`jas run`'s scenario `check`, again after the fix round) |
| 7 | budget exceeded (`--max-tokens`/`--timeout`), after `budget_stop` |
| 8 | retired (was the removed farm planner's refusal); jas no longer exits 8 |
| 9 | final reply cut off at `max_output_tokens`; raise it |
| 130 | interrupted (Ctrl-C / SIGTERM / SIGHUP) |

## Skills

A skill is a directory holding a `SKILL.md` whose frontmatter has a `name`
and `description`. Scanned, in order: project `.agents/skills` and `.claude/skills` in the
start folder and each parent up to `<root>`, nearest first (behind the
project trust prompt), then user: the
active profile's `~/.jas/profiles/<name>/skills`, then each parent it
`extends`, then jas's built-in skills under `<UserCacheDir>/jas/manual` (this
manual, `skill-creator` and `security-audit`). `~/.agents/skills`, `~/.claude/skills` and `~/.config/jas/skills`
are no longer read.
Only name and description reach the system prompt; the model reads the full
`SKILL.md` when a task matches. On a name clash the first found wins.
`disable-model-invocation: true` hides a skill from the model (it stays
runnable as `/skill:<name>`). To write or fix a skill, use the built-in
`skill-creator` skill; for a security audit, `security-audit` under
`jas run --read-only` (manual: Security audit).

## Memory and dreams

Memory is a per-profile store of notes kept between sessions, under
`~/.jas/profiles/<name>/memory/`: `MEMORY.md` indexes the profile's notes,
and `projects/<key>/` holds notes for one project (`jas memory --path`
prints that dir; with `memory: off` the chat refuses writes there outright).
`jas memory` and `/memory` report the mode, dirs, index
size and note counts. `jas dream` proposes a cleaned-up store from recent
sessions; review with `jas dream diff`, then `apply` or `discard`. See the
Memory and Dreams sections of `references/manual.md` for note format,
settings and flags.
