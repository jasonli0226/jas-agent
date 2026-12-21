# Use cases

Concrete situations where jas fits, each marked shipped or proposed. The
design doc (§4–§6) defines scope; this doc shows the intent behind it. Each
section names who it's for, the job to be done, and what "done" looks like.

Owner day-to-day use (updated 2026-11-03 Asia/Tokyo): **interactive pair
programming**, **starting a project from instructions**, and **studying an
existing repo to draft a scenario**. CI/`--json` stays a first-class
strength: `jas run` is the door a script, CI or another agent uses (use cases
4 and 8). The farm was removed (#290).

## 1. Interactive pair programming (`jas` chat — shipped)

**Who:** a developer working in a repo. **Job:** pair with the agent in the
terminal — ask, steer, approve edits, keep going — without leaving the same
harness CI will use later.

```sh
jas                         # inline chat in this project
jas --continue              # resume this project's last session
jas --approve=mutating      # confirm shell + file edits as you go
```

- Replies stream into the terminal's own scrollback (no fullscreen TUI).
- Same tools, approval ladder, deny/redact, and JSONL event log as `jas run`.
- `/model`, `/resume`, `/name`, skills, and project `AGENTS.md`/`CLAUDE.md`
  (after trust) are available in-session; `/help` lists commands and keys.
- Typing while a reply runs steers it; Ctrl+Q queues a follow-up; Esc
  stops the run.
- Profiles switch your personal skills, `AGENTS.md` and settings per context
  (`/profile`), and memory keeps corrections and preferences between
  sessions (§2c).

**Done when:** you can drive a multi-turn coding session, see diffs before
mutating tools apply (at `mutating`), and reopen the same session with
`--continue` or `/resume`.

**Why jas and not a general chat client:** the chat is task-shaped pair
programming over the coding harness — tools, approvals, and the event log are
the product, not open-ended conversation. For how that differs from pi's
interactive surface, see design §14.

## 2. One-shot coding tasks (`jas run` — shipped)

**Who:** a solo dev in a weekend loop. **Job:** get a reviewed change without
leaving the terminal.

Task in, files changed, you `git diff` — review stays with the human.

```sh
jas run "add a header comment to main.go explaining the retry logic"
jas run "write a table-driven test for parseConfig covering bad env vars"
jas run --approve=mutating "upgrade the deprecated io/ioutil calls in pkg/"
```

- Streaming output — you watch the agent work in the terminal.
- `--approve` is a ladder: `never` (default, permissive) → `shell`
  (confirm every shell command) → `mutating` (confirm shell *and* file
  edits). A denied call goes back to the model as a `denied` result and the
  run continues. Audit runs use `never`; fix runs use `mutating` — two jobs,
  one flag. Set your usual level once with `jas config set approve mutating`.
- Config is set once and stored, pi-style: first run onboards you, then
  `jas config set model …` / `jas auth add openrouter` persist to `~/.jas/`.
  `--model` and `JAS_*` env vars override for one run (design §10).
- The versioned JSONL event log (`~/.jas/sessions/<id>/events.jsonl`) is the
  audit trail: every tool call, every result, every token count.
- Project conventions come free: jas loads `AGENTS.md`/`CLAUDE.md` from the
  project root, after a one-time trust prompt per project (design §3).

**Done when:** the header-comment task finishes in ≤3 turns (design §7),
files changed, `git diff` shows exactly that change.

**Why jas and not `pi --print` / a raw API loop:** fewer turns and tokens per
task (design §7), from the tool policy (parallel reads, serialized mutations),
a cache-friendly prompt, and a context budget that elides old tool results
instead of blowing the window on a 20-turn task. The core approval gate and the
CI exit-code contract are also built in. Cold start is a hygiene bonus, not the
reason: the LLM round-trip dominates. Full comparison: design §14.

## 2a. Init a project from instructions (shipped)

**Who:** someone starting a greenfield app or a new package. **Job:** get a
working skeleton and conventions in place without a separate scaffolding CLI.

**Shipped today:** open `jas` in an empty or nearly empty directory (or
`jas run "…"`), put project rules in `AGENTS.md`, and use skills / chat to
scaffold files. There is **no** `jas new` / blueprint command — design §8
dropped scaffold-from-preset blueprints on purpose.

```sh
jas    # pair: "scaffold a Go module with cmd/, internal/, Makefile, AGENTS.md"
```

Add a `check:` to `.jas/scenario.yaml` (or let `jas bootstrap` draft one once
there is code) and `jas run` proves the skeleton builds: it runs the check at
the end, gives the model one fix round, and exits 6 if it still fails. A
dedicated `jas spec` interview command is not planned (#157).

**Done when (shipped):** the repo has the skeleton you asked for, an event log
of how it got there, and `AGENTS.md` (or equivalent) so the next chat session
keeps the same rules.

## 2b. Study an existing project → draft a scenario (`jas bootstrap` — shipped)

**Who:** someone adopting jas on a real repo. **Job:** turn "how this project
already works" into a draft agent policy they can edit and commit.

`jas bootstrap` starts with a **deterministic** scan (design §8.3) that
writes a draft `.jas/scenario.yaml` from what the repo already has:
`go.mod`, `package.json` scripts and dependencies, `pyproject.toml`,
`Cargo.toml`, `Makefile` targets, lockfiles and tool configs. Every line
carries a comment naming the file behind it, and only commands the repo
really has are proposed. It runs nothing and never opens `.env` or other
deny-floor files. When a model is configured, a short read-only study then
refines the draft: it reads READMEs and docs, and may add a command only when
it cites the repo line that documents it (marked `# model:` in the draft). It
may also draft an `AGENTS.md`, shown in full and written only after you
answer yes. You review and edit the draft; scenarios stay data.

```sh
jas bootstrap                      # draft .jas/scenario.yaml from the repo
jas bootstrap --dry-run --json     # CI: scan only, print the draft and report, write nothing
jas bootstrap --no-llm             # scan only, no model
```

An existing scenario is never touched: the draft goes to
`.jas/scenario.draft.yaml` with a diff. `--json` changes only the output
format: `jas bootstrap --json` calls the model when one is configured, so CI
passes `--no-llm` or `--dry-run` to keep the scan-only behavior. `--dry-run`
writes nothing, not even bootstrap's session log under `~/.jas`.

**Done when:** a repeatable draft scenario appears, every command in it is
one the repo has, and the next `jas` start asks for trust before it applies
(design §11).

## 2c. Personal context across sessions (profiles, memory, dreams — shipped)

**Who:** a developer who works across several kinds of project. **Job:** keep
their own instructions, skills and lessons learned without checking them into
every repo.

```sh
jas profile new ds --extends default    # a profile for data-science work
jas --profile ds                        # or: /profile ds in the chat
jas memory                              # what the agent remembers here
jas dream && jas dream diff             # propose a memory cleanup, review it
jas dream apply                         # nothing changes until you apply
```

- A profile bundles skills, `AGENTS.md` and settings under
  `~/.jas/profiles/<name>/`; it can `extends` a parent.
- Memory is a per-profile store of notes; the agent offers a note when you
  correct it or state a preference, and every write asks you.
- `jas dream` reads recent sessions and proposes merged, corrected and new
  notes, each cited to the session events behind it.

**Done when:** a fresh session in another repo picks up your profile's rules
and remembered preferences without you repeating them. Reference:
[manual → Profiles, Memory, Dreams](manual.md#profiles).

## 3. Batch work across a repo (shipped, one run at a time)

**Who:** a maintainer clearing mechanical debt. **Job:** many small, similar
changes with an audit trail per run.

```sh
jas run --approve=mutating "rename function foo to bar in pkg/api/, update all callers"
jas run "list every exported function in pkg/api with its signature"
```

Each run is an isolated session with its own event log. No daemon, no state to
corrupt — crash mid-task, re-run, the log still tells you what happened.

**Done when:** each run reports its turn/token counts (design §7) and leaves
an event log that reconstructs what it did.

### 3.1 Crash-resume (shipped)

**Who:** anyone running a 20-turn task on a laptop. **Job:** know what
happened when the run dies mid-task.

A mutating call runs **at most once**: jas fsyncs `tool_started` *before* the
call executes (design §3). A crash between the fsync and the result means the
replay records `interrupted`. The call is **not** re-executed; the model sees
the interrupted result and decides next. File writes are atomic (temp file +
rename), so a file is either old or new. A shell command may have run
partially, so the model is told to inspect before retrying. A chat session
reopens with `jas --continue` or `/resume` under these rules, and a `jas run`
continues headlessly with `jas run --resume <id>` (or `latest`), from a
script or CI job. To see which call was in flight when the run died:

```sh
# tool_started events with no matching tool_result
jq -s 'map(select(.type == "tool_result") | .call_id) as $done
       | map(select(.type == "tool_started" and (.call_id | IN($done[]) | not)))' \
  ~/.jas/sessions/<id>/events.jsonl
```

**Done when:** `jas run --resume <id>` continues a `jas run` from the log;
no mutating tool call from before the crash ever runs twice.

### 3.2 Context-full and turn-cap stops (shipped)

**Who:** the same dev, on a long task. **Job:** fail loudly, not silently.

jas tracks prompt tokens against the model's context window (from the built-in
catalog, or `jas config set models.<name>.context_window …`). Past a threshold
it elides old tool results in one chunk (last K verbatim, rest stubbed), which
keeps the prompt cache warm; `--compact` also summarizes older history, as
the chat does. It stops cleanly on `context_length_exceeded`. `max_turns`
(default 50; `jas config set max_turns …`) is the runaway stop, and
`--wrap-up` asks for a final answer at the cap instead of stopping without
one.

**Done when:** a context-full stop exits 3 and a turn-cap stop exits 4, each
with a clear message — and the CI contract in §4 holds.

## 4. CI / scripted use (`jas run --json` — shipped)

**Who:** a CI author wrapping agent runs in a pipeline. **Job:** machine-
readable runs with a clean failure contract.

Approver defaults to `never` (YOLO), so treat the job container as the real
boundary — same stance as design.md §3.1 and the anti-use-cases below. CI has
no TTY, so a run with `--approve=shell|mutating` exits 5 on its first gated
call instead of hanging. There is no `~/.jas/` in CI, so configure with
`JAS_*` env vars from the CI secret store.

```sh
# Prefer a throwaway container. jas is a static binary (CGO_ENABLED=0), so
# bind-mount a Linux build into the toolchain image you already use; the
# container only needs the project, a jas home and the API settings.
# No Docker socket, and run as yourself so files keep your ownership.
CGO_ENABLED=0 GOOS=linux go build -o /tmp/jas ./cmd/jas   # or your release binary
JAS_DIR="$(mktemp -d)"
docker run --rm --user "$(id -u):$(id -g)" \
  -e JAS_BASE_URL -e JAS_MODEL -e JAS_API_KEY -e JAS_HOME=/jas-home \
  -v /tmp/jas:/usr/local/bin/jas:ro \
  -v "$PWD":/work -v "$JAS_DIR":/jas-home -w /work \
  golang:1.23 \
  jas run --json "check all TODO comments in src/ and list them with file:line" \
  | jq -c 'select(.type == "tool_result")'
```

On a Linux CI host you can also set `sandbox` (`--sandbox=required`) to
confine the model's shell commands. Inside Docker, Landlock can meet
`required` when the container's seccomp profile allows the `landlock_*`
syscalls; bubblewrap also needs a container allowed to create user
namespaces, which default Docker profiles often refuse. Otherwise the
container stays the boundary. See
[manual: Shell sandbox](manual.md#shell-sandbox).

Exit contract (design §3): `0` final answer · `1` provider/config/internal
failure · `2` usage error · `3` context full · `4` turn cap · `5` approval
needed but no TTY · `7` `--max-tokens` / `--timeout` budget · `9` final reply
cut off at `max_output_tokens` · `130` interrupted (`6`: the scenario
`check` still fails after the fix round; full table in the
[manual](manual.md#exit-codes)). Tool errors alone never
fail the run:
the model sees them as results. The last event, `session_ended`, carries the
same code.
The event stream is the same JSONL written to the session log — one format for
humans (terminal) and machines (CI, scripts); its contract is
[event-log.md](event-log.md), and it is the seam a future RPC mode would
formalize (design §5). Cap a CI run with `--max-tokens N --timeout 30m` (exit 7).

Untrusted context files are skipped in CI unless `--trust-project` is passed —
fine for your own repo, think twice for third-party PRs.

The same contract serves a parent agent instead of a pipeline (use case 8).

**Done when:** the secrets fixture test from design §11 passes under `--json`
in CI — zero secret values in the transcript and event log.

## 5. Research (opt-in web tools — shipped)

**Who:** a dev writing docs or evaluating a dependency. **Job:** pull real
answers from the web into a task, scrubbed like any other tool output.

In-tree `web_fetch` (pure HTTP GET → HTML stripped to text) and `web_search`
(SearXNG when `search_base_url` is set, else DuckDuckGo lite) ship behind
`web_tools=true` (default off; design §12.1). `git_clone` is still deferred.
Enable for chat / `jas run`:

```sh
jas config set --local web_tools true
# optional private search:
# jas config set --local search_base_url http://localhost:8080
jas run "read the Go 1.23 iterator proposal and list the new range-over-func
semantics for our docs"
```

Fetched pages are untrusted input that can carry prompt injection. When web
tools are on, the default approve level rises to `shell` unless you set
`never` explicitly (design §11).

**Done when:** the answer cites fetched URLs, and redaction (§9) has applied
to every fetched page before it entered the transcript.

## 6. Learning: turn a session into a skill (partly shipped)

**Who:** the dev who solved something fiddly once. **Job:** turn that
research session into a reusable skill.

**Shipped today:** the built-in `skill-creator` skill walks the agent through
writing, improving and testing a skill ("make a skill for our release
steps"). The agent writes it into the active profile's `skills/` folder,
which always asks first, since every later session in every project loads
it. Future sessions see name + description and load the instructions on
demand.

**Proposed:** a skill drafted straight from the conversation (see the
[skill-from-conversation spec](superpowers/specs/2026-11-18-skill-from-conversation-design.md)),
and a `jas learn` command where web-derived drafts are queued for review
instead of installed.

**Done when:** the skill loads on demand in a fresh session, never
overwrites an existing skill without asking, and nothing web-derived is
advertised before you approve it.

## 7. Per-project operating rules (scenarios — shipped)

**Who:** a repo owner. **Job:** version the agent's behavior with the code.

A repo can carry its own agent policy — checked in, reviewable:

```yaml
# .jas/scenario.yaml
types: [web, server]
stacks: [typescript, postgres]
check: npm test                     # jas runs this at the end of a `jas run`
edit_check:                         # fast per-file check after a write or edit
  - {glob: "**/*.ts", run: "npx tsc --noEmit {file}"}
protect:                            # write and edit refuse these paths
  - prisma/migrations/**
generated:                          # files a tool writes (lockfiles)
  - {path: package-lock.json, regenerate: npm install --package-lock-only}
tools:                              # named commands, run through the project tool
  build: {run: npm run build, description: build the app}
```

The first time jas sees a project with a scenario it asks for trust — the
same gate `AGENTS.md` uses. It is a startup gate, **not a security
boundary**: scenario commands run with your permissions, so review
`.jas/scenario.yaml` like you review CI config. Anyone cloning the repo
gets the same agent behavior. Full key reference:
[manual → Scenarios](manual.md#scenarios); `jas bootstrap` drafts the
file from the repo (use case 2b).

**Done when:** a first-time contributor gets the trust prompt, and a
`jas run` that leaves the check failing exits 6 after its fix round.

## 8. Delegation from another agent (`jas-run` skill — shipped)

**Who:** a developer whose main agent is Claude Code, pi or another jas.
**Job:** hand a bounded coding job to a cheaper or differently configured
model and get back a result the parent can check, not a wall of chat.

```sh
jas skill install                  # put the jas-run skill where agents find it
jas skill list                     # installed (current) / (stale) per target
```

The bundled `jas-run` skill teaches the parent the `jas run` contract: the
flags, the exit codes and where the event log lives. The parent then runs
something like:

```sh
jas run --json --max-tokens 300000 --timeout 20m \
  "make TestParseConfig pass without changing its assertions"
```

and branches on the exit code (0 done, 6 the scenario `check` still fails,
7 a budget cap, …) instead of parsing prose. `--json` gives it every tool
call and result if it wants to verify; a scenario `check` makes "done" mean
the project's own test command passed. `jas skill install` refreshes a stale
copy after an upgrade. Reference: [manual → jas skill](manual.md#jas-skill).

**Done when:** the parent delegates, reads the exit code, and only opens the
event log on a non-zero exit.

## 9. Read-only audits and reviews (`--read-only`, `security-audit` — shipped)

**Who:** a maintainer or CI author who wants a review, not a change.
**Job:** let the model read the whole repo and report, with no way to edit
files or run commands.

```sh
jas run --read-only "security audit of this repository"
jas run --read-only "review the error handling in pkg/store and list gaps"
```

`--read-only` registers only `read`, `ls` and `grep` (plus the web tools when
`web_tools` is on): no `write`, `edit`, `shell` or scenario project tools, and
the end-of-run `check` is skipped. The built-in `security-audit` skill turns
the first prompt into a checklist audit (a short OWASP ASVS Level 1 subset, or
the project's `.jas/audit-checklist.md`) that ends with one machine-readable
line, so CI can fail on it:

```yaml
- run: osv-scanner scan --format json -r . > osv.json || true
- run: |
    jas run --read-only --trust-project --timeout 20m \
      "security audit of this repository; scanner report in osv.json" | tee audit.md
    ! grep -q '^AUDIT: FAIL' audit.md
```

To gate on a field instead of a line of text, give the run a schema and read
the written file with `jq`. With `audit-schema.json` holding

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

the job becomes

```yaml
- run: |
    jas run --read-only --trust-project --timeout 20m \
      --output-schema audit-schema.json -o audit.json \
      "security audit of this repository; scanner report in osv.json"
    jq -e '.verdict == "pass"' audit.json
```

A reply that does not match after one repair turn exits 6 and writes no
`audit.json`, so the step fails either way.

`--read-only` is not a sandbox and not offline: with web tools on, a fetch can
carry repository text out, so leave them off for a local-only review.
The same flag gives a pull-request review job. Write the diff to a file,
let the model read it and the code around it, and keep the report as an
artifact or post it as a comment:

```yaml
- uses: actions/checkout@v4
  with: {fetch-depth: 0}            # the base branch is needed for the diff
- run: git diff origin/${{ github.base_ref }}...HEAD > pr.diff
- run: |
    jas run --read-only --timeout 15m \
      "review the change in pr.diff: bugs, missing tests, security issues; cite file:line" \
      > review.md
```

Leave `--trust-project` off for pull requests from forks: the PR author
controls `AGENTS.md`, project skills and the scenario, so a trusted fork can
steer the review. The diff itself is still untrusted text the model reads.
Unlike the security audit, a free-form review has no pass/fail line; gate
on the audit, and treat the review as advice.

Reference: [manual → Security audit](manual.md#security-audit).

**Done when:** the report cites file and line for every finding, and
`git status` is clean after the run.

## 10. Unattended runs with a shell sandbox (`--sandbox` — shipped)

**Who:** someone running `jas run` at `approve=never` (the default) on a
laptop or CI host. **Job:** keep the model's shell commands away from
`~/.ssh`, `~/.aws` and the rest of the home directory without building a
container.

```sh
jas sandbox check                   # what this machine would give, and the fix
jas run --sandbox=required "..."    # confine, or exit 2 before the session opens
jas config set sandbox auto         # confine when a backend exists
```

Linux uses bubblewrap or Landlock and macOS uses Seatbelt; commands get a
read-only filesystem except the project, a private temp folder and a build
cache. `strict` insists on a backend that also hides project secrets and
blocks the IPC it can. The network stays open, and `!` commands you type are
not sandboxed. Reference: [manual → Shell sandbox](manual.md#shell-sandbox).

**Done when:** `jas sandbox check` reports the backend you expect, and a run
at `required` either confines every `shell` call or never starts.

## 11. Long work while you keep pairing (background tasks — shipped)

**Who:** a developer in the chat with a slow test suite or an open question.
**Job:** keep talking to the agent while a build runs or a researcher reads.

```text
/bg ! go test -race ./...           # your command, in the background
/bg how does the retry logic in pkg/client handle 429s?   # read-only researcher
/tasks                              # list, show or stop them (Ctrl+T: task panel)
```

The agent can start the same tasks itself (`task_shell`, `task_research`).
A finished task's result reaches the agent once; `auto_continue_tasks`
decides whether the chat asks first (default), starts a turn on its own, or
holds the result for your next message. Chat only: `jas run` has no
background tasks. Reference:
[manual → Background tasks](manual.md#background-tasks).

**Done when:** you can keep steering the main conversation while a task runs,
and its result arrives exactly once.

## 12. Several sessions in one repo (`jas sessions` — shipped)

**Who:** a developer running two jas sessions at once, in one checkout or in
linked worktrees. **Job:** know who is touching what, and never lose an edit
to a stale overwrite.

```sh
jas sessions                        # title, branch, files touched, heartbeat
jas sessions --prune                # drop records of dead sessions
```

Each session writes a small status record under `.jas/sessions/`
(git-excluded). `write` refuses to overwrite a file the session has seen when
its content changed since, whether another session, a process or you changed
it; the model must read it again and redo the change.

**Done when:** a second session's edit to a shared file is never silently
overwritten.

## 13. Choosing the model per job (providers, profiles — shipped)

**Who:** a developer who uses a frontier model for design work, a cheap one
for mechanical runs, and a local one for private code. **Job:** switch
without re-configuring each time.

```sh
jas config set provider ollama      # local model, no key
jas run --model z-ai/glm-5.3 "..."  # one-run override
jas --profile client-a              # its own model, skills and AGENTS.md
```

OpenAI-compatible endpoints (OpenRouter, OpenAI, DeepSeek, Groq and other
presets, vLLM, ollama) and native Anthropic Messages (experimental) share
one config; per-provider keys live in `auth.json`. `reasoning_effort` caps a
reasoning model's thinking in every session. Endpoints come only from your
global config, flags or env, so a cloned repo cannot redirect your key.
Reference: [providers.md](providers.md), [manual → Profiles](manual.md#profiles).

**Done when:** the same task runs against a hosted and a local model with
only a flag or profile changed.

## 14. Recurring jobs (skills + `jas run` — shipped)

**Who:** a developer who runs the same review or scan again and again, by
hand and in CI. **Job:** stop retyping a long prompt, the way an npm script
saves retyping a command.

The prompt goes in a skill with `disable-model-invocation: true`, so only
you trigger it; `jas run` expands `/skill:<name>`, and text after the name
appends to the prompt:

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

The same skill runs as `/skill:review` in the chat. Where the skill lives
decides where the job works:

- **One project:** `.agents/skills/` in the repo, committed. Project skills
  need trust, so a CI step passes `--trust-project` (not for pull requests
  from forks; see use case 9). Without trust the skill is not loaded and
  `jas run` exits 2 on the unknown name.
- **Every project:** the profile's `skills/` folder
  (`~/.jas/profiles/<name>/skills/`), which follows you into any repo with
  no trust prompt. The built-in `security-audit` skill already works this
  way: `jas run --read-only "/skill:security-audit"`.

The flags stay on the command line. A shell alias shortens them on your
machine; in CI the workflow file holds the full line once:

```yaml
- run: jas run --read-only --trust-project --timeout 15m --json "/skill:review" > review.jsonl
```

Named tasks that keep the prompt and flags together in
`.jas/scenario.yaml` are parked (#452) until retyping flags or finding
the jobs becomes a real problem.

**Done when:** a recurring job is one short `jas run` line, the same in the
terminal and in CI, and its prompt is reviewed like any other file in the
repo.

## Anti-use-cases (what jas deliberately isn't)

- **Not an IDE plugin.** No LSP/editor integration; a future RPC mode over
  the event log is the seam others could build one on.
- **Not an open-ended general chat product.** Interactive chat **is** a core
  feature (§1), but it is task-shaped pair programming over the same harness
  as `jas run` (same tools, approvals, event log) — not a social chatbot or
  a replacement for a general chat client.
- **Not a file-tree cookie-cutter.** Blueprints / `jas new` were dropped
  (design §8). Init today is chat + `AGENTS.md` / skills; reusable *agent*
  policy is scenarios (`jas bootstrap` drafts one).
- **Not autonomous infra.** The shell is unconfined by default (documented;
  opt into `--sandbox` or a container, use case 10). jas doesn't manage
  servers, deploy, or hold production keys.
- **Not a secret store.** Secrets never enter the transcript (§9), but jas is
  not a vault — blind secret access (planned) would proxy *declared* keys only.
- **Not "pi, but better."** Different jobs: pi optimizes interactive coding
  product depth; jas keeps chat + project setup on a CI-grade receipt that a
  script or another agent can call. Pick by the job (design §14).
