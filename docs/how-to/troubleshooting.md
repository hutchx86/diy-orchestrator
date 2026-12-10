# Troubleshooting

**A project shows 401.** The key is missing, wrong, expired or revoked. Check
the deployment page for key status and expiry, then rotate or issue a new key.

**A project shows 403 on an admin call.** The CSRF token is missing or stale.
Fetch `/csrf` again and send its value in `X-CSRF-Token` with the same cookie.

**The daemon refuses to start.** A non-loopback listener needs
`DIY_ORCH_PUBLIC_URL`. An `http://` public URL on a public address or hostname
needs `DIY_ORCH_ALLOW_PLAINTEXT=1`; on loopback, private or CGNAT it does not.
`DIY_ORCH_PROTOCOL=https` needs both TLS paths, and `DIY_ORCH_PROTOCOL=proxy`
needs `DIY_ORCH_TRUSTED_PROXIES`.

**Plaintext requests get 403.** With `DIY_ORCH_PROTOCOL=http` and no
`DIY_ORCH_ALLOW_PLAINTEXT`, the daemon answers only loopback, private,
link-local and CGNAT clients. The check uses the TCP peer, not
`X-Forwarded-For`. With `DIY_ORCH_PROTOCOL=proxy`, the guard is off and the
trusted proxy must enforce who can reach it.

**Sign-in returns 429.** Failed passwords from one address lock that address out
for 15 minutes. A reverse proxy must overwrite `X-Forwarded-For` and be listed
in `DIY_ORCH_TRUSTED_PROXIES`; otherwise every client shares the proxy address.

**Setup asks for a code.** It is printed in the orchestrator log at startup and
again after `DIY_ORCH_RESET_LOCAL_PASSWORD=1`.

**Issued endpoints show the wrong host.** Set `DIY_ORCH_PUBLIC_URL` to the
external base URL.

**Every key stopped working after a restart.** The pepper changed. Keep `pepper`
stable, or set `DIY_ORCHESTRATOR_PEPPER` to a stable value. The service refuses
to start when `projects.json` exists without a pepper.

**Smoke test gets 401.** `/api/v1/fleet` needs an admin session. Use `/healthz`
for liveness, or sign in before calling the fleet API.
