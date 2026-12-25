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

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

for repo in booeluo-security booeluo-core booeluo-backend booeluo-frontend; do
  repo="sukanemoero/$repo"
  # The newest release of the channel, then the successful run of its tag that has the artifact.
  if [[ "$CHANNEL" == "dev" ]]; then
    tag="$(gh release list -R "$repo" --limit 50 --json tagName,isPrerelease,isDraft --jq '[.[] | select(.isPrerelease and (.isDraft | not))][0].tagName // empty')"
  else
    tag="$(gh release view -R "$repo" --json tagName --jq .tagName)"
  fi
  [[ -n "$tag" ]] || { echo "ERROR: $repo has no $CHANNEL release" >&2; exit 1; }
  run_id=""
  for candidate in $(gh run list -R "$repo" --branch "$tag" --status success --limit 20 --json databaseId --jq '.[].databaseId'); do
    if gh api "repos/$repo/actions/runs/$candidate/artifacts" --jq '.artifacts[] | select(.expired | not) | .name' | grep -qx digests; then
      run_id="$candidate"
      break
    fi
  done
  [[ -n "$run_id" ]] || { echo "ERROR: no digests artifact for $repo $tag" >&2; exit 1; }
  echo "==> $repo $tag (run $run_id)"
  out="$TMP_DIR/${repo#*/}"
  gh run download "$run_id" -R "$repo" -n digests -D "$out"
  python3 -B "$ROOT_DIR/scripts/update-images-lock.py" --manifest "$out/digests.json" \
    --lock-file "$LOCK_FILE" --expected-repo "$repo" --source-run-id "$run_id"
done

echo "OK: updated $LOCK_FILE"
