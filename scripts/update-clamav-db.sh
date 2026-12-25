#!/usr/bin/env bash
# Explicit on-demand ClamAV 1.5.5 signature database update.
# Runs separately from the Network=none runtime clamd container.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
DB_DIR="${1:-${XDG_DATA_HOME:-$HOME/.local/share}/booeluo/clamav/db}"
CLAMAV_IMAGE="$(jq -r '.infrastructure.clamav.reference' "$ROOT_DIR/images.lock.json")"

if [[ "$CLAMAV_IMAGE" != *@sha256:* ]]; then
  echo "ERROR: invalid ClamAV pinned image reference: $CLAMAV_IMAGE" >&2
  exit 1
fi

mkdir -p "$DB_DIR"
chmod 0700 "$DB_DIR"

echo "==> Updating ClamAV signatures in $DB_DIR using $CLAMAV_IMAGE"
podman run --rm \
  --user=1000:1000 --userns=keep-id:uid=1000,gid=1000 \
  --read-only --cap-drop=ALL --security-opt=no-new-privileges:true \
  --tmpfs=/tmp:rw,nosuid,nodev,noexec,size=64m,mode=1777 \
  -v "$ROOT_DIR/templates/clamav/freshclam.conf:/etc/clamav/freshclam.conf:ro,Z" \
  -v "$DB_DIR:/var/lib/clamav:rw,Z" \
  --entrypoint=freshclam \
  "$CLAMAV_IMAGE" \
  --config-file=/etc/clamav/freshclam.conf --stdout
echo "OK: ClamAV signatures refreshed in $DB_DIR"
