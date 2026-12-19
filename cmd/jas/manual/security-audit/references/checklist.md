# Default audit checklist

A short, language-neutral subset of OWASP ASVS 4.0 Level 1. A project
replaces it with `.jas/audit-checklist.md` (same shape: an ID, a control,
what to look for).

| ID | Control | Look for |
|----|---------|----------|
| ASVS 2.1.1 | Passwords are at least 12 characters where users set them | sign-up and password-change validation |
| ASVS 2.4.1 | Passwords are stored with a slow, salted hash | bcrypt, scrypt, argon2 or PBKDF2; no MD5, SHA-1 or plain SHA-256 for passwords |
| ASVS 3.4.1 | Session cookies are `Secure`, `HttpOnly` and `SameSite` | cookie options in the framework config or handler |
| ASVS 3.3.1 | Logout and expiry invalidate the session on the server | logout handler, token revocation, session store |
| ASVS 4.1.1 | Access control is enforced on the server, on every protected route | middleware or checks per handler; routes that skip them |
| ASVS 4.2.1 | Object access checks ownership (no IDOR) | handlers that load records by an ID from the request |
| ASVS 5.1.3 | Input is validated against an allow list or schema at the boundary | request parsing, schema validators |
| ASVS 5.2.4 | No `eval` or dynamic code execution on input | `eval`, `exec`, `Function(`, template compilation from input |
| ASVS 5.3.3 | Output is encoded for its context (HTML, attributes, JS) | templates with escaping off, raw HTML rendering |
| ASVS 5.3.4 | Queries are parameterized | SQL or NoSQL built by string concatenation or formatting |
| ASVS 5.3.8 | No OS command injection | shell calls built from input; `shell=True`, `sh -c`, backticks |
| ASVS 12.3.1 | File paths from input cannot escape their folder | path joins with user input, missing clean/containment checks |
| ASVS 5.5.3 | Untrusted data is not deserialized into objects | pickle, Java serialization, YAML full load, `unserialize` |
| ASVS 2.10.4 | No secrets in source or committed config | API keys, passwords, private keys in code or tracked files |
| ASVS 14.2.1 | Dependencies have no known vulnerabilities | section 3 of the skill |
| ASVS 14.3.2 | Debug modes and verbose errors are off in production config | debug flags, stack traces in responses |
| ASVS 9.1.1 | TLS is used for external connections, with verification on | `http://` endpoints, `InsecureSkipVerify`, `verify=False` |
