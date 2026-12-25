# A smaller, tiered settings surface with setup help (#540)

Research: `docs/research/config-surface.md` (key inventory, layer model, six other
harnesses). This design picks from it.

## Why

jas has 34 plain settings keys, 3 pattern keys (`models.<name>.context_window`,
`providers.<name>.base_url|api`), a `JAS_<KEY>` env var for each plain key, and
7 precedence levels. The manual, `/settings` and `jas config list` all show them as
one flat list with no description. A new user needs about 6 of them. Other gaps:

- No safety choice during setup. `approve` and `sandbox` keep their defaults unless
  the user finds them.
- A typo'd key in a hand-edited config file is kept and ignored without a warning.
- `list` shows only the layer that wins, so finding where a value comes from takes
  manual digging.
- `jas config set` writes the global file, while `/settings` writes the local file
  in a trusted project. A model chosen in `/settings` does not follow the user to
  the next repository.

Success: a new user configures jas from the manual's first settings table, or from
`jas config init`, without reading the rest. Power users lose no key and no
command.

## Goals

1. Two tiers. **Basic:** `provider`, `model`, `approve`, `sandbox`, `web_tools`,
   `reasoning_effort`, plus `profile` shown read-only (owner choice). Every other key
   is **advanced** and sits in one group: model, safety, tools, chat & memory,
   limits, context, guard.
2. The manual, `jas config list`, `/settings` and the built-in manual skill show
   basic keys first and advanced keys grouped.
3. `jas config doctor [--json]` finds broken or ignored configuration.
4. `jas config get --explain <key>` shows every layer's value for one key.
5. `jas config init` asks how careful jas should be, and whether to turn on web
   tools.
6. Two keys are retired, and `guard_api` is worked out automatically when unset.
7. `/settings` writes to the global config by default, like `jas config set`.

## Non-goals

- Renaming keys, nesting keys (`guard.model`), or adding a `mode` key that sets
  `approve` and `sandbox` together.
- A JSON schema (`jas config schema`).
- Making `elide_at` or `keep_tool_results` internal. That waits for a session-log
  study.
- Fewer precedence layers. Claude Code, Codex and gemini-cli are about as deep;
  the problem is that users can't find what they need, not the number of layers.

## Anti-goals (failure even if it works)

- Any change to `jas run` flags, `--json`, exit codes, the event log, the approval
  ladder, the deny floor or redaction.
- A setup path that makes jas less safe than today's defaults without the user
  choosing it, or a recipe in the manual skill that lowers `approve` or `sandbox`
  unless the user asked.
- An advanced key that becomes hard to reach. Typing its name must still find it
  everywhere.
- Anything that leaves the inline chat (no alt-screen, no new full-screen view).

## Constraints

- AGENTS.md: docs follow features in the same commit (`docs/manual.md`,
  `make manual`, `cmd/jas/manual/jas/SKILL.md`, `README.md` and the zh READMEs when
  their sections change, `CHANGELOG.md`). `TestManual_*`, `TestManualSkill_*` and
  `TestReadmes_*` enforce part of it.
- Never write the session log synchronously from `Update`.
- `go test -race ./...` green, `CGO_ENABLED=0`.
- Retired keys follow the `farm_bell` path: removed from `settings.Keys`, a stored
  value is ignored, `jas config unset` still removes it, there is a test like
  `TestRun_IgnoresStoredFarmBell`, and an entry in the manual's "Removed" section.

## Approaches (per-key metadata)

Every phase after the docs regrouping reads per-key metadata: group, tier, a
one-line summary, and whether a change applies to the running chat.

- **A. Fields on `settings.KeySpec`, a hand-written manual, and a test that keeps
  them in step (chosen).** `KeySpec` gains `Group`, `Basic`, `Live` and `Summary`.
  The manual's tables stay prose a person writes, keeping the longer behaviour
  text. A test checks that the "Start here" table lists exactly the basic keys,
  and that each group's table lists exactly that group's keys.
