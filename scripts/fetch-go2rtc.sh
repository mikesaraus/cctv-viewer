#!/bin/sh
# Download the pinned go2rtc release into bin/go2rtc-<platform>/go2rtc,
# verifying its sha256.
#   scripts/fetch-go2rtc.sh <darwin_arm64|darwin_amd64|linux_amd64|linux_arm64|linux_arm>
set -eu

VERSION=v1.11.0
case "${1:-}" in
  darwin_arm64) SHA=9f05e7997efe15305b4287894925d0c422a3b98b685f741be711f265d509dbaf ;;
  darwin_amd64) SHA=b9103d0c3e1f95c08a6284dc37814acc7145460665f1876f6cf898f2b6ec9e89 ;;
  linux_amd64)  SHA=74935ae97526ed80380acb4e494f9f9799e7921f2bfd7393d0562df590f2b5ed ;;
  linux_arm64)  SHA=c0d8a9398ec4e2b2ebf0c3de8b0e86545e2bc29bdd9344a41ecd05866ae063c1 ;;
  linux_arm)    SHA=56a384dff2716f3079c02e423f2878faaba0d62b50178773b93885668a9ded12 ;;
  *) echo "usage: $0 <darwin_arm64|darwin_amd64|linux_amd64|linux_arm64|linux_arm>" >&2; exit 2 ;;
esac
PLATFORM=$1

ROOT=$(cd "$(dirname "$0")/.." && pwd)
DEST="$ROOT/bin/go2rtc-$PLATFORM"
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

TARBALL="$TMP/go2rtc_$PLATFORM.tar.gz"
curl -fsSL -o "$TARBALL" \
  "https://github.com/AlexxIT/go2rtc/releases/download/$VERSION/go2rtc_$PLATFORM.tar.gz"

if command -v sha256sum >/dev/null 2>&1; then GOT=$(sha256sum "$TARBALL" | cut -d' ' -f1); else GOT=$(shasum -a 256 "$TARBALL" | cut -d' ' -f1); fi
if [ "$GOT" != "$SHA" ]; then
  echo "sha256 mismatch for go2rtc_$PLATFORM.tar.gz: got $GOT, want $SHA" >&2
  exit 1
fi

# The archive holds a single binary named go2rtc_<platform>.
mkdir -p "$TMP/x"
tar -xzf "$TARBALL" -C "$TMP/x" "go2rtc_$PLATFORM"
mkdir -p "$DEST"
mv "$TMP/x/go2rtc_$PLATFORM" "$DEST/go2rtc"
chmod 755 "$DEST/go2rtc"
echo "OK go2rtc $VERSION $PLATFORM -> bin/go2rtc-$PLATFORM/go2rtc"
