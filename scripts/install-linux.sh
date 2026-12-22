#!/bin/sh
# Install CCTV Viewer as a systemd service on Linux, or update an install.
#
#   scripts/install-linux.sh [options]
#
# Run it from the repository, or from a copy holding scripts/ and the bin/
# files for this machine. Anything missing from bin/ is built or downloaded
# first, as the user running the script. Then, as root (it asks sudo), it
# installs:
#   /opt/cctv-viewer/                         the programs
#   /etc/systemd/system/cctv-viewer.service   the service, enabled at boot
#   user "cctv", home /var/lib/cctv-viewer    settings (.config/cctv-viewer) and log
# and starts the service. Running it again updates the programs, keeps the
# settings, and keeps the options below unless you give them again.
#
# Options:
#   --settings-from CIDRS  networks that may change settings, comma-separated,
#                          e.g. 192.168.1.0/24 (default: the previous install's,
#                          else this machine's network, asked when run in a terminal)
#   --full-from CIDRS      networks that may use more than the public view; anyone
#                          else gets only /public. Comma-separated, e.g.
#                          192.168.1.0/24, or "all" for no limit (default: the
#                          previous install's, else all)
#   --port N               the page's port (default 8090)
#   --memory SIZE          memory cap for the whole service, systemd MemoryMax
#                          (default 512M)
#   --no-v380, --v380      without or with V380 support (default: with, or as before)
#   --build                rebuild the gateway and the V380 decoder
#   --no-build             install the files in bin/ as they are
#   -h, --help
#
# Without --build, the gateway is rebuilt when its sources are newer than
# bin/ (after a git pull), and the decoder when patches/v380 is.
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
NAME=cctv-viewer
UNIT=/etc/systemd/system/$NAME.service
OPT=/opt/$NAME
SVC_USER=cctv
DATA=/var/lib/$NAME
MARK="# Written by scripts/install-linux.sh."

die() { echo "install-linux: $*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }
usage() { sed -n '2,/^set -eu/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'; }

FROM='' FULL='' PORT='' MEMORY='' V380='' BUILD=auto
while [ $# -gt 0 ]; do
  case $1 in
    --settings-from|--full-from|--port|--memory)
      [ $# -ge 2 ] || die "$1 needs a value"
      case $1 in --settings-from) FROM=$2 ;; --full-from) FULL=$2 ;; --port) PORT=$2 ;; --memory) MEMORY=$2 ;; esac
      shift ;;
    --settings-from=*) FROM=${1#*=} ;;
    --full-from=*) FULL=${1#*=} ;;
    --port=*) PORT=${1#*=} ;;
    --memory=*) MEMORY=${1#*=} ;;
    --no-v380) V380=0 ;;
    --v380) V380=1 ;;
    --build) BUILD=always ;;
    --no-build) BUILD=never ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1 (see --help)" ;;
  esac
  shift
done

[ "$(uname -s)" = Linux ] || die "this is for Linux; on a Mac use scripts/install-macos.sh"
[ -d /run/systemd/system ] || die "systemd isn't running here: use Docker, or run it by hand (docs/install.md)"

# This machine's CPU -> the build.sh target, the go2rtc platform and the .NET rid.
arm32() { T=linux-arm P=linux_arm R=linux-arm; }
case $(uname -m) in
  x86_64|amd64) T=linux-amd64 P=linux_amd64 R=linux-x64 ;;
  aarch64|arm64)
    # a 64-bit kernel can run a 32-bit system (Raspberry Pi OS 32-bit)
    if [ "$(getconf LONG_BIT 2>/dev/null)" = 32 ]; then arm32; else T=linux-arm64 P=linux_arm64 R=linux-arm64; fi ;;
  armv7*|armv8l) arm32 ;;
  *) die "unsupported CPU $(uname -m): CCTV Viewer runs on x86-64, 64-bit ARM and 32-bit ARMv7" ;;
esac
GW=$ROOT/bin/$NAME-$T
G2=$ROOT/bin/go2rtc-$P/go2rtc
DECDIR=$ROOT/bin/v380-$R

# V380 support: as asked, else as the previous install had it, else on.
if [ -z "$V380" ]; then
  if [ -f "$UNIT" ] && ! grep -q -- '-decoder' "$UNIT"; then V380=0; else V380=1; fi
