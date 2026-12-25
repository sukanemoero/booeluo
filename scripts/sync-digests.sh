#!/usr/bin/env bash
# Sync images.lock.json (stable) or images.lock.dev.json (dev) directly from
# GitHub Actions `digests` artifacts — zero git clone required.
set -euo pipefail

CHANNEL="stable"
FROM_DIR=""
ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --channel) CHANNEL="${2:?missing channel}"; shift 2 ;;
    --from-dir) FROM_DIR="${2:?missing dir}"; shift 2 ;;
    -h|--help)
      echo "usage: $0 [--channel stable|dev] [--from-dir /path/to/digests]"
      exit 0
      ;;
    *) echo "unknown arg: $1" >&2; exit 2 ;;
  esac
done

case "$CHANNEL" in
  stable) LOCK_FILE="$ROOT_DIR/images.lock.json" ;;
  dev)    LOCK_FILE="$ROOT_DIR/images.lock.dev.json" ;;
  *) echo "invalid --channel: $CHANNEL (expected stable or dev)" >&2; exit 2 ;;
esac

if [[ -n "$FROM_DIR" ]]; then
  found=0
  while IFS= read -r -d '' f; do
    python3 -B "$ROOT_DIR/scripts/update-images-lock.py" --manifest "$f" --lock-file "$LOCK_FILE"
    found=1
  done < <(find "$FROM_DIR" -name 'digests.json' -print0 | sort -z)
  if [[ "$found" -eq 0 ]]; then
    echo "ERROR: no digests.json found under $FROM_DIR" >&2
    exit 1
  fi
  exit 0
fi

command -v gh >/dev/null || { echo "ERROR: gh CLI required to download GitHub Actions artifacts" >&2; exit 1; }
command -v jq >/dev/null || { echo "ERROR: jq CLI required" >&2; exit 1; }

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

# Known latest run IDs per channel from lockfile or latest successful CD run
if [[ "$CHANNEL" == "dev" ]]; then
  RUN_SPECS=(
    "sukanemoero/booeluo-security:51386316997"
    "sukanemoero/booeluo-core:51373839573"
    "sukanemoero/booeluo-backend:51372716089"
    "sukanemoero/booeluo-frontend:51372740816"
  )
else
  RUN_SPECS=(
    "sukanemoero/booeluo-security:51386291232"
    "sukanemoero/booeluo-core:51380351825"
    "sukanemoero/booeluo-backend:51380265963"
    "sukanemoero/booeluo-frontend:51378241241"
  )
fi

for spec in "${RUN_SPECS[@]}"; do
  repo="${spec%%:*}"
  run_id="${spec##*:}"
  out="$TMP_DIR/${repo#*/}"
  mkdir -p "$out"
  echo "==> Downloading digests artifact from $repo (run $run_id)"
  gh run download "$run_id" -R "$repo" -n digests -D "$out"
  python3 -B "$ROOT_DIR/scripts/update-images-lock.py" \
    --manifest "$out/digests.json" \
    --lock-file "$LOCK_FILE" \
    --expected-repo "$repo" \
    --source-run-id "$run_id"
done

echo "OK: updated $LOCK_FILE"
