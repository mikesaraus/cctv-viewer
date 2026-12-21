#!/bin/sh
# A fake Tapo camera for development: a second go2rtc serving a test pattern
# over RTSP on 127.0.0.1:18554 (paths stream1, stream2) with the fake login
# fakeuser/fakepass. Matches cameras.dev.conf "fake-tapo ... port=18554".
# Runs in the foreground; Ctrl-C stops it. Needs scripts/fetch-go2rtc.sh first.
# Env: FFMPEG (default ffmpeg on the PATH, must have libx264), GO2RTC.
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
FFMPEG=${FFMPEG:-ffmpeg}
GO2RTC=${GO2RTC:-$ROOT/bin/go2rtc-darwin_arm64/go2rtc}
CONF="$ROOT/build/fake-camera.yaml"

"$FFMPEG" -hide_banner -encoders 2>/dev/null | grep -q libx264 || {
  echo "$FFMPEG has no libx264 (set FFMPEG, or brew install ffmpeg)" >&2; exit 1; }

SRC="exec:$FFMPEG -re -f lavfi -i testsrc2=size=640x360:rate=15 -c:v libx264 -preset ultrafast -tune zerolatency -g 30 -f rtsp {output}"

mkdir -p "$ROOT/build"
cat > "$CONF" <<YAML
api:
  listen: 127.0.0.1:11984
rtsp:
  listen: 127.0.0.1:18554
  username: fakeuser
  password: fakepass
webrtc:
  listen: ""
streams:
  stream2: $SRC
  stream1: $SRC
YAML

exec "$GO2RTC" -config "$CONF"
