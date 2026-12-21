#!/bin/sh
# Remove CCTV Viewer installed by scripts/install-linux.sh.
#
#   scripts/uninstall-linux.sh            stop and remove the service and the programs;
#                                         keep the settings and the "cctv" user
#   scripts/uninstall-linux.sh --purge    also delete the settings (cameras, passwords,
#                                         layouts), the log and the "cctv" user
#   --yes                                 don't ask before --purge deletes
set -eu

NAME=cctv-viewer
UNIT=/etc/systemd/system/$NAME.service
OPT=/opt/$NAME
SVC_USER=cctv
DATA=/var/lib/$NAME

die() { echo "uninstall-linux: $*" >&2; exit 1; }

PURGE=0 YES=0
for a in "$@"; do
  case $a in
    --purge) PURGE=1 ;;
    --yes|-y) YES=1 ;;
    -h|--help) sed -n '2,/^set -eu/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) die "unknown option: $a (see --help)" ;;
  esac
done

if [ "$(id -u)" != 0 ]; then
  command -v sudo >/dev/null 2>&1 || die "run this as root"
  exec sudo sh "$0" "$@"
fi

HOME_DIR=
id -u "$SVC_USER" >/dev/null 2>&1 && HOME_DIR=$(getent passwd "$SVC_USER" | cut -d: -f6)

if [ "$PURGE" = 1 ] && [ "$YES" = 0 ]; then
  [ -t 0 ] || die "--purge deletes the settings; add --yes to do it without asking"
  echo "This deletes CCTV Viewer's settings (cameras and their passwords, layouts,"
  echo "the page password) in ${HOME_DIR:-$DATA}, and the user $SVC_USER."
  printf 'Type "delete" to go ahead: '
  read -r ans
  [ "$ans" = delete ] || die "nothing removed"
fi

if command -v systemctl >/dev/null 2>&1; then
  if systemctl cat "$NAME" >/dev/null 2>&1; then
    echo "== stopping and disabling $NAME"
    systemctl disable --now --quiet "$NAME" 2>/dev/null || systemctl stop "$NAME" 2>/dev/null || true
  fi
fi
removed=
for f in "$UNIT" "$UNIT.d"; do
  [ -e "$f" ] && { rm -rf "$f"; removed="$removed $f"; }
done
if command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload 2>/dev/null || true
  systemctl reset-failed "$NAME" 2>/dev/null || true
fi
[ -e "$OPT" ] && { rm -rf "$OPT"; removed="$removed $OPT"; }
[ -n "$removed" ] && echo "removed:$removed"

if [ "$PURGE" = 0 ]; then
  if [ -n "$HOME_DIR" ]; then
    echo "Kept the settings in $HOME_DIR/.config/$NAME and the user $SVC_USER:"
    echo "installing again picks them up; --purge deletes them."
  fi
  exit 0
fi

if [ -n "$HOME_DIR" ]; then
  echo "== removing the user $SVC_USER"
  userdel "$SVC_USER" 2>/dev/null || echo "note: userdel $SVC_USER failed; remove the user yourself"
  getent group "$SVC_USER" >/dev/null 2>&1 && { groupdel "$SVC_USER" 2>/dev/null || true; }
fi
# Only the folder the installer made: never a home that was there before.
if [ -d "$DATA" ] && { [ -z "$HOME_DIR" ] || [ "$HOME_DIR" = "$DATA" ]; }; then
  rm -rf "$DATA"
  echo "removed: $DATA"
elif [ -n "$HOME_DIR" ] && [ "$HOME_DIR" != "$DATA" ]; then
  echo "note: $SVC_USER's home is $HOME_DIR, not $DATA; not deleting it. Its settings are in $HOME_DIR/.config/$NAME"
fi
echo "CCTV Viewer is removed."