fi

# newer_than FILE DIR...: true if a file under DIR... is newer than FILE.
newer_than() {
  f=$1; shift
  for d in "$@"; do
    [ -e "$ROOT/$d" ] || continue
    [ -n "$(find "$ROOT/$d" -newer "$f" ! -path '*/node_modules/*' ! -path '*/dist/*' -print 2>/dev/null | head -n1)" ] && return 0
  done
  return 1
}

# ---- 1. Build or download what is missing (as the user running this) ----
if [ "$BUILD" != never ]; then
  why=
  if [ "$BUILD" = always ]; then why="rebuilding"
  elif [ ! -x "$GW" ]; then why="missing"
  elif newer_than "$GW" cmd internal web/src web/index.html web/package.json go.mod go.sum; then why="its sources changed"
  fi
  if [ -n "$why" ]; then
    if have go && have npm && [ -f "$ROOT/scripts/build.sh" ] && [ -d "$ROOT/cmd" ]; then
      echo "== the gateway ($why): scripts/build.sh $T"
      sh "$ROOT/scripts/build.sh" "$T"
    elif [ -x "$GW" ]; then
      echo "note: the gateway's sources are newer than bin/$NAME-$T, but Go and Node.js aren't here to rebuild it; installing it as it is"
    else
      die "bin/$NAME-$T is missing and Go and Node.js aren't installed here.
Build it on another computer (scripts/build.sh $T), copy bin/ here and run this again: see docs/install.md."
    fi
  fi

  if [ ! -x "$G2" ]; then
    have curl && have tar || die "bin/go2rtc-$P/go2rtc is missing; downloading it needs curl and tar"
    echo "== go2rtc: scripts/fetch-go2rtc.sh $P"
    sh "$ROOT/scripts/fetch-go2rtc.sh" "$P"
  fi

  if [ "$V380" = 1 ]; then
    why=
    if [ "$BUILD" = always ]; then why="rebuilding"
    elif [ ! -x "$DECDIR/V380Decoder" ]; then why="missing"
    elif newer_than "$DECDIR/V380Decoder" patches/v380; then why="its patches changed"
    fi
    if [ -n "$why" ]; then
      [ -f "$ROOT/scripts/build-v380.sh" ] && have git && have curl \
        || die "bin/v380-$R is missing; building it needs git and curl (or install without V380 cameras: --no-v380)"
      echo "== the V380 decoder ($why): scripts/build-v380.sh $R (downloads .NET into build/, takes a while)"
      sh "$ROOT/scripts/build-v380.sh" "$R"
    fi
  fi
fi

[ -x "$GW" ] || die "missing bin/$NAME-$T (scripts/build.sh $T)"
[ -x "$G2" ] || die "missing bin/go2rtc-$P/go2rtc (scripts/fetch-go2rtc.sh $P)"
[ "$V380" = 0 ] || [ -x "$DECDIR/V380Decoder" ] \
  || die "missing bin/v380-$R/V380Decoder (scripts/build-v380.sh $R), or install without V380 cameras: --no-v380"

# ---- 2. Install, as root ----
if [ "$(id -u)" != 0 ]; then
  have sudo || die "run this as root"
  echo "== installing (needs sudo)"
  if [ "$V380" = 1 ]; then v=--v380; else v=--no-v380; fi
  exec sudo sh "$0" --no-build $v ${FROM:+--settings-from "$FROM"} ${FULL:+--full-from "$FULL"} ${PORT:+--port "$PORT"} ${MEMORY:+--memory "$MEMORY"}
fi

detect_network() {
  have ip || return 0
  dev=$(ip -4 route show default 2>/dev/null | sed -n 's/.* dev \([^ ]*\).*/\1/p' | head -n1)
  [ -n "$dev" ] || return 0
  ip -4 route show dev "$dev" scope link 2>/dev/null | awk '$1 ~ /\// { print $1; exit }'
}

