# Changelog

All notable changes to this project are documented in this file. The format is based on [Keep a Changelog](https://keepachangelog.com).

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
