#!/bin/sh
# Install the diy-host agent on a Linux or macOS machine.
#
# This script is fetched and run by the one-line command issued by the
# orchestrator. It redeems a one-time enrollment token, so the link never
# contains long-lived report/control keys.
set -eu

ORCH=""
TOKEN=""
TOKEN_FILE=""
BINARY=""
BINARY_BASE="${DIY_HOST_BINARY_BASE:-}"
OS=""
STATE_DIR=""
ENV_DIR="/etc/diy-host"
NO_START=0
ALLOW_PLAINTEXT=0
PLAIN_NEEDS_FLAG=0
CA=""

say() { printf '==> %s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
    case "$1" in
        --allow-plaintext) ALLOW_PLAINTEXT=1; shift ;;
        --orchestrator) ORCH="${2:?}"; shift 2 ;;
        --token) TOKEN="${2:?}"; shift 2 ;;
        --token-file) TOKEN_FILE="${2:?}"; shift 2 ;;
        --binary) BINARY="${2:?}"; shift 2 ;;
        --binary-base) BINARY_BASE="${2:?}"; shift 2 ;;
        --state-dir) STATE_DIR="${2:?}"; shift 2 ;;
        --ca) CA="${2:?}"; shift 2 ;;
        --no-start) NO_START=1; shift ;;
        -h|--help)
            cat <<EOF
Usage: install-diy-host.sh --orchestrator URL (--token TOKEN | --token-file PATH) [options]
  --binary PATH       use a local diy-host binary instead of downloading one
  --binary-base URL   release asset base URL
  --state-dir PATH    agent state directory
  --ca PATH           CA bundle for the orchestrator certificate
  --token-file PATH   read the one-time enrollment token from a 0600 file
  --no-start          install and configure but do not start the service
  --allow-plaintext   accept an http:// orchestrator (trusted lab network only);
                      also lets the agent download updates and installers over http
EOF
            exit 0 ;;
        *) die "unknown argument: $1" ;;
    esac
done

