#!/bin/sh
# Stand-in for V380Decoder: ignores its arguments and writes a raw H.265
# (Annex-B) test pattern to stdout, like the decoder's --output video mode.
# -g 24: a keyframe every 2 s; go2rtc starts each new viewer of a running
# stream at a keyframe (libx265's default interval is ~21 s here).
# Env: FFMPEG (default ffmpeg on the PATH, must have libx265).
FFMPEG=${FFMPEG:-ffmpeg}
exec "$FFMPEG" -hide_banner -loglevel error -re -f lavfi -i testsrc2=size=640x720:rate=12 \
  -c:v libx265 -preset ultrafast -tune zerolatency -g 24 -f hevc -
