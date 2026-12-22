#!/bin/sh
# Install CCTV Viewer on a Mac as a background service for your user (a launchd
# agent: starts when you log in, restarts if it crashes), or update an install.
# No sudo needed.
#
#   scripts/install-macos.sh [options] [-- more cctv-viewer serve flags]
#
# It builds or downloads anything missing from bin/, then installs:
#   ~/.local/share/cctv-viewer/                  the programs
#   ~/Library/LaunchAgents/local.cctv-viewer.plist
# Settings stay in ~/.config/cctv-viewer (or --config-dir), the log in
# ~/Library/Caches/cctv-viewer/cctv-viewer.log. Running it again updates the
# programs and keeps the options below unless you give them again (flags after
# -- are not kept: give them again).
#
# Options:
#   --settings-from CIDRS  networks that may change settings, comma-separated,
#                          e.g. 192.168.1.0/24 (default: the previous install's,
#                          else this Mac's network)
#   --full-from CIDRS      networks that may use more than the public view; anyone
#                          else gets only /public. Comma-separated, e.g.
#                          192.168.1.0/24, or "all" for no limit (default: the
#                          previous install's, else all)
#   --port N               the page's port (default 8090)
#   --config-dir DIR       the settings folder (default ~/.config/cctv-viewer)
#   --no-v380, --v380      without or with V380 support (default: with, or as before)
#   --build                rebuild the gateway and the V380 decoder
#   --no-build             install the files in bin/ as they are
#   -h, --help
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
NAME=cctv-viewer
LABEL=local.$NAME
APP="$HOME/.local/share/$NAME"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
PB=/usr/libexec/PlistBuddy

die() { echo "install-macos: $*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }
usage() { sed -n '2,/^set -eu/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'; }

FROM='' FULL='' PORT='' CONFDIR='' V380='' BUILD=auto
while [ $# -gt 0 ]; do
  case $1 in
    --settings-from|--full-from|--port|--config-dir)
      [ $# -ge 2 ] || die "$1 needs a value"
      case $1 in --settings-from) FROM=$2 ;; --full-from) FULL=$2 ;; --port) PORT=$2 ;; --config-dir) CONFDIR=$2 ;; esac
      shift ;;
    --settings-from=*) FROM=${1#*=} ;;
    --full-from=*) FULL=${1#*=} ;;
    --port=*) PORT=${1#*=} ;;
    --config-dir=*) CONFDIR=${1#*=} ;;
    --no-v380) V380=0 ;;
    --v380) V380=1 ;;
    --build) BUILD=always ;;
    --no-build) BUILD=never ;;
    -h|--help) usage; exit 0 ;;
    --) shift; break ;;
    *) die "unknown option: $1 (see --help)" ;;
  esac
  shift
done
# "$@" now holds the extra serve flags.

[ "$(uname -s)" = Darwin ] || die "this is for macOS; on Linux use scripts/install-linux.sh"
[ "$(id -u)" != 0 ] || die "run it as yourself, not with sudo: it installs for your user"
# go2rtc runs the programs from a command line split on spaces.
case $APP in *" "*|*"#"*) die "the install folder $APP has a space or '#' in it, which go2rtc can't run from" ;; esac

case $(uname -m) in
  arm64) P=darwin_arm64 R=osx-arm64 ;;
  x86_64) P=darwin_amd64 R=osx-x64 ;;
  *) die "unsupported CPU $(uname -m)" ;;
esac
GW=$ROOT/bin/$NAME
G2=$ROOT/bin/go2rtc-$P/go2rtc
DECDIR=$ROOT/bin/v380-$R

# prev FLAG: the value after FLAG in the installed agent's command line.
prev() {
  [ -f "$PLIST" ] || return 0
  i=0 last=
  while v=$("$PB" -c "Print :ProgramArguments:$i" "$PLIST" 2>/dev/null); do
    [ "$last" = "$1" ] && { printf '%s\n' "$v"; return 0; }
    last=$v i=$((i + 1))
  done
}
had_decoder() { [ -f "$PLIST" ] && "$PB" -c "Print :ProgramArguments" "$PLIST" 2>/dev/null | grep -q -- '^ *-decoder$'; }

if [ -z "$V380" ]; then
  if [ -f "$PLIST" ] && ! had_decoder; then V380=0; else V380=1; fi
fi

newer_than() {
  f=$1; shift
  for d in "$@"; do
    [ -e "$ROOT/$d" ] || continue
    [ -n "$(find "$ROOT/$d" -newer "$f" ! -path '*/node_modules/*' ! -path '*/dist/*' -print 2>/dev/null | head -n1)" ] && return 0
  done
  return 1
}
is_mac_binary() { [ -x "$1" ] && file -b "$1" | grep -q Mach-O; }