[ "$(id -u)" -eq 0 ] || die "run as root (the host agent manages systemd/launchd and network interfaces)"
[ -n "$ORCH" ] || die "--orchestrator is required"
plaintext_allowed() {
    case "$1" in
        localhost|127.*|10.*|192.168.*) return 0 ;;
        172.1[6-9].*|172.2[0-9].*|172.3[01].*) return 0 ;;
        100.6[4-9].*|100.[7-9][0-9].*|100.1[01][0-9].*|100.12[0-7].*) return 0 ;;
        *) return 1 ;;
    esac
}
url_host() {
    h=${1#*://}
    h=${h%%/*}
    h=${h%%:*}
    printf '%s' "$h"
}
case "$ORCH" in
    https://*) ;;
    http://*)
        host=$(url_host "$ORCH")
        if plaintext_allowed "$host"; then
            warn "plaintext HTTP on private address $host"
        else
            [ "$ALLOW_PLAINTEXT" -eq 1 ] || die "http orchestrator is only accepted on a private address; --allow-plaintext is for a trusted lab network only"
            PLAIN_NEEDS_FLAG=1
            warn "plaintext HTTP to $ORCH: the agent binary, its checksum and the keys can be intercepted"
        fi ;;
    *) die "orchestrator URL must be https" ;;
esac
ORCH="${ORCH%/}"
curl_ca() {
    if [ -n "$CA" ]; then
        curl --cacert "$CA" "$@"
    else
        curl "$@"
    fi
}
[ -n "$BINARY_BASE" ] || BINARY_BASE="$ORCH/install/diy-host"
if [ -n "$TOKEN_FILE" ]; then
    [ -z "$TOKEN" ] || die "use --token or --token-file, not both"
    TOKEN="$(cat "$TOKEN_FILE")" || die "could not read $TOKEN_FILE"
    rm -f "$TOKEN_FILE"
fi
[ -n "$TOKEN" ] || die "--token or --token-file is required"
case "$TOKEN" in diyoe_*) ;; *) die "the enrollment token must start with diyoe_" ;; esac
case "$TOKEN" in *[!A-Za-z0-9_-]*) die "the enrollment token contains unsupported characters" ;; esac
command -v curl >/dev/null 2>&1 || die "curl is required"

case "$(uname -s)" in
    Linux)
        OS=linux
        [ -n "$STATE_DIR" ] || STATE_DIR=/var/lib/diy-host
        ;;
    Darwin)
        OS=darwin
        [ -n "$STATE_DIR" ] || STATE_DIR=/usr/local/var/lib/diy-host
        ;;
    *) die "unsupported operating system: $(uname -s)" ;;
esac

case "$(uname -m)" in
    x86_64|amd64) ARCH=amd64 ;;
    aarch64|arm64) ARCH=arm64 ;;
    armv7l|armv7) ARCH=armv7 ;;
    *) die "unsupported architecture: $(uname -m)" ;;
esac
if [ "$OS" = darwin ] && [ "$ARCH" = armv7 ]; then
    die "armv7 is not supported on macOS"
fi

case "$STATE_DIR" in *[!A-Za-z0-9/_.:-]*) die "--state-dir contains unsupported characters" ;; esac

if [ "$OS" = linux ]; then
    command -v systemctl >/dev/null 2>&1 || die "systemd is required"
else
    command -v launchctl >/dev/null 2>&1 || die "launchctl is required"
fi

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

if [ -n "$BINARY" ]; then
    [ -f "$BINARY" ] || die "binary not found: $BINARY"
    install -m 0755 "$BINARY" /usr/local/bin/diy-host
else
    ASSET="diy-host-$OS-$ARCH"
    if command -v sha256sum >/dev/null 2>&1; then
        CHECK="sha256sum -c"
    elif command -v shasum >/dev/null 2>&1; then
        CHECK="shasum -a 256 -c"
    else
        die "sha256sum or shasum is required to verify the download"
    fi
    say "downloading $ASSET"
    curl_ca -fsSL --max-time 120 "$BINARY_BASE/$ASSET" -o "$TMP/$ASSET" \
        || die "could not download $BINARY_BASE/$ASSET"
    curl_ca -fsSL --max-time 30 "$BINARY_BASE/$ASSET.sha256" -o "$TMP/$ASSET.sha256" \
        || die "could not download the checksum $BINARY_BASE/$ASSET.sha256"
    (cd "$TMP" && $CHECK "$ASSET.sha256") || die "binary checksum failed"
    install -m 0755 "$TMP/$ASSET" /usr/local/bin/diy-host
fi

say "redeeming enrollment token"
# The token reaches curl on stdin. The outer installer invocation still carries it
# in argv and shell history, so run this from a private shell and clear history after.
RESP="$(printf '{"token":"%s"}' "$TOKEN" | curl_ca -fsS --max-time 20 -X POST "$ORCH/api/v1/enroll" \
    -H 'Content-Type: application/json' \
    --data-binary @-)" \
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
DIY_HOST_STATE_DIR='$STATE_DIR'
EOF
if [ -n "$CA" ]; then
    printf "DIY_ORCHESTRATOR_CA='%s'\n" "$CA" >> "$ENV_DIR/env"
fi
if [ "$PLAIN_NEEDS_FLAG" -eq 1 ]; then
    printf "DIY_HOST_ALLOW_PLAINTEXT=1\n" >> "$ENV_DIR/env"
fi
chmod 0600 "$ENV_DIR/env"

if [ "$OS" = linux ]; then
    UNIT="/etc/systemd/system/diy-host.service"
    cat > "$UNIT" <<EOF
[Unit]
Description=diy host agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
Environment=DIY_HOST_CONFIG=$ENV_DIR/env
ExecStart=/usr/local/bin/diy-host
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF
    systemctl daemon-reload
    if [ "$NO_START" -eq 0 ]; then
        systemctl enable diy-host || die "could not enable diy-host"
        systemctl restart diy-host || die "diy-host failed to start"
        systemctl is-active --quiet diy-host || die "diy-host is not active after start"
        say "diy-host is running"
    else
        say "installed; start it with: systemctl enable --now diy-host"
    fi
else
    PLIST="/Library/LaunchDaemons/network.diy.host.plist"
    cat > "$PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>network.diy.host</string>
  <key>ProgramArguments</key>
  <array>
    <string>/bin/sh</string>
    <string>-c</string>
    <string>exec /usr/local/bin/diy-host</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>/var/log/diy-host.log</string>
  <key>StandardErrorPath</key><string>/var/log/diy-host.log</string>
</dict>
</plist>
EOF
    chmod 0644 "$PLIST"
    launchctl bootout system/network.diy.host 2>/dev/null || true
    if [ "$NO_START" -eq 0 ]; then
        launchctl bootstrap system "$PLIST"
        say "diy-host is running"
    else
        say "installed; start it with: launchctl bootstrap system $PLIST"
    fi
fi
