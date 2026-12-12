#!/bin/sh
# Freshclam runs this after a successful database update. Keep the stock
# container entrypoint and daemons; only reconcile the missed notification.
set -eu

# The stock entrypoint may download the first database synchronously before
# launching clamd. No daemon means its next start reads the updated files.
# If a daemon is loading the old database, it already has a process ID.
command -v pidof >/dev/null
if ! pidof clamd >/dev/null 2>&1; then
    echo 'clamav: database updated before clamd start; startup will load it'
    exit 0
fi

if ! timeout 180 clamdscan --config-file=/etc/clamav/clamd.conf --ping=180:1; then
    echo 'clamav: clamd did not become ready after database update' >&2
    exit 1
fi
if ! timeout 30 clamdscan --config-file=/etc/clamav/clamd.conf --reload; then
    echo 'clamav: failed to request database reload' >&2
    exit 1
fi
echo 'clamav: database reload requested after successful update'
# Reload acceptance is NOT proof of freshness. The ingestion worker checks
# the daemon VERSION and signature age before allowing any upload.
