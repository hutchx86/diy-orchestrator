#!/bin/sh
# Install the diy-host agent on a Linux machine.
#
# This script is fetched and run by the one-line command issued by the
# orchestrator. It redeems a one-time enrollment token, so the link never
# contains long-lived report/control keys.
set -eu

ORCH=""
TOKEN=""
BINARY=""
BINARY_BASE="${DIY_HOST_BINARY_BASE:-https://github.com/hutchx86/diy-orchestrator/releases/latest/download}"
STATE_DIR="/var/lib/diy-host"
ENV_DIR="/etc/diy-host"
UNIT="/etc/systemd/system/diy-host.service"
NO_START=0

say() { printf '==> %s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
    case "$1" in
        --orchestrator) ORCH="${2:?}"; shift 2 ;;
        --token) TOKEN="${2:?}"; shift 2 ;;
        --binary) BINARY="${2:?}"; shift 2 ;;
        --binary-base) BINARY_BASE="${2:?}"; shift 2 ;;
        --state-dir) STATE_DIR="${2:?}"; shift 2 ;;
        --no-start) NO_START=1; shift ;;
        -h|--help)
            cat <<EOF
Usage: install-diy-host.sh --orchestrator URL --token TOKEN [options]
  --binary PATH       use a local diy-host binary instead of downloading one
  --binary-base URL   release asset base URL
  --state-dir PATH    agent state directory (default /var/lib/diy-host)
  --no-start          install and configure but do not start the service
EOF
            exit 0 ;;
        *) die "unknown argument: $1" ;;
    esac
done

[ "$(id -u)" -eq 0 ] || die "run as root (the host agent manages systemd and network interfaces)"
[ -n "$ORCH" ] || die "--orchestrator is required"
[ -n "$TOKEN" ] || die "--token is required"
command -v curl >/dev/null 2>&1 || die "curl is required"
command -v systemctl >/dev/null 2>&1 || die "systemd is required"

case "$(uname -s)" in
    Linux) ;;
    Darwin) die "macOS host support is not built yet; see the project TODO" ;;
    *) die "unsupported operating system: $(uname -s)" ;;
esac

case "$(uname -m)" in
    x86_64|amd64) ARCH=amd64 ;;
    aarch64|arm64) ARCH=arm64 ;;
    armv7l|armv7) ARCH=armv7 ;;
    *) die "unsupported architecture: $(uname -m) (supported: amd64, arm64, armv7)" ;;
esac

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

if [ -n "$BINARY" ]; then
    [ -f "$BINARY" ] || die "binary not found: $BINARY"
    install -m 0755 "$BINARY" /usr/local/bin/diy-host
else
    command -v sha256sum >/dev/null 2>&1 || die "sha256sum is required to verify the download"
    ASSET="diy-host-linux-$ARCH"
    say "downloading $ASSET"
    curl -fsSL --max-time 120 "$BINARY_BASE/$ASSET" -o "$TMP/$ASSET" \
        || die "could not download $BINARY_BASE/$ASSET"
    curl -fsSL --max-time 30 "$BINARY_BASE/$ASSET.sha256" -o "$TMP/$ASSET.sha256" \
        || die "could not download the checksum $BINARY_BASE/$ASSET.sha256"
    (cd "$TMP" && sha256sum -c "$ASSET.sha256") || die "binary checksum failed"
    install -m 0755 "$TMP/$ASSET" /usr/local/bin/diy-host
fi

say "redeeming enrollment token"
RESP="$(curl -fsS --max-time 20 -X POST "$ORCH/api/v1/enroll" \
    -H 'Content-Type: application/json' \
    --data "{\"token\":\"$TOKEN\"}")" \
    || die "enrollment failed; the token may be expired or already used"

jsonstr() {
    printf '%s' "$RESP" | sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p"
}
REPORT_ENDPOINT="$(jsonstr report_endpoint)"
REPORT_KEY="$(jsonstr report_key)"
CONTROL_KEY="$(jsonstr control_key)"
[ -n "$REPORT_ENDPOINT" ] || die "enrollment response did not include a report endpoint"
[ -n "$REPORT_KEY" ] || die "enrollment response did not include a report key"
[ -n "$CONTROL_KEY" ] || die "enrollment response did not include a control key"

say "writing $ENV_DIR/env"
mkdir -p "$ENV_DIR" "$STATE_DIR"
chmod 0700 "$ENV_DIR" "$STATE_DIR"
umask 077
cat > "$ENV_DIR/env" <<EOF
DIY_ORCHESTRATOR_ENDPOINT='$ORCH'
DIY_ORCHESTRATOR_KEY='$REPORT_KEY'
DIY_ORCHESTRATOR_CONTROL_KEY='$CONTROL_KEY'
EOF
chmod 0600 "$ENV_DIR/env"

cat > "$UNIT" <<EOF
[Unit]
Description=diy host agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
EnvironmentFile=$ENV_DIR/env
ExecStart=/usr/local/bin/diy-host -state-dir $STATE_DIR
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
if [ "$NO_START" -eq 0 ]; then
    systemctl enable --now diy-host
    say "diy-host is running"
else
    say "installed; start it with: systemctl enable --now diy-host"
fi
