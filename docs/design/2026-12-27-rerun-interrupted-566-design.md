# Approval to rerun a cut-off command (#566)

Approved by the owner on 2026-12-27.

## Why

jas never reruns a call that was cut off, but nothing stops the model from
issuing the same command again after a resume. For a migration, a deploy or a
payment script that was stopped part-way, that can apply a side effect twice,
and at `approve never` or under a grant nobody is asked.

Measured with a 4 s script stopped after 2 s and then resumed: only after
SIGKILL does the log end at `tool_started`, which the resume answers with
`interrupted`. SIGINT, SIGTERM and `--timeout` log `tool_started`, then a
`cancelled` result, although the script had already written its first side
effect. The rerun ran every time.

## Goals

- After a resume, a `shell` or `task_shell` call that repeats a cut-off
  `shell` command does not run without an explicit decision.
- The protection survives any number of resumes, and compaction, until the
  command is started again.
- The log shows who allowed or refused the rerun, and of which call.
- The model is no longer told that a started, then cancelled command did not
  run.

Non-goals: `write` and `edit` (atomic, and repeatable), `project` (a scenario
marks a risky command `approve: always`), researchers' own shells, and
background jobs killed when the chat closes (every dev server would prompt).
It guards against accidents and is not a security boundary: a changed command
is a different command.

## Approaches

1. **Derive the cut-off commands from the log on replay, and mark a matching
   call must-ask** (picked). It needs no new state on disk, and reuses the
   path that grants already cannot cover.
2. Store a hash of each command in the log. Rejected: a hash of a command
   holding a short secret can be brute-forced, and old logs would have none.
3. Only strengthen the prompt text. Rejected: that is what failed.

## Decisions

- **Cut off** means `tool_started` followed by an `interrupted` result, a
  `cancelled` result, or none. `not_run`, and `cancelled` with no
  `tool_started`, never ran.
- `Replay` collects these over the whole log in `ReplayState.CutOff`;
  `Interrupted` is empty from the second resume on, because the first one
  logs the results. A later `tool_started` of the same command removes its
  entry: the command did start again, so either its outcome is known or it is
  tracked as cut off anew. That also holds for logs from before this check.
- A `task_shell` rerun removes the entry only when its job ends on its own: if
  the chat closes or jas dies first, the next resume still protects the
  command. Within the running session the normal rules apply once the job has
  started. A background job that was not such a rerun is never tracked.
- A command stopped by its own `timeout_seconds` is not cut off: it ends as
  `error`, and the model was told about the timeout.
- **Match** on the command text alone, redacted on both sides. The log holds
  the redacted command, so nothing new is stored. Redacting it again can
  change it, so the logged text itself matches too. Commands that differ only
  in a secret match (an extra question); a change of redaction rules between
  runs can miss one. The working directory is always the project root, which
  a resume checks; `timeout_seconds` is ignored.
- **Who decides**

  | Situation | Result |
  |---|---|
  | terminal or chat, any level | y/N prompt, no `always` |
  | no terminal, `never` | denied, the run continues |
  | no terminal, `shell` or `mutating` | exit 5, as for any gated call |
  | `--allow-rerun` | the normal approval level applies |

- **One approval covers one run.** It records no grant. Once the rerun has
  started its outcome is known, so the normal rules apply again; if it is cut
  off too, the next resume protects it again.
- `--allow-rerun` (only with `--resume`) is for jobs whose commands are safe
  to repeat: without it a run that timed out in `go test ./...` cannot repeat
  that command unattended.
- The prompt and the denial say the command may have partly run and may still
  be running: after SIGKILL the child process outlives jas. Both denials, the
  automatic one and a person's, ask the model to inspect the state.
- **Log**: the `approval` event for such a call adds
  `reason: "rerun_interrupted"`, `interrupted_call_id`, and `source`: `human`,
  `policy` (the automatic denial) or `flag` (`--allow-rerun`). `unavailable`
  (exit 5) has no `source`: nobody decided. `call_id` stays the new call, as
  in every approval.
- **`guard_actions`**: a person who approves the rerun has seen the call, so
  the guard does not score it, as for any prompted call. Under
  `--allow-rerun` an unasked rerun is scored first. A guard denial is logged
  as the guard's own (`stage: "action"`), without the rerun fields, and the
  command stays protected.
- **Cancelled text**: a command-running call (`shell`, `task_shell`,
  `project`) cancelled after it started keeps status `cancelled`, so log
  readers do not break, but its output says it may have partly run. The system
  prompt says so too. For older logs replay gives the model the new text and
  leaves the file alone.

## Docs

`docs/manual.md` and its embedded copy (flag, resuming, approvals, events),
`docs/event-log.md`, both bundled skills (`jas`, `jas-run`) and
`CHANGELOG.md`.
