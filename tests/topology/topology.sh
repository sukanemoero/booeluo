#!/usr/bin/env bash
# Deployment topology acceptance matrix (P1 B5, prompt section 12).
#
# For each selected combination POSTGRES_INSTANCES x NATS_INSTANCES
# (0|1|2 x 0|1) it runs, in its own disposable Compose project:
#
#   render     deploy/bootstrap.sh render (compose config of the topology)
#   external   PG=0 / NATS=0: an "external" PostgreSQL / NATS container on a
#              dedicated network (aliases ext-pg / ext-nats), attached to the
#              roles with tests/topology/compose.external.yaml; the
#              Processing roles are provisioned there with
#              `make processing-db-provision` (administrator password in
#              postgres_password, docs/operations.md#processing-database-roles)
#   bootstrap  make bootstrap POSTGRES_INSTANCES=<pg> NATS_INSTANCES=<n>
#   up         make compose-up (images tagged TOPO_IMAGE_TAG; engine health
#              checks via `up --wait`) and `/app -healthcheck` in every role
#   no-fallback  only the selected bundled servers exist in the project
#              (external mode: no postgres / postgres-booru / nats container);
#              the external servers really serve the roles (sessions of
#              booeluo_app on ext-pg, client connections on ext-nats); a
#              plan whose roles still name the bundled service is refused
#   job        a P0 fixture job over the API (Compose service DNS)
#   rerun      make bootstrap again: exit 0, state unchanged, secrets
#              (sha256) and server containers unchanged
#   refusal    make bootstrap with another count: exit 3, nothing changed
#   storage    (cases in TOPO_STORAGE_CASES) Moebooru + worker-ingestion and
#              one PNG upload with ?plan=p1-storage-v1 until storage.state is
#              stored with stored_sha256 == upload_sha256 (the
#              worker's verified read-back of the post's original).
#              With PG>=1 Moebooru is the project's own (make booru-*); with
#              PG=0 a separately deployed Moebooru (its own Compose project and
#              postgres-booru, alias ext-moebooru on the external network) and
#              the project must not contain a moebooru container
#   metadata   (the same cases, after the storage smoke) make metadata-up
#              (worker-metadata, Compose profile metadata), one PNG upload with
#              ?plan=p1-storage-v2 until the job succeeded with storage stored
#              and metadata available (version 1, snapshot booru_md5 = the
#              verified stored booru_md5); for PG=0 worker-metadata reads the
#              separately deployed Moebooru
#   teardown   compose down -v of every project, external containers and
#              network removed, state directory removed (TOPO_KEEP=1 keeps them)
#
#   tests/topology/topology.sh run            # cases from TOPO_CASES
#   TOPO_CASES="0:0 1:1 2:1" tests/topology/topology.sh run
#   tests/topology/topology.sh down <pg:n>    # remove a kept case
#
# Environment:
#   TOPO_PREFIX          project prefix (default booeluo-topo); must match
#                        ^booeluo-(acc-)?[a-z0-9][a-z0-9-]{0,30}$, never "booeluo"
#   TOPO_CASES           space-separated pg:nats pairs (default all six)
#   TOPO_STORAGE_CASES   cases that also run the storage smoke (default "2:1 0:0")
#   TOPO_PORT_BASE       first loopback port (default 56500); case i uses
#                        base+10*i .. +4, the separate Moebooru base+90..
#   TOPO_IMAGE_TAG       processing image tag (default 0.1.0-p0-topo); built by
#                        compose-up (cache reused), never removed here
#   TOPO_MOEBOORU_IMAGE_TAG  existing Moebooru image tag (default fc5b4e28-b2-wb2;
#                        never built here: make booru-image first)
#   TOPO_STATE_DIR       state/secrets root (default ${TMPDIR:-/tmp}/booeluo-topo)
#   TOPO_LOG_DIR         per-case logs (default <state>/logs)
#   CONTAINER_ENGINE     podman (default) or docker
#   TOPO_KEEP=1          keep every case (inspect, then `down <case>`)
#
# Exit status: 0 when every selected case passed, 1 otherwise. Each case
# prints PASS/FAIL per check and a summary line; nothing outside the case's
# own projects, network, containers and state directory is touched.
set -uo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
ENGINE=${CONTAINER_ENGINE:-podman}
PREFIX=${TOPO_PREFIX:-booeluo-topo}
[[ "$PREFIX" =~ ^booeluo-(acc-)?[a-z0-9][a-z0-9-]{0,30}$ && "$PREFIX" != booeluo ]] ||
  { echo "topology.sh: TOPO_PREFIX='$PREFIX' must match ^booeluo-(acc-)?<name> (never the default project)" >&2; exit 2; }
