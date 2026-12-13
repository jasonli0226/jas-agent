# Changelog

All notable changes to this project are documented in this file. The format is based on [Keep a Changelog](https://keepachangelog.com).

## [Unreleased]
### Added
- `jas bootstrap` runs a short read-only model study that refines the drafted scenario. Each model-added command must cite the repo line that documents it. New flags `--no-llm`, `--max-tokens` and `--timeout`; `--dry-run` skips the model.
- The study may draft `AGENTS.md` (new, or additions appended under a dated heading), written only after an interactive yes.
- `bootstrap_result` events and `--json` fields (`llm_used`, `fallback_reason`, `session_id`, `tokens`, `removed`, `notes`, `agents_md`); every run keeps its own session log, not listed or resumable (except `--dry-run`, which writes none).
### Changed
- `jas bootstrap` (and `jas bootstrap --json`) now runs a model study when a model is configured. Pass `--no-llm`, or `--dry-run`, to keep the scan-only behavior.
- `jas bootstrap --dry-run` writes no session log (it used to write one).
- `jas run`'s wrap-up request keeps `tool_choice` unset, so it reuses the prompt cache; when the reply calls tools anyway, it is discarded and the wrap-up is sent once more with `tool_choice: none` (`wrap_up` event with `forced: true`).
### Fixed
- `jas run` runs the scenario `check` when the run only changed a file that was already modified or untracked; it used to compare `git status` alone and skip the check.
- A failing `edit_check` also removes directories the rejected write created, and a restore keeps setuid, setgid and sticky bits. A write an `edit_check` applies to is refused when the file's current content cannot be read, instead of skipping the check.

## [1.5.0] — 2026-12-11
Renumbers the 2.0.0 release: Go could not install 2.0.0, because a v2
module needs a `/v2` module path. `go install github.com/jasonli0226/jas-agent/cmd/jas@latest`
installs this release. It includes everything listed under 2.0.0, plus:
### Added
- `jas bootstrap` drafts a scenario from a read-only repo scan.
- Web results are labeled untrusted; the chat reviews fetched pages before the model reads them, with `v` to view a page.
- `v` at the "send results to the agent?" offer shows a background task's results first.
- Prompt cache breakpoints for Claude and Gemini models; the cached share in the status bar, `/cost`, and token totals on `session_ended`.
- Reasoning and cache-write tokens are recorded; cache writes are charged at their own weight.
- Inherited AGENTS.md files merge by section.
- Context relief on big windows and a loop stop for runs that repeat themselves.
- `jas run` wraps up before `--timeout` ends the run.
- Shell output drops ANSI codes, progress lines and repeated lines, and keeps head and tail when truncated.
### Fixed
- `jas run` checks the model before opening a session and retries without a refused `reasoning_effort`; the chat says when one is dropped.
- Windows: shell output, test build, and bootstrap fixtures on CRLF checkouts.
- Scenario follow-ups, session-log bugs, and the memory guard on macOS and Windows.
- `always` is offered at the approval prompt only when a grant can be kept.

## [2.0.0] — 2026-12-03 (renumbered as 1.5.0)
### Changed
- (BREAKING) `jas attach` and the farm are removed; jas is now two doors: interactive chat and `jas run`.
### Added
- Scenarios: `.jas/scenario.yaml` rules are enforced in every session.
- Background tasks in the chat: run shell commands and researchers without blocking; results are delivered to the agent when idle.
- `/profile new` and must-ask confirmation for profile writes.
- Bundled `jas run` skill and a skill installer for other agents.
### Fixed
- `reasoning_effort` now applies to compaction summary requests.
- `/resume` repaints the frame and knows pre-resume background tasks.
- Read numbers lines; grep shows context; read-only calls batch together.
- The `memory` setting inherits from parent profiles; retired config keys are marked; several low-severity review findings.