# ---- 1. Build or download what is missing ----
if [ "$BUILD" != never ]; then
  why=
  if [ "$BUILD" = always ]; then why="rebuilding"
  elif ! is_mac_binary "$GW"; then why="missing"
  elif newer_than "$GW" cmd internal web/src web/index.html web/package.json go.mod go.sum; then why="its sources changed"
  fi
  if [ -n "$why" ]; then
    have go && have npm || die "building the gateway needs Go and Node.js (see docs/install.md)"
    echo "== the gateway ($why): scripts/build.sh"
    sh "$ROOT/scripts/build.sh" native
  fi
  if [ ! -x "$G2" ]; then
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
      echo "== the V380 decoder ($why): scripts/build-v380.sh $R (downloads .NET into build/, takes a while)"
      sh "$ROOT/scripts/build-v380.sh" "$R"
    fi
  fi
fi
is_mac_binary "$GW" || die "missing bin/$NAME (scripts/build.sh)"
[ -x "$G2" ] || die "missing bin/go2rtc-$P/go2rtc (scripts/fetch-go2rtc.sh $P)"
[ "$V380" = 0 ] || [ -x "$DECDIR/V380Decoder" ] \
  || die "missing bin/v380-$R/V380Decoder (scripts/build-v380.sh $R), or install without V380 cameras: --no-v380"

# This Mac's network, e.g. 192.168.1.0/24.
mac_network() {
  ifc=$(route -n get default 2>/dev/null | awk '/interface:/ { print $2 }')
  [ -n "$ifc" ] || return 0
  ip=$(ipconfig getifaddr "$ifc" 2>/dev/null) || return 0
  mask=$(ipconfig getoption "$ifc" subnet_mask 2>/dev/null) || return 0
  awk -v ip="$ip" -v m="$mask" 'BEGIN {
    split(ip, a, "."); split(m, b, "."); bits = 0; net = ""
    for (i = 1; i <= 4; i++) {
      p = a[i] + 0; q = b[i] + 0; o = 0
      for (k = 128; k >= 1; k /= 2) {
        if (q >= k) { bits++; if (p >= k) o += k; q -= k }
        if (p >= k) p -= k
      }
      net = net (i > 1 ? "." : "") o
    }
    print net "/" bits
  }'
}

# ---- 2. Options: given, else the previous install's, else defaults ----
[ -n "$FROM" ] || FROM=$(prev -settings-from)
[ -n "$FULL" ] || FULL=$(prev -full-from)
FULL=${FULL:-all}
[ -n "$PORT" ] || PORT=$(prev -listen | sed -n 's/.*:\([0-9][0-9]*\)$/\1/p')
if [ -z "$CONFDIR" ]; then
  c=$(prev -config)
  [ -z "$c" ] || CONFDIR=$(dirname "$c")
fi
PORT=${PORT:-8090}
if [ -z "$FROM" ]; then
  guess=$(mac_network)
  if [ -t 0 ]; then
    echo "Which networks may change settings and do the first-time setup? (This Mac always may.)"
    printf 'Networks, comma-separated [%s]: ' "${guess:-none found}"
    read -r ans
    FROM=${ans:-$guess}
  else
    FROM=$guess
  fi
  [ -n "$FROM" ] || die "couldn't tell this Mac's network; give it: --settings-from 192.168.1.0/24"
fi
case $PORT in ''|*[!0-9]*) die "--port: not a number: $PORT" ;; esac
[ "$PORT" -ge 1 ] && [ "$PORT" -le 65535 ] || die "--port: out of range: $PORT"
case $FROM in *[!0-9A-Fa-f:./,]*) die "--settings-from: not a list of networks like 192.168.1.0/24: $FROM" ;; esac
case $FULL in all) ;; ''|*[!0-9A-Fa-f:./,]*) die "--full-from: not \"all\" or a list of networks like 192.168.1.0/24: $FULL" ;; esac
if [ -n "$CONFDIR" ]; then
  mkdir -p "$CONFDIR"
  CONFDIR=$(cd "$CONFDIR" && pwd)
  chmod 700 "$CONFDIR"
fi

UID_=$(id -u)
loaded() { launchctl print "gui/$UID_/$LABEL" >/dev/null 2>&1; }
if ! loaded && lsof -nP -iTCP:"$PORT" -sTCP:LISTEN >/dev/null 2>&1; then
  die "port $PORT is in use (CCTV Viewer already running from a terminal, scripts/run-mac.sh?): stop it, or use --port"
fi

# ---- 3. Install ----
if loaded; then
  echo "== stopping the running $NAME"
  launchctl bootout "gui/$UID_/$LABEL" 2>/dev/null || true
  i=0
  while loaded && [ $i -lt 20 ]; do sleep 1; i=$((i + 1)); done
