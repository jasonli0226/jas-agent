# Agent notes for jas

jas is a tiny, fast coding-agent harness in Go (CI-friendly, MIT, inline chat + `jas run`).

## Current focus

**Product framing (owner, 2026-12-01, #290):** one harness, two doors —
interactive **chat** (pair programming) when the owner drives, and **`jas run`**
(stable flags, exit codes, JSONL receipt, `--json`) when a script, CI or
another agent drives. Also first-class: **init from instructions** (chat +
`AGENTS.md` + a scenario), and **study→draft scenario** (`jas bootstrap`,
design §8.3). The farm and `jas attach` were removed in #290; new work extends
the two doors rather than adding a multi-agent or extension host. Docs:
README pitch, `docs/use-cases.md`.

**Shipped:** named profiles (#171); scenarios runtime (#286). Behavior
reference: `docs/manual.md`.

**Shipped (2026-11-25):** `reasoning_effort` setting (#265) caps reasoning
models' thinking in every session; profile inheritance (#266) — `profile.yaml`
`extends`, chain of at most 3, `jas profile show --resolved`. Reference:
`docs/manual.md` (Settings, Profiles).

**Shipped (2027-01-01):** subagents (#606, #607, #608, #610) — the chat's
`subagent` tool (replaces `task_research`), the inline Ctrl+T inspector, and
opt-in `jas run --subagents`. Reference: `docs/manual.md` (Background tasks).

**Other work (first-class together):** chat polish that stays inline;
scenario / `jas bootstrap` quality (design §8); memory and
`jas dream` (design §5 Track C, §12.3); the skill for invoking `jas run`
from another agent (#288); managed background tasks in the chat (#247).

## Constraints

- Stay **inline** (Bubble Tea `Println` scrollback). **No** alt-screen / fullscreen TUI, no theme arms race.
- Do **not** break `jas run`, `--json`, or exit codes; approval ladder and redaction unchanged.
- Proposed, core loop: session awareness (`docs/design/2026-11-02-session-awareness.md`). `jas spec` is not planned (#157): scenarios and `jas bootstrap` cover it. Any dashboard and scenario pipelines wait for their own design.
- Never append to the session log synchronously from `Update`: the log
  (`core.NewUILog`) forwards every event to the chat's bridge, whose
  `tea.Program.Send` blocks on an unbuffered channel the event loop — busy
  inside `Update` — never reads. Log from a `tea.Cmd` instead (see
  `tui/commands.go` `setModel`).
- Commits: `type: description`. Keep `go test -race ./...` green; `CGO_ENABLED=0`.
- Code comments: minimal — write why, invariant and security-constraint
  comments only; never restate the code. No file-layout signposts ("this
  file holds ...") or time-relative wording ("today", "later"). When a
  comment would restate the code, prefer carrying the constraint in a test
  or type name. If a change moves, renames or alters what an existing
  comment describes, update or delete that comment in the same change.
- PRs: a jas review is optional. After opening a PR, ask the owner whether
  to run one (the `pr-review-loop` skill in `.agents/skills/`), merge, or
  leave the PR open; do not review or merge without their answer. Claude
  Code: run `make claude-setup` once per clone (links the skill).
- Docs follow features: every user-visible change (CLI subcommand/flag, chat
  command/key, config key, auth, approval level, deny floor, exit code)
  updates `docs/manual.md` (the full reference; `make manual`
  copies it into the skill, and `TestManual_*` fails on a missing flag,
  setting, chat command, exit code or event, or a stale copy), `README.md`
  when the overview changes, and the built-in manual skill
  `cmd/jas/manual/jas/SKILL.md` in the same commit (`TestManualSkill_*`
  fails when its summary misses a chat command or subcommand) — the manual is embedded
  (`//go:embed`) and re-installed under `<UserCacheDir>/jas/manual/` at every
  start, so stale text ships until the next binary. A change to the
  `jas run` invocation surface (a flag or its meaning, an exit code, the
  event-log location) also updates the bundled
  `cmd/jas/manual/jas-run/SKILL.md` — the contract other agents load;
  `TestJasRunSkill_*` fails when it misses a `jas run` flag or exit code
  or mentions an unbuilt or removed feature.
- The docs site (`site/`, GitHub Pages) renders `docs/*.md` pages and
  `CHANGELOG.md`, so doc edits reach it on their own. Its hand-written
  parts do not: when a change alters what `site/landing.html` states
  (features, quick start, flags, exit codes, providers), update it in the
  same commit, as for `README.md`. A new user-facing top-level doc also
  needs a `DOC_PAGES` entry in `site/build.py`. Keep `make site` green.
- `README.zh-CN.md` and `README.zh-TW.md` are summary translations, English
  authoritative. When a change touches the README's Commands, Quick start or
  Chat sections, update both and set the commit in their header note to
  the README commit they now match (`git diff <commit> -- README.md` shows
  what is left to translate); detail-only sections stay untranslated. `TestReadmes_ListEverySubcommand`
  fails when any of the three READMEs misses a `jas` subcommand.
- A user-visible change (feature, behavior change or fix a user would
  notice) adds a line to `CHANGELOG.md` under `## [Unreleased]`, in the
  matching `Added`, `Changed` or `Fixed` group, in the same PR. A PR from an
  outside contributor ends its line with `Thanks @<login>.` A release
  renames that heading to `## [X.Y.Z] — <date>` and opens a new empty
  `[Unreleased]`; nothing is reconstructed from `git log` at release time.
