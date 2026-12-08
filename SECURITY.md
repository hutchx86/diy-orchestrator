# Security policy

## Supported versions

Security fixes land on the latest release and on `main`. Older releases are not
patched unless the README says otherwise.

## Reporting a vulnerability

Do not open a public issue. Use GitHub's private reporting:

1. Open the repository's **Security** tab.
2. Choose **Report a vulnerability**.
3. Include the affected version or commit, reproduction steps, and impact.

If private reporting is unavailable, contact the maintainer through their
GitHub profile and ask for a private channel.

## What to expect

This is a best-effort project, not a commercial product. Expect an
acknowledgement within a few days and a fix or mitigation once the report is
confirmed. There is no bug bounty and no guaranteed response time.

## Scope

In scope: authentication or authorisation bypass, report-key leakage or
forgery, control-key leakage or command injection, capability-check bypass,
CSRF bypass, OIDC token verification, session-cookie forgery, rate-limit
bypass, request smuggling, path traversal, unsafe defaults, missing security
headers, and audit-log gaps.

Out of scope: exposure caused by `DIY_ORCH_ALLOW_PLAINTEXT=1` on a public
interface, damage caused by a valid key posting bad data or running an
advertised control action, multi-tenant isolation between projects (every admin
sees every project in v1), findings that require control of the orchestrator
host or a reporting device, and denial of service that a valid key can already
cause within its rate limit.

## Control commands

The control channel executes typed actions from a fixed catalog. It does not
accept shell strings. Report keys cannot fetch or complete commands; a separate
`control:execute` key is required. Destructive actions require an explicit
confirmation. The agent must re-check local preconditions before acting.

Command parameters and results are held in memory only. They are never written
to `projects.json`, the report files or the audit log. Secret parameters are
redacted in every admin response. A restart drops pending commands and history.

If a control key leaks, see below. If a malicious admin queues a command, the
audit log records the action, project, command ID and requester, but not the
parameters.

## Key renewal

Report and control keys renew their expiry automatically while they are in use.
When a key is within the renewal window (30 days by default), an authenticated
request extends it to now + the key TTL (90 days by default). The key value does
not change, and the agent does nothing. A key that is unused for the full TTL
expires.

This keeps active projects enrolled without re-enrollment. It also means an
active leaked key does not age out; revoke it. `key_renewed` events are written
to the audit log with the old and new expiry dates.

## If a report key leaks

1. Revoke the key in `/projects` or `POST .../keys/{keyID}/revoke`.
2. Issue a replacement key and install it in the project's secret store.
3. Check `audit.jsonl` for `report_unauthorized` and unexpected
   `report_unauthorized`, `command_unauthorized` and `report_rate_limited` events around the exposure window.
4. If the pepper leaked as well, rotate it. That invalidates every key and
   requires re-enrolling every project.

## If a control key leaks

1. Revoke the control key in `/projects` or `POST .../keys/{keyID}/revoke`.
2. The key can only fetch commands for its own project. Review
   `audit.jsonl` for `command_delivered` and `command_result` events in the
   exposure window.
3. Issue a replacement control key and install it in the project's secret
   store.
4. If the attacker could have fetched a command, assume it executed. Check the
   device and the command result in the project page before the orchestrator is
   restarted, because the queue is in memory.
5. If the pepper leaked as well, rotate it and re-enroll every project.

## Disclosure

Please give us time to ship a fix before publishing details. Credit is given in
the release notes unless you prefer to stay anonymous.
