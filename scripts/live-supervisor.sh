#!/usr/bin/env bash
# Keep the loopback dev orchestrator and its LAN relay alive. This is for the
# development instance, not a production deployment; it deliberately uses the
# no-auth flag and binds the relay to every interface like the old hand-started
# process did.
set -u

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN="${DIY_ORCH_BIN:-$ROOT/build/diyorchestrator-live}"
RELAY_BIN="${DIY_ORCH_RELAY_BIN:-$ROOT/build/diyorchestrator-relay}"
STATE="${DIY_ORCH_STATE:-${XDG_STATE_HOME:-$HOME/.local/state}/diy-orchestrator/live}"
LISTEN="${DIY_ORCH_LISTEN:-127.0.0.1:8097}"
RELAY="${DIY_ORCH_RELAY:-0.0.0.0:8099}"
PUBLIC_URL="${DIY_ORCH_PUBLIC_URL:-http://127.0.0.1:8099}"
LOG="$STATE/supervisor.log"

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

  auth_args=()
  if [ "${DIY_ORCH_DEV_NO_AUTH:-0}" = "1" ]; then
    auth_args=(-dev-insecure-no-auth)
  fi
  host_args=()
  if [ -n "${DIY_ORCH_HOST_BIN_DIR:-}" ]; then
    host_args=(-host-bin-dir "$DIY_ORCH_HOST_BIN_DIR")
  fi
  "$BIN" "${auth_args[@]}" "${host_args[@]}" -listen "$LISTEN" -state-dir "$STATE" \
    -public-url "$PUBLIC_URL" >>"$LOG" 2>&1 &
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