CASES=${TOPO_CASES:-0:0 0:1 1:0 1:1 2:0 2:1}
STORAGE_CASES=${TOPO_STORAGE_CASES:-2:1 0:0}
PORT_BASE=${TOPO_PORT_BASE:-56500}
IMAGE_TAG=${TOPO_IMAGE_TAG:-0.1.0-p0-topo}
MB_TAG=${TOPO_MOEBOORU_IMAGE_TAG:-fc5b4e28-b2-wb2}
STATE_ROOT=${TOPO_STATE_DIR:-${TMPDIR:-/tmp}/booeluo-topo}
LOG_DIR=${TOPO_LOG_DIR:-$STATE_ROOT/logs}
PG_IMAGE=docker.io/pgvector/pgvector:0.8.7-pg18-bookworm@sha256:38681dc6eaf55308e2a4c6de392d131652dcfac70e1263e35cd9b5ea3fe39782
NATS_IMAGE=docker.io/library/nats:2.15.3-alpine3.22@sha256:558394a23dd3c36f2d3a64b51865fd09908010e80a542cea5e75c2af543ed62a
ROLES=(api coordinator outbox worker-embedding)
ALL_PROFILES=bundled-postgres,bundled-postgres-booru,bundled-nats,booru,booru-provision,ingestion,metadata,provision

# The caller's BOOELUO_* overrides and COMPOSE_* knobs must not leak into a
# case (only what the case sets is used).
while read -r v; do unset "$v"; done < <(compgen -e | grep -E '^(BOOELUO_|COMPOSE_|POSTGRES_INSTANCES$|NATS_INSTANCES$|BOOTSTRAP_)' || true)

mkdir -p -- "$STATE_ROOT" "$LOG_DIR" && chmod 700 "$STATE_ROOT"

# ------------------------------------------------------------------ per case
case_index() { local i=0 c; for c in 0:0 0:1 1:0 1:1 2:0 2:1; do [[ $c == "$1" ]] && { echo $i; return; }; i=$((i + 1)); done; return 1; }

