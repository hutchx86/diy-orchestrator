# diy-orchestrator: a read-only info plane for the diy-* device daemons

<div align="center">

<a href="LICENSE"><img src="https://img.shields.io/github/license/hutchx86/diy-orchestrator" alt="License"></a>
<a href="../../actions/workflows/ci.yml"><img src="https://github.com/hutchx86/diy-orchestrator/actions/workflows/ci.yml/badge.svg" alt="CI"></a>

**One Fleet view over the diy-key, diy-port and diy-sdwan daemons, using one
read-only JSON contract instead of one console per project.**

<img src="docs/images/fleet-dark.png" width="720" alt="Fleet view in dark mode">

</div>

> [!WARNING]
> This is an early info plane. It reads device state only and cannot change a
> device. The web UI has no authentication in v1 and binds to `127.0.0.1` by
> default. Do not expose it to a network you do not control, and keep tokens in
> the environment, never in the target file.

> [!NOTE]
> Not affiliated with Ubiquiti Inc. No vendor firmware or binaries are
> distributed here. Built with AI assistance under human review. See
> [Legal](#legal).

## Quick start

```
go build ./...
./diyorchestrator -mock -listen 127.0.0.1:8095
```

Open `http://127.0.0.1:8095/`. `-mock` serves three synthetic devices and makes
no network calls. See [Install / Usage](#install--usage) for a real target list.

## At a glance

|  |  |
| --- | --- |
| **What** | Polls several `diy-*` device daemons and renders their health, metrics and entities in one Fleet view |
| **Hardware** | Any Linux host for the orchestrator; the polled daemons run on their own boards |
| **Interface** | Read-only HTTP JSON, `diy.info/v1`, plus a small JSON snapshot endpoint |
| **Language** | Go |
| **Status** | First slice: poller, cache, Fleet UI, light/dark toggle. No sister daemon serves the API yet |
| **License** | AGPL-3.0-or-later |

## How it works

The orchestrator reads a target document, polls every target at
`/api/v1/info`, validates the payload against `diy.info/v1`, and keeps the last
good sample per target. A failed poll marks the card stale and keeps the old
data, so one broken device does not blank the page. Numeric metrics are kept in
a small in-memory ring for sparklines.

The UI is server-rendered HTML with embedded CSS and JavaScript. The only
client state is the light/dark preference in `localStorage`.

<img src="docs/images/fleet-light.png" width="720" alt="Fleet view in light mode">

| Component | Language | Role |
| --- | --- | --- |
| `diyorchestrator` | Go | Poller, cache, HTTP server, Fleet view |
| `internal/info` | Go | The `diy.info/v1` types and validation |
| `internal/poll` | Go | HTTP source, TLS pinning, poll loop, history |
| `internal/web` | Go | Templates, static assets, JSON snapshot |
| Target daemons | any | Serve `/api/v1/info` behind a bearer token |

## Features

- **Uniform schema**: one `diy.info/v1` envelope for every kind, with
  `metrics`, `states` and `entities`. The UI renders an unknown kind from the
  same fields.
- **Fleet view**: one card per target with health, the first three metrics, a
  sparkline from poll history, entity count and last-poll age.
- **Stale-safe cache**: a failed poll keeps the last good payload and shows the
  error instead of dropping the card.
- **Light and dark**: a persisted per-user toggle, dark by default.
- **Pinned TLS**: optional SHA-256 leaf-certificate pin per target, for the
  self-signed certificates the device daemons use.
- **Bearer tokens**: one token per target, read from an environment variable.
- **JSON snapshot**: `GET /api/v1/fleet` returns the cached fleet for scripts.
- **No build step**: server-rendered templates with embedded assets.

## Requirements

- Go 1.24 or newer to build.
- For a real deployment, each target daemon must implement `diy.info/v1`. None
  of the integrated daemons does yet; see
  [Roadmap / known limitations](#roadmap--known-limitations).
- One bearer token per target, exported in the environment of the orchestrator.
- Optional: a TLS certificate pin for each target.

## Repository layout

```
cmd/diyorchestrator/   entry point, flags, mock target list
internal/info/         diy.info/v1 types and validation
internal/config/       target document, token lookup, pin validation
internal/poll/         HTTP source, TLS pin, poller, history
internal/mock/         synthetic devices for UI work
internal/web/          templates, static assets, JSON snapshot
packaging/             systemd unit, container, example target document
docs/images/           README screenshots
.github/workflows/     CI (gofmt, vet, test, build)
```

## Install / Usage

Build and run against real targets:

```
go build -o diyorchestrator ./cmd/diyorchestrator
install -m 0755 diyorchestrator /usr/local/bin/diyorchestrator
install -d -m 0750 /etc/diy-orchestrator
install -m 0640 packaging/targets.example.json /etc/diy-orchestrator/targets.json
```

Set the token for each target and start the daemon:

```
export DIY_KEY_DEMO_01_TOKEN='...'
diyorchestrator -config /etc/diy-orchestrator/targets.json -listen 127.0.0.1:8095
```

The systemd unit and container files are under `packaging/`. The unit reads
`/etc/diy-orchestrator/env` for tokens, so they do not appear in the unit file.

## Configuration

`targets.json`:

```json
{
  "schema": "diy.orchestrator.targets/v1",
  "poll_interval_seconds": 15,
  "targets": [
    {
      "name": "demo-key",
      "kind": "diy-key",
      "url": "https://192.0.2.41:8080",
      "token_env": "DIY_KEY_DEMO_01_TOKEN",
      "ca_sha256": "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
    }
  ]
}
```

- `name` is the host or target identifier and must be unique. It is shown as
  the card sub-line.
- `kind` is `diy-key`, `diy-port` or `diy-sdwan`. Other values are allowed and
  render with a neutral badge.
- `url` is the base URL. The poller appends `/api/v1/info`.
- `token_env` names the environment variable holding the bearer token. If it is
  empty the request is unauthenticated and the daemon logs a warning.
- `ca_sha256` is optional. When set, the leaf certificate must match the pin;
  the chain is not otherwise verified.

## Verification

```
gofmt -l .            # must print nothing
go vet ./...
go test ./...
go build ./...
```

A live smoke test without any device:

```
./diyorchestrator -mock -listen 127.0.0.1:8095 &
curl -fsS http://127.0.0.1:8095/healthz
curl -fsS http://127.0.0.1:8095/api/v1/fleet | head
```

## Roadmap / known limitations

- `diy-key`, `diy-port` and `diy-sdwan` do not serve `/api/v1/info` yet. The
  per-project change is written up in the project's `implementation.md`, not in
  this repository.
- History is in memory only and is lost on restart. It holds 40 samples per
  target.
- The web UI has no authentication in v1. It binds to loopback by default. Put
  an authenticating proxy in front before listening on a network.
- No write path. Actuation is a later contract.
- The JSON snapshot is a local convenience, not a stable public API.

<details>
<summary>Troubleshooting</summary>

**Cards say "No data" or "error".** The poll failed. Check the daemon log for
the target name, the HTTP status and the token variable. A target that has never
answered has no last-good payload to keep.

**401 from a target.** The bearer token is missing or wrong. Confirm
`token_env` names an exported variable in the orchestrator's environment, not
just your shell.

**Certificate pin mismatch.** The target's leaf certificate changed. Read the
new SHA-256 fingerprint from the daemon's certificate and update `ca_sha256`.
Do not remove the pin unless you are switching to a publicly trusted
certificate.

**Address already in use.** Another instance is bound to the listen address.
Use `-listen 127.0.0.1:8096` for a second run.

</details>

<details>
<summary>Legal</summary>

This project is not affiliated with, endorsed by, or sponsored by Ubiquiti Inc.
UniFi, UniFi Protect and related names are trademarks of their respective
owners. No vendor firmware, binaries or proprietary code are distributed in
this repository. The software talks to hardware and software that the operator
owns or administers.

</details>

<details>
<summary>Disclaimer</summary>

This software is provided as-is, without warranty of any kind, express or
implied. The authors are not liable for any damage, data loss, network outage or
other harm arising from its use. Review the code and test on a spare host before
running it against production hardware.

</details>

## Security

See [SECURITY.md](SECURITY.md) for supported versions, private reporting and
scope.

## License

AGPL-3.0-or-later. See [LICENSE](LICENSE).
