# diy-orchestrator: report keys and a fleet view for the diy-* daemons

<div align="center">

<a href="LICENSE"><img src="https://img.shields.io/github/license/hutchx86/diy-orchestrator" alt="License"></a>
<a href="../../actions/workflows/ci.yml"><img src="https://github.com/hutchx86/diy-orchestrator/actions/workflows/ci.yml/badge.svg" alt="CI"></a>

**A small Go service that issues a report key per project and renders the
latest monitoring report pushed by each `diy-*` device.**


</div>

> [!WARNING]
> This service issues credentials and tells root agents what to install. Run it
> behind TLS or a trusted reverse proxy, use `-allow-plaintext` only on a
> trusted lab network, and store issued keys in the project's secret store,
> never in a repository or a world-readable file.

> [!NOTE]
> Not affiliated with Ubiquiti Inc. No vendor firmware or binaries are
> distributed here. Built with AI assistance under human review. See
> [Legal](#legal).

## Quick start

```
go build ./...
./diyorchestrator -mock -listen 127.0.0.1:8095
```

Open `http://127.0.0.1:8095/`. `-mock` seeds three synthetic deployments in a
temporary state directory; the first visit still asks you to create the local
administrator, and the setup code is printed in the log. For a real one, open
`/deployments`, choose **New deployment**, pick the diy-suite project,
then **Quick install**, **Manual install** or **Import existing**. Quick hands
you one command that installs diy-port and redeems a single-use enrollment
token; the other two show the report endpoint and keys once. The full contract
is in [docs/api.md](docs/api.md).

## At a glance

|  |  |
| --- | --- |
| **What** | Issues per-project report keys and receives monitoring reports pushed by `diy-*` daemons |
| **Hardware** | Any Linux host; the reporting devices run on their own boards |
| **Interface** | HTTPS JSON. `POST /api/v1/report` for projects, a small admin API for humans, OIDC via Authentik |
| **Language** | Go |
| **Status** | Push monitoring plus a typed control channel. diy-port, diy-key and diy-sdwan report and accept commands; host-managed install covers diy-port, diy-key and diy-sdwan |
| **License** | AGPL-3.0-or-later |

## How it works

The orchestrator does not poll devices. Agents push monitoring reports and, for
control, poll the orchestrator for queued commands. An admin creates a project
and the orchestrator returns two things: the report endpoint and a 256-bit
report key. The key is shown once. The project posts a `diy.info/v1` report to
`/api/v1/report` with that key. The orchestrator authenticates the key, binds
the payload to the project, validates it, stores the latest report, and renders
it in the Fleet view.

A stale or missing report marks the card, but the last good report is kept. A
revoked key stops working on the next request. Every key event and accepted
report is written to an audit log without the key itself.


| Component | Language | Role |
| --- | --- | --- |
| `diyorchestrator` | Go | Ingest, key lifecycle, admin API, Fleet UI |
| `internal/apikey` | Go | 256-bit key generation, HMAC digest, constant-time verify |
| `internal/store` | Go | Project registry, report samples, key rotation, audit, atomic persistence |
| `internal/web` | Go | Ingest, admin API, pages, CSRF, rate limits, security headers |
| `internal/oidcauth` | Go | OIDC relying party for Authentik |
| Reporting daemons | any | Post `diy.info/v1` over HTTPS with their report key |

## Features

- **Per-project report keys**: 256 bits from `crypto/rand`, shown once, stored
  only as an HMAC-SHA256 digest under a server pepper.
- **Key lifecycle**: 90-day default expiry, five active keys per project,
  immediate revocation, and one-write rotation.
- **Push reports**: `POST /api/v1/report` with a bearer key and a strict
  `diy.info/v1` payload.
- **Kind binding**: a project created as `diy-key` cannot accept a
  `diy-port` report.
- **OIDC via Authentik**: human sign-in through a signed session cookie, with
  users and groups provisioned from the provider. Off by default so local
  testing needs no IdP.
- **CSRF protection**: a double-submit token on every state-changing admin
  request.
- **Abuse limits**: 256 KiB body cap, per-key token bucket, generic 401s.
- **Audit log**: append-only JSON lines for project and key events, accepted
  reports, rejected auth and rate limits.
- **Stale-safe view**: the last good report survives a failed or stopped
  project; the card shows the age instead of disappearing.
- **Light and dark**: a persisted per-user toggle, dark by default.
- **Auto-renewing keys**: a key within 30 days of expiry is extended on use;
  no re-enrollment while the project reports or polls commands.
- **Grouped deployments**: enrolled daemons are grouped by project type, so the
  fleet stays readable as it grows.
- **Type-first setup**: pick diy-port, diy-key, diy-switch, diy-sdwan or
  diy-phone, then quick, manual or import. Quick install is per project where a
  one-command bootstrap exists.
- **Site-first control for diy-sdwan**: pick a site first, then the action.
  Deployment-level settings stay on the deployment page.
- **Inline deployment management**: all advertised actions are in one panel with
  their fields rendered inline and a specific verb, not a generic Configure.
- **Host usage strip**: CPU, RAM and disk current values plus a sparkline from
  the last reports, derived from the report metrics. The host page also shows
  temperature and 1/5/15-minute load average when the agent reports them.
- **Host-managed deployment**: a host agent can install a diy-port, diy-key or
  diy-sdwan deployment from the host page. The orchestrator creates the
  project, assigns it to the host, issues a one-time token and queues
  `host.deploy`; the agent runs the existing installer and records the
  deployment for idempotent retries. The host page can queue `host.undeploy` to
  stop and remove a deployment the host installed; the inventory record remains
  until it is deleted. Host records can be renamed, and deletion is blocked
  while deployments are assigned. A failed
  install can be retried with fresh keys, and manual/import deployments can be
  reassigned between hosts.
- **Protect camera names**: a diy-port deployment can take an optional Protect
  API key. The orchestrator reads camera names from the console's integration
  API, matches them to reported cameras by MAC, and caches them for five
  minutes. The map is also returned in the report response so the daemon can
  show the names in its own web UI. The console host is pinned with the key, so
  a later report cannot redirect the key. Without a key the card falls back to a
  short MAC label.
- **JSON admin API**: create projects, list them, add, rotate and revoke keys.
- **Typed control channel**: the agent polls for catalogued actions, executes
  one, and posts the result. No inbound connection and no caller-supplied
  command strings; `host.deploy` runs the orchestrator's installer for a
  supported integration.
- **Capabilities and preconditions**: the agent advertises supported actions in
  its report; the UI only offers those, and the agent re-checks local
  preconditions such as a paired camera.
- **Destructive confirmations**: delete, destroy, hub apply and reboot require
  an explicit confirmation.
- **Command hygiene**: commands are in memory only, secret parameters are
  redacted in admin responses, and the audit log records metadata only.
- **Alert webhook**: `-alert-webhook` posts opened, resolved and dismissed
  events as `diy.orchestrator.alert/v1` JSON to an operator-controlled URL.
  Delivery is asynchronous, retries twice, and never blocks alert
  reconciliation.
- **One-time secret results**: generated WireGuard configs are redacted in the
  command history and revealed once on a dedicated page. Re-run the action to
  generate a new key. Site role and kind are fixed at creation.

## Control plane

Control uses a separate `control:execute` key. The agent polls
`GET /api/v1/commands`, executes one typed action from a fixed catalog, and
posts the result. The orchestrator never opens a connection to the device, and
a report key cannot control it. Commands run on the enrolled agent's host; the
orchestrator only queues them.

Actions are per kind. `diy-sdwan` gets site create, update (including console
certificate URL and exposure), delete, sync, config, route toggles, topology,
endpoint, certificate and hub apply. FRITZ!Box sites are not yet implemented.
`diy-port` gets instance create, restart, rename and destroy. `diy-key` gets
host reboot. Destructive actions need a confirmation, and the rename action is
refused while a camera is paired.



For `diy-sdwan`, the deployment page starts with the sites reported by the hub.
The hub is not a site card: its host resources are the deployment's top
CPU/RAM/DISK strip, labelled with the hub name, and its page redirects back to
the deployment. Open a spoke site and its exposure editor is there: all spoke
sites and subnets, or a selective policy with per-peer ingress and egress
subnet checkboxes. The hub is transit only, so it is neither an exposure peer
nor a route override destination. Manual route overrides follow:
destination, subnets, enabled or disabled state and a per-peer Enable or
Disable button. Sync now is in the site header. A changed console certificate shows a red banner with a
one-click re-pin. The site header shows role, sync, exposure, endpoint and
certificate URL. The site actions below cover edit, WireGuard config, endpoint,
certificate and delete. Project settings such as topology and hub apply stay on
the deployment page. FRITZ!Box sites are monitored but have no control actions.
The other kinds use the same single inline action panel.

Each action has a specific verb, and each form has labeled fields and hints.
Destructive actions show a warning and require a confirmation checkbox. The
command history below shows status, parameters and results.


The full catalog, lease and delivery rules are in
[docs/control-plane.md](docs/control-plane.md).

## Requirements

- Go 1.26 or newer to build. `go.mod` selects a newer toolchain when the host
  compiler is older.
- For OIDC: an Authentik application with an explicit signing key selected.
  Leaving the signing key blank can produce tokens the verifier rejects.
- TLS, or a TLS-terminating reverse proxy, for anything that is not loopback.
- A writable state directory for the registry, reports, pepper, session key and
  audit log.

## Repository layout

```
cmd/diyorchestrator/   entry point, flags, posture checks
internal/apikey/       key generation, HMAC digest, constant-time verify
internal/control/      typed action catalog and in-memory command queue
internal/store/        projects, keys, reports, samples, persistence, audit
internal/web/          ingest, admin API, pages, CSRF, rate limits, headers
internal/oidcauth/     Authentik OIDC relying party
internal/websession/   signed session cookie
internal/info/         the diy.info/v1 types and validation
internal/demo/         synthetic projects for -mock
packaging/             systemd unit, container, example report/environment
docs/api.md            full monitoring API reference
docs/control-plane.md  control channel, catalog and lifecycle
.github/workflows/     CI
```

## Install / Usage

Build and install:

```
go build -o diyorchestrator ./cmd/diyorchestrator
install -m 0755 diyorchestrator /usr/local/bin/diyorchestrator
install -d -m 0700 /var/lib/diy-orchestrator
```

Run on loopback:

```
diyorchestrator \
  -state-dir /var/lib/diy-orchestrator \
  -listen 127.0.0.1:8095
```

The first start logs a one-time setup code. Open `/auth/setup`, enter that code
and create the local administrator. The code is required so that reaching the
setup page over the network is not enough to claim the instance.

### Users, groups and project access

An administrator manages accounts on **Users** and **Groups** in the sidebar.
New local users get a temporary password that must be changed at first sign-in.
Authentik users are created on their first OIDC login; their `groups` claim is
synced on every login. Mark a group **Admin group** to make its members
orchestrator administrators, including the Authentik group they arrive in.
Local group assignments are kept when the provider syncs; OIDC-sourced
memberships are replaced.

Every deployment has a **Project access** panel on its page. Grant a group or a
user one of three levels:

- **View only**: read the deployment, reports, history, keys and commands.
- **Edit**: view plus keys, commands, settings, rename, Protect, host assignment.
- **Decommission**: edit plus deleting the deployment, revoking its keys and
  uninstalling it from a host.

A project can carry several group and user grants; the highest matching grant
wins. `Can deploy` is set per grant and allows quick or host deployment for that
project. Users with no group see only the projects granted directly to them.
Administrators see every project and bypass these grants. Fleet, Deployments,
Alerts and Activity are filtered to the projects the signed-in user can read.

For Authentik, add a `groups` property mapping to the provider so the ID token
carries group names. The default profile and email scopes are not enough on
their own.

Choose **New deployment** in the UI. The flow is project first, then method:


- **Choose a project**: diy-port, diy-key, diy-switch, diy-sdwan, diy-phone, or
  Other for an unlisted daemon. Every card carries **Quick**, **Manual** and
  **Import**; **Details** opens the project page with its requirements and setup
  guide.
- **Quick install** is available where a one-command bootstrap exists. diy-port
  is the first: enter the console address and instance name and the next page
  gives you one command. It redeems a single-use `diyoe_` token for both keys,
  clones diy-port, installs it, writes a per-instance env file under
  `/etc/diy-port/` at `0600` and restarts the unit. The keys never appear in the
  command. If a host is registered, choose it in the Host field and the
  orchestrator queues `host.deploy` instead of showing a command. Cards without
  a bootstrap show a muted **Quick soon**.
- **Manual install** creates the deployment and issues both keys. It does not
  install the daemon; the next page gives you the values and the project's setup
  guide. Optionally choose a host to record where the daemon will run.
- **Import existing** is for a daemon that is already running. Add the values to
  its environment and restart it.

The manual and import paths show the report endpoint, report key and control key
once:

    Report endpoint: https://orchestrator.example/api/v1/report
    Report key:      diyo_...
    Control key:     diyo_...

A project reports with:

```
curl -s -o /dev/null -w '%{http_code}\n' \
  -H "Authorization: Bearer diyo_..." \
  -H "Content-Type: application/json" \
  --data @report.json \
  https://orchestrator.example/api/v1/report
```

The payload and the admin flow are documented in [docs/api.md](docs/api.md).

The systemd unit is in `packaging/systemd/`. It reads
`/etc/diy-orchestrator/env` for secrets so they do not appear in the unit file.

## Hosts

**Hosts** in the UI records a machine running the `diy-host` agent. **Add host**
issues a one-time enrollment token and gives you one root command:

```
curl -fsSL https://orchestrator.example/install/diy-host.sh | \
  sudo sh -s -- --orchestrator https://orchestrator.example --token <token>
```

The installer writes `/etc/diy-host/env` at `0600`, installs
`diy-host.service` on Linux or a launchd daemon on macOS, and starts it. The
orchestrator serves Linux amd64, arm64 and armv7 and macOS amd64 and arm64
binaries with checksums; a `v*` tag runs `.github/workflows/release.yml` to
publish the same assets as a GitHub release. The host agent reports CPU, memory,
disk, temperature where available, load average and OS facts, and implements
`host.update`, `host.deploy` and `host.undeploy`.

OIDC accounts are matched by provider subject first, then by email only when the
provider marks the email verified. A verified email can link an existing local
account by user ID; roles and groups stay on that local user. An unverified
email never links and creates a separate account. The provider must mark the
email verified unless `-oidc-allow-unverified-email` is set.

It also classifies the machine. A VM guest is detected through
`systemd-detect-virt`, DMI strings and the CPUID hypervisor flag. Hypervisor
evidence comes from a Proxmox `/etc/pve`, Xen dom0, a running libvirt socket,
or an active QEMU, VMware or VirtualBox process. The host list shows **VM**,
**Hypervisor**, **Nested hypervisor** or **Bare metal**, with the guest or
hypervisor kind. This is evidence-based: a machine that merely supports KVM is
not labelled a hypervisor. Hosts enrolled before this change show no role until
their agent is updated.

The host installer and the agent refuse to fetch binaries or installers from an
`http://` orchestrator that is not on loopback: the checksum comes from the same
server, so it does not protect against someone on the network path. On a
trusted lab network add `--allow-plaintext` to the installer; it writes
`DIY_HOST_ALLOW_PLAINTEXT=1` to `/etc/diy-host/env`, and the agent then passes
`--allow-plaintext` to integration installers. For a private orchestrator CA,
pass `--ca /path/to/ca.pem`; the installer uses it for asset downloads and
enrollment, writes `DIY_ORCHESTRATOR_CA`, and the agent forwards the path to
integration installers. The agent also validates `project_id` and instance
names in commands, refuses a truncated download, and runs only one diy-sdwan hub
per host.

The host agent retries at its configured interval even after failures, by
default every 5 seconds and never with a growing backoff: it is the management
path for every deployment on the machine. To skip the wait, run this as the
agent user (root for a systemd install), passing the same state directory the
unit uses:

```
sudo diy-host -retry -state-dir /var/lib/diy-host
```

It writes a retry flag that the agent consumes within a second, so the agent
reports and polls immediately. The flag holds no secret.

The host page can install a diy-port, diy-key or diy-sdwan deployment, reinstall
it with new keys, uninstall its unit and show its command history. The console
is required for diy-port, optional for diy-key and not used for diy-sdwan. A
reinstall issues new keys and revokes the old ones only after the command is
queued, so a failed retry leaves the running deployment connected. A diy-key
reinstall keeps the instance's own `DIYKEY_*` lines in `diykey.env`, and
uninstall removes only the orchestrator lines. diy-key
needs `git`, Python 3 with venv support, and systemd on the target;
PostgreSQL/pgvector and the optional models remain separate setup. diy-sdwan is
installed as a full WireGuard hub with `-manage-hub-wg`, needs `git`, Go,
`wg`/`wg-quick` and systemd, starts with an empty inventory, and serves its
password-protected web UI on `127.0.0.1:8080`. The generated web password is
written to `/etc/sdwand/web-password` mode 0600. Hub firewall enforcement stays
off. Integration deploy and uninstall are Linux/systemd only; the macOS agent
supports monitoring and self-update.

## Production TLS

Run the orchestrator on loopback and let a reverse proxy terminate TLS:

```
diyorchestrator \
  -state-dir /var/lib/diy-orchestrator \
  -listen 127.0.0.1:8097 \
  -behind-tls-proxy \
  -trusted-proxy 127.0.0.1/32 \
  -public-url https://orchestrator.example.com
```

`packaging/caddy/Caddyfile.example` is a minimal Caddy front end. Set the OIDC
redirect URL to the HTTPS callback, add the host agents with the HTTPS endpoint,
and do not expose the plaintext relay on a public interface. The relay's private
source filter is a development aid, not a substitute for TLS. The relay caps
concurrent connections (`-max-conns`, default 256) and closes connections idle
for five minutes. It forwards raw TCP, so the orchestrator sees relayed clients
as loopback: do not include loopback in `-trusted-proxy` while the relay runs.
`X-Forwarded-For` is read from the right, so only hops appended by trusted
proxies are skipped.

The built-in `-tls-cert` and `-tls-key` flags are an alternative when no proxy is
used. Keep the state directory on persistent storage and back it up before
changing the certificate or proxy.

## Configuration

| Flag | Default | Meaning |
| --- | --- | --- |
| `-state-dir` | `$XDG_STATE_HOME/diy-orchestrator` | Registry, reports, samples, pepper, session key, audit |
| `-listen` | `127.0.0.1:8095` | HTTP listen address |
| `-public-url` | empty | External base URL used in issued endpoints |
| `-stale-after` | `5m` | Age after which a report is stale |
| `-report-rate` | `60` | Reports per minute per key |
| `-key-ttl` | `2160h` | Default API key lifetime |
| `-key-renew-window` | `720h` | Extend a key when it is within this window before expiry. Must be shorter than `-key-ttl` |
| `-sample-retention` | `168h` | How long raw metric samples stay in `orchestrator.db` |
| `-audit-max-bytes` | `16777216` | Rotate `audit.jsonl` at this size; one previous file is kept |
| `-tls-cert`, `-tls-key` | empty | Serve TLS directly |
| `-behind-tls-proxy` | false | TLS is terminated by a trusted proxy |
| `-trusted-proxy` | empty | Comma-separated CIDRs allowed to supply `X-Forwarded-For` / `X-Real-IP` |
| `-allow-plaintext` | false | Allow plaintext HTTP on a non-loopback listen address or an `http://` `-public-url`; generated install commands then carry `--allow-plaintext`. Trusted lab networks only |
| `-dev-insecure-no-auth` | false | Deprecated and ignored: the local administrator login is always required |
| `-oidc-issuer` | empty | Authentik issuer URL |
| `-oidc-client-id` | empty | Authentik client ID |
| `-oidc-client-secret` | empty | Authentik client secret, or the environment variable |
| `-oidc-redirect-url` | empty | OIDC callback URL |
| `-oidc-allowed-emails` | empty | Comma-separated OIDC email allowlist |
| `-oidc-allowed-domains` | empty | Comma-separated OIDC email domain allowlist |
| `-oidc-allow-unverified-email` | false | Accept OIDC emails the provider does not mark `email_verified` |
| `-alert-webhook` | empty | URL for alert lifecycle webhook events |
| `-mock` | false | Seed synthetic projects in a temporary state directory |

Environment variables:

| Variable | Use |
| --- | --- |
| `DIY_ORCHESTRATOR_PUBLIC_URL` | External base URL, same as `-public-url` |
| `DIY_ORCHESTRATOR_TRUSTED_PROXIES` | Comma-separated proxy CIDRs, same as `-trusted-proxy` |
| `DIY_ORCHESTRATOR_OIDC_ISSUER` | Authentik issuer URL |
| `DIY_ORCHESTRATOR_OIDC_CLIENT_ID` | Authentik client ID |
| `DIY_ORCHESTRATOR_OIDC_REDIRECT_URL` | OIDC callback URL |
| `DIY_ORCHESTRATOR_OIDC_CLIENT_SECRET` | Authentik client secret |
| `DIY_ORCHESTRATOR_OIDC_ALLOW_UNVERIFIED_EMAIL` | `1` sets `-oidc-allow-unverified-email` |
| `DIY_ORCHESTRATOR_OIDC_ALLOWED_EMAILS` | Comma-separated OIDC email allowlist |
| `DIY_ORCHESTRATOR_OIDC_ALLOWED_DOMAINS` | Comma-separated OIDC email domain allowlist |
| `DIY_ORCHESTRATOR_ALERT_WEBHOOK` | URL for alert lifecycle webhook events |
| `DIY_ORCHESTRATOR_PEPPER` | HMAC pepper, 32+ bytes hex or base64. Losing it invalidates every key |
| `DIY_ORCHESTRATOR_SESSION_KEY` | Session cookie signing key, 32+ bytes hex or base64 |

State files, all `0600` inside a `0700` directory:

- `projects.json`: project registry and key digests.
- `reports/<project-id>.json`: the latest report.
- `orchestrator.db`: SQLite sample history (WAL, so `-wal` and `-shm` sidecars
  are present too). Raw samples are pruned after `-sample-retention`.
- `protect/<project-id>.json`: optional Protect console API key and TLS choice
  for camera names. Never returned by the API or logged.
- `pepper`: the HMAC pepper.
- `session.key`: the session signing key.
- `audit.jsonl`: append-only security events. It rotates to `audit.jsonl.1` at
  `-audit-max-bytes`; one previous file is kept.

## Backup and restore

Stop the service before taking or restoring a backup so SQLite and the JSON
files are consistent. Archive the whole state directory, not just the database:
the pepper and session key are part of it.

```
sudo systemctl stop diyorchestrator
sudo scripts/backup-state.sh /var/lib/diy-orchestrator \
  /var/backups/diy-orchestrator-$(date +%F).tar.gz
sudo systemctl start diyorchestrator
```

To restore, stop the service, move the current state directory aside, extract
the archive into the parent directory, restore ownership and modes, then start
the service. Without the original pepper every issued key is invalid.

## Verification

```
gofmt -l .            # must print nothing
go vet ./...
go test ./...
go build ./...
```

A live smoke test without a device:

```
./diyorchestrator -mock -listen 127.0.0.1:8095 &
curl -fsS http://127.0.0.1:8095/healthz
curl -fsS http://127.0.0.1:8095/api/v1/fleet
```

The test suite covers key generation and tampering, expiry, revocation,
rotation, store persistence and reload, report validation, the 202/400/401/409/
413/415/429 paths, CSRF rejection, the one-time key page, session signing, the
control catalog and queue, scope separation, capability gating, secret
redaction and destructive confirmation.

## Roadmap / known limitations

- diy-port, diy-key and diy-sdwan implement the reporter and control client.
  diy-switch and diy-phone do not.
- The latest report is kept per project. Numeric sparkline samples are stored in
  SQLite for seven days and the newest 120 per project are loaded after a
  restart; entity and state history is not stored.
- No multi-tenant admin roles. Every authenticated admin sees every project.
- Host-managed provisioning installs diy-port through `host.deploy`. Other
  integrations still use manual or import setup. The design and secret-injection
  rules are in [docs/api.md](docs/api.md#automatic-provisioning).
- No command approval workflow. Any authenticated admin can queue any action the
  agent advertises, with a confirmation for destructive ones.
- Commands and their history are in memory only. A restart drops the queue.
- No write path beyond the catalogued control actions.
- Keys renew in place while active. They do not rotate automatically; use the
  rotate action when you want a new secret.

<details>
<summary>Troubleshooting</summary>

**A project shows 401.** The key is missing, wrong, expired or revoked. Check
the deployment page for the key status and expiry, then rotate or issue a new key.

**A project shows 403 on an admin call.** The CSRF token is missing or stale.
Fetch `/csrf` again and send its value in `X-CSRF-Token` with the same cookie.

**The daemon refuses to start.** A non-loopback listen needs TLS, a trusted
proxy, or an explicit `-allow-plaintext`, plus `-public-url`. An `http://`
`-public-url` on a non-loopback host also needs `-allow-plaintext`, even when
the process listens on loopback behind a relay.

**Sign-in returns 429.** Five failed passwords from one address lock that
address out for 15 minutes. Behind the TCP relay every client shares the
loopback address, so failures from anyone count against everyone; sign in with
OIDC or wait for the window.

**Setup asks for a code.** It is printed in the orchestrator log at startup and
again after `-reset-local-password`.

**Issued endpoints show the wrong host.** Set `-public-url` to the external
base URL. Without it the endpoint is derived from the request Host header.

**Every key stopped working after a restart.** The pepper changed. Keep
`pepper` stable, or set `DIY_ORCHESTRATOR_PEPPER` to a stable value. The service
refuses to start when `projects.json` exists without a pepper, instead of
silently generating a replacement.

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
