#!/bin/sh
# Build the static diy-host release assets consumed by install/diy-host.sh.
# macOS is intentionally not built yet; the stats collector is Linux-only.
set -eu

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
OUT="${1:-$(dirname "$ROOT")/build}"
mkdir -p "$OUT"

build() {
    name="$1"
    goarch="$2"
    goarm="${3:-}"
    echo "building $name"
    if [ -n "$goarm" ]; then
        CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" GOARM="$goarm" \
            go build -trimpath -o "$OUT/$name" "$ROOT/cmd/diy-host"
    else
        CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" \
            go build -trimpath -o "$OUT/$name" "$ROOT/cmd/diy-host"
    fi
    (cd "$OUT" && sha256sum "$name" > "$name.sha256")
}

build diy-host-linux-amd64 amd64
build diy-host-linux-arm64 arm64
build diy-host-linux-armv7 arm 7

# TODO: macOS host support is not implemented. The Linux stats collector uses
# procfs, sysfs and syscall.Statfs; add a darwin implementation before
# publishing diy-host-darwin-amd64 / diy-host-darwin-arm64 assets.
