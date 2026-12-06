#!/usr/bin/env bash
# Keep the loopback dev orchestrator and its LAN relay alive. This is for the
# development instance, not a production deployment. The orchestrator always
# requires the local administrator login. The relay listens on every interface
# but only forwards private and loopback clients.
#
# DIY_ORCH_PUBLIC_URL is required: it is the address devices use to reach the
# relay. An http:// URL on the LAN also needs DIY_ORCH_ALLOW_PLAINTEXT=1, which
# passes -allow-plaintext and makes generated install commands opt in too. Do
# not set it on a network you do not trust: keys and code travel unencrypted.
set -u

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN="${DIY_ORCH_BIN:-$ROOT/build/diyorchestrator-live}"
RELAY_BIN="${DIY_ORCH_RELAY_BIN:-$ROOT/build/diyorchestrator-relay}"
STATE="${DIY_ORCH_STATE:-${XDG_STATE_HOME:-$HOME/.local/state}/diy-orchestrator/live}"
LISTEN="${DIY_ORCH_LISTEN:-127.0.0.1:8097}"
RELAY="${DIY_ORCH_RELAY:-0.0.0.0:8099}"
PUBLIC_URL="${DIY_ORCH_PUBLIC_URL:-}"
LOG="$STATE/supervisor.log"

if [ -z "$PUBLIC_URL" ]; then
  echo "supervisor: set DIY_ORCH_PUBLIC_URL to the URL devices use, e.g. http://192.0.2.10:8099" >&2
  exit 2
fi

mkdir -p "$STATE"
echo "supervisor: binary=$BIN state=$STATE listen=$LISTEN relay=$RELAY" >>"$LOG"

app=""
relay=""
stop() {
  trap - TERM INT EXIT
  [ -n "$relay" ] && kill "$relay" 2>/dev/null || true
  [ -n "$app" ] && kill "$app" 2>/dev/null || true
  wait "$relay" "$app" 2>/dev/null || true
  exit 0
}
trap stop TERM INT EXIT

while true; do
  if [ ! -x "$BIN" ]; then
    echo "supervisor: missing executable $BIN" >>"$LOG"
    sleep 5
    continue
  fi
  if [ ! -x "$RELAY_BIN" ]; then
    echo "supervisor: missing executable $RELAY_BIN" >>"$LOG"
    sleep 5
    continue
  fi

  plain_args=()
  if [ "${DIY_ORCH_ALLOW_PLAINTEXT:-0}" = "1" ]; then
    plain_args=(-allow-plaintext)
  fi
  host_args=()
  if [ -n "${DIY_ORCH_HOST_BIN_DIR:-}" ]; then
    host_args=(-host-bin-dir "$DIY_ORCH_HOST_BIN_DIR")
  fi
  disable_args=()
  if [ -n "${DIY_ORCH_DISABLE_INTEGRATIONS:-}" ]; then
    disable_args=(-disable-integrations "$DIY_ORCH_DISABLE_INTEGRATIONS")
  fi
  integration_args=()
  if [ -n "${DIY_ORCH_INTEGRATION_DIR:-}" ]; then
    integration_args=(-integration-dir "$DIY_ORCH_INTEGRATION_DIR")
  fi
  "$BIN" "${plain_args[@]}" "${host_args[@]}" "${disable_args[@]}" "${integration_args[@]}" \
    -listen "$LISTEN" -state-dir "$STATE" -public-url "$PUBLIC_URL" >>"$LOG" 2>&1 &
  app=$!

  "$RELAY_BIN" -listen "$RELAY" -target "$LISTEN" >>"$LOG" 2>&1 &
  relay=$!

  wait -n "$app" "$relay"
  rc=$?
  echo "supervisor: child exited rc=$rc at $(date -u +%FT%TZ); restarting" >>"$LOG"
  kill "$app" "$relay" 2>/dev/null || true
  wait "$app" "$relay" 2>/dev/null || true
  sleep 2
done
