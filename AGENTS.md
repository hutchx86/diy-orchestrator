# AGENTS.md

Guidance for coding agents working in this repository. Read `README.md` first
for what the project is; this file covers how to change it.

## Build and verify

    gofmt -l .            # must print nothing
    go vet ./...
    go test ./...
    go build ./...

Run the real commands before claiming a change works, and report the exact
command and result.

A live smoke test that needs no device:

    ./diyorchestrator -mock -listen 127.0.0.1:8095 &
    curl -fsS http://127.0.0.1:8095/healthz

## Layout

- `cmd/diyorchestrator/`: flags, startup, mock target list.
- `internal/info/`: the `diy.info/v1` types and validation. This is the shared
  contract; other projects implement it.
- `internal/config/`: target document, token lookup, pin validation.
- `internal/poll/`: HTTP source, TLS pin, poll loop, in-memory history.
- `internal/mock/`: synthetic devices for UI work. Never used in production.
- `internal/web/`: templates, embedded CSS/JS, JSON snapshot.
- `packaging/`: systemd unit, container files, example target document.
- `docs/images/`: README screenshots.

## Code

- Smallest correct change. Match the surrounding style; leave unrelated lines
  alone.
- Comments explain why, not what. No commented-out code, banner art, or author
  tags.
- Handle errors at boundaries and fail loudly. Never swallow an error or add a
  silent fallback. Validate a target payload before caching it.
- Prefer the standard library. Justify any new dependency.
- Add a regression test for every fix.

## Contract discipline

- `diy.info/v1` is shared with `diy-key`, `diy-port` and `diy-sdwan`. Adding a
  field is compatible within v1. Removing or renaming a field, changing a unit's
  meaning, or changing an endpoint needs a new schema value.
- The UI must render an unknown kind from `metrics`, `states` and `entities`
  alone. Never require a per-kind parser for the page to work.
- The orchestrator is read-only. Do not add a write path without a new,
  reviewed contract.

## Boundaries

- Never commit a real target document, a bearer token, a private key or a
  certificate.
- The UI has no authentication in v1. Keep the default listen address on
  loopback. Do not make a public bind the default.
- Do not push, force-push, or rewrite published history unless the maintainer
  asks.

## Writing

- No em dashes (U+2014) and no en dash ranges. Use a comma, colon, full stop,
  parentheses, or "to".
- Plain, specific prose. No filler, no "not just X, but Y" constructions, no
  closing summary.
- Commit messages: imperative subject under 72 characters; body explains why.
  No emoji.

## AI assistance

AI-assisted changes are allowed. The author is responsible for reviewing and
testing them. Disclose material AI assistance in the PR description; do not add
generated-by trailers unless the maintainer asks.
