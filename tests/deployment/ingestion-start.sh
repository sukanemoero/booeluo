#!/usr/bin/env bash
# Host-only scanner recovery regression, with a fake Compose provider.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
TMP=$(mktemp -d)
trap 'rm -rf -- "$TMP"' EXIT
export LOG="$TMP/log" STATE_FILE="$TMP/state" SCANNER_JSON="$TMP/json"
cat >"$TMP/compose" <<'FAKE'
#!/usr/bin/env bash
set -eu
case "$*" in
  'ps -a --format json clamav')
    [[ ${SCENARIO:-} != inspect-failure ]] || exit 1
    cat "$SCANNER_JSON" ;;
  'up -d --build --wait --wait-timeout 300 clamav worker-ingestion')
    echo start >>"$LOG"
    case "$SCENARIO" in
      late-unhealthy) if [[ ! -e $STATE_FILE ]]; then
        printf '%s\n' '{"Service":"clamav","State":"running","Health":"unhealthy"}' >"$SCANNER_JSON"
        touch "$STATE_FILE"; exit 1
      fi ;;
      unrelated-failure|post-recovery-failure) exit 1 ;;
    esac ;;
  'up -d --no-deps --force-recreate --wait --wait-timeout 300 clamav')
    echo recover >>"$LOG"
    [[ $SCENARIO != recovery-failure ]] || exit 1
    printf '%s\n' '[{"Service":"clamav","State":"running","Health":"healthy"}]' >"$SCANNER_JSON" ;;
  *) echo "unexpected Compose operation: $*" >&2; exit 99 ;;
esac
FAKE
chmod +x "$TMP/compose"
run() {
  export SCENARIO=$1
  printf '%s' "$2" >"$SCANNER_JSON"
  : >"$LOG"; rm -f "$STATE_FILE"
  bash "$ROOT/deploy/ingestion-start.sh" 300 -- "$TMP/compose" >"$TMP/out" 2>&1
}
expect() { [[ $(cat "$LOG") == "$1" ]] || { cat "$TMP/out" "$LOG" >&2; exit 1; }; }
reject() { if run "$@"; then echo "unexpected success: $1" >&2; exit 1; fi; }
healthy='[{"Service":"clamav","State":"running","Health":"healthy"}]'
unhealthy='{"Service":"clamav","State":"running","Health":"unhealthy"}'
starting='[{"Service":"clamav","State":"running","Health":"starting"}]'
stopped='[{"Service":"clamav","State":"exited","Health":"unhealthy"}]'
run fresh ''; expect start
run fresh '[]'; expect start
run healthy "$healthy"; expect start
run starting "$starting"; expect start
run stopped "$stopped"; expect start
run unhealthy "$unhealthy"; expect $'recover\nstart'
run late-unhealthy "$starting"; expect $'start\nrecover\nstart'
reject recovery-failure "$unhealthy"; expect recover
reject post-recovery-failure "$unhealthy"; expect $'recover\nstart'
reject unrelated-failure "$healthy"; expect start
reject inspect-failure "$healthy"; expect ''
reject malformed 'not JSON'; expect ''
reject ambiguous "$unhealthy"$'\n'"$unhealthy"; expect ''
reject wrong-service '{"Service":"postgres","State":"running","Health":"unhealthy"}'; expect ''
echo 'ingestion-start: PASS (scoped one-shot recovery, no restart of healthy/stopped services, late unhealthy, fail closed)'
