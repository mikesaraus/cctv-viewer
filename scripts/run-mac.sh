#!/bin/sh
# Build and run the gateway on the Mac. --dev uses the fake cameras
# (a copy of cameras.dev.conf in build/run-dev, fake V380 decoder, build/dev-secrets.env).
# Without --dev the camera list and secrets live in ~/.config/cctv-viewer
# (created on first start; set the page password in the browser).
# --dev listens on 127.0.0.1:8091 with go2rtc on 21984/21985/28554, so it never
# meets a real service on :8090/1984/1985/8554. The log goes to stderr and to
# cctv-viewer.log in the run directory (build/run-dev, or
# ~/Library/Caches/cctv-viewer without --dev).
#   scripts/run-mac.sh [--dev]
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
WEB_CI=missing sh scripts/build.sh native

GO2RTC=$ROOT/bin/go2rtc-darwin_arm64/go2rtc
[ -x "$GO2RTC" ] || { echo "missing $GO2RTC (run scripts/fetch-go2rtc.sh darwin_arm64)" >&2; exit 1; }

case "${1:-}" in
  --dev)
    mkdir -p build/run-dev
    chmod 700 build  # holds dev-secrets.env; the gateway insists on a private directory
    chmod 700 build/run-dev
    # Settings saves rewrite the camera list: work on a copy, never the tracked file.
    if [ ! -e build/run-dev/cameras.conf ]; then
      (umask 077; cp cameras.dev.conf build/run-dev/cameras.conf)
      chmod 600 build/run-dev/cameras.conf
    fi
    exec bin/cctv-viewer serve -config build/run-dev/cameras.conf \
      -secrets build/dev-secrets.env -go2rtc "$GO2RTC" \
      -decoder "$ROOT/scripts/fake-v380-decoder.sh" -run-dir build/run-dev \
      -listen 127.0.0.1:8091 -go2rtc-api 127.0.0.1:21984 -go2rtc-v380-api 127.0.0.1:21985 \
      -go2rtc-rtsp 127.0.0.1:28554
    ;;
  "")
    exec bin/cctv-viewer serve -go2rtc "$GO2RTC" \
      -decoder "$ROOT/bin/v380-osx-arm64/V380Decoder"
    ;;
  *) echo "usage: $0 [--dev]" >&2; exit 2 ;;
esac
