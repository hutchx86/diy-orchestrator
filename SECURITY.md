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
forgery, HMAC or pepper handling, CSRF bypass, OIDC token verification,
session-cookie forgery, rate-limit bypass, request smuggling, path traversal,
unsafe defaults, missing security headers, and audit-log gaps.

Out of scope: exposure caused by `-allow-plaintext` or dev mode on a public
interface, damage caused by a valid key posting bad data, multi-tenant
isolation between projects (every admin sees every project in v1), findings
that require control of the orchestrator host or a reporting device, and
denial of service that a valid key can already cause within its rate limit.

## If a report key leaks

1. Revoke the key in `/projects` or `POST .../keys/{keyID}/revoke`.
2. Issue a replacement key and install it in the project's secret store.
3. Check `audit.jsonl` for `report_unauthorized` and unexpected
   `report_accepted` events around the exposure window.
4. If the pepper leaked as well, rotate it. That invalidates every key and
   requires re-enrolling every project.

## Disclosure

Please give us time to ship a fix before publishing details. Credit is given in
the release notes unless you prefer to stay anonymous.
