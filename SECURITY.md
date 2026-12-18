# Security policy

## Supported versions

Only the latest tagged release on `main` receives security fixes.

## Reporting a vulnerability

**Do not open a public issue for a vulnerability.** Instead, use GitHub's
private vulnerability reporting: the "Report a vulnerability" option under this
repository's Security tab. If that is not possible, email the owner via the
email on the GitHub profile.

Please include:

- a description of the issue and its impact,
- steps or a proof of concept,
- the affected version (`jas --version`).

You should get an acknowledgement within a few days. Please do not publicly
disclose the issue before a fix is released.

## Scope

jas is a coding-agent harness: it runs a model with tool access to your
machine. Of particular interest:

- shell-command or file-tool escapes from the documented path confinement,
  deny floor, or redaction rules;
- key leakage into logs, the event log, or model requests;
- prompt-injection vectors that bypass the approval ladder in `jas run`
  non-interactive mode.

Out of scope: what the model itself writes or runs when you approved it —
the `shell` tool is unsandboxed unless you set `sandbox` (`README` → "Shell
safety"). The sandbox is in scope: a command escaping a backend's documented
guarantees (reading the deny floor or hidden project files, writing outside
the writable paths, reaching a socket the backend says it blocks) is a
report. What each backend does not hide or block is listed in the manual
(Shell sandbox) and is not a bug. For isolation beyond that, run jas in a
container.

## Disclosure

Fixes ship in a regular release; credit is given unless you prefer to stay
anonymous.
