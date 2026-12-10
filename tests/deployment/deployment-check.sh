#!/usr/bin/env bash
# Gate tests with no daemon or real credentials.
set -euo pipefail
cd "$(dirname "$0")/../.."
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
export CHECK_LOG=$work/log
cat >"$work/engine" <<'FAKE'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"$CHECK_LOG"
case "$*" in
  info) [[ ${FAIL_INFO:-0} == 0 ]];;
  version|'compose version'|'compose ps -a') exit 0;;
  'compose config --quiet') [[ ${FAIL_CONFIG:-0} == 0 ]];;
  'compose up --help') printf '%s\n' '  --wait  Wait' '  --wait-timeout int';;
  *) exit 99;;
esac
FAKE
chmod +x "$work/engine"
gate() { bash deploy/deployment-check.sh test "$work/engine" go pin wait -- "$work/engine" compose; }
gate >"$work/result" 2>&1
grep -q 'Validation PASS' "$work/result"
if FAIL_INFO=1 gate >"$work/result" 2>&1; then exit 1; fi
grep -q '\[FAIL\] ENG-003' "$work/result"
grep -q '\[BLOCKED\] CMP-001' "$work/result"
if FAIL_CONFIG=1 gate >"$work/result" 2>&1; then exit 1; fi
grep -q '\[FAIL\] CMP-003' "$work/result"
if make -s --no-print-directory CHECK=1 fmt >"$work/result" 2>&1; then exit 1; fi
grep -q 'CHECK=1 unsupported' "$work/result"
if grep -Eq '^(compose (run|build|pull|down|rm|stop|start|restart)|compose up -d)' "$CHECK_LOG"; then exit 1; fi
if make -s --no-print-directory redeploy CHECK=1 SERVICE=api >"$work/result" 2>&1; then exit 1; fi
grep -q 'LIFE-004' "$work/result"
if bash deploy/lifecycle-control.sh plan-start worker-vision false -- "$work/engine" compose >"$work/result" 2>&1; then exit 1; fi
grep -q 'LIFE-005' "$work/result"
printf '%s\n' 'deployment-check: fake-engine validation passed'
