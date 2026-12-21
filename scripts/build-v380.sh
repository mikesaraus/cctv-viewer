#!/bin/sh
# Build the patched V380Decoder (upstream pinned commit + patches/v380/*.patch).
#   scripts/build-v380.sh <rid>   -> bin/v380-<rid>/V380Decoder
# rid: osx-arm64, osx-x64, linux-x64, linux-arm64 or linux-arm (32-bit ARMv7).
# Installs the pinned .NET SDK into build/dotnet (Microsoft's dotnet-install.sh,
# pinned commit and checksum) if missing.
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
RID=${1:-}
case "$RID" in osx-arm64|osx-x64|linux-x64|linux-arm64|linux-arm) ;; *) echo "usage: $0 <osx-arm64|osx-x64|linux-x64|linux-arm64|linux-arm>" >&2; exit 2 ;; esac
cd "$ROOT"

REPO=https://github.com/PyanSofyan/V380Decoder
COMMIT=$(tr -d ' \n' < patches/v380/UPSTREAM_COMMIT)
SRC=build/v380src
DOTNET_ROOT=$ROOT/build/dotnet
# The SDK the Mac build used (2026-12-20). Unpinned fallback: --channel 10.0.
DOTNET_SDK=10.0.405
# dotnet-install.sh from dotnet/install-scripts at a fixed commit, checked by
# sha256 (https://dot.net/v1/dotnet-install.sh moves, so it cannot be pinned).
INSTALL_SH_URL=https://raw.githubusercontent.com/dotnet/install-scripts/5147e32300a8e908f5d737c8cff63a76b4b63531/src/dotnet-install.sh
INSTALL_SH_SHA256=082f7685e156738a1b2e2ed8381a621870d4ce8e8c59278034556f05c186eb2e

export DOTNET_CLI_TELEMETRY_OPTOUT=1
export DOTNET_NOLOGO=1
export DOTNET_ROOT
export DOTNET_CLI_HOME="$ROOT/build/dotnet-home"
export DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1
export NUGET_PACKAGES="$ROOT/build/nuget"

# Fresh source at the pinned commit, patches applied in order.
if [ ! -d "$SRC/.git" ]; then
  mkdir -p build
  git clone -q "$REPO" "$SRC"
fi
git -C "$SRC" fetch -q origin 2>/dev/null || true
git -C "$SRC" checkout -q -f "$COMMIT"
git -C "$SRC" reset -q --hard "$COMMIT"
git -C "$SRC" clean -q -fdx
for p in patches/v380/*.patch; do
  echo "applying $p"
  git -C "$SRC" apply "$ROOT/$p"
done

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1
}

# The pinned .NET SDK, local to the repo.
if [ ! -x "$DOTNET_ROOT/dotnet" ] || ! "$DOTNET_ROOT/dotnet" --list-sdks | grep -q "^$DOTNET_SDK "; then
  mkdir -p build
  curl -fsSL "$INSTALL_SH_URL" -o build/dotnet-install.sh
  if [ "$(sha256 build/dotnet-install.sh)" != "$INSTALL_SH_SHA256" ]; then
    echo "build/dotnet-install.sh: checksum mismatch, not running it" >&2
    exit 1
  fi
  sh build/dotnet-install.sh --version "$DOTNET_SDK" --install-dir "$DOTNET_ROOT" --no-path
fi

"$DOTNET_ROOT/dotnet" publish "$SRC/V380Decoder.csproj" -c Release -r "$RID" --self-contained \
  -o "bin/v380-$RID" -nologo
echo "OK bin/v380-$RID/V380Decoder"
