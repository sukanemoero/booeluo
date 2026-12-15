#!/usr/bin/env bash
# Called after the existing bind/secret preparation. Recover only the selected
# project's unhealthy scanner; preserve the signature volume and fail closed.
set -euo pipefail
fail() { printf 'ingestion startup: %s\n' "$*" >&2; exit 1; }
[[ $# -ge 3 && $2 == -- && $1 =~ ^[1-9][0-9]*$ ]] || fail 'usage: ingestion-start.sh WAIT_SECONDS -- COMPOSE ...'
wait_seconds=$1; shift 2
compose=("$@")
scanner_state() {
  local rows
  rows=$("${compose[@]}" ps -a --format json clamav) || return 1
  # Docker Compose may return a JSON array or NDJSON; the native adapter
  # returns an array. Never select a container by its guessed name.
  jq -ers '
    [.[] | if type == "array" then .[] else . end] |
    if length == 0 then "absent"
    elif length != 1 then error("expected at most one scanner container")
    elif (.[0] | type != "object" or .Service != "clamav" or (.State | type != "string") or (.Health | type != "string")) then error("invalid scanner status")
    elif .[0].State == "running" and .[0].Health == "unhealthy" then "unhealthy"
    else "other" end
  ' <<<"$rows"
}
read_state() {
  state=$(scanner_state) || fail 'cannot determine ClamAV container state; inspect make status and make logs SERVICE=clamav'
}
start_ingestion() {
  "${compose[@]}" up -d --build --wait --wait-timeout "$wait_seconds" clamav worker-ingestion
}
recover_scanner() {
  echo 'ingestion startup: existing ClamAV is unhealthy; recreating only clamav once after bind preparation (signature volume retained)' >&2
  "${compose[@]}" up -d --no-deps --force-recreate --wait --wait-timeout "$wait_seconds" clamav ||
    fail 'ClamAV recovery failed; inspect make logs SERVICE=clamav and host SELinux AVC records. No further automatic retry.'
}
read_state
if [[ $state != unhealthy ]]; then
  if start_ingestion; then exit 0; fi
  # A scanner auto-started by the engine may still have been starting when
  # the initial state was read. Retry only for an observed unhealthy scanner.
  read_state
  [[ $state == unhealthy ]] || fail 'Compose startup failed without an unhealthy ClamAV; inspect the original error and make status'
fi
recover_scanner
start_ingestion || fail 'startup still failed after one scanner recovery; inspect make status and make logs SERVICE=clamav'
