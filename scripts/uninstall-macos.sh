#!/bin/sh
# Remove CCTV Viewer installed by scripts/install-macos.sh.
#
#   scripts/uninstall-macos.sh            stop it and remove the programs and the
#                                         launchd agent; keep the settings
#   scripts/uninstall-macos.sh --purge    also delete the settings (cameras, passwords,
#                                         layouts) and the log
#   --yes                                 don't ask before --purge deletes
set -eu

NAME=cctv-viewer
LABEL=local.$NAME
APP="$HOME/.local/share/$NAME"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
PB=/usr/libexec/PlistBuddy

die() { echo "uninstall-macos: $*" >&2; exit 1; }

PURGE=0 YES=0
for a in "$@"; do
  case $a in
    --purge) PURGE=1 ;;
    --yes|-y) YES=1 ;;
    -h|--help) sed -n '2,/^set -eu/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) die "unknown option: $a (see --help)" ;;
  esac
done
[ "$(uname -s)" = Darwin ] || die "this is for macOS; on Linux use scripts/uninstall-linux.sh"
[ "$(id -u)" != 0 ] || die "run it as yourself, not with sudo"

# Where the installed agent kept its settings and log (read before removing it).
prev() {
  [ -f "$PLIST" ] || return 0
  i=0 last=
  while v=$("$PB" -c "Print :ProgramArguments:$i" "$PLIST" 2>/dev/null); do
    [ "$last" = "$1" ] && { printf '%s\n' "$v"; return 0; }
    last=$v i=$((i + 1))
  done
}
CONFDIR="$HOME/.config/$NAME"
c=$(prev -config)
[ -z "$c" ] || CONFDIR=$(dirname "$c")
RUNDIR=$(prev -run-dir)
[ -n "$RUNDIR" ] || RUNDIR="$HOME/Library/Caches/$NAME"

if [ "$PURGE" = 1 ] && [ "$YES" = 0 ]; then
  [ -t 0 ] || die "--purge deletes the settings; add --yes to do it without asking"
  echo "This deletes CCTV Viewer's settings (cameras and their passwords, layouts,"
  echo "the page password) in $CONFDIR, and its log in $RUNDIR."
  printf 'Type "delete" to go ahead: '
  read -r ans
  [ "$ans" = delete ] || die "nothing removed"
fi

UID_=$(id -u)
if launchctl print "gui/$UID_/$LABEL" >/dev/null 2>&1; then
  echo "== stopping $NAME"
  launchctl bootout "gui/$UID_/$LABEL" 2>/dev/null || true
fi
removed=
for f in "$PLIST" "$APP"; do
  [ -e "$f" ] && { rm -rf "$f"; removed="$removed $f;"; }
done
[ -n "$removed" ] && echo "removed:$removed"

if [ "$PURGE" = 0 ]; then
  [ -d "$CONFDIR" ] && echo "Kept the settings in $CONFDIR: installing again picks them up; --purge deletes them."
  exit 0
fi
for d in "$CONFDIR" "$RUNDIR"; do
  case $d in /|"$HOME"|"$HOME/"|"$HOME/Library"|"$HOME/.config") echo "note: not deleting $d"; continue ;; esac
  [ -d "$d" ] && { rm -rf "$d"; echo "removed: $d"; }
done
echo "CCTV Viewer is removed."
