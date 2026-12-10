#!/bin/sh
# Build the integration manifests and sidecar binaries into one directory.
# Usage: scripts/build-integrations.sh OUT [GOOS] [GOARCH]
set -eu

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
OUT="${1:?usage: scripts/build-integrations.sh OUT [GOOS] [GOARCH]}"
GOOS="${2:-$(go env GOOS)}"
GOARCH="${3:-$(go env GOARCH)}"

rm -rf "$OUT"
mkdir -p "$OUT"

for src in "$ROOT"/integrations/manifests/*; do
    [ -d "$src" ] || continue
    kind="$(basename "$src")"
    dest="$OUT/$kind"
    mkdir -p "$dest"
    cp "$src/integration.json" "$dest/integration.json"
    if [ -f "$src/install.sh" ]; then
        cp "$src/install.sh" "$dest/install.sh"
        chmod 0755 "$dest/install.sh"
    fi
done

build_plugin() {
    kind="$1"
    command="$2"
    CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" \
        go build -trimpath -o "$OUT/$kind/$command" "$ROOT/cmd/$command"
}

build_plugin diy-key diy-key-plugin
build_plugin diy-port diy-port-plugin
build_plugin diy-sdwan diy-sdwan-plugin

echo "integrations: $OUT ($GOOS/$GOARCH)"