fi

# put SRC DEST: copy through a new file (replacing a signed binary in place upsets macOS).
put() { cp "$1" "$2.new" && chmod 755 "$2.new" && mv -f "$2.new" "$2"; }
echo "== installing the programs in $APP"
mkdir -p "$APP"
put "$GW" "$APP/$NAME"
put "$G2" "$APP/go2rtc"
rm -rf "$APP/v380" "$APP/v380.new"
if [ "$V380" = 1 ]; then
  cp -R "$DECDIR" "$APP/v380.new"
  mv "$APP/v380.new" "$APP/v380"
fi

# The licenses travel with the programs.
for f in LICENSE THIRD-PARTY-NOTICES.md; do
  [ ! -f "$ROOT/$f" ] || cp "$ROOT/$f" "$APP/$f"
done
rm -rf "$APP/licenses"
[ ! -d "$ROOT/licenses" ] || cp -R "$ROOT/licenses" "$APP/licenses"

xml() { printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }
arg() { printf '    <string>%s</string>\n' "$(xml "$1")"; }
mkdir -p "$HOME/Library/LaunchAgents"
TMPPL=$(mktemp)
trap 'rm -f "$TMPPL"' EXIT
{
  echo '<?xml version="1.0" encoding="UTF-8"?>'
  echo '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">'
  echo '<!-- Written by scripts/install-macos.sh; running it again rewrites this file. -->'
  echo '<plist version="1.0">'
  echo '<dict>'
  echo "  <key>Label</key><string>$LABEL</string>"
  echo '  <key>ProgramArguments</key>'
  echo '  <array>'
  arg "$APP/$NAME"; arg serve
  arg -go2rtc; arg "$APP/go2rtc"
  if [ "$V380" = 1 ]; then arg -decoder; arg "$APP/v380/V380Decoder"; fi
  arg -listen; arg ":$PORT"
  arg -settings-from; arg "$FROM"
  if [ "$FULL" != all ]; then arg -full-from; arg "$FULL"; fi
  if [ -n "$CONFDIR" ]; then arg -config; arg "$CONFDIR/cameras.conf"; fi
  for x in "$@"; do arg "$x"; done
  echo '  </array>'
  echo '  <key>RunAtLoad</key><true/>'
  echo '  <key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>'
  echo '  <key>ThrottleInterval</key><integer>5</integer>'
  echo '  <key>ExitTimeOut</key><integer>20</integer>'
  echo '</dict>'
  echo '</plist>'
} > "$TMPPL"
plutil -lint -s "$TMPPL" || die "the generated launchd file is invalid"
mv -f "$TMPPL" "$PLIST"
chmod 644 "$PLIST"

echo "== starting $NAME"
launchctl enable "gui/$UID_/$LABEL" 2>/dev/null || true
launchctl bootstrap "gui/$UID_" "$PLIST"

up=0 i=0
while [ $i -lt 30 ]; do
  sleep 1
  i=$((i + 1))
  curl -fsS -o /dev/null --max-time 2 "http://127.0.0.1:$PORT/" 2>/dev/null && { up=1; break; }
done
LOG="$HOME/Library/Caches/$NAME/$NAME.log" last=
for x in "$@"; do
  case $last in -run-dir) LOG="$x/$NAME.log" ;; -log-file) LOG=$x ;; esac
  last=$x
done
if [ $up = 0 ]; then
  [ -f "$LOG" ] && tail -n 30 "$LOG"
  die "it didn't come up on port $PORT; see the log above ($LOG)"
fi

ifc=$(route -n get default 2>/dev/null | awk '/interface:/ { print $2 }')
ADDR=
[ -z "$ifc" ] || ADDR=$(ipconfig getifaddr "$ifc" 2>/dev/null || true)
# An update keeps the page password, cameras and layouts: say so, rather than
# send the reader to a first-time setup the page won't offer.
NEXT="Next: open that page from a device on $FROM, choose the page
  password, then add your cameras in Settings."
grep -q '^PAGE_PASSWORD_HASH=.' "${CONFDIR:-$HOME/.config/$NAME}/secrets.env" 2>/dev/null \
  && NEXT="Updated: the page password, cameras and layouts are kept."
cat <<EOF

CCTV Viewer is running and starts when you log in: http://${ADDR:-<this Mac>}:$PORT
  $NEXT
  If macOS asks whether cctv-viewer may accept incoming connections or find
  devices on your local network, allow it: other devices can't open the page,
  and cameras stay offline, otherwise.
  Log:       $LOG
  Settings:  ${CONFDIR:-$HOME/.config/$NAME} (back this folder up)
  Update:    git pull, then run this script again
  Remove:    scripts/uninstall-macos.sh (keeps the settings unless --purge)
EOF