# Options not given: keep the previous install's, else the defaults.
if [ -f "$UNIT" ]; then
  [ -n "$FROM" ] || FROM=$(sed -n 's/.*-settings-from[ =]\([^ \\]*\).*/\1/p' "$UNIT" | head -n1)
  [ -n "$FULL" ] || FULL=$(sed -n 's/.*-full-from[ =]\([^ \\]*\).*/\1/p' "$UNIT" | head -n1)
  [ -n "$PORT" ] || PORT=$(sed -n 's/.*-listen[ =][^ \\]*:\([0-9][0-9]*\).*/\1/p' "$UNIT" | head -n1)
  [ -n "$MEMORY" ] || MEMORY=$(sed -n 's/^MemoryMax=//p' "$UNIT" | head -n1)
fi
FULL=${FULL:-all}
PORT=${PORT:-8090}
MEMORY=${MEMORY:-512M}
if [ -z "$FROM" ]; then
  guess=$(detect_network)
  if [ -t 0 ]; then
    echo "Which networks may change settings and do the first-time setup? (This machine always may.)"
    printf 'Networks, comma-separated [%s]: ' "${guess:-none found}"
    read -r ans
    FROM=${ans:-$guess}
  else
    FROM=$guess
  fi
  [ -n "$FROM" ] || die "couldn't tell this machine's network; give it: --settings-from 192.168.1.0/24"
fi

case $PORT in ''|*[!0-9]*) die "--port: not a number: $PORT" ;; esac
[ "$PORT" -ge 1 ] && [ "$PORT" -le 65535 ] || die "--port: out of range: $PORT"
case $FROM in *[!0-9A-Fa-f:./,]*) die "--settings-from: not a list of networks like 192.168.1.0/24: $FROM" ;; esac
case $FULL in all) ;; ''|*[!0-9A-Fa-f:./,]*) die "--full-from: not \"all\" or a list of networks like 192.168.1.0/24: $FULL" ;; esac
case $MEMORY in infinity) ;; ''|*[!0-9KMGT%]*) die "--memory: use a size like 512M: $MEMORY" ;; esac

# The service user; its home holds the settings and the log.
if ! id -u "$SVC_USER" >/dev/null 2>&1; then
  NOLOGIN=/usr/sbin/nologin
  [ -x "$NOLOGIN" ] || NOLOGIN=/sbin/nologin
  echo "== adding the system user $SVC_USER (home $DATA)"
  useradd --system --user-group --create-home --home-dir "$DATA" --shell "$NOLOGIN" "$SVC_USER"
fi
DATA=$(getent passwd "$SVC_USER" | cut -d: -f6)
SVC_GROUP=$(id -gn "$SVC_USER")
install -d -m 700 -o "$SVC_USER" -g "$SVC_GROUP" "$DATA"

if systemctl is-active --quiet "$NAME"; then
  echo "== stopping $NAME"
  systemctl stop "$NAME"
fi

# put SRC DEST: copy through a temporary name, so a running copy is never overwritten in place.
put() { install -m 755 "$1" "$2.new" && mv -f "$2.new" "$2"; }
echo "== installing the programs in $OPT"
install -d -m 755 "$OPT"
put "$GW" "$OPT/$NAME"
put "$G2" "$OPT/go2rtc"
rm -rf "$OPT/v380" "$OPT/v380.new"
if [ "$V380" = 1 ]; then
  cp -R "$DECDIR" "$OPT/v380.new"
  chown -R root:root "$OPT/v380.new"
  chmod -R u+rwX,go+rX,go-w "$OPT/v380.new"
  mv "$OPT/v380.new" "$OPT/v380"
fi

# The licenses travel with the programs.
for f in LICENSE THIRD-PARTY-NOTICES.md; do
  [ ! -f "$ROOT/$f" ] || install -m 644 "$ROOT/$f" "$OPT/$f"
done
rm -rf "$OPT/licenses"
[ ! -d "$ROOT/licenses" ] || { cp -R "$ROOT/licenses" "$OPT/licenses" && chown -R root:root "$OPT/licenses" && chmod -R u+rwX,go+rX,go-w "$OPT/licenses"; }

