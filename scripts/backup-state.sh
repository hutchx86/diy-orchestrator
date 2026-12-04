#!/bin/sh
# Archive a stopped diy-orchestrator state directory. The pepper, session key,
# projects, reports and SQLite sidecars are all included, so a restore keeps
# existing keys working.
set -eu

state="${1:?usage: backup-state.sh STATE_DIR ARCHIVE.tar.gz}"
archive="${2:?usage: backup-state.sh STATE_DIR ARCHIVE.tar.gz}"

[ -d "$state" ] || { echo "state directory not found: $state" >&2; exit 1; }
case "$archive" in
    /*) ;;
    *) archive="$(pwd)/$archive" ;;
esac

umask 077
parent="$(dirname "$state")"
name="$(basename "$state")"
tar -C "$parent" -czf "$archive" "$name"
chmod 0600 "$archive"
printf 'wrote %s\n' "$archive"
