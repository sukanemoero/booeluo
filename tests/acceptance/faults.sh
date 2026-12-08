#!/usr/bin/env bash
# Process-level fault-injection acceptance tests (tests/acceptance/faults_test.go).
#
# Starts a dedicated, disposable PostgreSQL (pgvector) and NATS (JetStream)
# container named after the test project, runs the role binaries as real
# processes against them, injects faults, and removes exactly those two
# containers (and their anonymous volumes) afterwards. Nothing else is
# touched.
#
#   BOOELUO_ACC_PROJECT=booeluo-acc-faults tests/acceptance/faults.sh [go test -run regexp]
#
# Environment:
#   BOOELUO_ACC_PROJECT   required; must match ^booeluo-acc-[a-z0-9][a-z0-9-]{0,40}$
#   BOOELUO_ACC_ENGINE    container CLI (default: podman); e.g. docker
#   BOOELUO_ACC_PG_PORT   loopback port for PostgreSQL (default 55450)
#   BOOELUO_ACC_NATS_PORT loopback port for NATS (default 54240)
#   BOOELUO_ACC_KEEP=1    keep the containers after the run (debugging)
#   BOOELUO_ACC_RACE=1    build the role binaries with -race
#   BOOELUO_POSTGRES_SCHEMA  optional: run the scenarios in this PostgreSQL schema
#                         instead of public (roles inherit it; migrate creates it)
#
# The containers are never shared with `make test-integration` / `make test-e2e`:
# all of them reset the IMAGEGRAPH_* streams.
set -euo pipefail

PG_IMAGE=docker.io/pgvector/pgvector:0.8.7-pg18-bookworm@sha256:38681dc6eaf55308e2a4c6de392d131652dcfac70e1263e35cd9b5ea3fe39782
NATS_IMAGE=docker.io/library/nats:2.15.3-alpine3.22@sha256:558394a23dd3c36f2d3a64b51865fd09908010e80a542cea5e75c2af543ed62a

die() { echo "faults.sh: $*" >&2; exit 2; }

PROJECT=${BOOELUO_ACC_PROJECT:-}
[[ "$PROJECT" =~ ^booeluo-acc-[a-z0-9][a-z0-9-]{0,40}$ ]] ||
  die "BOOELUO_ACC_PROJECT must be set to a test project name matching ^booeluo-acc-[a-z0-9-]+ (got '${PROJECT}')"
read -r -a ENGINE <<<"${BOOELUO_ACC_ENGINE:-podman}"
PG_PORT=${BOOELUO_ACC_PG_PORT:-55450}
NATS_PORT=${BOOELUO_ACC_NATS_PORT:-54240}
PG_NAME="$PROJECT-pg"
NATS_NAME="$PROJECT-nats"
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
RUN=${1:-^TestAcc}

# Test-only credentials for throwaway containers (alphanumeric).
PG_PASS="acc$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')"
NATS_PASS="acc$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')"

cleanup() {
  if [[ "${BOOELUO_ACC_KEEP:-}" == 1 ]]; then
    echo "faults.sh: keeping $PG_NAME and $NATS_NAME (remove with: ${ENGINE[*]} rm -f -v $PG_NAME $NATS_NAME)"
    return
  fi
  "${ENGINE[@]}" rm -f -v "$PG_NAME" "$NATS_NAME" >/dev/null 2>&1 || true
}

for n in "$PG_NAME" "$NATS_NAME"; do
  if "${ENGINE[@]}" container exists "$n" 2>/dev/null || "${ENGINE[@]}" inspect "$n" >/dev/null 2>&1; then
    die "container $n already exists; remove it or choose another BOOELUO_ACC_PROJECT"
  fi
done
trap cleanup EXIT

"${ENGINE[@]}" run -d --name "$PG_NAME" -p "127.0.0.1:$PG_PORT:5432" \
  -e POSTGRES_USER=acc -e POSTGRES_PASSWORD="$PG_PASS" -e POSTGRES_DB=acc \
  "$PG_IMAGE" -c max_connections=200 >/dev/null
"${ENGINE[@]}" run -d --name "$NATS_NAME" -p "127.0.0.1:$NATS_PORT:4222" \
  "$NATS_IMAGE" -js -sd /data/jetstream --user acc --pass "$NATS_PASS" >/dev/null

for _ in $(seq 1 90); do
  if "${ENGINE[@]}" exec "$PG_NAME" pg_isready -h 127.0.0.1 -U acc -d acc >/dev/null 2>&1; then break; fi
  sleep 1
done
"${ENGINE[@]}" exec "$PG_NAME" pg_isready -h 127.0.0.1 -U acc -d acc >/dev/null || die "PostgreSQL did not become ready"

export BOOELUO_TEST_ACCEPTANCE=1
export BOOELUO_ACC_PG_ADMIN_DSN="postgres://acc:$PG_PASS@127.0.0.1:$PG_PORT/acc?sslmode=disable"
export BOOELUO_ACC_NATS_URL="nats://127.0.0.1:$NATS_PORT" BOOELUO_ACC_NATS_USER=acc BOOELUO_ACC_NATS_PASSWORD="$NATS_PASS"
export BOOELUO_ACC_ENGINE="${ENGINE[*]}" BOOELUO_ACC_PG_CONTAINER="$PG_NAME" BOOELUO_ACC_NATS_CONTAINER="$NATS_NAME"
# The end-to-end and integration gates stay off: this broker is ours alone.
unset BOOELUO_TEST_E2E BOOELUO_TEST_POSTGRES_DSN BOOELUO_TEST_NATS_URL

cd "$ROOT"
go test -count=1 -v -timeout 45m -run "$RUN" ./tests/acceptance/