# setup_case <pg:n>: sets the case variables and exports the environment.
setup_case() {
  PG=${1%%:*} NATS=${1##*:}
  local idx; idx=$(case_index "$1") || { echo "topology.sh: invalid case '$1'" >&2; exit 2; }
  P=$((PORT_BASE + 10 * idx))
  PROJECT="$PREFIX-p${PG}n${NATS}"
  STATE="$STATE_ROOT/p${PG}n${NATS}"
  EXT_NET="$PROJECT-ext"
  EXT_PG="$PROJECT-ext-pg" EXT_NATS="$PROJECT-ext-nats"
  MB_PROJECT="$PROJECT-mb" MB_STATE="$STATE/mb"
  EXTERNAL=0; [[ $PG == 0 || $NATS == 0 ]] && EXTERNAL=1
  STORAGE=0; [[ " $STORAGE_CASES " == *" $1 "* ]] && STORAGE=1
  EXT_BOORU=0; [[ $STORAGE == 1 && $PG == 0 ]] && EXT_BOORU=1
  [[ $EXT_BOORU == 1 ]] && EXTERNAL=1
  export COMPOSE_PROJECT_NAME="$PROJECT"
  export BOOELUO_SECRETS_DIR="$STATE/secrets" BOOELUO_BOOTSTRAP_STATE="$STATE/bootstrap-state"
  export BOOELUO_POSTGRES_HOST_PORT=$P BOOELUO_BOORU_POSTGRES_HOST_PORT=$((P + 1)) BOOELUO_NATS_HOST_PORT=$((P + 2))
  export BOOELUO_API_HOST_PORT=$((P + 3)) BOOELUO_MOEBOORU_HOST_PORT=$((P + 4))
  export BOOELUO_IMAGE_TAG="$IMAGE_TAG" BOOELUO_MOEBOORU_IMAGE_TAG="$MB_TAG"
  export TOPO_EXT_NETWORK="$EXT_NET"
  MAKE_COMPOSE="$ENGINE compose --env-file /dev/null -f deploy/compose.yaml"
  if [[ $EXTERNAL == 1 ]]; then MAKE_COMPOSE+=" -f tests/topology/compose.external.yaml"; fi
  [[ $PG == 0 ]] && export BOOELUO_POSTGRES_HOST=ext-pg
  [[ $NATS == 0 ]] && export BOOELUO_NATS_URL=nats://ext-nats:4222
  [[ $EXT_BOORU == 1 ]] && export BOOELUO_BOORU_ENDPOINT=http://ext-moebooru:3000
  API="http://127.0.0.1:$((P + 3))"
}

mk() { (cd "$ROOT" && make --no-print-directory DOTENV_FILE=/dev/null COMPOSE_OVERRIDE= CONTAINER_ENGINE="$ENGINE" COMPOSE="$MAKE_COMPOSE" "$@"); }
dc() { (cd "$ROOT" && $MAKE_COMPOSE -f deploy/compose.booru.yaml "$@"); }

PASSES=() FAILS=()
pass() { echo "  PASS $*"; PASSES+=("$*"); }
fail() { echo "  FAIL $*"; FAILS+=("$*"); }
check() { local what=$1; shift; if "$@"; then pass "$what"; else fail "$what"; fi; }

# rand_secret <file>: test-only random value, same format as secrets-init.
rand_secret() {
  [[ -e $1 ]] && return 0
  (umask 077 && printf 'p%s\n' "$(LC_ALL=C tr -dc 'A-Za-z0-9' </dev/urandom | head -c 47)" >"$1") && chmod 644 "$1"
}
secret() { tr -d '\n' <"$BOOELUO_SECRETS_DIR/$1"; }
sums() { (cd "$BOOELUO_SECRETS_DIR" && sha256sum -- * 2>/dev/null); }
project_containers() { $ENGINE ps -a --filter "label=com.docker.compose.project=$1" --format '{{.Names}}' | sort; }
cid() { $ENGINE inspect -f '{{.Id}}' "$1" 2>/dev/null; }

wait_cmd() { # <seconds> <cmd...>
  local s=$1; shift
  for ((i = 0; i < s; i++)); do "$@" >/dev/null 2>&1 && return 0; sleep 1; done
  return 1
}

start_external() {
  $ENGINE network exists "$EXT_NET" 2>/dev/null || $ENGINE network create "$EXT_NET" >/dev/null || return 1
  if [[ $PG == 0 ]]; then
    rand_secret "$BOOELUO_SECRETS_DIR/postgres_password"
    $ENGINE run -d --name "$EXT_PG" --network "$EXT_NET" --network-alias ext-pg \
      -e POSTGRES_USER=booeluo_processing -e POSTGRES_DB=booeluo_processing \
      -e POSTGRES_PASSWORD="$(secret postgres_password)" "$PG_IMAGE" >/dev/null || return 1
    wait_cmd 90 $ENGINE exec "$EXT_PG" pg_isready -h 127.0.0.1 -U booeluo_processing -d booeluo_processing || return 1
  fi
  if [[ $NATS == 0 ]]; then
    rand_secret "$BOOELUO_SECRETS_DIR/nats_password"
    $ENGINE run -d --name "$EXT_NATS" --network "$EXT_NET" --network-alias ext-nats \
      "$NATS_IMAGE" -js -sd /data/jetstream -m 8222 --user processing --pass "$(secret nats_password)" >/dev/null || return 1
    wait_cmd 60 $ENGINE exec "$EXT_NATS" wget -q -O /dev/null "http://127.0.0.1:8222/healthz?js-enabled-only=true" || return 1
  fi
  return 0
}

# Separately deployed Moebooru: its own Compose project with its own
# postgres-booru server, joined to the external network as ext-moebooru.
start_ext_booru() {
  mkdir -p "$MB_STATE/secrets" && chmod 700 "$MB_STATE" "$MB_STATE/secrets"
  local f
  for f in postgres_password postgres_migrator_password postgres_app_password nats_password api_admin_token \
    api_client_token booru_postgres_password moebooru_password_salt moebooru_owner_password moebooru_app_password \
    moebooru_admin_password; do rand_secret "$MB_STATE/secrets/$f"; done
  [[ -e $MB_STATE/secrets/moebooru_secret_key_base ]] || { od -An -N64 -tx1 /dev/urandom | tr -d ' \n' >"$MB_STATE/secrets/moebooru_secret_key_base"; chmod 644 "$MB_STATE/secrets/moebooru_secret_key_base"; }
  [[ -e $MB_STATE/secrets/moebooru_service_api_key ]] || { LC_ALL=C tr -dc 'A-Za-z0-9' </dev/urandom | head -c 43 >"$MB_STATE/secrets/moebooru_service_api_key"; chmod 644 "$MB_STATE/secrets/moebooru_service_api_key"; }
  : >"$MB_STATE/compose.env"
  mbdc() {
    (cd "$ROOT" && env -u BOOELUO_POSTGRES_HOST -u BOOELUO_NATS_URL -u BOOELUO_BOORU_ENDPOINT \
      COMPOSE_PROJECT_NAME="$MB_PROJECT" BOOELUO_SECRETS_DIR="$MB_STATE/secrets" \
      BOOELUO_BOORU_POSTGRES_HOST=postgres-booru BOOELUO_BOORU_DB_ADMIN_USER=booru_admin \
      BOOELUO_BOORU_DB_ADMIN_SECRET=booru_postgres_password BOOELUO_BOORU_POSTGRES_HOST_PORT=$((PORT_BASE + 91)) \
      BOOELUO_MOEBOORU_SERVER_HOST=ext-moebooru:3000 BOOELUO_MOEBOORU_URL_BASE=http://ext-moebooru:3000 \
      $ENGINE compose --env-file "$MB_STATE/compose.env" -f deploy/compose.yaml -f deploy/compose.booru.yaml \
      -f tests/topology/compose.external-booru.yaml "$@")
  }
  COMPOSE_PROFILES=bundled-postgres-booru,booru mbdc up -d --wait --wait-timeout 300 postgres-booru || return 1
  COMPOSE_PROFILES=bundled-postgres-booru,booru,booru-provision mbdc run --rm -T moebooru-provision || return 1
  COMPOSE_PROFILES=bundled-postgres-booru,booru mbdc up -d --wait --wait-timeout 600 moebooru || return 1
  # The Processing project uses the separate deployment's service API key.
  cp "$MB_STATE/secrets/moebooru_service_api_key" "$BOOELUO_SECRETS_DIR/moebooru_service_api_key" &&
    chmod 644 "$BOOELUO_SECRETS_DIR/moebooru_service_api_key"
}

roles_healthy() {
  local r c ok=0
  for r in "${ROLES[@]}"; do
    c="$PROJECT-$r-1"
    [[ "$($ENGINE inspect -f '{{.State.Health.Status}}' "$c" 2>/dev/null)" == healthy ]] || { echo "    $c not healthy"; ok=1; }
    $ENGINE exec "$c" /app -healthcheck >/dev/null 2>&1 || { echo "    $c: /app -healthcheck failed"; ok=1; }
  done
  [[ "$($ENGINE inspect -f '{{.State.ExitCode}}' "$PROJECT-migrate-1" 2>/dev/null)" == 0 ]] || { echo "    migrate did not exit 0"; ok=1; }
  return $ok
}

only_selected_servers() {
  local got want=() s
  got=$(project_containers "$PROJECT")
  echo "    project containers: $(tr '\n' ' ' <<<"$got")"
  [[ $PG -ge 1 ]] && want+=(postgres)
  [[ $PG -eq 2 ]] && want+=(postgres-booru)
  [[ $NATS -eq 1 ]] && want+=(nats)
  for s in postgres postgres-booru nats; do
    if [[ " ${want[*]} " == *" $s "* ]]; then
      grep -qx "$PROJECT-$s-1" <<<"$got" || { echo "    selected server $s missing"; return 1; }
    else
      ! grep -qx "$PROJECT-$s-1" <<<"$got" || { echo "    unselected bundled server $s exists (fallback)"; return 1; }
    fi
  done
  return 0
}

external_serves() {
  local n
  if [[ $PG == 0 ]]; then
    n=$($ENGINE exec "$EXT_PG" psql -X -At -U booeluo_processing -d booeluo_processing \
      -c "select count(*) from pg_stat_activity where usename='booeluo_app'" 2>/dev/null | tail -1)
    echo "    ext-pg booeluo_app sessions: ${n:-?}"
    [[ ${n:-0} -ge 1 ]] || return 1
  fi
  if [[ $NATS == 0 ]]; then
    n=$($ENGINE exec "$EXT_NATS" wget -q -O - http://127.0.0.1:8222/varz 2>/dev/null | sed -n 's/.*"connections": *\([0-9]*\).*/\1/p' | head -1)
    echo "    ext-nats client connections: ${n:-?}"
    [[ ${n:-0} -ge 1 ]] || return 1
  fi
  return 0
}

# The plan of an external topology whose roles still name the bundled
# service is refused (exit 3): no silent bundled replacement.
external_plan_refused() {
  local out rc
  out=$(cd "$ROOT" && env -u BOOELUO_POSTGRES_HOST -u BOOELUO_NATS_URL make --no-print-directory \
    CONTAINER_ENGINE="$ENGINE" COMPOSE="$MAKE_COMPOSE" bootstrap-plan 2>&1)
  rc=$?
  echo "$out" | grep -E 'REFUSED|Error [0-9]' | sed 's/^/    /' | head -4
  # make reports the script's exit status 3 (refused) as "Error 3".
  [[ $rc != 0 ]] && grep -q 'Error 3' <<<"$out" && grep -q REFUSED <<<"$out"
}

fixture_job() {
  local tok id st r
  tok=$(secret api_client_token)
  r=$(curl -sS -m 20 -X POST "$API/v1/jobs" -H "Authorization: Bearer $tok" -H 'Content-Type: application/json' \
    -H "Idempotency-Key: topo-$PROJECT-$(date +%s%N)" -d '{"source_key":"images/gradient-4x4.ppm"}') || return 1
  id=$(jq -r '.id // empty' <<<"$r")
  [[ -n $id ]] || { echo "    submit: $r"; return 1; }
  for ((i = 0; i < 120; i++)); do
    st=$(curl -sS -m 10 -H "Authorization: Bearer $tok" "$API/v1/jobs/$id" | jq -r .state)
    case $st in succeeded) echo "    job $id succeeded after ${i}s"; return 0 ;; failed | canceled) break ;; esac
    sleep 1
  done
  echo "    job $id state $st"
  return 1
}

