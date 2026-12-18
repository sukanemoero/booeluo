#!/usr/bin/env bash
# Adoption of an existing (P0-shaped) installation, end to end, on a
# disposable Compose project (docs/operations.md#adopting-an-existing-installation):
#
#   1. old flow: the stack runs with the legacy superuser wiring
#      (deploy/postgres/compose.legacy-superuser.yaml): migrate and every role
#      log in as the superuser booeluo_processing, which owns every object;
#      a fixture job and a staged upload are processed (tests/acceptance);
#   2. the roles are stopped; `make processing-db-provision` WITHOUT
#      ADOPT_OWNER is refused and changes nothing;
#   3. `make processing-db-provision ADOPT_OWNER=booeluo_processing` moves the
#      ownership to booeluo_migrator and grants booeluo_app; a rerun (without
#      ADOPT_OWNER) and `make processing-db-check` succeed unchanged;
#   4. the normal wiring starts (migrate as booeluo_migrator, roles as
#      booeluo_app): the earlier jobs are still there, a new end-to-end run
#      passes and the privilege tests (tests/dbprivileges) pass against the
#      live stack.
# The project is removed (containers, network, its own volumes) at the end.
#
#   BOOELUO_DBPRIV_PROJECT=booeluo-<name> tests/dbprivileges/adopt.sh
#
# Environment:
#   BOOELUO_DBPRIV_PROJECT     required, ^booeluo-[a-z0-9][a-z0-9-]{0,40}$, never "booeluo"
#   BOOELUO_DBPRIV_ENGINE      container CLI (default podman)
#   BOOELUO_DBPRIV_API_PORT / _PG_PORT / _NATS_PORT   loopback ports (default 57540/57541/57542)
#   BOOELUO_DBPRIV_IMAGE_TAG   role image tag (default 0.1.0-p0-dbpriv); BOOELUO_DBPRIV_BUILD=0 reuses it
#   BOOELUO_DBPRIV_STATE_DIR   secrets and env file (default ${TMPDIR:-/tmp}/booeluo-dbpriv/<project>)
#   BOOELUO_DBPRIV_KEEP=1      keep the project afterwards
set -euo pipefail

die() { echo "adopt.sh: $*" >&2; exit 2; }
log() { echo "adopt.sh: $*" >&2; }

PROJECT=${BOOELUO_DBPRIV_PROJECT:-}
[[ "$PROJECT" =~ ^booeluo-[a-z0-9][a-z0-9-]{0,40}$ ]] || die "BOOELUO_DBPRIV_PROJECT must match ^booeluo-[a-z0-9-]+ (got '$PROJECT')"
ENGINE=${BOOELUO_DBPRIV_ENGINE:-podman}
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
STATE=${BOOELUO_DBPRIV_STATE_DIR:-${TMPDIR:-/tmp}/booeluo-dbpriv/$PROJECT}
(umask 077 && mkdir -p -- "$STATE/secrets")
STATE=$(cd -- "$STATE" && pwd)
API_PORT=${BOOELUO_DBPRIV_API_PORT:-57540}
PG_PORT=${BOOELUO_DBPRIV_PG_PORT:-57541}
NATS_PORT=${BOOELUO_DBPRIV_NATS_PORT:-57542}
ROLES=(api coordinator outbox worker-embedding)
SECRETS=(postgres_password postgres_migrator_password postgres_app_password nats_password api_admin_token api_client_token)

while read -r v; do [[ "$v" == BOOELUO_DBPRIV_* ]] || unset "$v"; done < <(compgen -e | grep '^BOOELUO_' || true)
export COMPOSE_PROJECT_NAME="$PROJECT" COMPOSE_PROFILES=bundled
export BOOELUO_SECRETS_DIR="$STATE/secrets" BOOELUO_IMAGE_TAG="${BOOELUO_DBPRIV_IMAGE_TAG:-0.1.0-p0-dbpriv}"
export BOOELUO_API_HOST_PORT="$API_PORT" BOOELUO_POSTGRES_HOST_PORT="$PG_PORT" BOOELUO_NATS_HOST_PORT="$NATS_PORT"
: >"$STATE/compose.env"
BASE=("$ENGINE" compose --env-file "$STATE/compose.env" -f deploy/compose.yaml)
dc() { (cd "$ROOT" && "${BASE[@]}" "$@"); }
dc_legacy() { (cd "$ROOT" && "${BASE[@]}" -f deploy/postgres/compose.legacy-superuser.yaml "$@"); }
mk() { make -s --no-print-directory -C "$ROOT" -f Makefile -f deploy/postgres/processing.mk "CONTAINER_ENGINE=$ENGINE" "DOTENV_FILE=$STATE/compose.env" COMPOSE_OVERRIDE= "COMPOSE=${BASE[*]}" "$@"; }
psql_admin() { dc exec -T postgres psql -X -At -h 127.0.0.1 -U booeluo_processing -d booeluo_processing -c "$1"; }

cleanup() {
	if [[ "${BOOELUO_DBPRIV_KEEP:-}" == 1 ]]; then log "keeping project $PROJECT"; return; fi
	log "removing project $PROJECT"
	COMPOSE_PROFILES=bundled,provision dc_legacy down -v --remove-orphans --timeout 60 >/dev/null 2>&1 || true
	for f in "${SECRETS[@]}"; do rm -f -- "$STATE/secrets/$f"; done
	rm -f -- "$STATE/compose.env"; rmdir -- "$STATE/secrets" "$STATE" 2>/dev/null || true
}
trap cleanup EXIT

for f in "${SECRETS[@]}"; do
	[[ -e "$STATE/secrets/$f" ]] || { printf 'dbp%s\n' "$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')" >"$STATE/secrets/$f"; chmod 644 "$STATE/secrets/$f"; }
