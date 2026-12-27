# Research: browser CLIs and drivers for jas

**Date:** 2026-12-28. **For:** the design doc of #458. **Written against:** jas `f62fc19`.

**Scope:** the owner checks their own frontend on localhost from the interactive chat, as an optional feature, and leans
towards a skill that drives a browser CLI through the shell tool. So the CLIs come first (§2, §3); native drivers follow (§4-§6),
and the rest is short (§7). Facts for the design, not the design. Short names for sources:

- **AB** = `vercel-labs/agent-browser` v0.45.1 (`https://github.com/vercel-labs/agent-browser/blob/v0.45.1/<path>`)
- **PWC** = npm `@playwright/cli` 0.1.27 (`https://github.com/microsoft/playwright-cli/blob/v0.1.27/<path>`); **PWCORE** = its
  dependency `playwright-core` 1.67.0-alpha-2026-12-17, `lib/coreBundle.js` unless a path is given
- **CDPX** = `chromedp/chromedp` v0.25.0; **CDPROTO** = `chromedp/cdproto` v0.162.7 (`file:line` in the module)
- **CR** = Chromium 159.0.8154.112, `https://chromium.googlesource.com/chromium/src/+/refs/tags/159.0.8154.112/<path>`; **PDL** =
  `third_party/blink/public/devtools_protocol/domains/*.pdl` in CR
- **PW** = `microsoft/playwright` v1.66.1; **MCP** = `microsoft/playwright-mcp` v0.0.88 README; **PPTR** = `puppeteer/puppeteer` v26.3.0
- Runs: Ubuntu 26.04, kernel 7.0, `kernel.apparmor_restrict_unprivileged_userns=1`, Google Chrome 159.0.8154.112, Node 24.22.1,
  Go 1.27.5, headless, local test servers. jas's own `sandbox` package and `tools.RunShellIn` did the wrapping.

Legend: ✅ verified by running · 📖 read in source or docs · ❓ not confirmed. Nothing was run on macOS or Windows.

## 1. Findings that change the design