server_ids() { local s; for s in postgres postgres-booru nats; do echo "$s $(cid "$PROJECT-$s-1")"; done; }

rerun_idempotent() {
  local s0 s1 c0 c1 st0 st1 out rc
  s0=$(sums) c0=$(server_ids) st0=$(cat "$BOOELUO_BOOTSTRAP_STATE")
  out=$(mk bootstrap 2>&1); rc=$?
  s1=$(sums) c1=$(server_ids) st1=$(cat "$BOOELUO_BOOTSTRAP_STATE")
  echo "$out" | grep -E 'unchanged|REFUSED|exists, keeping' | sed 's/^/    /' | head -12
  [[ $rc == 0 && "$s0" == "$s1" && "$c0" == "$c1" && "$st0" == "$st1" ]] && grep -q "state .* unchanged" <<<"$out"
}

count_change_refused() {
  local other s0 s1 st0 st1 out rc
  other=$(((PG + 1) % 3))
  s0=$(sums) st0=$(cat "$BOOELUO_BOOTSTRAP_STATE")
  out=$(mk bootstrap POSTGRES_INSTANCES=$other 2>&1); rc=$?
  s1=$(sums) st1=$(cat "$BOOELUO_BOOTSTRAP_STATE")
  echo "$out" | grep -E 'REFUSED|Error [0-9]' | sed 's/^/    /' | head -3
  echo "    make exit $rc (POSTGRES_INSTANCES=$other)"
  # make reports the script's exit status 3 (refused) as "Error 3".
  [[ $rc != 0 && "$s0" == "$s1" && "$st0" == "$st1" ]] && grep -q 'Error 3' <<<"$out"
}

