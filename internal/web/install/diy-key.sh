#!/bin/sh
# Host install for diy-key.
#
# Clones diy-key into /opt/diy-key, builds its Python venv, creates one systemd
# instance with the project's instance manager, writes the orchestrator keys
# into that instance's diykey.env, and restarts it. The enrollment token is
# passed in DIY_ORCHESTRATOR_TOKEN, not argv.
set -eu

ORCH=""
TOKEN="${DIY_ORCHESTRATOR_TOKEN:-}"
NAME="main"
PARENT=""
CONSOLE=""
REPO="https://github.com/hutchx86/diy-key"
REF="main"
DIR="/opt/diy-key"
CA=""

say() { printf '==> %s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

usage() {
    cat <<'EOF'
Usage: diy-key-host-install.sh --orchestrator URL --name NAME [options]

  --orchestrator URL   base URL of the orchestrator (https, or http on loopback)
  --token TOKEN        one-time enrollment token (or DIY_ORCHESTRATOR_TOKEN)
  --name NAME          diy-key instance name, 1 to 12 letters/digits/-/_
  --parent-iface IFACE macvlan parent interface
  --console HOST       Protect console address for tokenless reconnect
  --repo URL           git repository (default: https://github.com/hutchx86/diy-key)
  --ref BRANCH         git branch or tag (default: main)
  --dir PATH           checkout directory (default: /opt/diy-key)
  --ca PATH            CA bundle for a private orchestrator certificate
EOF
}

while [ $# -gt 0 ]; do
    case "$1" in
        --orchestrator) ORCH="${2:?}"; shift 2 ;;
        --token)        TOKEN="${2:?}"; shift 2 ;;
        --name)         NAME="${2:?}"; shift 2 ;;
        --parent-iface) PARENT="${2:?}"; shift 2 ;;
        --console)      CONSOLE="${2:?}"; shift 2 ;;
        --repo)         REPO="${2:?}"; shift 2 ;;
        --ref)          REF="${2:?}"; shift 2 ;;
        --dir)          DIR="${2:?}"; shift 2 ;;
        --ca)           CA="${2:?}"; shift 2 ;;
        -h|--help)      usage; exit 0 ;;
        *)              die "unknown argument: $1" ;;
    esac
done

[ "$(id -u)" -eq 0 ] || die "run as root"
[ -n "$ORCH" ] || die "--orchestrator is required"
[ -n "$TOKEN" ] || die "--token or DIY_ORCHESTRATOR_TOKEN is required"
case "$NAME" in *[!A-Za-z0-9_-]*|"") die "--name must be 1 to 12 letters, digits, '-' or '_'" ;; esac
[ "${#NAME}" -le 12 ] || die "--name must be at most 12 characters"
case "$PARENT" in *[!A-Za-z0-9_.:-]*) die "--parent-iface contains unsupported characters" ;; esac
case "$CONSOLE" in *[!A-Za-z0-9.:-]*) die "--console contains unsupported characters" ;; esac
case "$DIR" in *[!A-Za-z0-9/_.:-]*) die "--dir contains unsupported characters" ;; esac

case "$ORCH" in
    https://*) ;;
    http://127.0.0.1|http://127.0.0.1:*|http://localhost|http://localhost:*|http://\[::1\]|http://\[::1\]:*)
        warn "plaintext HTTP is only acceptable on a loopback test" ;;
    *) die "orchestrator URL must be https" ;;
esac
ORCH="${ORCH%/}"

for cmd in git curl python3 systemctl; do
    command -v "$cmd" >/dev/null 2>&1 || die "$cmd is required"
done

if [ -d "$DIR/.git" ]; then
    say "updating $DIR"
    git -C "$DIR" fetch --depth 1 origin "$REF"
    git -C "$DIR" checkout -q FETCH_HEAD
else
    say "cloning $REPO"
    install -d -m 0755 "$(dirname "$DIR")"
    git clone --depth 1 --branch "$REF" "$REPO" "$DIR"
fi

if [ ! -x "$DIR/venv/bin/python" ]; then
    say "creating Python venv"
    python3 -m venv "$DIR/venv" || die "python3 -m venv failed; install python3-venv"
fi
say "installing diy-key requirements"
"$DIR/venv/bin/python" -m pip install --disable-pip-version-check -r "$DIR/diykey/requirements.txt" \
    || die "pip install failed"

say "exchanging enrollment token with $ORCH"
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
INTERVAL="$(jsonstr interval_seconds)"
[ -n "$REPORT_ENDPOINT" ] || die "enrollment response did not include a report endpoint"
[ -n "$REPORT_KEY" ] || die "enrollment response did not include a report key"
[ -n "$CONTROL_KEY" ] || die "enrollment response did not include a control key"
[ -n "$INTERVAL" ] || INTERVAL=30

UNIT="/etc/systemd/system/diy-key-instance-$NAME.service"
if [ ! -f "$UNIT" ]; then
    say "creating diy-key instance $NAME"
    set -- create "$NAME"
    if [ -n "$PARENT" ]; then
        set -- "$@" --parent-iface "$PARENT"
    fi
    (cd "$DIR/diykey" && "$DIR/venv/bin/python" core/instance_manager.py "$@") \
        || [ -f "$UNIT" ] || die "diy-key instance could not be created"
fi

ENV_FILE="$DIR/diykey/instances/$NAME/diykey.env"
install -d -m 0700 "$(dirname "$ENV_FILE")"
umask 077
{
    printf 'DIY_ORCHESTRATOR_ENDPOINT=%s\n' "$REPORT_ENDPOINT"
    printf 'DIY_ORCHESTRATOR_KEY=%s\n' "$REPORT_KEY"
    printf 'DIY_ORCHESTRATOR_CONTROL_KEY=%s\n' "$CONTROL_KEY"
    printf 'DIY_ORCHESTRATOR_INTERVAL=%s\n' "$INTERVAL"
    if [ -n "$CA" ]; then
        printf 'DIY_ORCHESTRATOR_CA=%s\n' "$CA"
    fi
    if [ -n "$CONSOLE" ]; then
        printf 'DIYKEY_CONSOLE_HOST=%s\n' "$CONSOLE"
    fi
} > "$ENV_FILE"
chmod 0600 "$ENV_FILE"
say "wrote orchestrator keys to $ENV_FILE (0600)"

systemctl daemon-reload
systemctl restart "$UNIT" || die "diy-key instance failed to restart"
printf '\n'
say "diy-key instance '$NAME' is installed and enrolled"
printf '    unit   : %s\n' "$UNIT"
printf '    note   : PostgreSQL/pgvector and optional models are separate setup\n'