- **B. Fields on `KeySpec`, with the manual's settings tables generated** between
  markers by `make manual`, the way gemini-cli does it. There is no drift, but every
  row shrinks to the one-line summary. The behaviour text now in the rows (for
  `context_max_tokens`, `reasoning_effort`, `memory`, …) would have to move out in
  the same PR, which is a large docs rewrite bundled with a code change.
- **C. A separate metadata file** (for example `settings/keys.json`) that the code
  embeds. It is easier for non-Go readers, but it is a second source next to
  `KeySpec` that has to be joined by name and checked for gaps.

A was chosen (by Claude; the owner delegated how): it keeps the manual readable,
needs no generator, and the test gives most of B's protection against drift.

## Design

### Metadata (phase 2)

```go
type KeySpec struct {
    Name     string
    Default  string
    Options  []string
    Validate func(string) error
    Flag     bool
    Group    string // one of the Group* constants
    Basic    bool
    Live     bool   // a /settings change applies to the running chat session
    Summary  string // one line, at most 80 characters
}
```

Group constants: `model`, `safety`, `tools`, `chat` (chat & memory), `limits`,
`context`, `guard`. A test fails when a key has no group or no summary, when a
summary is longer than 80 characters, or when the basic set differs from the goal 1
list.

Assignments follow the research inventory table (§2). Where it is unclear: the
model group has `base_url`, `max_output_tokens`, `prompt_cache` and `compact_model`;
the tools group has `max_tool_output` and `search_base_url`; the limits group has
`max_turns`; `profile` is basic and in the model group.

