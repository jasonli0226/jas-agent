---
name: jas-run
description: Invoke `jas run`, a one-shot coding-agent harness command, to delegate a bounded coding job from your own agent session. Use when you are an agent (Claude Code, pi, another jas, or any harness) that wants a self-contained task implemented, tested and reported by a separate agent with a stable exit code and a JSONL event log, instead of doing the work yourself or pairing interactively.
metadata:
  author: jas-agent
  version: "dev"
---

# Invoking `jas run` from another agent

You are the parent; `jas run` is the worker. Give it one bounded job,
read the exit code and the log, and keep going.

## When to invoke

Delegate to `jas run` when:

- the job is **bounded and verifiable**: "apply this fix and make
  `go test ./...` pass", "review this diff", "add flag X to command Y";
- you want a **machine-readable result**: a stable exit code and a
  JSONL event log, not prose you have to parse;
- you want the work done by a **separate agent** with its own tools,
  budget and approval ladder, so its mistakes stay contained.

Do it yourself instead when the job needs your own context, is a
conversation, or is too small to be worth a process.

## How to invoke

```
jas run --json --trust-project --wrap-up --timeout 30m "fix the flaky test in tools/shell_test.go and make go test ./tools pass"
```

- The task is the single positional argument: state the goal, the
  files, and the command that proves it done. A task starting with
  `/skill:<name>` runs that skill with the rest as its input (exit 2 on
  an unknown name), including one hidden from the model.
- `--json` streams the event log as JSONL on stdout (same events jas
  writes to `~/.jas/sessions/<id>/events.jsonl`).
- `--trust-project` loads the project's own context (`AGENTS.md` /
  `CLAUDE.md`, project skills, project settings and `.jas/scenario.yaml`)
  without an interactive trust prompt. Without a terminal an untrusted
  project loads bare.
- A trusted `.jas/scenario.yaml` with a `check` arms the end-of-run
  check: when the run changed files (including a `shell` edit to a file
  that was already modified or untracked), jas runs it after the final answer,
  gives the model one fix round on failure, and exits 6 if it still
  fails. `--no-check` skips it.
