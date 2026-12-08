#!/usr/bin/env bash
# Storage fault-matrix acceptance runner (tests/acceptance/storage_*_test.go,
# tests/acceptance/STORAGE.md).
#
# Starts disposable infrastructure named after the test project, runs the
# role binaries (api, coordinator, outbox, worker-ingestion, worker-metadata,
# migrate) as real
# processes against it, injects faults, and removes exactly what it created:
#
#   <project>-pg, <project>-nats     Processing PostgreSQL (pgvector) and NATS
#                                    (JetStream) containers, like faults.sh;
#                                    each scenario creates and drops its own
#                                    database and resets the IMAGEGRAPH_* streams
#   compose project <project>        the real pinned Moebooru image
#                                    (deploy/compose.booru.yaml) on its own
#                                    bundled postgres-booru server, published on
#                                    127.0.0.1:BOOELUO_ACC_BOORU_PORT; its
#                                    url_base is the scenario's Booru fault proxy
#                                    (127.0.0.1:BOOELUO_ACC_BOORU_PROXY_PORT), so
#                                    the file URLs Moebooru reports have the
#                                    origin the ingestion worker is configured with
#
#   BOOELUO_ACC_PROJECT=booeluo-acc-storage tests/acceptance/storage.sh run ['^TestAccStorage']
#   tests/acceptance/storage.sh up | test [regexp] | status | logs | down
#
# Environment:
#   BOOELUO_ACC_PROJECT        required; ^booeluo-acc-[a-z0-9][a-z0-9-]{0,40}$
#   BOOELUO_ACC_ENGINE         container CLI (default podman)
#   BOOELUO_ACC_COMPOSE        compose command (default "<engine> compose")
#   BOOELUO_ACC_PG_PORT        Processing PostgreSQL loopback port (default 55460)
#   BOOELUO_ACC_NATS_PORT      NATS loopback port (default 54250)
#   BOOELUO_ACC_BOORU_PORT     Moebooru loopback port (default 18310)
#   BOOELUO_ACC_BOORU_PG_PORT  postgres-booru loopback port (default 55461)
#   BOOELUO_ACC_CLAMAV_ADDR    required: clamd host:port (tcp) for the upload
#                              security gate of worker-ingestion (not started
#                              here; e.g. the deploy/clamav image on loopback)
#   BOOELUO_ACC_BOORU_PROXY_PORT  Booru fault proxy port, opened by each
#                              scenario (default 18311)
#   BOOELUO_ACC_MOEBOORU_IMAGE_TAG  Moebooru image tag, built beforehand with
#                              `make booru-image BOOELUO_MOEBOORU_IMAGE_TAG=<tag>`
#                              (default fc5b4e28-b2-wb2); never built here
#   BOOELUO_ACC_STATE_DIR      test-only secrets (default ${TMPDIR:-/tmp}/booeluo-acc/<project>-storage)
#   BOOELUO_ACC_KEEP=1         `run` leaves everything up (remove with `down`)
#   BOOELUO_ACC_RACE=1         build the role binaries with -race
#   BOOELUO_ACC_TIMEOUT        go test -timeout (default 90m)
#
# Never shares a broker with test-integration, test-e2e or test-acceptance
# (all of them reset the IMAGEGRAPH_* streams). deploy/secrets/ is never read.
set -euo pipefail

PG_IMAGE=docker.io/pgvector/pgvector:0.8.7-pg18-bookworm@sha256:38681dc6eaf55308e2a4c6de392d131652dcfac70e1263e35cd9b5ea3fe39782
NATS_IMAGE=docker.io/library/nats:2.15.3-alpine3.22@sha256:558394a23dd3c36f2d3a64b51865fd09908010e80a542cea5e75c2af543ed62a

die() { echo "storage.sh: $*" >&2; exit 2; }
log() { echo "storage.sh: $*" >&2; }

PROJECT=${BOOELUO_ACC_PROJECT:-}
[[ "$PROJECT" =~ ^booeluo-acc-[a-z0-9][a-z0-9-]{0,40}$ ]] ||
  die "BOOELUO_ACC_PROJECT must be set to a test project name matching ^booeluo-acc-[a-z0-9-]+ (got '${PROJECT}')"