# A random 48x48 RGB PNG (incompressible), unique per run.
make_png() {
  python3 -I -c '
import os, struct, sys, zlib
w = h = 48
raw = b"".join(b"\x00" + os.urandom(w * 3) for _ in range(h))
def chunk(t, d): return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xffffffff)
sys.stdout.buffer.write(b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0))
  + chunk(b"IDAT", zlib.compress(raw)) + chunk(b"IEND", b""))' >"$1"
}

storage_smoke() {
  if [[ $EXT_BOORU == 1 ]]; then
    start_ext_booru || { echo "    separate Moebooru deployment failed"; return 1; }
  else
    mk booru-secrets-init >/dev/null || return 1
    mk booru-provision || return 1
    mk booru-up || return 1
  fi
  mk ingestion-up || return 1
  local tok png id st sha r
  tok=$(secret api_client_token)
  png="$STATE/smoke.png"; make_png "$png"; sha=$(sha256sum <"$png" | cut -c1-64)
  r=$(curl -sS -m 30 -X POST "$API/v1/uploads?plan=p1-storage-v1" -H "Authorization: Bearer $tok" \
    -H "Idempotency-Key: topo-storage-$(date +%s%N)" -H 'Content-Type: image/png' --data-binary @"$png") || return 1
  id=$(jq -r '.id // empty' <<<"$r")
  [[ -n $id ]] || { echo "    upload: $r"; return 1; }
  for ((i = 0; i < 240; i++)); do
    r=$(curl -sS -m 10 -H "Authorization: Bearer $tok" "$API/v1/jobs/$id")
    st=$(jq -r '.storage.state // empty' <<<"$r")
    [[ $st == stored || $(jq -r .state <<<"$r") == failed ]] && break
    sleep 1
  done
  echo "    storage: $(jq -c '{state, storage: (.storage | {state, post_id, provenance, transformed, upload_sha256, stored_sha256})}' <<<"$r")"
  [[ $st == stored && $(jq -r .storage.stored_sha256 <<<"$r") == "$sha" && $(jq -r .storage.upload_sha256 <<<"$r") == "$sha" ]] || return 1
  if [[ $EXT_BOORU == 1 ]]; then
    # No bundled Moebooru in the Processing project (separately deployed).
    ! project_containers "$PROJECT" | grep -q -- '-moebooru' || { echo "    project contains a moebooru container"; return 1; }
    echo "    Moebooru served by separate project $MB_PROJECT: $(project_containers "$MB_PROJECT" | tr '\n' ' ')"
  fi
  return 0
}

