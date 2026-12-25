# Shell output that carries web content (#520)

## Why

The guard taints a session only from `web_fetch` / `web_search` results. A
page read through `shell` (`curl https://evil.example/`) is neither labeled,
guarded nor tainting, so with `guard_actions=true` the next unasked `shell`
call runs unscored. That is the attack phase 2 (#513) targets, through
another door.

## Goals

- A `shell` call whose command fetches from the network gets the `web_fetch`
  treatment: redacted, scored by the result guard, offered to the result
  reviewer, labeled `[untrusted … from <host>]`, and tainting the session.
  An unclean result is denied when no one can review it.
- Background `task_shell` jobs whose command fetches deliver their output
  labeled and tainting, like researcher reports.
- Ordinary commands (`go test`, `make`, `git log`) never taint.

Non-goals (the manual lists them as limits): content written to disk and
read later (`git clone`, package installs; `curl -o f && cat f` is caught only
through `curl`); fetches inside interpreters or scripts
(`python -c "requests.get(…)"`, `./fetch.sh`); other tools that print remote
text (`git ls-remote`, `npm view`, `pip download`, `nc`, `socat`); sessions
without a guard.

## Approaches

1. **The shell tool flags its own result** (picked). `Shell.Call` classifies
   the command with the #474 parser; a fetching command sets a new
   `core.Result` field naming the untrusted source and `Origin` to the
   fetched URL. `reviewUntrusted` treats a flagged result like an
   `UntrustedOutput` tool's. The tool always flags (it cannot see the guard);
   core decides whether the flag counts (below).
2. Per-call interface `UntrustedFor(args)` beside `UntrustedOutput`: same
   behavior, a second interface, the command parsed twice.
3. Core parses commands: rejected, it pulls the shell parser into `core`.

## Decisions

- Output handling is the same as `web_fetch` (owner, 2026-12-25).
- Fetch commands: `curl`, `wget`, `http`/`https` (httpie), `xh`, `gh api`, gh reads of public text (`gh issue|pr|repo|release|run|gist` with `view|list|diff|status`, `gh search`; owner, 2026-12-25),
  `lynx`/`w3m`/`links` with `-dump`, matched in **command position** of every
  call the parser walks (pipelines, `&&`/`;` lists, `$(…)`, backticks,
  function bodies), after unwrapping the same wrappers the deny floor uses
  (`envWrappers` in `tools/shellparse.go`, plus `env`), and recursively inside
  the string argument of `eval` and `sh -c`/`bash -c`. A command name is read
  with the deny floor's `wordReader.readings`, so `C=curl; $C url` and
  `/usr/bin/curl` count. `echo curl` does not. Unparseable commands count as
  fetching: unknown must not pass as harmless (the deny floor already denies
  them, so this only matters if that changes).
- Only sessions with a guard (`guard_model`, which needs `web_tools=true`)
  treat a flagged shell result as untrusted; `reviewUntrusted` checks
  `Executor.Guard != nil`. Without a guard the flag is ignored: otherwise
  every `curl` would add a page-review y/N in the chat on top of the shell
  approval, for users who never turned the web tools on (builder's call;
  owner can veto). The rule is the same in the chat, `jas run` and
  researchers (whose gate is already a `ResultReviewer`); no special case.
- `curl -o file` counts (little output, cheap guard call).
- Source label: `web content via shell`; host is the first `http(s)://`
  argument's host of a fetch command, or empty (`gh api` → `api.github.com`).
  A line with several hosts is labeled with the first; the guard reads the
  whole output. Loopback (`curl localhost:8080`) is not exempt: safe default,
  costs a guard call per local fetch.
- A non-zero exit is already a `statusOK` result (the exit note is text), so
  it is reviewed. A timed-out fetch is `IsError` (`statusError`) yet may carry
  partial page text: a flagged result is reviewed on `statusOK` and
  `statusError`, never `statusDenied`/`statusCancelled`. Replay's `noteTaint`
  then counts a labeled output whatever its status (denied and cancelled
  outputs are replaced and cannot carry the label).
- The chat's review prompt names a shell result by its `Origin` host and path
  plus the command, cut to the preview width (`reviewTarget`), and offers no
  "always" host grant: a shell line can reach other hosts than the one shown
  (builder's call; owner can veto).
- `task_shell`: the job is marked tainted at start by the same classifier
  (only when the session has a guard); at delivery its output is labeled and
  taints like a researcher report through the existing `Manager.Taint` path,
  and `task_output` on it taints too. No result guard at delivery (there is no
  review point); the action guard scores the calls that follow. The report
  head on resume is read from the task's log file, unredacted, as for
  researchers today.
- Resume: replay already rebuilds taint from the label in logged output; a
  tainted `task_shell` delivery uses the existing `task_delivered.tainted`.

## Left to the builder

- Field name on `core.Result` and how `reviewUntrusted` reads it alongside
  `UntrustedOutput`.
- Where the classifier lives in `tools/` and its table of commands.
- `task_shell` plumbing: the start-time classification travels
  `StartShell` → `job.tainted` → `finish(…, tainted, report)` (today
  `run()` passes `false`); `researcherTainted` is renamed, since it now covers
  shell jobs.
- Docs in the same PR: manual Guard section (shell door, command list, the
  limits above), the built-in skill `cmd/jas/manual/jas/SKILL.md` (its guard
  summary lists what carries the label), `docs/event-log.md`
  (`task_finished.tainted` now covers shell tasks; a labeled shell
  `tool_result` taints on resume), CHANGELOG `Added`, README only if its
  overview names the guard's doors.