read -r -a ENGINE <<<"${BOOELUO_ACC_ENGINE:-podman}"
read -r -a COMPOSE <<<"${BOOELUO_ACC_COMPOSE:-${ENGINE[*]} compose}"
PG_PORT=${BOOELUO_ACC_PG_PORT:-55460}
NATS_PORT=${BOOELUO_ACC_NATS_PORT:-54250}
BOORU_PORT=${BOOELUO_ACC_BOORU_PORT:-18310}
BOORU_PG_PORT=${BOOELUO_ACC_BOORU_PG_PORT:-55461}
PROXY_PORT=${BOOELUO_ACC_BOORU_PROXY_PORT:-18311}
IMAGE_TAG=${BOOELUO_ACC_MOEBOORU_IMAGE_TAG:-fc5b4e28-b2-wb2}
PG_NAME="$PROJECT-pg"
NATS_NAME="$PROJECT-nats"
BOORU_CONTAINER="$PROJECT-moebooru-1"
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
STATE=${BOOELUO_ACC_STATE_DIR:-${TMPDIR:-/tmp}/booeluo-acc/$PROJECT-storage}
(umask 077 && mkdir -p -- "$STATE/secrets") || die "cannot create state directory $STATE"
chmod 700 -- "$STATE" "$STATE/secrets"
STATE=$(cd -- "$STATE" && pwd)
SECRETS="$STATE/secrets"

# Drop the caller's BOOELUO_* overrides (Compose pass-through variables).
while read -r v; do
  [[ "$v" == BOOELUO_ACC_* ]] || unset "$v"
done < <(compgen -e | grep '^BOOELUO_' || true)

export COMPOSE_PROFILES=bundled-postgres-booru,booru
export BOOELUO_SECRETS_DIR="$SECRETS"
export BOOELUO_MOEBOORU_IMAGE_TAG="$IMAGE_TAG"
export BOOELUO_MOEBOORU_HOST_PORT="$BOORU_PORT"
export BOOELUO_BOORU_POSTGRES_HOST_PORT="$BOORU_PG_PORT"
export BOOELUO_BOORU_POSTGRES_HOST=postgres-booru
export BOOELUO_BOORU_DB_ADMIN_USER=booru_admin BOOELUO_BOORU_DB_ADMIN_SECRET=booru_postgres_password
# Generated absolute URLs (file_url) point at the scenario's fault proxy.
export BOOELUO_MOEBOORU_SERVER_HOST="127.0.0.1:$PROXY_PORT"
export BOOELUO_MOEBOORU_URL_BASE="http://127.0.0.1:$PROXY_PORT"
: >"$STATE/compose.env"
FILES=(-f deploy/compose.yaml -f deploy/compose.booru.yaml -f deploy/moebooru/compose.publish.yaml)
dc() { (cd "$ROOT" && "${COMPOSE[@]}" --env-file "$STATE/compose.env" -p "$PROJECT" "${FILES[@]}" "$@"); }

exists() { "${ENGINE[@]}" container exists "$1" 2>/dev/null || "${ENGINE[@]}" inspect "$1" >/dev/null 2>&1; }

rand() { printf '%s%s' "$1" "$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')"; }

make_secrets() {
  local f p
  # Processing infrastructure (test containers, never mounted into Moebooru).
  for f in acc_pg_password acc_nats_password; do
    p="$SECRETS/$f"
    [[ -e "$p" ]] || (umask 077 && rand acc >"$p")
  done
  # Compose-declared secrets (all of deploy/compose.yaml must resolve) and
  # the Moebooru ones (booru-secrets-init formats).
  for f in postgres_password postgres_migrator_password postgres_app_password nats_password api_admin_token \
    api_client_token booru_postgres_password moebooru_password_salt moebooru_owner_password \
    moebooru_app_password moebooru_admin_password; do
    p="$SECRETS/$f"
    [[ -e "$p" ]] || { rand p >"$p"; chmod 644 "$p"; }
  done
  p="$SECRETS/moebooru_secret_key_base"
  [[ -e "$p" ]] || { (od -An -N64 -tx1 /dev/urandom | tr -d ' \n') >"$p"; chmod 644 "$p"; }
  p="$SECRETS/moebooru_service_api_key"
  if [[ ! -e "$p" ]]; then
    local k
    k=$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')
    printf '%s\n' "${k:0:43}" >"$p"
    chmod 644 "$p"
  fi
}