# metadata_smoke: worker-metadata up, then a p1-storage-v2 upload is stored
# and its source metadata becomes available (needs the storage smoke's
# Moebooru and worker-ingestion).
metadata_smoke() {
  mk metadata-up || return 1
  local tok png id r st ms
  tok=$(secret api_client_token)
  png="$STATE/smoke-v2.png"; make_png "$png"
  r=$(curl -sS -m 30 -X POST "$API/v1/uploads?plan=p1-storage-v2" -H "Authorization: Bearer $tok" \
    -H "Idempotency-Key: topo-metadata-$(date +%s%N)" -H 'Content-Type: image/png' --data-binary @"$png") || return 1
  id=$(jq -r '.id // empty' <<<"$r")
  [[ -n $id && $(jq -r .plan_version <<<"$r") == p1-storage-v2 ]] || { echo "    upload: $r"; return 1; }
  for ((i = 0; i < 240; i++)); do
    r=$(curl -sS -m 10 -H "Authorization: Bearer $tok" "$API/v1/jobs/$id")
    st=$(jq -r .state <<<"$r")
    [[ $st == succeeded || $st == failed || $st == canceled ]] && break
    sleep 1
  done
  echo "    v2 job: $(jq -c '{state, plan_version, steps: [.steps[] | {name, state, attempt}], storage: .storage.state, metadata: (.metadata | {state, version, error_code, tags: .snapshot.tags, booru_md5: .snapshot.booru_md5})}' <<<"$r")"
  ms=$(jq -r '.metadata.snapshot.booru_md5 // empty' <<<"$r")
  [[ $st == succeeded && $(jq -r .storage.state <<<"$r") == stored && $(jq -r .metadata.state <<<"$r") == available &&
    $(jq -r .metadata.version <<<"$r") == 1 && -n $ms && $ms == $(jq -r .storage.booru_md5 <<<"$r") ]] || return 1
  [[ "$($ENGINE inspect -f '{{.State.Health.Status}}' "$PROJECT-worker-metadata-1" 2>/dev/null)" == healthy ]] ||
    { echo "    $PROJECT-worker-metadata-1 not healthy"; return 1; }
  return 0
}

