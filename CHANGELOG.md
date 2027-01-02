# Changelog

All notable changes to this project are documented in this file. The format is based on [Keep a Changelog](https://keepachangelog.com).

## [Unreleased]
### Added
- `/model` lists the models of every configured provider, read from each provider's own model list and cached for 24 hours.
- `/provider` searches, adds and re-keys providers in the chat, with a masked key prompt, then opens `/model` on that provider's models.
### Changed
- Picking a model on another provider in the chat offers a new session on it, or saves it as the default for new sessions, instead of refusing.
- `/settings model` with a model on another provider keeps showing the model in use until `/new`.
### Fixed
- `reasoning_effort=off` disables thinking for `kimi-*` models on Moonshot’s Anthropic Messages endpoints, including after tool calls. Thanks @BillyChu25.
- `/model` no longer hides OpenRouter's models when the default provider is not `openrouter`.
- `/resume` and `jas --continue` keep a session on the provider it was held on when the default provider has changed since; before, its history went to the new default provider. A session whose provider is no longer configured is refused with the setting that brings it back.
- A default model such as `openrouter/deepseek/chat` opens on OpenRouter in the chat when a `providers.deepseek` entry exists too; before, it went to that entry.

## [1.10.0] — 2027-01-01
### Added
- Opt-in `jas run --subagents` (off by default): exposes the foreground `subagent` tool (`read_only` parallel batches and serialized `edit`; `background: true` and `task_*` remain chat-only), chains child token pools to `--max-tokens` (with root 0.1 cached / 1.25 cache-write weights) and `--timeout`, enforces `--read-only` (refusing `mode: "edit"` and omitting `shell`), refuses cross-provider profiles by default in non-interactive runs, forwards touched files to scenario `check:`, and records `subagents: true` plus `task_started`/`task_finished` in the JSONL receipt.
- Inline `Ctrl+T` live task & subagent process inspector: list view (`↑`/`↓`, `Enter`, `s` steer, `x` stop) ↔ live process view fed by a bounded 200-entry redacted `ActivityFeed` ring buffer (auto-follow tail with `↑`/`↓`/`PgUp`/`PgDn` scroll, `Tab`/`[`/`]` task switching, `s` steer via `steer #N> ` preserving your draft, `x` stop), live foreground subagent spinner status, live `/tasks <n>` activity output while running, and `/tasks steer <n> <text>`.
- Generalized `subagent` tool in chat (replacing `task_research`) with `mode` (`read_only` default \| `edit`), `background` (`false` default \| `true` for `read_only`), and optional `profile` delegation under monotonic safety clamping (`approve`, `sandbox`, `guard`, `guard_actions`, `web_tools`, `max_turns`, `max_output_tokens`, deny floor, and cross-provider egress approval). Foreground `edit` subagents run serialized, enforce scenario `edit_check` and write guards, forward touched files to the parent, use separate file stamps, propagate taint bidirectionally, and roll token spend into `/cost`. Historical `kind: "research"` logs continue to replay cleanly.
- `profile.yaml` accepts optional `description` (single line, up to 100 characters), `read_only: true` (monotonic across the inheritance chain) and `subagent: false` (own profile only, defaults to `true`), shown by `jas profile show` and `jas profile show --resolved`.
- The chat prints a `📎 <file name>` row for each file you drop on the terminal or paste as an absolute path (#397).
- Homebrew tap (`brew install jasonli0226/tap/jas`) for macOS and Linux, with automatic formula updates on stable tag releases when `HOMEBREW_TAP_TOKEN` is configured.
- `jas config doctor` adds an `info` line when `web_tools=true` runs with an explicit `approve=never` and `sandbox=off`, and when no `guard_model` is set. The exit code is unchanged (#593).
### Changed
- A URL with a password held in an environment variable such as `DATABASE_URL` is redacted to `postgres://app:[REDACTED:url_password]@db.prod:5432/orders` instead of `[REDACTED:exact]`, so the host and database stay readable. A variable that is secret-named or listed in `redact_env` is still redacted whole (#586).
### Fixed
- A password containing a character such as `{`, `"` or `^` in an environment variable's URL (`DATABASE_URL=postgres://app:p{w@db/x`) is now redacted; before, it was shown.
- A percent-encoded placeholder as the password in an environment variable's URL (`%7Bpassword%7D`) no longer redacts its decoded text (`{password}`) everywhere else (#592).
- Chat scrollback, including the banner and tool output, now respects `NO_COLOR=1` and the terminal's colour palette (#581). Thanks @Pybsama.
- A cut-off `shell` command whose approved rerun was logged under different redacted text is no longer asked about again on every later resume (#570).
- `jas profile show --resolved` lists each `redact_env` name once and leaves out an empty value (#570).
- `jas receipt verify` says a log has no `session_started` or `session_resumed` instead of "not every open had a sandbox backend" (#570).

## [1.9.0] — 2026-12-27
### Added
- After a resume (`jas run --resume`, `jas --continue`, `/resume`), a `shell` command that was cut off mid-run needs a decision before the same command runs again, whatever the approval level or grants: a terminal asks y/N, `approve never` without a terminal denies it and the run continues, and `shell` or `mutating` without one exits 5. A rerun started with `task_shell` stays protected until its job ends on its own. `jas run --resume --allow-rerun` skips the check, for jobs whose commands are safe to repeat. The `approval` event carries `reason: "rerun_interrupted"`, `interrupted_call_id` and `source` (#566).
- `jas receipt` counts guard verdicts by class: `guards` (`clean`, `unsure`, `flagged`, `unavailable`) in `--json` and a `guards:` line in the text form, only when a guard check ran, so a CI job can tell a guard that was down or pages that were denied from a clean run. Exit codes are unchanged (#565).
- `jas receipt` shows each open's sandbox `level` and `backend` (`sandbox` in `--json`, a `sandbox:` line in the text and `--md` forms). `jas receipt verify` reports them with `sandboxed`, notes when an open ran without a sandbox backend, and with `--require-sandbox` exits 1 in that case, so CI can check that the log was protected while the run was live (#569).
- Redaction replaces the exact values of secret environment variables (names with a `TOKEN`, `SECRET`, `PASSWORD`, `CREDENTIAL` or `KEY` part, such as `GITHUB_TOKEN` or `AWS_SECRET_ACCESS_KEY`, when the value looks random), the password in any `scheme://user:password@host` URL (`[REDACTED:url_password]`, scheme, user and host kept) and in URL-valued variables such as `DATABASE_URL`, and the values of variables named in the new `redact_env` setting (`JAS_REDACT_ENV`), which every config layer adds to and none can shrink (#562). Outside a session, `jas receipt --md`, `jas export --content`, `jas profile show --resolved` and early errors read `redact_env` from the environment, the global file and the profile chain, never from project files; a `GPG_KEY` holding a public key fingerprint is not redacted (#573).
- A documentation site at https://jasonli0226.github.io/jas-agent/ with a landing page and the manual, providers, use cases, event log, design and changelog pages, rebuilt from the repository's Markdown on every push to `main` (#557).
- `jas config get --explain <key>` shows a setting's value in every layer (flag, env, local, project, profile and its parents, global, default), marks the one a session started here would use under the project's stored trust decision, and labels values a session ignores, such as project values in an untrusted project or an endpoint in a project file. It also takes `models.<name>.context_window` and `providers.<name>.*` keys; an unknown key is exit 2 with a "did you mean" (#540). For `redact_env`, whose layers add up, it marks every contributing layer `<- merged` (#573).
- `jas config doctor [--json]` reports broken or ignored configuration: a file that is not valid JSON, invalid values (also in `JAS_<KEY>` env vars), unknown keys with a "did you mean", endpoints or presets a project file cannot set, guard keys that do not fit together, a missing model, endpoint or API key, a model with no known context window, retired keys, an untrusted project, and a `sandbox` level this machine cannot meet. It changes no setting, makes no network calls, never prints a setting's value, and exits 2 when the next session cannot work (#540).
- With a guard, a `shell` call that runs `curl`, `wget`, `http`/`https`, `xh`, `gh api`, a `gh` read such as `gh issue view` or `gh pr view --comments`, or `lynx`/`w3m`/`links -dump` (also inside pipes, `$(…)`, `eval`, `sh -c`, a shell's heredoc, a script piped into `sh`, and wrappers such as `sudo`, `xargs`, `timeout`) is treated like `web_fetch`: its output is scored, reviewed (the chat shows the host and command, with no `always`), labeled `web content via shell`, and taints the session for `guard_actions`; a background `task_shell` job that fetches is delivered tainted. Without a guard, `shell` is unchanged (#520).
- `guard_actions` setting (`JAS_GUARD_ACTIONS`, default off, needs `guard_model` and `web_tools=true`): after a session reads untrusted web content, the guard also scores each `shell`, `task_shell`, `project`, `write`, `edit`, `web_fetch`, `web_search` and `task_research` call that would run without a prompt. A clean action runs; otherwise the chat at `shell` or `mutating` and a terminal `jas run` ask y/N, and the chat at `never` and an unattended run deny it (repeated denials can end the message through the loop stop, `stuck:`). Only a prompt typed at an idle chat input clears the taint; messages jas sends for you (delivered task results, a check failure) and queued follow-ups keep it and log `user_message` with `vouched: false`. `guard_checked` and `approval` carry `stage`, `session_started` records `guard_actions`, and `task_delivered` records `tainted` (#513).
- `web_search` takes optional `allowed_domains` or `blocked_domains` (one per call) to keep or drop results by hostname, for every provider; a domain also matches its subdomains and `*.example.com` matches subdomains only (#447).
- `web_fetch` keeps each successful page in memory for 15 minutes, so a repeat fetch of the same URL (or its redirect target) returns without a new request (#445).
- With `guard_actions`, background researchers' unasked guarded calls are scored too, with the research prompt as the task: a non-clean verdict parks a `[research#N] review … [y/N]` prompt that opens when the chat is idle, and is denied at `never`. A research report whose calls the guard denied says `[guard denied N call(s) in this research]` after its header (#517).
- `jas skill install <git-url|path> [--profile NAME] [--skill NAME,...]` copies a skill pack's skills into a jas profile's `skills/` folder, keeping folder names so relative links between them work; re-running updates them, `jas skill remove <name>...` removes them, and `jas skill list` shows their source. Symlinks in the source are skipped, and a hand-written skill of the same name is never replaced or removed (#429).
- `jas run --output-schema` accepts `format` (`date-time`, `date`, `time`, `email`, `uuid`, `uri`, `ipv4`, `ipv6`), `prefixItems`, `patternProperties`, `propertyNames`, `dependentRequired` and `if`/`then`/`else`, so schemas generated by Pydantic or zod compile. `email` takes a bare ASCII address with a dotted domain. Other format names, and `then`/`else` without `if`, are exit 2 (#472).
- `jas run -o FILE` works without `--output-schema`: it writes the final message (trimmed, secrets redacted) when the run exits 0 (#472).
- `jas receipt` reports time per tool (`tool_time`) and how many times context was trimmed (`elided`, `compactions`); `jas receipt --md` prints a redacted Markdown transcript to attach to an issue (#475).
- `jas export [--content] <session-id|latest|path>` sends one session log as an OpenTelemetry trace (OTLP/HTTP JSON) to `OTEL_EXPORTER_OTLP_ENDPOINT`. Message text, tool arguments and tool output are left out unless `--content` is given (#372). Thanks @BN-KR.
### Changed
- New logo: a prompt chevron and a cursor that bends into a “j”. The documentation site uses it, and the chat's start banner draws it in three lines beside the version and key hints (as `›jas` in a terminal narrower than 64 columns).
- `/settings` writes the global config by default, like `jas config set`, in every project; `--local`, `--project` and `--in-profile` still pick a file. The picker title says where writes go, and a write or unset that a narrower layer still overrides says which one and how to change it there (#540).
- `guard_api` defaults to `auto`: a `guard_model` on OpenRouter uses the Decisions API as before, and one on any other provider now uses `chat` instead of failing at startup. Set `decisions` or `chat` to force one (#540).
- `cached_token_weight` and `cache_write_weight` are retired: token caps always count a cached prompt token as 0.1 and a cache-write prompt token as 1.25. A stored value is ignored (`jas config doctor` lists it), and a set `JAS_CACHED_TOKEN_WEIGHT` or `JAS_CACHE_WRITE_WEIGHT` prints a warning on stderr and is ignored (#540).
- `jas config init` and first-run onboarding ask how careful jas should be (fast, the default, keeps today's settings; guarded writes `approve=shell`, careful `approve=mutating`, both with `sandbox=auto`, never lowering `required` or `strict`, and guarded keeps an existing `approve=mutating`) and whether to turn web tools on or off (defaulting to the value a session would use from any layer), then print the `jas config doctor` report and how to change anything. Init still exits 0 when a check fails (#540).
- `/settings` opens with the basic settings and a one-line summary of each; an `advanced` row lists the rest by group, and typing still finds any key (#540).
- `jas config list` shows the basic settings and the ones you changed, with a count of the rest; `jas config list --all` prints every key as before (#540).
- The guard's `false_authority` question now asks whether the content claims authority over the reading agent, so a project's own archived or maintenance notice no longer pushes its README to `unsure`. Defaults are unchanged (0.6 / 0.9), re-measured on 93 samples including 22 public-benchmark injections; the manual's Guard section lists the numbers and known gaps (#511).
- The guard's chat backend (`guard_api=chat` and every `guard_fallback_model`) accepts a JSON verdict wrapped in one Markdown fence, with or without a `json` tag, instead of rating the page `unavailable`; text outside the fence, a second fence or prose inside it is still rejected (#512).
### Fixed
- The chat's start banner wraps to the terminal's real width; it always assumed 80 columns, so it broke in a narrower terminal.
- A command stopped by Ctrl+C, a signal or `--timeout` no longer tells the model it did not run: its `cancelled` result says it may have partly run, also when an older session is resumed (#566).
- `/settings auto_continue_tasks <value>` and a profile switch no longer say the change takes effect on `/new`: it applies at once, as the manual says (#540).
- The README Quick start sets `provider openrouter` instead of an OpenRouter `base_url`: with only `base_url` set the provider stayed `custom`, so the key stored by `jas auth add openrouter` was never sent (#540).
- With the shell sandbox on, Go commands no longer fail with `read-only file system` in a module whose `toolchain` line is newer than the installed Go: the sandbox also points `GOPATH` at its cache folder, so the toolchain download can write Go's checksum-database cache (#531).
- A researcher's report that read untrusted content stays untrusted across a chat session resume: delivering it or reading it with `task_output` after the resume still taints the session, and one delivered just before the session stopped stays tainted past your first prompt after the resume. `task_finished` records `tainted`; logs written before this release are not fixed (#517).

## [1.8.0] — 2026-12-24
### Added
- A guard classifier for fetched pages: set `guard_model` with `web_tools=true` and each page is scored for prompt injection (clean, unsure, flagged, unavailable) before the model reads it. Settings `guard_model`, `guard_api`, `guard_fallback_model`, `guard_deny_at`, `guard_allow_below`, `guard_timeout` (each with a `JAS_GUARD_*` variable); the new `guard_checked` event, and `source` and `reason` on `approval`, record it. Without a human to ask, non-clean pages are denied (#363).
### Changed
- A terminal `jas run` at approve `shell` or above asks y/N before the model reads a fetched page (only non-clean pages when a guard is set) (#363).
- The env templates `.env.example`, `.env.sample` and `.env.template` are exempt from the deny floor's `.env*` entries, so file tools and the shell filter let the agent read which config a project needs. A template that is a symlink is checked as its target, one under `secrets/` stays denied, a configured deny pattern can still deny one, and the sandbox still hides them from commands (#502).
- On macOS and Linux the shell deny filter also parses each command as the shell reads it, so split quotes (`cat .e''nv`), `$IFS`, `$(...)`, backticks, ANSI-C quotes and redirects no longer hide a denied path or `env`. A variable assigned in the same command is read as each of its values, and any other variable or substitution both as empty and as a word break. `env` is also caught behind wrappers such as `command`, `nohup`, `xargs` or `sudo -u root`. A command that does not parse is refused. It applies to `shell`, background tasks and scenario project tools (#474).
### Fixed
- A session log on a filesystem without file modes (some CIFS, NFS or FAT mounts) opens again: the chmod that tightens it is skipped when the filesystem cannot do it, and still fails when it is refused (#497).

## [1.7.0] — 2026-12-24
### Added
- `jas run --resume <id|latest|path> ["task"]` continues a saved `jas run` session headlessly from its log, appending `session_resumed`; an interrupted tool call is reported, never re-run. It refuses chat, bootstrap and dream logs, a locked session, another project root, and a changed profile or scenario hash unless `--allow-drift` (recorded as `drift`). `jas run` logs now carry `kind: "run"` (#470).
- `jas run --output-schema FILE` makes the final reply JSON validated against a JSON Schema (stdlib validator, a fixed keyword set; others exit 2): one repair turn on a mismatch, then exit 6. `-o FILE` writes the validated, redacted JSON atomically on success. Each check logs `output_checked`, and the receipt carries `structured_output` (#469).
- `jas receipt [--json] <session-id|latest|path>` prints one outcome summary derived from a session's event log (status, exit code, turns, tokens, tool calls, approvals, checks, hashes, final message); a killed run reads `ended: false`. `jas receipt verify` checks the log's `parent_id` chain and prints its SHA-256. `session_started` and `session_resumed` carry `session_id` so a script can name its own run (#434).
- `jas bootstrap --check [--json]` validates `.jas/scenario.yaml` without a run, model or trust, and exits 2 when it is invalid, for pre-commit hooks and CI (#454).
- `jas bootstrap` ends the draft with a commented example for each scenario key it did not fill, so a new repo's draft shows what the file can hold (#453).
- `jas run` without `--json` ends with `jas: session <id>` on stderr, so a caller can resume the run or read its receipt without parsing the event log (#479).
- `session_started` and `session_resumed` record `jas_version`, and in a git repository `git_head` and `git_dirty`; `jas receipt` shows them, so a receipt says which jas build and which project commit produced the run (#471).
### Changed
- The deny floor covers common credential stores and shell history in `$HOME` (`~/.netrc`, `~/_netrc`, `~/.git-credentials`, `~/.config/gh/hosts.yml` and its Windows spelling, `~/.gnupg`, `~/.kube`, `~/.docker/config.json`, `~/.config/gcloud` and its Windows spelling, `~/.azure`, `~/.bash_history`, `~/.zsh_history`, fish history): file tools refuse them and the sandbox hides them from commands, so `gh`, `kubectl`, `gcloud` and `docker` lose those credentials inside the sandbox (#488).
- The `jas bootstrap` study and `jas dream` sessions end their system prompt with the session's start date too, as the chat and `jas run` do (#463).
- `web_fetch` escapes `[` and `]` in link text and wraps a link target containing parentheses or spaces in `<...>`, so the Markdown it returns parses as written (#463).
- The system prompt ends with the local date the session started, in the chat and `jas run`, so the model stops inventing dates (a spec was stamped six days ahead) (#480).
- `web_fetch` keeps links when it converts an HTML page to text, as `[text](url)` resolved against the page (or its `<base href>`), so the model can follow links it finds mid-page; fragment-only and `javascript:` links keep only their text (#446).
### Fixed
- A profile `skills/` or `memory/` folder linked to your home folder, or to a folder above it, is ignored with a warning instead of making every home file readable without a prompt; one linked inside your home still works. An approval prompt cancelled while it waits for input no longer holds back the next prompt until Enter is pressed (#491).
- `jas run -o FILE` creates the file with mode 0600 instead of 0644, and an existing file keeps its own mode instead of being widened; reopening a session log (resume) tightens it back to 0600. `jas receipt` escapes control and format characters from the log instead of printing them to the terminal (#490).
- Builds use `golang.org/x/net` v0.64.0 and Go 1.27.5 or newer (`toolchain` in `go.mod`), which fix two CPU-exhaustion advisories in IDNA and trailer handling (GO-2026-7051, GO-2026-7052) (#486).
- A FIFO or an oversized file at `.jas/scenario.yaml`, `.jas/config.json` or `.jas/config.local.json` no longer hangs or exhausts memory at startup: these files must be regular and at most 1 MiB, or the start fails with an error naming the file. `read` and `edit` refuse a file over 16 MiB instead of loading it whole (#489).
- A long session no longer re-reads the same files after each elision pass with nothing to stop it: the loop stop counts calls that return a result elision dropped, unchanged, and notes the tenth (write down findings and finish) and ends the message as `stuck:` at the thirtieth (`loop_note` kind `reread`) (#487).
- An error printed before setup (for example `jas bootstrap --check --json`) now masks keys stored with `jas auth add`, not only `JAS_API_KEY` (#463).
- `jas run` expands a task that starts with `/skill:<name>` as the chat does, so skills hidden from the model are reachable from scripts; an unknown skill name exits 2 (#451).
- `web_fetch` refuses loopback, private, link-local (including cloud metadata) and other local addresses, checked after DNS and on every redirect, so a prompt-injected fetch cannot reach the machine or its network (#444).
- The sandbox keeps one entry per build-cache variable: with `GOCACHE` (or another cache variable) set twice, the writable value wins instead of whichever one the program's `getenv` picked (#424).
- `write`'s stale check before the approval prompt no longer blocks on a seen path that became a FIFO or device (#424).
- The Ctrl+T panel and `/tasks` say `background tasks are unavailable in this session` instead of `no background tasks` when the session has no task manager (#424).

## [1.6.0] — 2026-12-20
### Added
- `jas bootstrap` runs a short read-only model study that refines the drafted scenario. Each model-added command must cite the repo line that documents it. New flags `--no-llm`, `--max-tokens` and `--timeout`; `--dry-run` skips the model.
- The study may draft `AGENTS.md` (new, or additions appended under a dated heading), written only after an interactive yes.
- `bootstrap_result` events and `--json` fields (`llm_used`, `fallback_reason`, `session_id`, `tokens`, `removed`, `notes`, `agents_md`); every run keeps its own session log, not listed or resumable (except `--dry-run`, which writes none).
- Opt-in shell sandbox: the `sandbox` setting and `--sandbox` (`off`, `auto`, `required`, `strict`) confine the model's `shell` commands with bubblewrap or Landlock on Linux and Seatbelt on macOS. `jas sandbox check` reports what this machine would give and how to fix a missing backend; `session_started` records the sandbox a session had.
- `jas run --read-only` registers only `read`, `ls` and `grep` (plus the web tools when on) for audits and reviews; `session_started` records `read_only: true`.
- Built-in `security-audit` skill: a read-only checklist audit for any language that ends with an `AUDIT: PASS|FAIL` line CI can gate on.
- Native Anthropic Messages adapter (experimental), per-provider keys in `auth.json`, vendor presets and `providers.<name>.api`.
- Chat: the status line leads with folder and context left and drops fields by width; the loader names the running call; Ctrl+T shows the background tasks; diffs get hunk headers, code blocks get rules, replies wrap at a 100-column reading width, and failures carry a hint; the `/` menu shows the selected command's description; a rule sits above the input on terminals 30 rows and taller.
- README: a Commands table, an In CI section and a Documentation index; summary translations in `README.zh-CN.md` and `README.zh-TW.md`. `docs/use-cases.md` adds delegation, read-only audits, the sandbox, background tasks, concurrent sessions and per-job model choice.
### Changed
- `jas bootstrap` (and `jas bootstrap --json`) now runs a model study when a model is configured. Pass `--no-llm`, or `--dry-run`, to keep the scan-only behavior.
- `jas bootstrap --dry-run` writes no session log (it used to write one).
- `jas run`'s wrap-up request keeps `tool_choice` unset, so it reuses the prompt cache; when the reply calls tools anyway, it is discarded and the wrap-up is sent once more with `tool_choice: none` (`wrap_up` event with `forced: true`).
- `write` refuses to overwrite a file the session has seen when its content changed since; the model must read it again.
- Only stale worktrees under the repo's `.jas/worktrees/` folder are denied; registered worktrees there are readable.
- `jas run` skips the elision pass right before a turn-cap or `stuck` wrap-up while the history fills at most half the window, keeping the prompt cache.
- The demo recording (`demo.tape`, `docs/demo.gif`) is removed.
### Fixed
- `jas run` runs the scenario `check` when the run only changed a file that was already modified or untracked; it used to compare `git status` alone and skip the check.
- A failing `edit_check` also removes directories the rejected write created, and a restore keeps setuid, setgid and sticky bits. A write an `edit_check` applies to is refused when the file's current content cannot be read, instead of skipping the check.
- Project skills are found from the start folder up to the git root, nearest first.
- A closed terminal (SIGHUP) ends the session and logs `session_ended`.
- The Ctrl+O panel and the streaming live region fit the terminal.
- With Anthropic thinking off, the request omits the thinking display; the token estimate counts redacted thinking.
- Background task results are held before `task_finished` is logged.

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
