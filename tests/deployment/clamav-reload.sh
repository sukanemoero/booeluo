#!/usr/bin/env bash
# Exercise freshclam's post-update callback without a scanner or CDN access.
set -euo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
export FAKE_LOG="$work/log"
export PATH="$work:$PATH"
cat > "$work/pidof" <<'FAKE'
#!/bin/sh
[ "$1" = clamd ] && [ "${FAKE_RUNNING:-1}" = 1 ]
FAKE
cat > "$work/clamdscan" <<'FAKE'
#!/bin/sh
[ "$1" = --config-file=/etc/clamav/clamd.conf ] || exit 99
printf '%s\n' "$2" >> "$FAKE_LOG"
case "$2" in
    --ping=180:1) [ "${FAKE_PING_FAIL:-0}" = 0 ] ;;
    --reload) [ "${FAKE_RELOAD_FAIL:-0}" = 0 ] ;;
    *) exit 99 ;;
esac
FAKE
chmod 700 "$work/pidof" "$work/clamdscan"
hook="$root/deploy/clamav/reload-after-update.sh"

: > "$FAKE_LOG"
FAKE_RUNNING=0 sh "$hook"
[[ ! -s $FAKE_LOG ]]
FAKE_RUNNING=1 sh "$hook"
[[ $(cat "$FAKE_LOG") == $'--ping=180:1\n--reload' ]]
: > "$FAKE_LOG"
if FAKE_PING_FAIL=1 sh "$hook"; then exit 1; fi
[[ $(cat "$FAKE_LOG") == --ping=180:1 ]]
: > "$FAKE_LOG"
if FAKE_RELOAD_FAIL=1 sh "$hook"; then exit 1; fi
[[ $(cat "$FAKE_LOG") == $'--ping=180:1\n--reload' ]]
echo 'clamav-reload: initial bootstrap, readiness and reload failure paths passed'
