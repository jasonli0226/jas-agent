# Subagents: generalized `subagent` tool, opt-in `jas run --subagents`, and inline process view

Draft for review — 2026-12-31 (revised after `jas` review `20261231T123601-d99a64`).

## Why

jas already has one narrow subagent: the chat's background researcher
(`task_research` / `/bg <prompt>`, shipped in #298) on top of `tasks.Manager`.
It works well for read-only side questions, but five gaps limit its usefulness:

1. **Async-only.** `task_research` always returns immediately and delivers its
   report later. The main agent cannot delegate a noisy multi-file lookup or a
   bounded fix-and-test loop synchronously to keep its own context window small.
2. **Read-only only.** There is no way to hand a clean-context subagent a
   bounded editing task (for example, updating tests or refactoring one
   package) even when the parent session is paused waiting for it.
3. **Locked to the active profile and model.** `researchFactory` reuses the
   chat's current provider, model and system prompt. The main agent cannot
   delegate to a specialized user profile (such as `reviewer` or a cheaper/fast
   model profile) without switching the whole chat.
4. **Chat-only.** `jas run` has no subagents. Most CI jobs should stay flat and
   cheap, so subagents must stay off by default there, but large-repo audits
   (parallel read-only fan-out before a single `--output-schema` synthesis) and
   long migration/fix jobs benefit from an opt-in `--subagents` door.
5. **No live activity view.** While a researcher runs, `/tasks <n>` returns
   `task #N is still researching` until its report file is written, and
   `Ctrl+T` (`tui/tasks.go`) refreshes task states each frame without showing
   live tool activity or letting the owner select, inspect, steer or stop a
   running subagent from the panel.

This design replaces `task_research` with a general `subagent` tool while
keeping `task_shell` (`/bg ! <cmd>`) untouched and keeping jas inside the
small-harness boundary set in #290 and #492.

## Goals

1. **Replace `task_research` with `subagent`** supporting `mode`
   (`read_only` default | `edit`), `background` (`false` default | `true`),
   and optional `profile` (any user profile in `~/.jas/profiles/`).
2. **Keep `task_shell`, `task_status`, `task_output` and `task_stop`** as
   plain process tools for dev servers, watchers and long shell commands.
3. **Enforce monotonic safety across profiles and modes.** A subagent may
   specialize instructions, skills and model, and may tighten safety, but can
   never loosen the parent's `read_only`, `approve`, `sandbox`, `guard`,
   `guard_actions`, `web_tools` or `deny_patterns`, nor launder taint (including
   mid-turn across sibling tool calls).
4. **Opt-in `jas run --subagents`** (off by default): foreground subagents
   only, sharing the parent's `core.TokenPool` (`--max-tokens`), deadline
   (`--timeout`), security floor, touched-file tracking (for scenario
   `check:`), and JSONL receipt; cross-provider profiles refused by default in
   non-interactive runs.
5. **Inline process visibility in chat:** upgrade the `Ctrl+T` live-region
   panel so the owner can inspect a running subagent's live activity stream,
   switch between tasks, steer a running subagent, or stop it — without
   leaving inline scrollback.

## Non-goals

- **No multi-agent orchestrator, planner, worktrees, or `jas attach`** (#290).
  Background subagents remain strictly read-only so two writers never race on
  the working tree.
- **No recursive subagents.** Subagents are depth 1: they never receive
  `subagent`, `task_*`, or memory-write tools.
- **No background tasks in `jas run`.** `task_shell`, `task_*` and
  `subagent(background: true)` remain chat-only.
- **No new agent-definition file format.** Profiles under `~/.jas/profiles/`
  are the single specialization unit; `profile.yaml` gains only three optional
  metadata fields (`description`, `read_only`, `subagent`).
- **No alt-screen or fullscreen TUI.** No `Ctrl+1..9` tab buffers and no
  farm dashboard.

## Anti-goals (failure even if it works)

- A default `jas run` invocation changing behavior, cost, exit codes, or
  tool surface when `--subagents` is not passed.
- A subagent escaping the parent's `--read-only`, `--sandbox`, `--approve`,
  `guard`, `guard_actions`, deny floor, `--max-tokens`, or `--timeout` by
  selecting a looser profile.
- A cross-provider profile silently sending repo context to another provider
  or endpoint using stored `auth.json` credentials in non-interactive
  `jas run --subagents`.
- A prompt-injected (tainted) parent laundering taint by spawning a fresh
  `edit` subagent — including when an earlier `read_only` subagent in the same
  assistant turn tainted the executor.
- Two `edit` subagents running concurrently against the same working tree or
  colliding on inline approval prompts.
- Writing to the session event log synchronously inside Bubble Tea's `Update`.

## Constraints

- Stay **inline** (Bubble Tea `Println` scrollback + bounded live region).
- Keep `go test -race ./...` green with `CGO_ENABLED=0`.
- Historical session logs with `kind: "research"` and `task_research` events
  must continue to replay cleanly.
- Docs follow features in the same PR (`docs/design.md`, `docs/manual.md`,
  `make manual`, `docs/event-log.md`, `docs/use-cases.md`,
  `cmd/jas/manual/jas/SKILL.md`, `cmd/jas/manual/jas-run/SKILL.md`,
  `README.md` + zh summaries if command overview changes, `site/landing.html`
  if flags change, `CHANGELOG.md`).

## Approaches

### Tool shape

- **A. Single `subagent` tool replacing `task_research` (chosen).** Parameters:
  `prompt`, `mode` (`read_only` | `edit`), `background` (bool), `profile`
  (string). Keeps `task_shell`, `task_status`, `task_output`, `task_stop`.
  Clean mental model: one tool to delegate to an agent, one tool (`task_shell`)
  to run a background shell process.
- **B. Separate `subagent_read` and `subagent_edit` tools.** Avoids dynamic
  serialization in `core.Executor`, but splits one concept across two tools
  (or four if foreground/background split too) and duplicates schema/docs.
- **C. Replace `task_shell` too (everything is a subagent).** Rejected: running
  a dev server or `go test -race ./...` in the background should not pay for
  an LLM loop.

### Live inspection UI

- **A. Upgrade the existing inline `Ctrl+T` live-region panel into a list ↔
  process inspector (chosen).** Reuses the bounded live-region pattern of
  `Ctrl+O` (`toolExpand`) and `Ctrl+T` (`taskPanel`) in `tui/`. Zero
  alt-screen state, works for both foreground and background subagents plus
  shell tasks, and collapses cleanly with `Esc` or `Ctrl+T`.
- **B. Switchable full-transcript tabs (`Ctrl+1..9`, like the old farm).**
  Rejected: conflicts with Bubble Tea `Println` scrollback and reintroduces
  the view-switching complexity removed in #290.

## Design

### 1. Tool surface (`subagent`)

`subagent` replaces `task_research` (`core.SubagentTool = "subagent"`).
Export shared task-kind constants in `core` (`TaskKindShell = "shell"`,
`TaskKindResearch = "research"`, `TaskKindSubagent = "subagent"`) so `tasks`,
`tui`, and `core` share one definition instead of duplicating `kindResearch`.

Schema:

```json
{
  "type": "object",
  "properties": {
    "prompt": {
      "type": "string",
      "description": "Self-contained instructions and context for the subagent."
    },
    "mode": {
      "type": "string",
      "enum": ["read_only", "edit"],
      "description": "read_only (default): read, ls, grep, shell (subject to approval level), optional web tools. edit: adds write and edit; foreground only. Refused if the target profile is marked read_only."
    },
    "background": {
      "type": "boolean",
      "description": "Run asynchronously and deliver the report later (chat only; requires mode read_only). Default false."
    },
    "profile": {
      "type": "string",
      "description": "Optional user profile name from ~/.jas/profiles/ to specialize instructions, skills or model."
    }
  },
  "required": ["prompt"]
}
```

Mode × execution × surface matrix:

| `mode` | `background` | Chat | `jas run --subagents` | `jas run` (default) | Concurrency |
|---|---|---|---|---|---|
| `read_only` (default) | `false` | Allowed | Allowed | Tool absent | Parallel within a single tool batch (`runBatch`) |
| `read_only` | `true` | Allowed (`tasks.Manager`, max 4) | Refused (error result) | Tool absent | Async in background (`tasks.Manager`) |
| `edit` | `false` | Allowed (unless `--read-only`) | Allowed (unless `--read-only`) | Tool absent | **Serialized** barrier in `core.Executor` |
| `edit` | `true` | Refused (error result) | Refused (error result) | Tool absent | Never concurrent |

Toolsets granted to a subagent:
- `read_only`: `read`, `ls`, `grep`, `shell` (gated per the effective approval
  level — no gate at `approve=never`, matching parent semantics; omitted when
  parent is `--read-only`), and `web_fetch`/`web_search` only when both parent
  and effective profile enable `web_tools`.
- `edit`: adds `write`, `edit`, and trusted scenario `project` tools (if
  enabled in parent).
- Never granted to any subagent: `subagent`, `task_*`, or memory-write grants
  (memory stays single-writer to the parent session).

Note on `--read-only` parent sessions:
- When the parent runs with `--read-only`, `subagent(mode="edit")` is refused
  with an error result, and `subagent(mode="read_only")` gets **no `shell`**
  (strictly matching parent's `--read-only` toolset: `read`, `ls`, `grep`, plus
  web tools if enabled).

### 2. Profile architecture & monotonic attenuation

Profiles under `~/.jas/profiles/<name>/` remain the single mechanism for
reusable roles (e.g. `reviewer`, `fast`, `go-dev`).

#### `profile.yaml` metadata

Extend `settings.ProfileMeta` (`settings/profile_chain.go`) with three optional
fields:

```yaml
extends: default
description: "Read-only code and PR reviewer"
read_only: true
subagent: true # optional; defaults to true. Set false to disallow subagent delegation.
```

- `description` (optional, max 100 chars, own profile only): shown next to the
  profile name in the `subagent` tool description so the model knows what
  profiles exist and when to pick them. Profiles with no `profile.yaml` still
  appear by name.
- `read_only` (optional bool, default `false`, monotonic across the chain): if
  `true` on any profile in the resolved chain and the caller requests
  `mode: "edit"`, `subagent` **refuses** the call with an error result naming
  the profile (more debuggable than silent clamping). The tool description notes
  which profiles are read-only.
- `subagent` (optional `*bool`, default `true`, own profile only): when
  explicitly `false`, omits the profile from the `subagent` tool description
  and refuses `subagent(profile="<name>")` with an error result. Because it
  defaults to `true`, existing profiles work without edits; `docs/manual.md`,
  `jas profile show --resolved`, and the built-in `jas` skill
  (`cmd/jas/manual/jas/SKILL.md`, which instructs agents how to create
  profiles) document all three fields.

#### Resolution, provider/endpoint inheritance, and monotonic attenuation

When `profile` is specified, `jas` loads its chain via `loadChain` (max chain
3) and resolves its effective config by clamping against the parent:

- **Provider & `base_url` inheritance:** if the target profile sets no
  `provider`, it inherits the parent's active `provider` **and** `base_url`
  (plus live `model` if unset). If it names a `provider`, its `base_url` and
  credentials resolve through the standard config + `auth.json` loader.
  Missing auth or an unknown model returns a clean tool error without crashing
  the parent.
- **Cross-provider egress check:** compares the resolved `(provider, base_url)`
  pair against the parent's active `(provider, base_url)`. Any difference is
  treated as a cross-provider egress boundary (cannot silently consume another
  provider's key from `auth.json`).

| Setting | Effective value in subagent |
|---|---|
| `AGENTS.md` + `skills/` | Target profile's resolved chain (read-only skills; subagent cannot write into profile skills) |
| `provider`, `base_url`, `model`, `reasoning_effort` | Target profile's resolved values (inheriting parent's `provider`, `base_url` and live `model` when unset) |
| `read_only` | `parent.read_only \|\| call.mode == "read_only" \|\| call.background` (with `profile.read_only && mode == "edit"` refused explicitly) |
| `approve` | `max(parent.approve, profile.approve)` where `never < shell < mutating` |
| `sandbox` | `max(parent.sandbox, profile.sandbox)` where `off < auto < required` |
| `guard` | `parent.guard \|\| profile.guard` (cannot disable parent's guard) |
| `guard_actions` | Inherited from parent (`parent.guard_actions \|\| profile.guard_actions`), so the child's own unasked mutating calls are scored by `Guard` just as in `cmd/jas/research.go` |
| `web_tools` | `parent.web_tools && profile.web_tools` (cannot enable if parent disabled) |
| `deny_patterns` | Union of parent and profile patterns (already a `Union` key) |
| `max_turns` | `min(parent.max_turns, profile.max_turns)` (when both > 0) |
| `max_output_tokens` | `min(parent.max_output_tokens, profile.max_output_tokens)` (when both > 0) |

The subagent system prompt wraps the profile's `AGENTS.md` + project context
with a short subagent brief stating its mode (`read_only` vs `edit`), that it
cannot spawn nested subagents, and that its final message is returned directly
to the parent agent.

#### Approval model (spawn-time vs. inner calls)

Inner tool calls inside a subagent always pass through the effective `Gate`
and `Guard`/`GuardActions`:
- **Foreground subagent in chat:** uses the parent's **live inline `Gate`**
  (not parked — it is the active foreground turn!) with a per-subagent prefix
  (`[subagent#2] approve edit: core/exec.go? [y/N/always]`), showing full
  diffs and commands. Standing `always` grants are shared with the chat's
  `Gate`.
- **Background subagent in chat:** uses `tg.ForTask(id, waiting)` (parked
  prompts that wait until the main turn is idle and input is empty).
- **`jas run --subagents`:** uses the parent's non-interactive `Approver`
  (with `effective.approve`) and `Guard`/`GuardActions`.

Spawn-time gating happens **before** the child session starts (via a
spawn-time gate wrapper / `Refuser` in `core/exec.go` so a blocked spawn never
leaks into a half-started child or an unexpected inner exit 5):

| Case | Chat | `jas run --subagents` |
|---|---|---|
| Same profile (or omitted), `read_only` or `edit` | **No outer spawn prompt** (avoids double-prompting; inner mutating calls prompt with diffs/commands). | **No outer spawn prompt**; inner calls follow `effective.approve`. |
| Different profile, **same `(provider, base_url)`** | At `shell` or `mutating`: prompts once `approve subagent: profile "reviewer" (openai/gpt-5-mini, read_only)? [y/N/always]` with a **per-profile standing grant** (parallel to `skillAsk` / `CoversSkill`). At `never`: auto-allowed unless tainted. | At `never` or `shell`: auto-allowed. At `mutating` (non-interactive): gated at spawn time → `Unavailable` (exit 5) directly on the spawn call, or clean `Refuser` refusal before starting any child. |
| Different profile, **different `(provider, base_url)`** (egress boundary) | **Must-ask** (even at `approve=never`), offering a per-profile `always` grant in chat so the owner explicitly approves egress to another provider/endpoint. | Interactive terminal: asks `[y/N]`. Non-interactive: **refused by default** (`Refused` / error tool result at `never`, `Unavailable` exit 5 at `shell`/`mutating`, matching `rerun_interrupted`), preventing silent use of another provider's `auth.json` key. |
| Parent is **tainted** and `guard_actions` is on | `subagent` is in `core.guardedTool` (`core/action.go`) with its own `actionArgs` entry rendering `mode`, `profile`, `background` and `prompt`. Spawn-time scoring checks the delegation itself; because the child also inherits taint, `Guard` and `GuardActions`, the child's own mutating calls are still scored by `Guard`. | Same: non-clean verdict denied when no reviewer can inspect it; child also starts tainted with `GuardActions` enabled. |

Free text at a foreground or background subagent's inner approval prompt
denies that call and steers **that subagent** (preserving existing researcher
behavior).

### 3. Core execution invariants (`core/`)

#### Serializing `edit` subagents without double-gating

Today `core/exec.go` (`Executor.RunCalls`) uses `Tool.Kind() == ReadOnly` for
both parallel batching and approval gating. A single `subagent` tool needs:
- `mode: "read_only"` → parallelizable in `runBatch`, no outer mutating gate.
- `mode: "edit"` → **serialized** barrier (never runs in parallel with another
  `edit` subagent or main-turn mutating tool), while delegating mutating
  approvals to the child's inner tools.

Add an optional interface in `core` (and record this refinement in
`docs/design.md` alongside the two-kind doctrine):

```go
// SerialTool is an optional Tool extension: when Serial(args) is true,
// Executor flushes any open read-only batch and runs the call alone as a
// barrier without changing its approval Kind.
type SerialTool interface {
    Serial(args json.RawMessage) bool
}
```

In `Executor.RunCalls`:
- `s.tool.Kind() == ReadOnly && !isSerial(s.tool, s.call.Input)` → append to
  parallel `batch`.
- Otherwise → `flush()`, run alone. For a serial `ReadOnly` call, run through
  the serial path (`checkAction` if eligible, spawn-time profile gate if
  cross-profile, `emitStarted`, execute alone, `reviewUntrusted`, `emitResult`).

#### Bidirectional taint (including mid-turn re-snapshotting)

`Executor.RunCalls` (`core/exec.go:133`) currently snapshots `r.tainted` and
`r.heads` **once per `RunCalls`**, before the call loop. If a single assistant
turn emits `[subagent(read_only), subagent(edit)]`, the first call can taint
`e.taint` inside `runBatch`, leaving `r.tainted` stale when the serial `edit`
subagent starts.

Invariants:
- **Re-snapshot before every serial barrier:** whenever `RunCalls` flushes a
  batch and runs a serial call (including `subagent(mode="edit")`), it
  refreshes `r.tainted, r.heads, r.task = e.taintSnapshot()` so taint acquired
  earlier in the same turn is immediately visible to `checkAction` and to the
  spawned child. Add a unit + race test covering `[subagent(read_only, tainted), subagent(edit)]` in one turn.
- **Parent → Child:** pass the fresh taint snapshot into the subagent factory;
  if tainted, seed the child executor with `TaintDelivered(h)` for each head
  before turn 1 (and enable `Guard`/`GuardActions` as inherited).
- **Child → Parent:** keep `TaintSticky: true` on the child session; copy
  child taint + redacted report head back to the parent executor on return or
  delivery.

#### Shared `TokenPool`, cache weights, cost accounting, and deadline

- **`jas run --subagents`:** child gets
  `core.NewTokenPool("subagent", childCap, parentPool)` where `parentPool` is
  the run's `--max-tokens` pool (`core/tokens.go` locks the root first on
  concurrent `Reserve` and reads `SetCachedWeight`/`SetCacheWriteWeight` from
  the root, so child pools inherit the root's cache weights automatically when
  weights are configured on the root). Child inherits the parent `ctx`
  (`--timeout`), keeping exit `7` exact across parent + children.
- **Chat:** child gets a per-subagent pool (default 200k tokens, matching
  `tasks.ResearchTokens`, with root cache weights set identically to
  `rootPool`) and `WrapUp: true`, and adds its `InTokens`/`OutTokens` to the
  parent session's cost tracker and `task_finished` event so `/cost` includes
  subagent spend.

#### File stamps, `Touched`, and scenario checks

- **Separate `core.FileStamps`:** each subagent gets its own `FileStamps`.
  The subagent must read a file before `write` can overwrite it. Conversely,
  if a subagent edits a file the parent read earlier, the parent's `FileStamps`
  still hold the old hash, so a subsequent parent `write` is **intentionally
  refused as stale until the parent re-reads** (and `core/readdedup.go`
  compares on-disk bytes against history, so that re-read returns the updated
  content and refreshes the parent's stamp).
- **Forward `Touched`:** a foreground `edit` subagent's executor forwards its
  `Touched(tool, path)` calls to the parent executor's `Touched` callback so
  `jas run --subagents` still triggers `.jas/scenario.yaml`'s end-of-run
  `check:` when only a subagent modified files, and session records list all
  touched files.
- **Scenario `edit_check` and write guards:** foreground `edit` subagents wire
  `e.wireScenario(childExec, childLog)` (enforcing `PostWrite` / `edit_check`
  and protected paths) and `WritePrecheck` (blocking writes to profile skills
  and memory).

#### Crashed / interrupted foreground `edit` subagent and resume

- On resume after SIGKILL or cancel, an unfinished foreground `subagent` tool
  call replays as `interrupted`/`cancelled`; when its logged args had
  `mode: "edit"`, the result warns that partial edits or commands may have
  been applied and asks the model to inspect working-tree state (matching
  #566).
- Any partial child log `<session>/tasks/<n>.events.jsonl` left on disk by a
  crashed foreground or background subagent is **never re-opened for append**
  on resume; `NextID` advances past all logged `task_id`s and the partial child
  log remains read-only for forensics.

### 4. CLI (`jas run --subagents`)

- **Default:** off. Existing `jas run` pipelines see no new tool, no prompt
  change, and no extra token spend.
- **Flag:** `--subagents` on `jas run` (boolean flag).
- **CI / automation use cases:**
  1. *Parallel subsystem audit:*
     `jas run --read-only --subagents --output-schema audit.json --max-tokens 400000 "audit auth/, storage/, and api/ in parallel and synthesize findings"`
  2. *Context-isolated large-repo fix:*
     `jas run --subagents --max-tokens 500000 --timeout 20m "fix failing integration tests in pkg/sync"` — subagent absorbs verbose failure logs and multi-file search while the parent stays focused.
  3. *Self-review before exit:*
     `jas run --subagents "implement X, then delegate a read-only review to profile reviewer and fix blocking issues"`
- **No background tasks in `jas run`:** `background: true` returns an error
  tool result explaining that background subagents are chat-only; multiple
  read-only foreground `subagent` calls in one assistant turn still execute
  concurrently via `Executor.runBatch`.
- **`jas-run` skill:** updated to document `--subagents` and advise parent
  agents calling `jas run` to omit `--subagents` for small leaf jobs.

### 5. `tasks.Manager` foreground + background lifecycle & inline UI / UX

#### `tasks.Manager` registration (`StartForeground` vs. background)

To keep IDs, logs, `Ctrl+T`, `/tasks`, `StopAll`, and replay clean without
conflating foreground tool calls with the 4-slot background cap:

- **`Manager.StartBackground` (shell / background subagent):** enforces
  `MaxRunning = 4` (counting only live background jobs), logs `task_started` /
  `task_finished`, and queues finished results in `m.held` for `Deliver`.
- **`Manager.StartForeground` (foreground subagent):**
  - Allocates the next monotonic `ID` from `m.nextID` (shared with background
    tasks so `ReplayState.NextID` and `<session>/tasks/<n>.*` paths never
    collide).
  - Does **not** count against the 4-slot background limit (bounded instead by
    tool-call concurrency: serial for `edit`, batch size for `read_only`).
  - Does **not** enqueue into `m.held` or trigger `auto_continue_tasks`
    (its final report returns directly as the parent's `tool_result`).
  - Derives its `ctx` from the parent tool call's `ctx`; `Manager.StopAll()`
    cancels **both** background and foreground tasks (on session close /
    Ctrl-C twice, a running foreground subagent cancels cleanly and returns a
    `cancelled` tool result).
  - Records `Kind = core.TaskKindSubagent`, `Mode`, `Profile`, `Model`,
    `Background = false`, and `EventsPath` so `List()` / `Get()` / `Ctrl+T` /
    `/tasks` display it uniformly.

#### Live activity feed (`tasks.ActivityFeed`)

Every running subagent — foreground or background — attaches a bounded
in-memory ring buffer (e.g. 200 entries, all redacted and sanitized) fed by a
tee on its `EventLog`:
- current phase (`thinking…`, `running grep "Executor"`, `editing core/exec.go`,
  `waiting approval`, `wrapping up…`)
- timestamped tool starts & compact one-line results
- assistant progress text lines
- live prompt/completion token counter

For **finished** subagents, `/tasks <n>` keeps its existing markdown-file read
of `<n>.md` unchanged; for **running** subagents (before `<n>.md` exists),
`/tasks <n>` and `Ctrl+T` read from the live `ActivityFeed` instead of
returning `"task #N is still researching"`.

#### Live status line during a foreground subagent

While a foreground subagent runs inside the active turn, the inline spinner
shows its current activity:

```text
⠋ subagent#2 (edit · go-dev): edit core/exec.go · 14.2k tok · Ctrl+T inspect
```

When multiple foreground `read_only` subagents run concurrently in one batch:

```text
⠋ 3 subagents running (41.8k tok) · Ctrl+T inspect
```

Transcript lines stay terse and consistent with existing task lines:

```text
▸ subagent#2 started (edit, go-dev): add SerialTool to Executor
✓ subagent#2 done (18s, 21k tok) — /tasks 2 to view
```

#### Upgraded `Ctrl+T` inline panel (list ↔ process view)

Pressing `Ctrl+T` opens (or collapses) the inline live-region panel (height
capped to `min(m.height/2, 18)` rows, matching `Ctrl+O`'s `toolExpand`
behavior). It has two modes:

1. **Task list view (default):**
   ```text
   ▸ tasks & subagents (3)  [↑↓ select · Enter inspect · s steer · x stop · Ctrl+T close]
   > #3 subagent (read_only · reviewer)  running   grep "TokenPool"       12s   8.4k tok
     #2 subagent (edit)                  waiting   approve edit: exec.go  31s  19.1k tok
     #1 shell                            running   go test -race ./...    45s
   ```
   - `↑` / `↓`: move selection cursor across active and recent tasks.
   - `Enter`: switch into the selected task's **Process view**.
   - `x`: stop the selected running task (`Manager.Stop(id)` — cancel only, no
     synchronous log write from `Update`).
   - `Esc` / `Ctrl+T`: close panel.

2. **Process view (inspecting one task/subagent live):**
   ```text
   ▸ #3 subagent (read_only · reviewer) · running · 14s · 9.1k tok  [Tab switch · s steer · x stop · Esc list]
     [00:01] grep "TokenPool" core/ → 4 matches
     [00:04] read core/tokens.go:1-90 → 90 lines
     [00:09] read cmd/jas/research.go:1-86 → 86 lines
     [00:12] thinking: comparing researchPool against parent TokenPool…
     [00:14] grep "rootPool" cmd/jas/ (running…)
   ```
   - **Auto-follow tail:** scrolls automatically as new entries arrive while
     at the bottom; `↑`/`↓`/`PgUp`/`PgDn` scrolls back (pausing auto-follow
     until scrolled back to bottom, like `Ctrl+O`).
   - **`Tab` / `[` / `]`:** switch directly to the next/previous task without
     returning to the list.
   - **`x` (stop):** cancels the inspected task (`Manager.Stop(id)`).
   - **`Esc`:** returns to Task list view (`Ctrl+T` closes the panel outright).
   - For a `shell` task, Process view tails its `<n>.log` file (redacted).

#### Input, steering (`s`), and approval focus state machine

The chat keeps **one** input box (`m.input`) and reuses `m.stash` (the exact
mechanism already used by `askMsg` and `approvalMsg` in `tui/model.go`):

- **Priority order for `m.input`:**
  1. Open approval prompt (`m.approval != nil`) — always wins focus.
  2. Open question (`m.ask != nil`) / picker (`m.picker != nil`).
  3. Steer mode (`m.steerTaskID != 0`, entered via `s` inside `Ctrl+T`): stashes
     any existing draft into `m.stash`, shows prompt prefix `steer #N> ` on
     `m.input`, and lets the user type one line. `Enter` calls
     `Manager.Steer(id, text)` (non-blocking, no session-log write) and
     restores `m.stash`; `Esc` cancels and restores `m.stash`.
  4. Normal chat input.
- **Steer vs. parked approval race:**
  - If `m.approval != nil` for task `#N` is already open, `s` is disabled
    (free text in the approval prompt itself already denies the call and steers
    task `#N`).
  - If an approval prompt opens while `m.steerTaskID != 0`, steer mode cancels
    cleanly (restoring or preserving draft) and yields `m.input` to the
    approval prompt.
- **Foreground vs. background approval ordering (e.g. `/bg` started while a
  foreground subagent runs):**
  - A **foreground** subagent uses the main turn's live inline `Gate` (not
    parked), so its approval prompt opens immediately while the parent turn
    runs, just like the main agent's own tool calls.
  - A **background** subagent uses `tg.ForTask` (parked until the main turn is
    idle, no other prompt is open, and input is empty).
  - Therefore foreground and background prompts never deadlock or compete for
    the same slot: foreground prompts resolve immediately during the turn, and
    parked background prompts open once the turn goes idle.
- **Slash command equivalents:**
  - `/bg <prompt>` — starts a background read-only subagent.
  - `/bg ! <cmd>` — starts a background shell task.
  - `/tasks` — lists tasks; `/tasks <n>` — live activity tail (running) or
    rendered markdown report (finished); `/tasks steer <n> <text>` — steers a
    running subagent; `/tasks stop <n>` — stops a task.

### 6. Event log & replay (`docs/event-log.md`)

- Extend both `core.TaskStarted` and `core.TaskEvent` (`core/task_events.go`)
  with optional fields (omitted for `shell` and pre-change logs):
  - `mode` (`"read_only"` | `"edit"`)
  - `profile` (string, omitted when default/same)
  - `model` (string, resolved model)
  - `background` (bool; `false` for foreground subagents)
  - `events` (string, path to `<session>/tasks/<n>.events.jsonl`)
- New subagent tasks log `kind: "subagent"` (`core.TaskKindSubagent`). Replay
  (`core/replay.go`, `tasks/manager.go`, `tui/tasks.go`) continues to recognize
  `kind: "research"` (`core.TaskKindResearch`) from historical logs identically.
- Update package/struct doc comments in `tasks/` and `core/task_events.go` so
  `TaskStarted` / `Task` reflect both foreground subagents and background
  tasks.
- Foreground subagents log both the parent's `tool_started`/`tool_result` and
  paired `task_started`/`task_finished` (with `background: false`, `events`,
  `in_tokens`, `out_tokens`, `tainted`), keeping the parent JSONL receipt
  self-contained and verifiable.

## Phased delivery

1. **Phase 1 — Core & profile primitives:**
   `core.SerialTool` in `Executor.RunCalls`, mid-turn taint re-snapshotting
   before serial barriers + race test, bidirectional taint seeding, `core`
   `TaskKind*` constants, `core.actionArgs` support for `subagent`,
   `ProfileMeta` (`description`, `read_only`, `subagent`) + `jas profile show --resolved`,
   per-profile approval wrapper + standing grant in `core/approve.go` &
   `tui/gate.go`, `docs/design.md` tool-kind update.
2. **Phase 2 — `subagent` tool in chat (replacing `task_research`):**
   Monotonic profile resolver (including `(provider, base_url)` inheritance and
   egress check), `Manager.StartForeground` + `StartBackground`, foreground
   `read_only`/`edit` + background `read_only`, `Touched` & scenario
   `edit_check` forwarding, shared cost accounting, backwards-compatible
   `kind: "research"` replay, docs & tests.
3. **Phase 3 — Inline `Ctrl+T` live process viewer & steering:**
   `tasks.ActivityFeed` ring buffer, `Ctrl+T` list ↔ process view with
   `Tab`/`[`/`]` switching, `m.stash`-backed `s` steer mode, `x` stop, live
   `/tasks <n>` and `/tasks steer <n> <text>`.
4. **Phase 4 — `jas run --subagents`:**
   Opt-in `--subagents` flag, child `TokenPool` chained to `--max-tokens`
   (root cache weights), cross-provider refusal in non-interactive runs,
   scenario `check:` integration via forwarded `Touched`, JSONL receipt events,
   `jas-run` skill and docs.

## Decisions (resolved)

1. **Cross-provider profiles in non-interactive `jas run --subagents`:**
   Refused by default. Defer any explicit allowlist flag (such as
   `--allow-subagent-profiles`) until a real CI workflow needs multi-provider
   subagents.
2. **Profile visibility (`subagent: false`):** All user profiles in
   `~/.jas/profiles/` are delegatable by default; setting `subagent: false` in
   `profile.yaml` hides and blocks a profile from `subagent`. Document
   `description`, `read_only`, and `subagent` in `docs/manual.md`,
   `jas profile show --resolved`, and `cmd/jas/manual/jas/SKILL.md` (the
   built-in skill that teaches agents how to create profiles).
3. **`/bg` command:** Keep `/bg <prompt>` minimal (background read-only
   subagent on the active profile) and `/bg ! <cmd>` (background shell);
   profile selection lives on the `subagent` tool.

## Docs

Updates ship with their respective phases in the same PR:
`docs/design.md` (tool-kind / `SerialTool` note), `docs/manual.md` (and
`make manual`), `docs/event-log.md`, `docs/use-cases.md`,
`cmd/jas/manual/jas/SKILL.md`, `cmd/jas/manual/jas-run/SKILL.md`,
`site/landing.html` (if `jas run` flags section changes), `README.md` +
`README.zh-CN.md` / `README.zh-TW.md` (if overview/commands change), package
doc comments in `tasks/` and `core/task_events.go`, and `CHANGELOG.md`.
