# Host apt updates

Research note, 2026-12-06. No code changes.

## Question

Can the orchestrator update a host with apt, and can it open a small SSH shell
with only apt update and apt upgrade rights when a package asks for input?

## Current facts on dev-vm-01

| Fact | Evidence |
| --- | --- |
| Debian 13 (trixie), apt 3.0.4 | `/etc/os-release`, `apt-get --version` |
| Orchestrator runs as `opencode` | `ps -o user,pid,cmd -p 337288` |
| `opencode` has NOPASSWD sudo for apt, apt-get, dpkg and more | `sudo -n -l` |
| Host agent is not installed as a service | `systemctl status diy-host` is not found; last report 13h old |
| Host agent unit would run as root | `integrations/diyhost/install.sh` has no `User=` |
| Security updates already automatic | `unattended-upgrades` 2.12 active and enabled; `20auto-upgrades` |
| Apt timers exist | `apt-daily.timer`, `apt-daily-upgrade.timer` |
| Pending upgrades | 7: docker-ce stack and terraform; no kernel or grub |
| Pending full upgrade removes nothing | `apt-get -s full-upgrade` |
| `apt-listchanges` installed, `needrestart` absent | `dpkg -l` |
| `ucf` installed | `dpkg -l` |
| Disk 88G used of 126G, 34G free | `df -h /` |
| Docker active, two ambilight containers | `docker ps`, `systemctl is-active docker` |
| SSH active, key-only | `PasswordAuthentication no`; root login default `prohibit-password` |
| Control lease 30 min, result limit 1 MiB | `internal/control/manager.go:15`, `internal/hostagent/agent.go:34` |
| Orchestrator is not a systemd unit | started by `scripts/live-supervisor.sh` under `setsid` |

The last point matters for updates: a reboot does not bring the orchestrator
back. Fix that before any update that requires a reboot.

## Recommendation

1. Use a fixed, noninteractive apt job in the host agent for normal updates.
   Do not run apt synchronously through the control command. Do not add a
   general web shell.
2. Keep `unattended-upgrades` for security patches. The orchestrator job covers
   the rest and reports what is pending, what changed and whether a reboot is
   required.
3. If an interactive case appears, use a restricted SSH account with a forced
   command menu. Prefer a normal SSH client over a browser terminal. A browser
   terminal is possible, but it is a separate, high-risk feature.

## Option A: fixed apt job (recommended)

Add two host actions:

- `host.packages.check`: run `apt-get update`, then a simulated upgrade and
  return the package list. Read-only apart from the apt lists.
- `host.packages.upgrade`: start a detached job that runs the real upgrade.
  The action returns immediately with a job ID. The host report carries the job
  state and the last log lines, so the host page can poll without a new stream.

### Command shape

```sh
export DEBIAN_FRONTEND=noninteractive
export APT_LISTCHANGES_FRONTEND=none
export UCF_FORCE_CONFFOLD=1
export NEEDRESTART_MODE=l        # if needrestart is installed later

apt-get -q update
apt-get -y \
  -o DPkg::Lock::Timeout=300 \
  -o Dpkg::Options::=--force-confdef \
  -o Dpkg::Options::=--force-confold \
  upgrade
```

- Use `upgrade` by default. It does not remove packages. `full-upgrade` can
  remove packages and should be a separate, explicitly confirmed choice.
- `--force-confold` keeps local configuration files. The new versions are left
  as `.dpkg-dist` and reported. This is the safe default for SSH, network and
  service configuration.
- `DPkg::Lock::Timeout` handles contention with `apt-daily` and
  `unattended-upgrades`.
- `APT_LISTCHANGES_FRONTEND=none` stops apt-listchanges from waiting for input.
- `UCF_FORCE_CONFFOLD=1` does the same for ucf-managed files.
- Do not run `autoremove` automatically. Report candidates instead.
- Do not reboot automatically. Report `/var/run/reboot-required` and leave the
  reboot to the operator.

### Detached job

The agent's control command has a 30 minute lease and a 1 MiB result. A kernel
or Docker upgrade can exceed that, and an agent or orchestrator restart would
lose a synchronous command. Start a transient unit instead:

```sh
systemd-run --unit=diy-host-apt-<job> --collect \
  --property=Type=oneshot \
  /usr/local/lib/diy-host/apt-update.sh <job>
```

The wrapper writes `<state-dir>/apt/<job>.status` and `.log`. The agent includes
`packages.job`, `packages.pending`, `packages.reboot_required` and
`packages.last_error` in its normal report. The host page shows them. The job
survives the agent and the orchestrator.

### Failure handling