cmd_up() {
  for n in "$PG_NAME" "$NATS_NAME" "$BOORU_CONTAINER"; do
    exists "$n" && die "container $n already exists; remove it (storage.sh down) or choose another BOOELUO_ACC_PROJECT"
  done
  "${ENGINE[@]}" image exists "localhost/booeluo/moebooru:$IMAGE_TAG" 2>/dev/null ||
    die "image localhost/booeluo/moebooru:$IMAGE_TAG is missing; build it with make booru-image BOOELUO_MOEBOORU_IMAGE_TAG=$IMAGE_TAG"
  make_secrets
  log "starting $PG_NAME (127.0.0.1:$PG_PORT) and $NATS_NAME (127.0.0.1:$NATS_PORT)"
  "${ENGINE[@]}" run -d --name "$PG_NAME" --label "booeluo.acc.project=$PROJECT" -p "127.0.0.1:$PG_PORT:5432" \
    -e POSTGRES_USER=acc -e POSTGRES_PASSWORD="$(<"$SECRETS/acc_pg_password")" -e POSTGRES_DB=acc \
    "$PG_IMAGE" -c max_connections=300 >/dev/null
  "${ENGINE[@]}" run -d --name "$NATS_NAME" --label "booeluo.acc.project=$PROJECT" -p "127.0.0.1:$NATS_PORT:4222" \
    "$NATS_IMAGE" -js -sd /data/jetstream --user acc --pass "$(<"$SECRETS/acc_nats_password")" >/dev/null
  log "starting Moebooru (compose project $PROJECT, image tag $IMAGE_TAG, 127.0.0.1:$BOORU_PORT, url_base $BOOELUO_MOEBOORU_URL_BASE)"
  dc up -d --wait --wait-timeout 300 postgres-booru
  COMPOSE_PROFILES=bundled-postgres-booru,booru,booru-provision dc run --rm -T moebooru-provision
  dc up -d --wait --wait-timeout 600 moebooru
  for _ in $(seq 1 90); do
    if "${ENGINE[@]}" exec "$PG_NAME" pg_isready -h 127.0.0.1 -U acc -d acc >/dev/null 2>&1; then break; fi
    sleep 1
  done
  "${ENGINE[@]}" exec "$PG_NAME" pg_isready -h 127.0.0.1 -U acc -d acc >/dev/null || die "PostgreSQL did not become ready"
  curl -fsS -o /dev/null --max-time 10 "http://127.0.0.1:$BOORU_PORT/post.json?limit=1" || die "Moebooru is not answering on 127.0.0.1:$BOORU_PORT"
  log "infrastructure up"
}

cmd_test() {
  local run=${1:-^TestAccStorage}
  [ -n "${BOOELUO_ACC_CLAMAV_ADDR:-}" ] ||
    die "BOOELUO_ACC_CLAMAV_ADDR (clamd host:port) is required: worker-ingestion scans every upload before storing it"
  export BOOELUO_TEST_ACCEPTANCE=1 BOOELUO_TEST_STORAGE_ACCEPTANCE=1
  export BOOELUO_ACC_PG_ADMIN_DSN="postgres://acc:$(<"$SECRETS/acc_pg_password")@127.0.0.1:$PG_PORT/acc?sslmode=disable"
  export BOOELUO_ACC_NATS_URL="nats://127.0.0.1:$NATS_PORT" BOOELUO_ACC_NATS_USER=acc
  BOOELUO_ACC_NATS_PASSWORD="$(<"$SECRETS/acc_nats_password")"
  export BOOELUO_ACC_NATS_PASSWORD
  export BOOELUO_ACC_ENGINE="${ENGINE[*]}" BOOELUO_ACC_PG_CONTAINER="$PG_NAME" BOOELUO_ACC_NATS_CONTAINER="$NATS_NAME"
  export BOOELUO_ACC_BOORU_URL="http://127.0.0.1:$BOORU_PORT" BOOELUO_ACC_BOORU_PROXY_ADDR="127.0.0.1:$PROXY_PORT"
  export BOOELUO_ACC_BOORU_USER=booeluo_service BOOELUO_ACC_BOORU_API_KEY_FILE="$SECRETS/moebooru_service_api_key"
  export BOOELUO_ACC_BOORU_CONTAINER="$BOORU_CONTAINER"
  unset BOOELUO_TEST_E2E BOOELUO_TEST_POSTGRES_DSN BOOELUO_TEST_NATS_URL
  cd "$ROOT"
  go test -count=1 -v -timeout "${BOOELUO_ACC_TIMEOUT:-90m}" -run "$run" ./tests/acceptance/
}

cmd_down() {
  log "removing $PG_NAME, $NATS_NAME and compose project $PROJECT (with volumes)"
  "${ENGINE[@]}" rm -f -v "$PG_NAME" "$NATS_NAME" >/dev/null 2>&1 || true
  COMPOSE_PROFILES=bundled-postgres-booru,booru,booru-provision dc down -v --remove-orphans --timeout 60 || true
  rm -rf -- "$SECRETS"
  rm -f -- "$STATE/compose.env"
  rmdir -- "$STATE" 2>/dev/null || true
}

case "${1:-}" in
up) cmd_up ;;
test) cmd_test "${2:-}" ;;
status)
  "${ENGINE[@]}" ps -a --filter "name=^$PROJECT-" --format '{{.Names}} {{.Status}}'
  ;;
logs) dc logs --no-color --tail "${2:-200}" moebooru ;;
down) cmd_down ;;
run)
  if [[ "${BOOELUO_ACC_KEEP:-}" != 1 ]]; then trap cmd_down EXIT; fi
  cmd_up
  cmd_test "${2:-}"
  ;;
*) die "usage: $0 run [regexp] | up | test [regexp] | status | logs [n] | down" ;;
esac
