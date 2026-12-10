#!/usr/bin/env bash
# Keep the development orchestrator alive. All runtime settings come from the
# .env file named by DIY_ORCH_CONFIG; the binary has no flags. There is no
# relay: the app binds the address in the file and its plaintext guard limits
# clients to loopback, private, link-local and CGNAT ranges.
set -u
umask 077

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN="${DIY_ORCH_BIN:-$ROOT/build/diyorchestrator-live}"
CONFIG="${DIY_ORCH_CONFIG:-$ROOT/../build/orchestrator.env}"
if [ ! -f "$CONFIG" ]; then
  CONFIG="/etc/diy-orchestrator/env"
fi
if [ ! -f "$CONFIG" ]; then
  echo "supervisor: missing config file; set DIY_ORCH_CONFIG" >&2
  exit 2
fi

STATE="$(sed -n 's/^DIY_ORCH_STATE_DIR=//p' "$CONFIG" | tail -n 1)"
STATE="${STATE%\"}"
STATE="${STATE#\"}"
STATE="${STATE:-${XDG_STATE_HOME:-$HOME/.local/state}/diy-orchestrator}"
LOG="$STATE/supervisor.log"
export DIY_ORCH_CONFIG="$CONFIG"

mkdir -p "$STATE"
chmod 0700 "$STATE"
touch "$LOG"
chmod 0600 "$LOG"
echo "supervisor: binary=$BIN config=$CONFIG state=$STATE" >>"$LOG"

app=""
stop() {
  trap - TERM INT EXIT
  [ -n "$app" ] && kill "$app" 2>/dev/null || true
  wait "$app" 2>/dev/null || true
  exit 0
}
trap stop TERM INT EXIT

while true; do
  if [ ! -x "$BIN" ]; then
    echo "supervisor: missing executable $BIN" >>"$LOG"
    sleep 5
    continue
  fi

  "$BIN" >>"$LOG" 2>&1 &
  app=$!

  wait "$app"
  rc=$?
  echo "supervisor: app exited rc=$rc at $(date -u +%FT%TZ); restarting" >>"$LOG"
  kill "$app" 2>/dev/null || true
  wait "$app" 2>/dev/null || true
  sleep 2
done