- `--output-schema FILE` makes the final reply one JSON value matching a
  JSON Schema file. jas puts the schema in the system prompt, takes the
  reply (or its one ```json block), validates it, and gives the model one
  repair turn on a mismatch; a second mismatch exits 6 (output did not
  match). A run that ended otherwise keeps its own exit code. `--no-check`
  does not skip it; `--read-only` still repairs. `-o FILE` (`--output`)
  writes the validated JSON (compact, secrets redacted, mode 0600 or the
  existing file's mode) atomically, only on
  a run that exits 0; on any other exit the file is not created or
  changed. Without `--output-schema`, `-o` writes the plain final message
  (trimmed, secrets redacted) under the same rule. Keywords: `type`, `enum`,
  `const`, `properties`, `required`, `additionalProperties`,
  `patternProperties`, `propertyNames`, `dependentRequired`,
  `minProperties`, `maxProperties`, `prefixItems`, `items`, `minItems`,
  `maxItems`, `uniqueItems`, `minLength`, `maxLength`, `pattern` (RE2),
  `format` (`date-time`, `date`, `time`, `email`, `uuid`, `uri`, `ipv4`,
  `ipv6`), `minimum`, `maximum`, `exclusiveMinimum`, `exclusiveMaximum`,
  `multipleOf`, `allOf`, `anyOf`, `oneOf`, `not`, `if`/`then`/`else`,
  local `$ref`, and annotations; any other keyword or format name exits 2,
  as does `then`/`else` without `if`. Schema file
  max 64 KiB.
- `--approve <level>` sets what prompts before running (`never`
  default, `shell`, `mutating`). In a headless run a prompt cannot be
  answered, so prefer `never` and rely on the deny floor, or expect
  exit 5.
- Fetched web pages (`web_tools=true`): on a terminal at `--approve shell`
  or above, `jas run` asks y/N before the model reads a page. With
  `guard_model` set, only non-clean pages ask. With `--approve never` or no
  terminal and a guard, non-clean pages are denied: the model gets a denial
  result, the run continues and the exit code is unchanged. Each guard run
  logs a `guard_checked` event.
- Guard actions: with `guard_actions=true` (also needs `guard_model` and
  `web_tools=true`), once the run has read a web result, each `shell`, `write`,
  `edit` or web call that would run unasked is scored first. Non-clean ones are
  denied, or ask y/N on a terminal at `--approve shell` or above. A denied
  action is a denied tool result: the run continues and is never exit 5, but
  six denied calls in a row trigger the loop stop like any other denials
  (exit 4, `reason` starting `stuck:`, after one last answer request with
  `--wrap-up`). Events: `guard_checked` and `approval` with `stage: "action"`.
- `--sandbox <level>` (`off` default, `auto`, `required`, `strict`)
  confines the model's shell commands on Linux (bwrap or Landlock) and
  macOS (Seatbelt). `auto` runs unconfined with a notice when no backend
  fits; `required` and `strict` exit 2 before the session opens. The
  network and the macOS login Keychain stay reachable, and Landlock does
  not hide project files, so use
  `strict` when project secrets matter. `jas sandbox check` shows what the
  machine gives.
- Budgets: `--max-turns N`, `--max-tokens N`, `--timeout D` (e.g.
  `30m`). Hitting a budget stops the run with exit 7 (or 4 at the turn
  cap).
- `--wrap-up` asks for a final answer when a cap approaches — including
  holding back a time reserve before `--timeout` expires — instead of
  stopping mid-work; `--compact` summarizes old history when the context
  fills.
- `--read-only` for an audit or review that must not change the tree: the
  model gets only `read`, `ls` and `grep` (plus the web tools when
  `web_tools` is on) and cannot write, edit or run commands; the scenario
  check is skipped, and `session_started` records `read_only: true`.
- `--subagents` opts in to the foreground `subagent` tool (off by default).
  **Omit `--subagents` for small leaf jobs** so they stay flat and cheap;
  pass it for large-repo parallel audits (`--read-only --subagents`),
  context-isolated fixes, or self-review workflows. Foreground only
  (`background: true` is refused; `jas run` still has no `task_*` tools):
  parallel `read_only` subagents and serialized `edit` subagents (under
  `--read-only`, `mode: "edit"` is refused and `read_only` subagents omit
  `shell`). Subagents share `--max-tokens` (chained to the run's pool with
  0.1 cached / 1.25 cache-write weights, plus a 200k per-subagent cap) and
  `--timeout`, forward touched files to the scenario `check:`, and log
  `task_started`/`task_finished` in the JSONL receipt (`session_started`
  records `subagents: true`). In non-interactive runs, cross-provider
  profiles are refused by default (`denied` at `never`, exit 5 at
  `shell`/`mutating`).
- Model and config come from `~/.jas/config.json`; override with
  `--model <provider/model>`, `--provider <name>` (a preset such as
  `openrouter`, `openai` or `deepseek`, or a `providers.<name>` entry),
  `--profile <name>`, or `--name T` to title the session.
- The key: the provider's `auth.json` entry, then its preset key variable
  (`OPENROUTER_API_KEY`, `OPENAI_API_KEY`, …), then `JAS_API_KEY`. A
  provider's own key beats `JAS_API_KEY`, so in CI set the vendor's
  variable or `jas auth add <provider> --env NAME`.

## Reading the result

The exit code is the contract:

| code | meaning |
|---|---|
| 0 | the model gave a final answer |
| 1 | provider failure after retries, unreadable config/auth/trust file, or internal error |
| 2 | usage error: bad flags, invalid setting, invalid `.jas/scenario.yaml`, missing model or key, a model id the endpoint refused in the last 7 days (reason in `~/.jas/provider-rejects.json`) or that OpenRouter does not list, a `sandbox` level this machine cannot meet or an invalid `sandbox_writable` (stderr ends `; run jas sandbox check`); no session is opened |
| 3 | context full |
| 4 | turn cap (`max_turns`) hit, or stopped as stuck: the same failing call with the same error 5 times, 6 denied calls in a row, or 30 re-reads of results elided to fit the context (`reason` starts `stuck:`) |
| 5 | approval needed but no terminal to ask |
| 6 | a check run by jas failed after one fix round: the scenario's `check`, or the reply did not match `--output-schema` |
| 7 | budget exceeded: `--max-tokens` / `--timeout` |
| 8 | retired (jas no longer exits 8) |
| 9 | the final reply was cut off at `max_output_tokens` |
| 130 | interrupted (Ctrl+C / SIGTERM / SIGHUP) |

- Structured result: write a schema file, then
  `jas run --trust-project --output-schema s.json -o out.json "task"`.
  Branch on the exit code (0 answered and `out.json` written, 6 the output
  did not match after one repair, others as above), then read the value
  with `jq '.field' out.json`.
- Exit 0 does not mean the task succeeded; it means the agent answered.
  Read the answer and the log's tool activity before believing it.
- The full event log is at `~/.jas/sessions/<id>/events.jsonl` (`JAS_HOME`
  moves `~/.jas`); with `--json` the same lines are on stdout. Tool
  errors the model saw are events too; they never set the exit code.
- For one outcome object, run `jas receipt --json <id>` afterwards: `<id>`
  is the `session_id` on the first `--json` event (without `--json`, the
  `jas: session <id>` line jas prints on stderr at exit), or pass the path of a
  saved `--json` stream. Check `ended` before trusting `status`.
  `guards` counts guard verdicts (`clean`, `unsure`, `flagged`,
  `unavailable`), present only when a guard check ran. The exit code does
  not show them: `unavailable` above 0 means the guard could not score
  something, which is not a clean result.
  `tool_time` shows where a slow run spent its time;
  `jas receipt --md <id>` prints a redacted Markdown transcript to attach
  to an issue.
  `jas receipt verify <id>` checks the log's chain (not tamper-proof).
  For an audit-grade log, run with `--sandbox required` (or `strict`):
  with `off`, a shell command can edit the live log before jas exits.
  Save the `--json` stream outside the project root and
  `sandbox_writable`, run `jas receipt verify --require-sandbox <stream>`
  after jas exits (exit 1 when an open had no sandbox backend), and store
  the stream and its SHA-256 where the run cannot write (CI artifacts).
  The receipt's `sandbox` lists each open's `level` and `backend`.
  Avoid `latest` when other jas sessions may run at the same time.
- To continue a run that stopped (exit 3, 4, 7, 9 or 130, a crash, a
  killed job) or to send a follow-up, run
  `jas run --json --resume <session_id> ["next instruction"]` from the
  same project root. If you may resume, run the first job with `--json`
  or keep its stderr; do not search `~/.jas/sessions` for it (a jas
  agent's deny floor blocks that path). It appends to the same log; a tool call that was in
  flight is not re-run but reported to the model as `interrupted`. The
  task is optional (default: continue the task). It exits 2 before any
  model call for a log that is not a `jas run` session, a session
  open in another jas, a different project root, or a changed profile or
  scenario hash; pass `--allow-drift` to accept the change, which
  `session_resumed.drift` records. `--name` cannot be combined with it.
  A `shell` command that was cut off (crash, signal, `--timeout`) is denied
  if the model tries the same command again at `--approve never` (exit 5 at
  `shell` or `mutating`), logged as `approval` with
  `reason: "rerun_interrupted"`. Pass `--allow-rerun` when the job's commands
  are safe to repeat, such as tests; leave it out for deploys or migrations.
- `session_started.sandbox` records the shell sandbox the run had:
  `level`, `backend` (`none` when off or none fits), `hides`, `writable`
  and a `note` on why a stronger backend was not used.
- Run from the project root: file tools are confined to the project,
  and project context is what the task usually needs.

## When not to nest

- Do not start an **interactive** `jas` chat inside your session to
  "talk to it": that blocks on a terminal you do not have.
- Do not **recurse**: a `jas run` you start must not start another
  `jas run` (or `jas`, or any sub-jas) for the same job. One worker per
  job; you read its result.
- `jas run` has **no background task tools** and no chat commands; do
  not instruct the task to use them (and do not ask for `subagent` unless
  you passed `--subagents`).

## Install

This skill ships with the jas binary. To install it where other agents
discover skills:

```
jas skill install
```

That writes this skill to `~/.agents/skills/` (the agentskills.io
location) and to `~/.claude/skills/` (Claude Code) when present, so a
Claude Code or pi session in any project loads it. `jas skill list`
shows where it is installed and whether the copy is stale;
`jas skill remove` uninstalls.
