#!/usr/bin/env bash
# Durable, forward-only journal for the guarded local installer. Never infer
# a fresh library from missing volumes or adopt an unjournaled installation.
set -euo pipefail
umask 077
fail() { printf 'install: %s\n' "$*" >&2; exit 1; }
[[ $# -ge 15 ]] || fail 'internal installer usage'
action=$1 resume=$2 state=$3 engine=$4 secrets=$5 pg=$6 nats=$7 ai=$8 mode=$9
key=${10} import=${11} wait=${12} server=${13}; shift 13
[[ $1 == -- && $# -ge 2 ]] || fail 'missing recursive Make command'; shift
make_cmd=("$@")
[[ $import == 0 || $import == 1 ]] || fail 'invalid resolved import policy'
case "$action:$resume" in plan:0|plan:1|apply:0|apply:1) ;; *) fail 'invalid action or RESUME (expected 0 or 1)';; esac
case "$pg:$nats" in 1:1|2:1) ;; *) fail 'guarded install requires bundled infrastructure';; esac
[[ $wait =~ ^[0-9]{1,5}$ ]] || fail 'INSTALL_VERIFY_TIMEOUT must be an integer from 0 to 99999 seconds'
wait=$((10#$wait))
command -v flock >/dev/null || fail 'flock (util-linux) is required'
state=$(realpath -ms -- "$state")
secrets=$(realpath -ms -- "$secrets")
journal="$state.install"
parent=$(dirname -- "$journal")
[[ -d $parent && ! -L $state && ! -L $journal ]] || fail 'invalid state directory or symlinked state file'
mk() { "${make_cmd[@]}" --no-print-directory CHECK=0 POSTGRES_INSTANCES="$pg" NATS_INSTANCES="$nats" IMPORT_AI="$import" "$@" 9>&-; }
# Apply holds a nonblocking per-state lock through every recursive step. Plan
# creates no lock or journal. Other lifecycle mutations must not run concurrently.
if [[ $action == apply ]]; then
  [[ ! -L $journal.lock && ( ! -e $journal.lock || -f $journal.lock ) ]] || fail 'invalid installation lock'
  exec 9>>"$journal.lock"
  flock -n 9 || fail 'another installation is in progress'
fi
project=$(mk -s library-install-project BOORU_DB_SERVER="$server")
[[ $project =~ ^[a-z0-9][a-z0-9_-]*$ ]] || fail 'invalid effective project'
provider=$(mk -s library-install-provider)
[[ $provider == docker-compose || $provider == podman-compose ]] || fail 'invalid resolved provider'
printf 'install: Compose provider=%s\n' "$provider"
context=$(jq -cn --arg provider "$provider" --arg root "$(pwd -P)" --arg project "$project" --arg engine "$engine" --arg state "$state" --arg secrets "$secrets" --arg pg "$pg" --arg nats "$nats" --arg ai "$ai" --arg mode "$mode" --arg key "$key" --arg import "$import" '$ARGS.named')
steps=(bootstrap secrets build provision core booru ingestion metadata ai verify complete)
phase=0; bootstrap_hash=''; tmp=''
trap 'if [[ -n $tmp ]]; then rm -f -- "$tmp"; fi' EXIT
hash_state() { sha256sum <"$state" | cut -d ' ' -f 1; }
# Mark a potentially data-bearing phase BEFORE entering it. A missing volume
# after an attempted start is ambiguous, so refuse rather than create a blank
# replacement, even when a start failed before actually creating that volume.
record() {
  local next=$1
  (( next >= phase )) || return 0
  phase=$next
  tmp=$(mktemp "$journal.tmp.XXXXXX")
  jq -n --argjson context "$context" --argjson phase "$phase" --arg hash "$bootstrap_hash" '{version:1,context:$context,phase:$phase,bootstrap_sha256:$hash}' >"$tmp"
  sync -f "$tmp"
  mv -fT -- "$tmp" "$journal"; tmp=''
  sync -f "$parent"
  printf 'install: phase=%s\n' "${steps[$phase]}"
}
need_volume() {
  "$engine" volume inspect "${project}_$1" >/dev/null || fail "phase ${steps[$phase]}: volume ${project}_$1 missing or inaccessible; restore or investigate, never create a blank replacement"
}
mk library-install-options
if [[ -e $journal ]]; then
  [[ -f $journal && -r $journal && $(stat -c %a -- "$journal") == 600 ]] || fail 'invalid installation journal'
  [[ $resume == 1 ]] || fail 'installation journal exists; use make install RESUME=1 CHECK=1 for an interrupted install, or make up for a complete library'
  jq -e --argjson context "$context" '.version == 1 and (.context == $context or (.context.provider == null and $context.provider == "docker-compose" and .context == ($context | del(.provider)))) and (.phase | type == "number" and floor == . and . >= 0 and . <= 10) and (.bootstrap_sha256 | type == "string" and test("^([0-9a-f]{64})?$"))' "$journal" >/dev/null || fail 'journal does not match the selected installation; use the original project, counts, settings, paths and resolved IMPORT_AI (0 or 1)'
  phase=$(jq -r .phase "$journal")
  bootstrap_hash=$(jq -r .bootstrap_sha256 "$journal")
  (( phase < 10 )) || fail 'installation is complete; use make up'
  printf 'install: resuming phase=%s\n' "${steps[$phase]}"
  if [[ -f $state ]]; then
    mk library-guard GUARD_MODE=resume BOORU_DB_SERVER="$server"
    mk bootstrap-check
    actual=$(hash_state)
    if (( phase > 0 )); then [[ $bootstrap_hash == "$actual" ]] || fail 'recorded bootstrap state changed'; fi
    bootstrap_hash=$actual
  else
    (( phase == 0 )) || fail 'recorded bootstrap state is missing; restore it'
    mk library-guard GUARD_MODE=fresh BOORU_DB_SERVER="$server" || fail 'first bootstrap was interrupted before recording topology; use documented bootstrap recovery, then resume'
  fi
  if (( phase >= 2 )); then mk library-install-secrets; fi
  if (( phase >= 4 )); then need_volume staging; fi
  if (( phase >= 5 )); then need_volume moebooru-data; fi
  if (( phase >= 6 )); then need_volume clamav-db; fi
  if (( phase >= 8 )) && [[ $ai == true ]]; then need_volume artifacts; fi
else
  [[ $resume == 0 ]] || fail 'no installation journal; older or granular partial installs require documented recovery, not automatic adoption'
  mk library-guard GUARD_MODE=fresh BOORU_DB_SERVER="$server"
fi
mk bootstrap-plan
mk booru-plan BOORU_DB_SERVER="$server"
printf 'install-plan: %s installation; AI=%s/%s, initial import=%s; startup and verification follow provisioning.\n' "$(if [[ $resume == 1 ]]; then echo resume; else echo fresh; fi)" "$ai" "$mode" "$import"
printf 'install-plan: review the plan; make install%s INSTALL_CONFIRM=1 with the same topology and settings.\n' "$(if [[ $resume == 1 ]]; then echo ' RESUME=1'; fi)"
[[ $action == apply ]] || exit 0
if [[ ! -e $journal ]]; then record 0; fi
if (( phase == 0 )); then
  if [[ ! -f $state ]]; then mk bootstrap BOOTSTRAP_FRESH_ONLY=1; fi
  [[ -f $state && ! -L $state ]] || fail 'bootstrap did not record topology'
  bootstrap_hash=$(hash_state)
  record 1
fi
if (( phase == 1 )); then
  mk application-secrets-init
  if [[ $ai == true && $mode == managed ]]; then
    if [[ $key == /run/secrets/ai-managed/master.key ]]; then mk ai-managed-key-init; fi
    mk ai-managed-key-check
  fi
  mk booru-secrets-init BOORU_DB_SERVER="$server"
  record 2
fi
if (( phase <= 3 )); then
  mk booru-image
  record 3
  mk booru-provision BOORU_DB_SERVER="$server"
fi
# Replay only the nonprivileged runtime chain on resume, after checking all
# data-bearing volumes and secrets belonging to phases already attempted.
record 4; mk core-up IMPORT_AI=0
record 5; mk booru-up BOORU_DB_SERVER="$server"
record 6; mk ingestion-up BOORU_DB_SERVER="$server"
record 7; mk metadata-up BOORU_DB_SERVER="$server"
if [[ $ai == true ]]; then record 8; mk ai-up; fi
record 9
mk status
end=$((SECONDS + wait))
until mk verify; do
  (( SECONDS < end )) || fail 'services started but verification failed; resolve the reported dependency and resume installation'
  echo 'install: waiting for feature dependencies before retrying verification' >&2
  sleep 5
done
need_volume staging
need_volume moebooru-data
need_volume clamav-db
if [[ $ai == true ]]; then need_volume artifacts; fi
record 10
printf 'install: complete; use make up, make down, make status and make verify for routine operation.\n'