- Apt lock held: the lock timeout waits, then fails with the log. Do not kill
  dpkg.
- Debconf or conffile prompt: the noninteractive flags should prevent it. If a
  package still waits, the job log shows where; leave it running and use SSH.
  Do not kill a running dpkg.
- Service restarts: upgrading docker-ce restarts dockerd and its containers.
  Warn before upgrading on a host that runs containers. On dev-vm-01 that is
  the two ambilight containers.
- Kernel or grub update: noninteractive defaults can be wrong for grub-pc
  device selection. Current pending packages contain neither. Treat a future
  kernel or grub update as a maintenance-window operation, check the simulated
  plan first, and keep the interactive SSH path available.
- Disk space: check before starting. 34G is free now; apt cache and a kernel
  package set can consume several gigabytes.
- Phased updates: Debian may hold packages back by phasing. Report kept-back
  packages; do not force them.

### UI

- Host page: "System updates" panel with pending count, the package list, a
  simulated plan, last job status and reboot-required state.
- Upgrade requires confirmation and names the packages.
- No auto-reboot and no auto-remove in the first version.

### Prerequisite

The host agent is not installed on dev-vm-01 right now. Install and enable the
`diy-host` service first. Without it there is no root-side executor and the host
page is reading a 13 hour old report.

The orchestrator runs as `opencode`, which already has NOPASSWD apt sudo. A
server-local apt endpoint would work for this one host, but it would make the
web app a root-capable apt interface and would not cover other hosts. The host
agent is the cleaner boundary and the intended architecture.

## Option B: restricted SSH menu (for interactive input)

This is feasible and does not require a general shell.

- Create `apt-operator` with a key-only login.
- `authorized_keys` entry:
  `command="sudo /usr/local/sbin/diy-apt-menu",no-port-forwarding,no-agent-forwarding,no-X11-forwarding`
- `sudoers`: `apt-operator ALL=(root) NOPASSWD: /usr/local/sbin/diy-apt-menu`
- The menu offers check, update, upgrade, full-upgrade, show log and exit. It
  runs apt with a PTY and `DEBIAN_FRONTEND=dialog` when interactive.
- Log the session with `script` or `tlog`; keep sudo and auth logs.
- `PermitTTY yes`, but no arbitrary command: `ForceCommand` overrides whatever
  the client asks for.

Security limits:

- Apt runs maintainer scripts as root. Restricting the command does not make
  the upgrade unprivileged. A malicious package can still run code as root.
  The restriction prevents a general interactive root shell, not root-equivalent
  package installation.
- The menu must take fixed choices, not arbitrary apt arguments. Otherwise the
  user can pass `-o APT::Update::Pre-Invoke::=...` and run commands.
- Store the private key outside the repo, mode 0600. Rotate it.
- Prefer a normal SSH client for this. The host already runs sshd with
  password authentication disabled.

## Option C: browser terminal

A browser terminal can be built with ttyd or a small websocket plus xterm.js,
reverse-proxied through the orchestrator's authenticated UI, running
`sudo /usr/local/sbin/diy-apt-menu` under a PTY. The SSH menu remains the only
command it can run.

It is not recommended for the first version:

- The orchestrator is reachable over the LAN listener. A web root terminal is a
  high-value target.
- It needs websocket proxying, origin checks, a one-time token, TLS, session
  timeout, clipboard policy and session recording.
- Terminal escape sequences and resize handling add browser-side work.
- The existing host agent has no streaming channel. The agent polls control and
  posts one result. A PTY stream needs a new transport, either a websocket from
  the agent to the orchestrator or an inbound agent listener. Both are larger
  than the apt job.

If it is built later, bind it to localhost, put it behind the orchestrator's
admin auth and a short-lived token, and only expose the fixed menu.

## What not to do

- Do not expose a general root shell in the web UI.
- Do not run apt synchronously through `host.deploy` or a 30 minute lease.
- Do not kill dpkg or apt on timeout; a half-configured package set is worse
  than a waiting job.
- Do not auto-reboot. The orchestrator does not auto-start after reboot today.
- Do not use `full-upgrade` or `autoremove` by default.
- Do not let the web action accept arbitrary apt arguments.

## Open questions

1. Is this only for the orchestrator host, or for every host running the agent?
2. Is there a maintenance window for Docker restarts on dev-vm-01?
3. Should the orchestrator itself become a systemd service before reboot-capable
   updates are allowed?
4. Is out-of-band SSH acceptable for the rare interactive case, or is a browser
   terminal required?
5. Should `full-upgrade` ever be available from the UI, or only `upgrade` with
   a separate manual SSH path for removals?