teardown_case() {
  # Never fall back to the default project (compose.yaml names it booeluo).
  [[ -n ${PROJECT:-} && ${COMPOSE_PROJECT_NAME:-} == "$PROJECT" && $PROJECT == "$PREFIX"-p* ]] ||
    { echo "  teardown refused: project '${COMPOSE_PROJECT_NAME:-}' is not a case project of $PREFIX" >&2; return 1; }
  echo "  teardown $PROJECT"
  (cd "$ROOT" && COMPOSE_PROFILES=$ALL_PROFILES $MAKE_COMPOSE -f deploy/compose.booru.yaml down -v --remove-orphans --timeout 40) >/dev/null 2>&1 ||
    (cd "$ROOT" && COMPOSE_PROFILES=$ALL_PROFILES $ENGINE compose --env-file /dev/null -f deploy/compose.yaml -f deploy/compose.booru.yaml down -v --remove-orphans --timeout 40) >/dev/null 2>&1
  if [[ -d $MB_STATE ]]; then
    : >"$MB_STATE/compose.env"
    (cd "$ROOT" && COMPOSE_PROJECT_NAME="$MB_PROJECT" BOOELUO_SECRETS_DIR="$MB_STATE/secrets" \
      COMPOSE_PROFILES=bundled-postgres-booru,booru,booru-provision $ENGINE compose --env-file "$MB_STATE/compose.env" \
      -f deploy/compose.yaml -f deploy/compose.booru.yaml -f tests/topology/compose.external-booru.yaml down -v --remove-orphans --timeout 40) >/dev/null 2>&1
  fi
  $ENGINE rm -f -v "$EXT_PG" "$EXT_NATS" >/dev/null 2>&1
  $ENGINE network exists "$EXT_NET" 2>/dev/null && $ENGINE network rm "$EXT_NET" >/dev/null 2>&1
  rm -rf -- "$STATE"
  local left
  left=$( (project_containers "$PROJECT"; project_containers "$MB_PROJECT"; $ENGINE volume ls -q | grep -E "^($PROJECT|$MB_PROJECT)_"; $ENGINE network ls --format '{{.Name}}' | grep -E "^($PROJECT)") | tr '\n' ' ')
  [[ -z ${left// /} ]] && echo "  teardown complete (no containers, volumes or networks of $PROJECT left)" || echo "  teardown LEFT: $left"
}

run_case() {
  local c=$1
  setup_case "$c"
  PASSES=() FAILS=()
  echo "=== case POSTGRES_INSTANCES=$PG NATS_INSTANCES=$NATS project=$PROJECT ports $P-$((P + 4)) external=$EXTERNAL storage=$STORAGE ext_booru=$EXT_BOORU"
  if project_containers "$PROJECT" | grep -q . || $ENGINE network exists "$EXT_NET" 2>/dev/null; then
    echo "  FAIL project $PROJECT already has resources; run: $0 down $c"; return 1
  fi
  mkdir -p "$BOOELUO_SECRETS_DIR" && chmod 700 "$STATE" "$BOOELUO_SECRETS_DIR"

  check "render (deploy/bootstrap.sh render)" bash -c "cd '$ROOT' && COMPOSE='$MAKE_COMPOSE' POSTGRES_INSTANCES=$PG NATS_INSTANCES=$NATS deploy/bootstrap.sh render"
  if [[ $EXTERNAL == 1 ]]; then
    check "external servers started (network $EXT_NET)" start_external
  fi
  check "make bootstrap POSTGRES_INSTANCES=$PG NATS_INSTANCES=$NATS" mk bootstrap POSTGRES_INSTANCES=$PG NATS_INSTANCES=$NATS
  if [[ $PG == 0 ]]; then
    check "make processing-db-provision (external PostgreSQL)" mk processing-db-provision
  fi
  if ! mk compose-up; then fail "make compose-up"; return 1; fi
  pass "make compose-up (up --wait)"
  check "roles healthy (engine health + /app -healthcheck)" roles_healthy
  check "only the selected bundled servers exist" only_selected_servers
  if [[ $EXTERNAL == 1 ]]; then
    check "external servers serve the roles" external_serves
    check "external plan naming bundled services is refused" external_plan_refused
  fi
  check "P0 fixture job via the API" fixture_job
  check "bootstrap rerun idempotent (state, secrets, servers unchanged)" rerun_idempotent
  check "count change refused without BOOTSTRAP_TRANSITION" count_change_refused
  check "make bootstrap-check" mk bootstrap-check
  if [[ $STORAGE == 1 ]]; then
    if storage_smoke; then
      pass "storage smoke (p1-storage-v1 upload stored)"
      check "metadata smoke (metadata-up; p1-storage-v2 upload stored, metadata available)" metadata_smoke
    else
      fail "storage smoke (p1-storage-v1 upload stored)"
    fi
  fi
  echo "  case $c: ${#PASSES[@]} passed, ${#FAILS[@]} failed"
  [[ ${#FAILS[@]} == 0 ]]
}

# run_one <case>: run_case, then teardown unless TOPO_KEEP=1.
run_one() {
  local rc
  run_case "$1"; rc=$?
  [[ ${TOPO_KEEP:-} == 1 ]] || teardown_case
  return $rc
}

case "${1:-}" in
run)
  summary=() rc=0
  for c in $CASES; do
    log="$LOG_DIR/topo-p${c%%:*}n${c##*:}.log"
    if (run_one "$c") >"$log" 2>&1; then summary+=("PASS $c ($log)"); else summary+=("FAIL $c ($log)"); rc=1; fi
    grep -E '^  (PASS|FAIL|teardown)' "$log"
    echo "${summary[-1]}"
  done
  echo "=== topology summary"
  printf '%s\n' "${summary[@]}"
  exit $rc
  ;;
case)
  run_one "${2:?case pg:n}"
  ;;
down)
  setup_case "${2:?case pg:n}"
  teardown_case
  ;;
*)
  echo "usage: $0 run | case <pg:n> | down <pg:n>" >&2
  exit 2
  ;;
esac