done
chmod 700 "$STATE/secrets"
PW=$(<"$STATE/secrets/postgres_password")
DSN_BASE="127.0.0.1:$PG_PORT/booeluo_processing?sslmode=disable"

e2e() { # min-prior-jobs
	(cd "$ROOT" && BOOELUO_ACC_STACK=1 BOOELUO_ACC_API_URL="http://127.0.0.1:$API_PORT" BOOELUO_ACC_SECRETS_DIR="$STATE/secrets" \
		BOOELUO_ACC_POSTGRES_DSN="postgres://booeluo_processing:$PW@$DSN_BASE" BOOELUO_ACC_FIXTURE_DIR="$ROOT/testdata/fixtures" \
		BOOELUO_ACC_IDLE=1s BOOELUO_ACC_MIN_PRIOR_JOBS="$1" go test -count=1 -v -run '^TestStackEndToEnd$' ./tests/acceptance/)
}

# 1. Old flow (P0 shape).
if [[ "${BOOELUO_DBPRIV_BUILD:-1}" != 0 ]]; then log "building images (tag $BOOELUO_IMAGE_TAG)"; dc build; fi
log "1. legacy superuser wiring (P0 shape)"
dc_legacy up -d --wait --wait-timeout 300
e2e 0
owners=$(psql_admin "SELECT string_agg(DISTINCT pg_get_userbyid(relowner)::text, ',') FROM pg_class WHERE relnamespace = 'public'::regnamespace AND relkind = 'r'")
roles=$(psql_admin "SELECT count(*) FROM pg_roles WHERE rolname IN ('booeluo_migrator','booeluo_app')")
[[ "$owners" == booeluo_processing && "$roles" == 0 ]] || die "not P0-shaped: owners=$owners new roles=$roles"
jobs_before=$(psql_admin "SELECT count(*) FROM jobs")
log "P0-shaped: tables owned by $owners, $jobs_before job(s)"

log "2. make compose-up with the new wiring is refused by its preflight and recreates nothing"
ids_before=$(dc ps -a -q | sort | tr '\n' ' ')
if out=$(mk compose-up 2>&1); then echo "$out"; die "compose-up accepted an unadopted P0 installation"; fi
echo "$out" | grep -v '^\[' | tail -8
grep -q "processing-db-preflight: the Processing database roles are not provisioned" <<<"$out" || die "preflight message missing"
[[ "$(dc ps -a -q | sort | tr '\n' ' ')" == "$ids_before" ]] || die "the refused compose-up changed containers"
log "stop the roles; provisioning without ADOPT_OWNER must be refused"
dc stop "${ROLES[@]}"
if out=$(mk processing-db-provision 2>&1); then echo "$out"; die "provisioning without ADOPT_OWNER succeeded on a P0 installation"; fi
echo "$out"
grep -q "existing installation: objects in schema public are owned by other roles" <<<"$out" || die "refusal message missing"
roles=$(psql_admin "SELECT count(*) FROM pg_roles WHERE rolname IN ('booeluo_migrator','booeluo_app')")
owners=$(psql_admin "SELECT string_agg(DISTINCT pg_get_userbyid(relowner)::text, ',') FROM pg_class WHERE relnamespace = 'public'::regnamespace AND relkind = 'r'")
[[ "$roles" == 0 && "$owners" == booeluo_processing ]] || die "refused provisioning changed something: roles=$roles owners=$owners"

log "3. explicit adoption, rerun, check"
mk processing-db-provision ADOPT_OWNER=booeluo_processing
owners=$(psql_admin "SELECT string_agg(DISTINCT pg_get_userbyid(relowner)::text, ',') FROM pg_class WHERE relnamespace = 'public'::regnamespace AND relkind IN ('r','S','i')")
[[ "$owners" == booeluo_migrator ]] || die "ownership after adoption: $owners"
hash_before=$(psql_admin "SELECT md5(string_agg(rolname || rolpassword, ',' ORDER BY rolname)) FROM pg_authid WHERE rolname IN ('booeluo_migrator','booeluo_app')")
mk processing-db-provision
mk processing-db-check
hash_after=$(psql_admin "SELECT md5(string_agg(rolname || rolpassword, ',' ORDER BY rolname)) FROM pg_authid WHERE rolname IN ('booeluo_migrator','booeluo_app')")
[[ "$hash_before" == "$hash_after" ]] || die "a rerun changed a role password"
log "rerun idempotent: role passwords unchanged"

log "4. normal wiring: migrate as booeluo_migrator, roles as booeluo_app"
dc up -d --wait --wait-timeout 300
migrate_user=$(dc logs --no-color migrate 2>/dev/null | grep -o '"user":"[a-z_]*"' | tail -1)
log "migrate logged $migrate_user"
[[ "$migrate_user" == '"user":"booeluo_migrator"' ]] || die "migrate did not use booeluo_migrator"
e2e "$jobs_before"
(cd "$ROOT" && BOOELUO_DBPRIV_EXPECT_SESSIONS=1 \
	BOOELUO_DBPRIV_ADMIN_DSN="postgres://booeluo_processing:$PW@$DSN_BASE" \
	BOOELUO_DBPRIV_MIGRATOR_DSN="postgres://booeluo_migrator:$(<"$STATE/secrets/postgres_migrator_password")@$DSN_BASE" \
	BOOELUO_DBPRIV_APP_DSN="postgres://booeluo_app:$(<"$STATE/secrets/postgres_app_password")@$DSN_BASE" \
	go test -count=1 -v ./tests/dbprivileges/)
log "adoption path passed"
