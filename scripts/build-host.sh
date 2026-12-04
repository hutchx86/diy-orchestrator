#!/bin/sh
# Build the static diy-host release assets consumed by install/diy-host.sh.
set -eu

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
OUT="${1:-$(dirname "$ROOT")/build}"
mkdir -p "$OUT"

build() {
    name="$1"
    goos="$2"
    goarch="$3"
    goarm="${4:-}"
    echo "building $name"
    if [ -n "$goarm" ]; then
        CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" GOARM="$goarm" \
            go build -trimpath -o "$OUT/$name" "$ROOT/cmd/diy-host"
    else
        CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
            go build -trimpath -o "$OUT/$name" "$ROOT/cmd/diy-host"
    fi
    (cd "$OUT" && sha256sum "$name" > "$name.sha256")
}

build diy-host-linux-amd64 linux amd64
build diy-host-linux-arm64 linux arm64
build diy-host-linux-armv7 linux arm 7
build diy-host-darwin-amd64 darwin amd64
build diy-host-darwin-arm64 darwin arm64