1. ✅ **Under jas's bwrap, neither CLI's daemon survives to the next shell command.** `setsid` does not leave a PID namespace.
   Without a sandbox (jas's default) and under Landlock, both survive. (§3)
2. ✅ **agent-browser hides that loss:** the next command starts a new browser on `about:blank` and `get url` exits 0. Playwright CLI
   fails with exit 1 and "Browser 'default' is not open". (§3)
3. ✅ **Two ways work under bwrap:** put the whole flow in one shell command, or keep the daemon in a jas background task
   and put its socket in the session's `TMPDIR`. (§3)
4. ✅ **Chrome's own sandbox does not start inside jas's bwrap (on this Ubuntu) or Landlock,** so the CLIs fail there until told to
   use `--no-sandbox` (Playwright CLI under Landlock was run only with it). With jas's sandbox off, both ran the installed Chrome with its sandbox on. (§3, §6)
5. ✅ **With jas's sandbox off, a CLI's browser outlives the shell command, and nothing in jas stops it:** the process-group kill
   misses it. It ends on `close` or after one idle hour. (§3)
6. **Both CLIs use an installed Chrome with no browser download** ✅. agent-browser is one native binary (26 MB) that needs no Node at run
   time; Playwright CLI needs Node 20 or newer 📖. (§2)
7. ✅ **Chrome's flags alone cover "does it render, what does it log",** not clicking. `--dump-dom` missed content that
   arrived after 700 ms unless `--virtual-time-budget` was set. (§2)
8. **Both CLIs ship an Apache-2.0 SKILL.md** 📖. Neither knows about jas's sandbox, so points 1 to 4 need text of jas's own. (§2)
9. ✅ **agent-browser opens `file://` URLs by default; Playwright CLI blocks them.** agent-browser has the stronger domain allowlist. (§2)
10. ✅ **agent-browser controls Chrome over a loopback TCP port,** Playwright CLI and chromedp over a pipe. (§2, §5)

**Against the issue's text:** chromedp v0.24.x is now v0.25.0, and it no longer opens a debugging port by default (§5). go-rod's last
*release* is Jul 2024, but its repo has commits up to Aug 2026. A driver-level domain allowlist is not enough on its own (§7).
The Playwright MCP caveat is accurate: its origin lists do "*not* serve as a security boundary and *do not* affect redirects" (MCP README:410,413).

## 2. The CLIs compared

| | agent-browser (Vercel) | Playwright CLI (Microsoft) | Chrome's own flags |
|---|---|---|---|
| Version, date 📖 | 0.45.1, 2026-12-15 | 0.1.27, 2026-12-17; depends on a Playwright *alpha* build | 159.0.8154.112 |
| Licence 📖 | Apache-2.0 | Apache-2.0 | Chrome's terms |
| Install 📖 | `npm i -g agent-browser`, Homebrew, or a release binary; `agent-browser install` only if there is no browser | `npm i -g @playwright/cli@latest`; `playwright-cli install-browser` only if there is no browser | none |
| Size ✅ | 26 MB (linux-x64 26.0 MB, darwin-arm64 22.4, win32-x64 25.4) | 19 MB of `node_modules`, plus Node | none |
| Node at run time | **No**: Rust binary; npm only links it (AB scripts/postinstall.js) 📖 | **Yes**, >= 20 (PWC package.json) 📖 | no |
| Default browser | its own download, then installed Chrome, Chromium, Brave (AB cli/src/native/cdp/chrome.rs:1578-1628) 📖; used `/opt/google/chrome` here ✅ | channel `chrome`, i.e. installed Chrome (PWCORE:76816-76821) 📖 ✅ | itself |
| Other browser 📖 | `--executable-path`, `--cdp`, `--auto-connect` | `open --browser=`, `attach --cdp=`, `attach --extension=` | – |
| Control channel | TCP port on 127.0.0.1 (chrome.rs:620), plus a second loopback port held by the daemon ✅ | `--remote-debugging-pipe`; no TCP listener ✅ | none |
| Profile | new temp folder ✅; `--profile` keeps one 📖 | new temp folder ✅; `--persistent`, `--profile=` keep one 📖 | the **real profile** unless `--user-data-dir` is given |
| `--no-sandbox` | only if `CI` is set, root, or a container is detected (chrome.rs:2329-2366) 📖; else sandbox on ✅ | sandbox on for installed Chrome; **off for downloaded builds on Linux** (PWCORE:76822-76829); `PLAYWRIGHT_MCP_SANDBOX` overrides 📖 ✅ | sandbox on |
| `localhost` | works ✅ | works ✅ | works ✅ |
| `file://` | **opens** (`/etc/hostname` was read) ✅ | refused: `Access to "file:" protocol is blocked` ✅ | opens |
| Own SKILL.md 📖 | yes, a 3.3 KB stub (below) | yes, 17.7 KB plus 10 reference files | no |

**Browser downloads, if one is needed.** ✅ Chrome for Testing 159.0.8154.112 zips, by HTTP `content-length`: linux64 209 MB, mac-arm64 202 MB,
win64 218 MB; headless shell linux64 132 MB (`https://storage.googleapis.com/chrome-for-testing-public/159.0.8154.112/…`).
📖 agent-browser installs Chrome for Testing (AB cli/src/install.rs:8) into `~/.agent-browser/browsers`. Playwright's alpha pins Chrome for Testing
160.0.8195.19 and its headless shell (`playwright-core/browsers.json`); its exact download size was not measured ❓.

**Daemons.** Both start one on the first command, one per session name, and it owns the browser.

| | agent-browser | Playwright CLI |
|---|---|---|
| Detaches with 📖 | `setsid()` (AB cli/src/connection.rs:1296-1310) | `detached: true` + `unref()` (PWCORE `lib/tools/cli-client/session.js`) |
| Socket 📖 | `AGENT_BROWSER_SOCKET_DIR`, else `$XDG_RUNTIME_DIR/agent-browser`, `~/.agent-browser`, temp folder (connection.rs:105-150) | `$XDG_RUNTIME_DIR/playwright/cli/`, else `<tmp>/pw-<hash>/cli/`; `PWTEST_SOCKETS_DIR` overrides but is a test variable (PWCORE:9495-9522) |
| Other state 📖 | beside the socket | session files in `$XDG_CACHE_HOME` or `~/.cache`, `ms-playwright/daemon/` (`registry.js:120-128`) |
| Stops 📖 | `close`; one hour idle (`--idle-timeout`); the default spares headed and attached browsers (running.rs:20-24) | `close`, `close-all`, `kill-all`; one hour idle when headless (`open --idle-timeout=`) |
| Session name | `--session`; the unnamed one is shared by every agent on the machine 📖 (AB skill-data/core/SKILL.md) | `-s=`; the socket name includes a hash of the workspace folder (PWCORE:78345) 📖 |

**Output** ✅, on a page that logs an error, throws late and fetches a missing URL:

| | agent-browser | Playwright CLI |
|---|---|---|
| Snapshot | `- button "Save" [ref=e2]` (`snapshot -i`: interactive elements and headings) | `- button "Save" [ref=e3]` in a YAML tree; `open` and `click` write it to a file and print the path |
| Act on a ref | `click @e2` | `click e3`; also prints the Playwright code it ran |
| `console.error` | `console`: `[error] boom from page` | `console`: `[ERROR] boom from page @ http://localhost:…/:1` |
| Uncaught error | **not in `console`**; `errors` shows it with a stack | in `console`, with a stack |
| Failed request | `network requests`: `GET …/api/missing (Fetch) 404` | `requests`: `[GET] …/api/missing => [404] Not Found`; also in `console` |
| Problems shown unasked | no | yes: `open` and `click` print `Console: 3 errors, 0 warnings` |

- ✅ agent-browser needs a snapshot before a ref works: a fresh `click @e2` gave `Unknown ref: e2`. Its skill's sample output
  (`@e1 [heading] "Log in"`) differs from what 0.45.1 prints.
- ✅ Playwright CLI writes snapshots and console logs to `.playwright-cli/` in the working folder, so in the project root, with a `.gitignore` inside.
- 📖 Playwright CLI starts npm once a day to look for updates unless `NO_UPDATE_NOTIFIER` or `CI` is set (PWC playwright-cli.js:61).

**Safety options**

- agent-browser: ✅ `--allowed-domains localhost` opened `localhost` and refused `127.0.0.1` ("not in the allowed domains list"). 📖 It also covers
  WebSocket, EventSource, beacons and workers, and turns off WebRTC; its docs call it browser-level containment, to be combined
  with host egress controls (AB skill-data/core/references/trust-boundaries.md). 📖 Also `--content-boundaries`, action policies and `confirm`.
- Playwright CLI: 📖 `network.allowedOrigins`/`blockedOrigins` in the config file, with ports (`http://localhost:*`) (PWC README:772-784). The MCP docs
  for the same setting say it is not a security boundary. 📖 `run-code` runs Playwright code, and the check that keeps
  file arguments inside the workspace is skipped in the CLI's `skillMode` (PWCORE:68811-68813).
- 📖 Both can attach to the owner's running browser with its logins (`--auto-connect`; `attach --extension=chrome`). A skill has to rule that out.

**Skills**

- agent-browser: `skills/agent-browser/SKILL.md`, 3,306 bytes, a stub that tells the agent to run `agent-browser skills get core`; that prints
  `skill-data/core/SKILL.md` (20,439 bytes) for the installed version. `references/commands.md` is 76,612 bytes. Install: `npx skills add vercel-labs/agent-browser`.
- Playwright CLI: `skills/playwright-cli/SKILL.md`, 17,726 bytes. Install: `playwright-cli install --skills=agents` writes to `.agents/skills`.
- Both are Apache-2.0: copying needs the licence text and a note of changes. Both name `Bash(...)` in `allowed-tools`, a Claude Code tool name.

**Chrome's own flags** ✅, always with `--headless --user-data-dir=<temp>`:

- `--dump-dom URL` prints the DOM after scripts ran, in about 0.2 s. A page that fetched its text after 700 ms came out **empty**.
  `--virtual-time-budget=5000` fixed that and took 0.9 s; `--timeout=2000` did not.
- `--screenshot=<file> --window-size=800,600` wrote an 800x600 PNG.
- `--enable-logging=stderr` adds lines such as `INFO:CONSOLE:1] "boom from page", source: http://localhost:…/ (1)`. An error thrown after 50 ms showed
  only with the time budget. The failed request did not show.
- There are no clicks, no refs and no state between runs. ❓ How the time budget treats WebSockets, such as a dev server's hot reload, was not tested.

## 3. Can a CLI daemon survive between two commands?

**Why not under bwrap.** 📖 jas starts each command with `--unshare-pid --die-with-parent` (sandbox/bwrap.go:95). When the command ends, the
namespace's init ends and the kernel kills everything left in it; a new session or process group changes nothing. Two more
walls: `/run/user/<uid>` is an empty private tmpfs per command (bwrap.go:66), which is where both sockets go by default, and home is read-only.

**Results** ✅: open in one command, read the URL in the next, through jas's `tools.RunShellIn`; same outcome for both CLIs unless noted.

| jas sandbox | Next command finds the browser? | Notes |
|---|---|---|
| none (jas's default) | **yes** | jas kills the shell's process group (tools/shell_unix.go:33-37), but the daemon has left it |
| Landlock | **yes** | needs `--no-sandbox` and the socket in `TMPDIR` |
| bwrap | **no** | also with the socket in `TMPDIR`: the socket file is still there, nobody listens |
| bwrap, one command: open, snapshot, console, close | **works inside it** | 0.4 s (agent-browser), 1.1 s (Playwright CLI) |
| bwrap, daemon held by a jas background task | **yes** | a task ran `open …; sleep 50`; later commands read and clicked |
| bwrap clients, daemon started outside the sandbox | agent-browser **yes**, Playwright CLI **no** | Playwright's session files were in another cache folder |

- The background-task row works because tasks and shell commands use the same sandbox policy (tasks/manager.go:318) and so, in this
  test, one `TMPDIR` and cache folder. The browser lives until the task ends or times out. ❓ Not tried in a real chat session.
- ✅ `export XDG_RUNTIME_DIR=$TMPDIR` in every command was enough for both CLIs, with no test variable. Each command is a new shell, so it must be repeated.
- **The Chrome sandbox conflict comes on top** ✅. Under bwrap and Landlock agent-browser failed until `AGENT_BROWSER_ARGS=--no-sandbox` was set (its own
  error suggests that flag), and Playwright CLI under bwrap until `PLAYWRIGHT_MCP_SANDBOX=false`. For the owner's own localhost pages that is a smaller risk
  than for the open web, but such pages also load third-party scripts.
- ✅ With `--no-sandbox`, Chrome still crashed at start if its config folder could not be created (`chrome_crashpad_handler: --database is required`). It
  started when `~/.config/google-chrome` existed but was not writable. Setting `XDG_CONFIG_HOME` to a folder in `TMPDIR` should avoid it ❓.
- ✅ localhost works from inside bwrap, because the network namespace is shared. A dev server in a background task is reachable for the same reason.
- **macOS** 📖: jas's Seatbelt profile has no PID namespace, so a daemon should survive if its socket is under the project root or `TMPDIR`
  (sandbox/seatbelt.go). ❓ Not run, nor whether Chrome starts there. **Windows** 📖: jas runs each command in a
  job object and terminates the job afterwards (tools/shell_windows.go:77-78). A detached daemon normally stays in the job, so it probably dies ❓ not run.

## 4. Native option: chromedp and the alternatives

- 📖 chromedp v0.25.0 (2026-12-25, MIT, no cgo). ✅ It adds **1.93 MB** stripped on linux/amd64 (darwin/arm64 1.90, windows/arm64 1.85), about 14% of
  jas's 14.05 MB. cdproto alone with three domains adds 0.88 MB.
- 📖 The API was rewritten in Oct-Dec 2026 (typed `Run`/`Do`, `cdp.Call`; `ActionFunc` is gone, CDPX action.go:60,79), with 16 releases from v0.21.1 to v0.25.0
  in 8 weeks, and one person wrote 93 of the last 100 commits. Pin it and keep it behind one package.
- 📖 Others: go-rod v0.116.2 (2024-07-12), 218 open issues; mafredri/cdp v0.35.0 (2024-09-01); playwright-go v0.6401.0 (2026-11-05), which drives Playwright's
  Node driver. cdproto plus chromedp's exported pipe transport (CDPX browser.go:144) is a lighter route, at the cost of writing the process handling.

## 5. Native option: lifecycle

- ✅ chromedp talks over `--remote-debugging-pipe`, with no TCP listener; the pipe also works through jas's bwrap and Landlock wrappers.
- ✅ On Linux, cancelling the context, a crash and a SIGKILL of the parent left 0 processes, with and without a sandbox. The graceful
  `chromedp.Cancel` was run without one only. 📖 `ModifyCmdFunc` replaces the default that sets `Pdeathsig` (allocate_linux.go:23-33): set it again.
- 📖 The browser lives as long as the context of the *first* `Run`/`Do`, so that one must not carry a tool timeout (chromedp.go:172-192).
- ✅ The profile stays on disk after a parent SIGKILL. 📖 chromedp deletes only a folder it made itself (allocate.go:235-245,351-363), and the sandbox makes jas choose the folder.
- ✅ **`--user-data-dir` is not full isolation:** a crash report still went to the real `~/.config/google-chrome/Crash Reports`. Set `HOME`, `XDG_CONFIG_HOME`,
  `CHROME_CONFIG_HOME` and `TMPDIR` too. ✅ Keep `TMPDIR` short: Chrome dies with `Socket path too long` at about 107 bytes.
- 📖 As root, chromedp adds `--no-sandbox` silently (allocate.go:246-251). Chrome gets jas's API keys through the environment unless `NoInheritEnv` is set (allocate.go:751-770).
- 📖 Browser lookup (allocate.go:653-697): first match, no version check; no Edge on Linux or macOS.

## 6. Confinement

| How Chrome was started ✅ | Chrome's sandbox on | `--no-sandbox` |
|---|---|---|
| Directly | works: "You are adequately sandboxed" | – |
| jas bwrap | **does not start** | starts |
| jas Landlock rules, unchanged | **does not start** | starts |
| jas Landlock plus write access to `/proc` | **works** | – |

- **bwrap:** ✅ the kernel log shows `apparmor="DENIED" … profile="unpriv_bwrap" comm="chrome" capname="sys_admin"`: Ubuntu's profile strips capabilities from what
  bwrap starts. ❓ It may work on distributions without that rule. **Landlock:** Chrome must write `/proc/self/uid_map`, and jas grants
  `/proc` read-only (sandbox/landlock_rules.go). ❓ What a write grant there exposes was not reviewed.
- ✅ The two sandboxes protect different things: Chrome's confines the page's code; its browser and network processes stay outside it with full
  file and network access, and those are what bwrap or Landlock limits.
- 📖 Chromium says `--no-sandbox` "should never be used when browsing the open web" (CR docs/security/apparmor-userns-restrictions.md); Puppeteer calls it "**strongly
  discouraged**" (PPTR docs/troubleshooting.md:282).
- ❓ macOS: whether Chrome's own Seatbelt profile can start inside jas's was not tested. Windows: jas has no sandbox, so Chrome's is the only one.

## 7. The other questions, in short

**Network policy.** ✅ Of the single mechanisms tried on a page with about 20 ways out, only an in-process proxy with `--proxy-bypass-list=<-loopback>` and
`--webrtc-ip-handling-policy=disable_non_proxied_udp` let nothing through. `Fetch.enable` on the browser target covers redirects, popups and all workers,
but not WebSocket, WebRTC or WebTransport. ✅ The often quoted `--force-webrtc-ip-handling-policy` did nothing in Chrome 159. 📖 Without `<-loopback>` Chrome sends loopback and
`169.254/16` around the proxy (CR net/docs/proxy.md). jas's address check could be reused (tools/web_fetch_guard.go:22-29,74-84), but it blocks localhost, which is
the target here. Limits: HTTPS shows only `CONNECT host:port`, and an allowed host can still relay data.

**Snapshot and refs.** ✅ `Accessibility.getFullAXTree` (📖 experimental, PDL Accessibility:231-240) covers shadow DOM, but each same-site iframe needs its own call and a
cross-site iframe its own session, and node ids repeat across sessions. 📖 Playwright walks the DOM instead (PW packages/injected/src/ariaSnapshot.ts). ✅ The CDP tree still has most
visually hidden text (`opacity:0`, off-screen, white on white, covered) and `aria-label`, and drops `aria-hidden` text that the user can see. So a snapshot does not filter out
hidden instructions; treat it as untrusted. The CLIs were not tested for this ❓.

**Knowing that a page has loaded.** ✅ No single event works: `load` came at 7 ms with an empty body for an app that filled in at 720 ms, and `networkIdle` never came for a page that
polls. 📖 Playwright marks `networkidle` "DISCOURAGED" (PW docs/src/api/params.md:7), and agent-browser's skill warns against it for apps. Waiting for an expected text or element
with a hard limit is the reliable form; agent-browser has `wait --text` 📖.

**Screenshots.** 📖 `Page.captureScreenshot` returns PNG, JPEG or WebP with `quality` and `clip` (CDPROTO page/page.go:52-65); ✅ it works headless. Chrome's flag ✅ and both CLIs 📖 write a
file. A screenshot shows only what is rendered, so it lacks the hidden text above. Whether the model can see it depends on jas passing images on, which was not looked at ❓.

**Downloads, dialogs, local URLs, permissions** (raw CDP through chromedp). ✅ Downloads go to `~/Downloads` even headless, unless `Browser.setDownloadBehavior` is `deny`. ✅ Dialogs hang the page until
answered. 📖 agent-browser accepts `alert` and `beforeunload` by itself and has `dialog` commands; Playwright CLI has `dialog-accept` and `dialog-dismiss`. ✅ The tool can open `file://` and
`chrome://`, so it needs a scheme check; a web page cannot. ✅ Location and notifications are denied in headless.

## 8. Not confirmed

- Everything on macOS and Windows, for the CLIs and for Chrome under jas's Seatbelt profile.
- The background-task route in a real chat session, with approvals and the task time limit.
- Chrome's sandbox inside bwrap on a distribution without Ubuntu's AppArmor rule; Chromium as a snap; Edge.
- How the CLIs handle hidden text, downloads and cross-site iframes, and whether agent-browser's allowlist stops every route in §7. Only a refused navigation was run.
- `--virtual-time-budget` with a dev server's hot-reload socket.
- Real token cost of the two skills and of snapshots on a large page; only file sizes were measured.
