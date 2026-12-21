#!/bin/sh
# Build the web page and the gateway (the page is built into the binary).
#   scripts/build.sh                 -> bin/cctv-viewer, for this machine
#   scripts/build.sh linux-amd64     -> bin/cctv-viewer-linux-amd64 (64-bit PC / server)
#   scripts/build.sh linux-arm64     -> bin/cctv-viewer-linux-arm64 (64-bit ARM: Raspberry Pi 4/5 on a 64-bit OS)
#   scripts/build.sh linux-arm       -> bin/cctv-viewer-linux-arm   (32-bit ARMv7: Raspberry Pi 2/3, Orange Pi One)
# ("mac" and "pi" are older names for native and linux-arm.)
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
TARGET=${1:-native}
case "$TARGET" in
  mac) TARGET=native ;;
  pi) TARGET=linux-arm ;;
esac
case "$TARGET" in native|linux-amd64|linux-arm64|linux-arm) ;; *) echo "usage: $0 [native|linux-amd64|linux-arm64|linux-arm]" >&2; exit 2 ;; esac
cd "$ROOT"

if [ -f web/package.json ]; then
  # WEB_CI=missing (run-mac.sh): install only when node_modules is absent
  if [ "${WEB_CI:-always}" = always ] || [ ! -d web/node_modules ]; then (cd web && npm ci); fi
  (cd web && npm run build)
  # vite empties web/dist; keep the placeholder the Go embed and git rely on
  : > web/dist/.gitkeep
else
  echo "note: web/package.json not found, skipping the web build"
fi

case "$TARGET" in
  native)      OUT=bin/cctv-viewer; go build -o "$OUT" ./cmd/cctv-viewer ;;
  linux-amd64) OUT=bin/cctv-viewer-$TARGET; CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o "$OUT" ./cmd/cctv-viewer ;;
  linux-arm64) OUT=bin/cctv-viewer-$TARGET; CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o "$OUT" ./cmd/cctv-viewer ;;
  linux-arm)   OUT=bin/cctv-viewer-$TARGET; CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -o "$OUT" ./cmd/cctv-viewer ;;
esac
echo "OK $OUT"
