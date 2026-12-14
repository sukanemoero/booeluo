#!/usr/bin/env bash
# Exercise the real Makefile and its fragments without a daemon or local data.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$root"
cp --parents Makefile deploy/postgres/processing.mk deploy/moebooru/booru.mk \
  deploy/backup/backup.mk deploy/lifecycle.mk deploy/deployment-check.mk "$work"
cd "$work"
unset CONTAINER_ENGINE COMPOSE COMPOSE_PROVIDER DOTENV_FILE MAKEFLAGS GNUMAKEFLAGS MFLAGS MAKEOVERRIDES MAKELEVEL
unset BOOELUO_LEGACY_SUPERUSER AI_IMPORT_DRAFT_ONLY
export BOOELUO_AI_ENABLED=false BOOELUO_AI_MODE=legacy IMPORT_AI=0 CHECK=0
export BOOELUO_SECRETS_DIR="$work/secrets" BOOELUO_BOOTSTRAP_STATE="$work/state"
export COMPOSE_PROFILES= BOORU_DB_SERVER=postgres

cat > probe.mk <<'MAKE'
.PHONY: probe-engine probe-recursive
probe-engine:
	@printf '%s|%s|%s\n' '$(CONTAINER_ENGINE)' '$(firstword $(COMPOSE))' "$$CONTAINER_ENGINE"
probe-recursive:
	@$(MAKE) -f Makefile -f probe.mk DOTENV_FILE=other.env probe-engine
MAKE

probe() { make -s --no-print-directory -f Makefile -f probe.mk "$@"; }
check() {
  if [ "$1" != "$2" ]; then
    printf 'FAIL %s: expected %s, got %s\n' "$3" "$1" "$2" >&2
    exit 1
  fi
  printf 'PASS %s\n' "$3"
}
check podman "$(probe container-engine)" default
printf 'CONTAINER_ENGINE=docker\n' > .env
check podman "$(probe container-engine)" root-dotenv-ignored
printf 'CONTAINER_ENGINE=docker\n' > deploy/.env
check 'docker|docker|docker' "$(probe probe-engine)" dotenv
check 'podman|bash|podman' "$(CONTAINER_ENGINE=podman probe probe-engine)" shell-override
check 'docker|docker|docker' "$(CONTAINER_ENGINE=podman probe CONTAINER_ENGINE=docker probe-engine)" command-line-override
printf 'CONTAINER_ENGINE=podman\n' > other.env
check 'docker|docker|docker' "$(probe probe-recursive)" recursive
printf 'CONTAINER_ENGINE=podman\nCONTAINER_ENGINE="docker" # comment\n' > deploy/.env
check docker "$(probe container-engine)" quoted-last-value
printf 'CONTAINER_ENGINE=auto\n' > deploy/.env
if probe container-engine > result 2>&1; then
  echo 'FAIL invalid dotenv accepted' >&2
  exit 1
fi
grep -Fq 'must be docker or podman' result
echo 'PASS invalid dotenv'
check podman "$(probe CONTAINER_ENGINE=podman container-engine)" explicit-override-invalid-dotenv
if probe CONTAINER_ENGINE= container-engine > result 2>&1; then
  echo 'FAIL empty override accepted' >&2
  exit 1
fi
grep -Fq 'must not be empty' result
echo 'PASS empty override'
printf 'CONTAINER_ENGINE=\n' > deploy/.env
check podman "$(probe container-engine)" empty-dotenv-default
check /tmp/mock-engine "$(probe CONTAINER_ENGINE=/tmp/mock-engine container-engine)" custom-cli

# Provider selection is independent and never contacts the engine at parse time.
printf 'CONTAINER_ENGINE=podman\nCOMPOSE_PROVIDER=podman-compose\n' > deploy/.env
check podman "$(probe container-engine)" native-dotenv-engine
if probe CONTAINER_ENGINE=docker container-engine > result 2>&1; then
  echo 'FAIL Docker accepted native Podman provider' >&2; exit 1
fi
check docker "$(probe CONTAINER_ENGINE=docker COMPOSE_PROVIDER=docker-compose container-engine)" explicit-provider-override
if probe COMPOSE_PROVIDER=invalid container-engine >result 2>&1; then
  echo 'FAIL invalid Compose provider accepted' >&2; exit 1
fi
