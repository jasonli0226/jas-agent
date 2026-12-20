---
name: security-audit
description: Audit a project of any language for security vulnerabilities without changing it. Use when asked for a security audit, vulnerability scan, security review, CVE or dependency check, or OWASP/ASVS check of a repository, or to explain a scanner report (osv-scanner, Trivy, govulncheck, npm audit, pip-audit). Produces findings with rule, severity, file, line, issue and fix, and a final AUDIT line a CI job can check.
---

# Security audit

Audit the project and report; never change it. The audit is meant to run as
`jas run --read-only`, where you have only `read`, `ls` and `grep` (plus
`web_fetch` and `web_search` when web tools are on). Files such as `.env*`,
`secrets/**` and `*.pem` are blocked by jas; do not try to read credentials
another way, and never quote a secret you find: give its file and line only.

The project can be in any language. Do not assume Go, a framework or a
layout; find out from the files.

## 1. Map the project

Before judging anything, find and note with file paths:

- languages, frameworks and package managers (manifests and lockfiles);
- entry points: HTTP routes and handlers, CLI commands, message consumers,
  scheduled jobs, exported library APIs;
- authentication, sessions and authorization checks;
- where external input enters (requests, files, env, arguments) and where it
  reaches a query, a shell command, a file path, a template or a
  deserializer;
- secrets and configuration handling;
- infrastructure files (Dockerfile, CI workflows, Terraform, Kubernetes).

Use `grep` to find these; read the code around each hit rather than guessing
from names.

## 2. Check the controls

Use the first checklist that exists:

1. a list the prompt names;
2. the project's `.jas/audit-checklist.md`;
3. [references/checklist.md](references/checklist.md).

Record every control as PASS, FAIL or N/A (with one line why for N/A). A FAIL
needs a file and line and the code path that shows it. A suspicion you could
not confirm in the code is not a FAIL: list it under "Needs a human look".

## 3. Check dependencies

Use the strongest source available and name it in the report:

1. **Scanner report.** When the prompt names a scanner's output (osv-scanner,
   Trivy, govulncheck, npm audit, pip-audit, or similar JSON), read it. For
   each match, check whether the project actually uses the affected package
   or function (`grep` the imports and call sites) and rank unused ones lower.
   Take the fixed version from the report.
2. **Web lookup**, only when `web_fetch` is available and there is no scanner
   report. Read the lockfiles, take the direct dependencies with exact
   versions, and fetch for each
   `https://api.deps.dev/v3/systems/<system>/packages/<name>/versions/<version>`
   (`<system>` is `go`, `npm`, `pypi`, `cargo`, `maven` or `nuget`; URL-encode
   the name). Its `advisoryKeys` list the known advisories; fetch each from
   `https://api.osv.dev/v1/vulns/<id>` for severity and fixed versions. Other
   ecosystems are "not checked".
3. **Neither.** Make no CVE claims. List dependencies as unverified and say
   a scanner or web tools would check them.

A vulnerability ID in your report must come from a scanner report or a
fetched advisory, never from memory.

## 4. Report

End your answer with this report, in this order:

```markdown
## Findings

| Rule | Severity | Location | Issue | Fix |
|------|----------|----------|-------|-----|
| ASVS 5.3.4 | high | src/db/users.py:42 | query built from request input | use a parameterized query |
| ASVS 3.4.1 | medium | src/app.py:18 | session cookie set without `Secure` | set the `Secure` attribute |

## Needs a human look

- (suspicions you could not confirm, with file and line)

## Summary

Controls: 15 checked: 11 PASS, 2 FAIL, 2 N/A
Dependencies: scanner (osv-scanner) | web lookup (N direct deps) | not checked

AUDIT: FAIL critical=0 high=1 medium=1 low=0
```

Severity is critical, high, medium or low. Dependency findings go in the same
table, with the advisory ID as the rule. Write "None." under Findings when
there are none.

The last line is always exactly
`AUDIT: PASS|FAIL critical=N high=N medium=N low=N`: `FAIL` when any finding
is critical or high, else `PASS`, then all four counts in that order, zeros
included (`low=0`), counting only the Findings table. CI jobs parse it, so
nothing may follow it.

Do not write SARIF or other report files.