`Live` replaces the hand-kept lists of settings that apply to the running session
(the `/settings` and `/profile` rows in the manual's Chat section, and the README).
Those lists name `approve`, `model`, `hints` and `scenario_check`, while the
`auto_continue_tasks` row says it applies at once, so they have already drifted.
The live set is `approve`, `model`, `hints`, `scenario_check` and
`auto_continue_tasks`: `TaskDelivery()` re-reads the config that `reconfigure`
refreshes (`cmd/jas/chat_settings.go:237-253`). `applyLive` still prints "takes effect
on /new" for `auto_continue_tasks` (`tui/settings_ui.go:139`); phase 2 makes it
read `Live` and fixes that. A test checks that each list names exactly the live
keys.

### Docs (phase 1)

`docs/manual.md` Settings, new order:

1. **Start here:** a table with the basic keys: key, when to set it, example
   command.
2. **Where settings live:** the layer table, then the trust and global-only
   endpoint rules, shortened to a few lines that link to Approvals and Profiles.
3. **All settings by group:** one table per group, rows of about 40 words at most.
   Longer behaviour text moves into the section that owns the feature (Context,
   Memory, Guard, background tasks), with a link from the row. The guard thresholds
   and timeout say "calibration: change only with data".
4. **Environment variables:** unchanged.

`README.md` Configuration keeps the layer block and gets the basic-keys table; the
compaction paragraph moves to the manual. The zh READMEs change only if the Quick
start, Commands or Chat sections change. `cmd/jas/manual/jas/SKILL.md` Config:
the 30-key sentence becomes the basic keys plus "full list: manual → Settings",
and a short "Configuring jas for the user" recipe list (intent → `jas config set`
or `jas auth add --env` command) with three rules: never edit JSON by hand, never
lower `approve` or `sandbox` unless the user asked, and use `--local` for
settings tied to one repository and global for personal ones.

Phase 1 runs before the metadata exists, so it fixes the groups that phase 2
encodes.

### `jas config list` and `/settings` (phase 2)

`jas config list` default output:

```
provider          openrouter      (global config)
model             z-ai/glm-5.3    (global config)
approve           never           (default)
sandbox           off             (default)
web_tools         false           (default)
reasoning_effort  (not set)
profile           default         (default)
max_turns         500             (local config)
… N more at their defaults: jas config list --all
```

Basic keys come first, then every advanced key whose value does not come from the
built-in default, then `models.*` and `providers.*` entries as today. `--all`
prints today's output unchanged. `list` is not part of the `jas run` contract;
scripts use `jas config get <key>`.

`/settings` with no argument opens the existing inline picker:

```
settings (writes: global)
  provider          openrouter      global
  model             z-ai/glm-5.3    global
  approve           never           default
  ...
  profile           default         default   (change with /profile)
  advanced ▸ 27 more: model · safety · tools · chat · limits · context · guard
```

Typing filters across every key, advanced included. Choosing the advanced row
opens a second picker with the advanced keys sorted by group, each row showing its
group. Rows show `Summary` as their description, and the picker turns on its
`hint` line (today used only by the `/` menu, `tui/picker.go:29`) so the selected
key's summary is shown in full. Choosing `profile` opens `/profile`.

### `/settings` write scope (phase 7)

Today `DefaultSettingsScope` (cmd/jas/chat_settings.go:93-98) returns local in a
trusted project and global otherwise. After this phase it always returns global. The picker
title says where writes go. After a write, when a narrower layer (local, project or
a flag) still wins, the confirmation says so:

`model=x (global config) — local config overrides it here; /settings --local model x to change it there`

`--local`, `--project` and `--in-profile` stay. This is a behaviour change for
current users, so it is its own phase and PR. Docs in the same PR: CHANGELOG
"Changed"; the manual's `/settings` and `/settings unset` rows; README
Configuration (it says `/settings` writes local by default); the SKILL.md chat
summary if it mentions the scope; the comment on `SetDefaultModel`
(cmd/jas/chat_settings.go:76-77). The zh READMEs change only if their Chat section
mentions the scope.

### `jas config doctor [--json]` (phase 3)

A read-only report, one line per finding, with three levels:

- `fail`: the next session cannot work, e.g. the provider needs a key and none is
  found (`settings.ResolveKey`), a value fails validation, or guard keys don't fit
  together (`config.go:104-125`).
- `warn`: something is ignored: an unknown key, with a "did you mean" suggestion
  when it is close to a real one; a global-only key in a project or local file; a
  file not applied because the project is untrusted; a model with no known window.
- `info`: a retired key still stored, or a sandbox setting with no backend on this
  machine (`auto` falls back with a notice).

Doctor reads the stored trust decision the way `jas memory` does
(`storedProjectTrust`, cmd/jas/memory_cmd.go:74), unlike `jas config get` and
`list`, which show the trusted view (`config_cmd.go:58-60`). Trust is recorded
against a hash of the project's files, so there are two cases. Trusted and
unchanged: project and local values are checked as applied. Not decided, or the
files changed since: an `info` line says the project and local files apply only
once trusted (the next chat asks; `jas run` needs `--trust-project`), and their
values are still checked so a mistake shows up before the prompt. Each finding gives its file and key, and a fix
command when there is one. Messages never print a setting's value; validation
errors that would include one are reworded to name only the key, and all output
goes through the redactor, as `jas bootstrap --check --json` does. The rewording
is local to doctor: the shared validation errors that `jas run` and `jas config
set` print are not changed. With
`--json`, each finding is an object: `level`, `key`, `file`, `message`, `fix`.
Exit 0 when there is no `fail`, 2 when there is one (like `jas bootstrap --check`).
No network calls. `$schema` in a file is not reported as unknown. Doctor reuses the
existing checks (validation, trust warnings, key resolution, window lookup,
sandbox detection) and adds no new rules about what is valid.

### `jas config get --explain <key>` (phase 4)

```
approve = shell   (project config)
  asks before shell commands, or also before edits
  flag      --approve                 (not set)
  env       JAS_APPROVE               (not set)
  local     .jas/config.local.json    (not set)
  project   .jas/config.json          shell   <- wins
  profile   default                   (not set)
  global    ~/.jas/config.json        never
  default                             never
  applies: live in the chat
```

Values from project and local files the session would ignore (untrusted project,
global-only key) are shown with `(ignored: …)`. Pattern keys work too
(`models.<name>.context_window`, `providers.<name>.*`). An unknown key is a
usage error (exit 2) with a "did you mean". The flag line says `per run` because
`get` cannot see a flag.

### `jas config init` (phase 5)

After the provider, key and model questions:

```
How careful should jas be?
  1) fast     runs commands and edits without asking        (approve=never, sandbox=off)
  2) guarded  asks before each shell command; sandbox if available  (approve=shell, sandbox=auto)
  3) careful  asks before shell commands and edits; sandbox if available  (approve=mutating, sandbox=auto)
Choice [1]:
Let the agent fetch web pages and search? [y/N]:
```

- Fast is pre-selected (owner choice), so pressing Enter keeps today's defaults.
  When fast is chosen, `approve` and `sandbox` are not written; only guarded and
  careful write them, to the global file.
- Web tools: `y` writes `web_tools=true`. Turning web tools on raises the session
  level to `shell` when `approve` is still the default (`SessionApprove`,
  settings/config.go:84-88), so fast plus web tools still asks before shell
  commands. Init keeps that rule (owner choice) and, when web tools are on and
  `approve` is unset, prints one line after the question:
  `web tools on: jas asks before shell commands while approve is at its default (untrusted pages). Never ask: jas config set approve never`.
  Guarded and careful already ask before shell commands, so they get no notice.
- At the end it runs doctor's checks for the chosen provider and model, prints the
  result, and says how to change anything (`/settings`, `jas config set`).
- The new questions read stdin the same way as today's questions, so piped answers
  keep working.

### Retired keys and `guard_api` (phase 6)

- `cached_token_weight` and `cache_write_weight` become constants with today's
  defaults (0.1, 1.25). They leave `settings.Keys`; a stored value is ignored and
  doctor reports it as retired. When `JAS_CACHED_TOKEN_WEIGHT` or
  `JAS_CACHE_WRITE_WEIGHT` is set, jas prints one warning on stderr per process
  (`jas: JAS_CACHE_WRITE_WEIGHT is retired and ignored`) and ignores it (owner
  choice). The manual moves both to "Removed"; CHANGELOG "Changed".
- `guard_api` with no value set: `decisions` when `guard_model` resolves to the
  OpenRouter preset (the same check as `cmd/jas/guard.go:57`), otherwise `chat`. An
  explicit value wins. This only changes setups that fail today. The `guard_api`
  default shown in docs and `list` becomes `auto`, and `auto` is accepted as a
  value (Claude's call, so "work it out" can also be written explicitly). The
  derivation lives in `cmd/jas/guard.go` (`buildGuard`), which already resolves
  `guard_model`; `settings` only validates the value. `buildGuard` is the only
reader of `Run.GuardAPI` (cmd/jas/guard.go:28), so the chat and `jas run` both get
the derived value and `auto` never reaches a backend. `auto` counts as unset for the
  "guard_api set without guard_model" check (`settings/config.go:105`), so an
  explicit `auto` without `guard_model` is inert, not an error.

## Phases

Each phase is one PR, with its own plan, tests and docs, merged before the next
starts. Phases 3, 4, 6 and 7 depend only on phase 2; phase 5 also depends on
phase 3, because its final check reuses doctor's checks.

1. docs: regroup the Settings reference; README Configuration; SKILL.md config
   summary and recipes.
2. feat: key metadata; basic-first `jas config list` (`--all`); `/settings` picker
   tiers.
3. feat: `jas config doctor`.
4. feat: `jas config get --explain`.
5. feat: safety and web questions plus a check in `jas config init`.
6. refactor: retire the two cache weights; derive `guard_api`.
7. feat: `/settings` writes to the global config by default.

## Left to the builder

- Group order inside the advanced picker and the manual, and the exact summary text
  for each key.
- Wording of doctor messages and of the "did you mean" threshold.
- How the advanced picker row is rendered, as long as it reuses the inline picker.
- Test names and file placement.