TMPUNIT=$(mktemp)
trap 'rm -f "$TMPUNIT"' EXIT
{
  echo "$MARK Running it again rewrites this"
  echo "# file and keeps -settings-from, -full-from, -listen, MemoryMax and V380 support."
  echo "[Unit]"
  echo "Description=CCTV Viewer"
  echo "After=network-online.target"
  echo "Wants=network-online.target"
  echo
  echo "[Service]"
  echo "User=$SVC_USER"
  echo "Group=$SVC_GROUP"
  echo "ExecStart=$OPT/$NAME serve \\"
  echo "  -go2rtc $OPT/go2rtc \\"
  [ "$V380" = 0 ] || echo "  -decoder $OPT/v380/V380Decoder \\"
  echo "  -listen :$PORT \\"
  if [ "$FULL" = all ]; then
    echo "  -settings-from $FROM"
  else
    echo "  -settings-from $FROM \\"
    echo "  -full-from $FULL"
  fi
  [ "$V380" = 0 ] || echo "Environment=DOTNET_SYSTEM_GLOBALIZATION_INVARIANT=1"
  echo "Restart=on-failure"
  echo "RestartSec=5"
  echo "# stop the gateway first, so it can close the camera connections cleanly"
  echo "KillMode=mixed"
  echo "TimeoutStopSec=20"
  echo "MemoryMax=$MEMORY"
  echo "NoNewPrivileges=yes"
  echo "ProtectSystem=strict"
  echo "ProtectHome=yes"
  echo "ReadWritePaths=$DATA"
  echo "PrivateTmp=yes"
  echo
  echo "[Install]"
  echo "WantedBy=multi-user.target"
} > "$TMPUNIT"
if [ -f "$UNIT" ] && ! grep -qF "$MARK" "$UNIT" && ! cmp -s "$UNIT" "$TMPUNIT"; then
  cp "$UNIT" "$UNIT.bak"
  echo "note: your own $UNIT is saved as $UNIT.bak"
fi
install -m 644 "$TMPUNIT" "$UNIT"

echo "== starting $NAME"
systemctl daemon-reload
systemctl enable --quiet "$NAME"
systemctl restart "$NAME"

# Wait for the page.
up=0 i=0
while [ $i -lt 30 ]; do
  sleep 1
  i=$((i + 1))
  if have curl; then
    curl -fsS -o /dev/null --max-time 2 "http://127.0.0.1:$PORT/" 2>/dev/null && { up=1; break; }
  elif have wget; then
    wget -q -O /dev/null -T 2 "http://127.0.0.1:$PORT/" 2>/dev/null && { up=1; break; }
  elif [ $i -ge 3 ]; then
    systemctl is-active --quiet "$NAME" && { up=1; break; }
  fi
done
if [ $up = 0 ]; then
  systemctl --no-pager status "$NAME" -n 30 || true
  die "the service didn't come up on port $PORT; see the log above (journalctl -u $NAME)"
fi

ADDR=
have ip && ADDR=$(ip -4 route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p' | head -n1)
[ -n "$ADDR" ] || ADDR=$(hostname -I 2>/dev/null | awk '{ print $1 }')
# An update keeps the page password, cameras and layouts: say so, rather than
# send the reader to a first-time setup the page won't offer.
NEXT="Next: open that page from a device on $FROM, choose the page
  password, then add your cameras in Settings."
grep -q '^PAGE_PASSWORD_HASH=.' "$DATA/.config/$NAME/secrets.env" 2>/dev/null \
  && NEXT="Updated: the page password, cameras and layouts are kept."
cat <<EOF

CCTV Viewer is running and starts at boot: http://${ADDR:-<this machine>}:$PORT
  $NEXT
  Log:       journalctl -u $NAME -f
  Settings:  $DATA/.config/$NAME (back this folder up)
  Update:    git pull, then run this script again
  Remove:    scripts/uninstall-linux.sh (keeps the settings unless --purge)
EOF
if have ufw && ufw status 2>/dev/null | grep -q '^Status: active'; then
  echo "  Firewall: ufw is on; let other devices in with: sudo ufw allow $PORT/tcp"
elif have firewall-cmd && firewall-cmd --state >/dev/null 2>&1; then
  echo "  Firewall: firewalld is on; let other devices in with:"
  echo "            sudo firewall-cmd --permanent --add-port=$PORT/tcp && sudo firewall-cmd --reload"
fi
