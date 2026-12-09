# Operator entry points for a complete local/library deployment. Included
# after the individual service and backup fragments; no duplicate provisioner.
# The old targets remain available for advanced topologies and recovery.
LIBRARY_PROFILES = bundled-postgres,bundled-postgres-booru,bundled-nats,booru,ingestion,metadata,semantic,provision,booru-provision
LIBRARY_COMPOSE = COMPOSE_PROFILES='$(LIBRARY_PROFILES)' $(BOORU_PROVISION_ENV) $(BOORU_COMPOSE)
INSTALL_PG = $(or $(POSTGRES_INSTANCES),1)
INSTALL_NATS = $(or $(NATS_INSTANCES),1)
INSTALL_SERVER = $(if $(filter 2,$(INSTALL_PG)),postgres-booru,postgres)
LOG_TAIL ?= 100

# The rendered model can contain private settings. Never print it or store it
# in an artifact. mktemp creates a private file; cleanup also on failure.
# The guard inspects the exact effective project and volume names.
.PHONY: library-guard library-existing library-start library-fresh library-install-options
library-guard:
	@set -eu; umask 077; model=$$(mktemp); trap 'rm -f -- "$$model"' EXIT; \
	  $(LIBRARY_COMPOSE) config --format json >"$$model"; \
	  bash deploy/lifecycle-guard.sh '$(GUARD_MODE)' '$(CONTAINER_ENGINE)' '$(BOOTSTRAP_STATE)' '$(SECRETS_DIR)' '$(INSTALL_PG)' "$$model"

library-install-options:
	@case '$(INSTALL_PG):$(INSTALL_NATS)' in 1:1|2:1) ;; *) echo 'install: use the granular installation guide for external PostgreSQL/NATS' >&2; exit 1;; esac
	@if [ '$(origin COMPOSE)' = 'command line' ] || [ '$(origin COMPOSE)' = environment ]; then echo 'install: custom COMPOSE commands require the granular guide' >&2; exit 1; fi
	@test -z '$(COMPOSE_OVERRIDE)' || { echo 'install: local Compose overrides require the granular installation guide' >&2; exit 1; }
	@test '$(BOOELUO_LEGACY_SUPERUSER)' != 1 && test '$(BOOTSTRAP_TRANSITION)' != 1 && test '$(BOOTSTRAP_RECOVER)' != 1 || { echo 'install: legacy, transition and recovery modes require the granular guide' >&2; exit 1; }
	@test '$(PROCESSING_DB_PREFLIGHT)' != 0 || { echo 'install: do not bypass the database preflight' >&2; exit 1; }
	@if [ '$(origin BOORU_DB_SERVER)' = 'command line' ] || [ '$(origin BOORU_DB_SERVER)' = environment ]; then \
	  test '$(BOORU_DB_SERVER)' = '$(INSTALL_SERVER)' || { echo 'install: Booru must use the selected local database' >&2; exit 1; }; fi

library-fresh: library-install-options
	@$(MAKE) library-guard GUARD_MODE=fresh BOORU_DB_SERVER='$(INSTALL_SERVER)'

# No privileged provisioning or secret creation on an existing library.
# Also fail before touching services if an original/staging volume is absent.
library-existing:
	@test -f '$(BOOTSTRAP_STATE)' || { echo 'up: no recorded topology; use install-plan for a new library or the documented recovery procedure' >&2; exit 1; }
	@test '$(COMPOSE_PROFILES)' = '$(RECORDED_PROFILES)' || { echo 'up: use the recorded infrastructure profiles; unset a conflicting COMPOSE_PROFILES' >&2; exit 1; }
	@test '$(BOOTSTRAP_TRANSITION)' != 1 && test '$(BOOTSTRAP_RECOVER)' != 1 && test '$(BOOELUO_LEGACY_SUPERUSER)' != 1 || { echo 'up: legacy/transition/recovery must be run explicitly' >&2; exit 1; }
	@test '$(PROCESSING_DB_PREFLIGHT)' != 0 || { echo 'up: do not bypass the database preflight' >&2; exit 1; }
	@$(MAKE) library-guard GUARD_MODE=existing
	@$(MAKE) bootstrap-check
	@$(SECRET_FILES) prepare '$(SECRETS_DIR)' $(sort $(CORE_REQUIRED_SECRETS) $(DEPLOY_APP_SECRETS) $(BOORU_SECRETS))

# Run storage before enabling optional AI. A failed AI activation is an error,
# not a successful full deployment; the base library remains available if
# recovery succeeded. Do not provision a database or select another plan.
library-start:
	@$(MAKE) core-up
	@$(MAKE) booru-up
	@$(MAKE) ingestion-up
	@$(MAKE) metadata-up
	$(if $(AI_ON),@$(MAKE) ai-up)
	@echo 'library: startup complete; run make verify for feature dependencies and the separate upload acceptance test.'

.PHONY: doctor install-plan install up down restart status logs verify upgrade
# Read-only diagnostics: no builds, pulls, secrets initialization or provider calls.
doctor:
	@command -v jq >/dev/null || { echo 'doctor: jq is required for deployment diagnostics' >&2; exit 1; }
	$(CONTAINER_ENGINE) version
	$(CONTAINER_ENGINE) info >/dev/null
	$(CONTAINER_ENGINE) compose version
	$(if $(filter docker,$(notdir $(CONTAINER_ENGINE))),$(CONTAINER_ENGINE) buildx version)
	@$(MAKE) library-guard GUARD_MODE=scope
	@$(MAKE) bootstrap-plan
	@$(MAKE) booru-plan
	@echo 'doctor: model and topology checks passed; this does not prove container or feature readiness.'

install-plan: library-fresh
	@$(MAKE) bootstrap-plan POSTGRES_INSTANCES='$(INSTALL_PG)' NATS_INSTANCES='$(INSTALL_NATS)'
	@$(MAKE) booru-plan BOORU_DB_SERVER='$(INSTALL_SERVER)'
	@echo 'install-plan: review the local database targets and project above; make install INSTALL_CONFIRM=1 applies this fresh-only plan.'

install:
	@test '$(INSTALL_CONFIRM)' = 1 || { echo 'install: review make install-plan, then run make install INSTALL_CONFIRM=1 (same topology/settings)' >&2; exit 1; }
	@$(MAKE) install-plan
	@$(MAKE) bootstrap BOOTSTRAP_FRESH_ONLY=1 POSTGRES_INSTANCES='$(INSTALL_PG)' NATS_INSTANCES='$(INSTALL_NATS)'
	@$(MAKE) application-secrets-init
	@$(MAKE) booru-secrets-init BOORU_DB_SERVER='$(INSTALL_SERVER)'
	@$(MAKE) booru-image
	@$(MAKE) booru-provision BOORU_DB_SERVER='$(INSTALL_SERVER)'
	@$(MAKE) library-start BOORU_DB_SERVER='$(INSTALL_SERVER)'

up: library-existing
	@$(MAKE) booru-image-check
	@$(MAKE) library-start

# Include all known profiles so disabling AI does not leave old semantic
# containers behind. Never remove volumes, images or unrelated orphans.
down:
	@$(MAKE) library-guard GUARD_MODE=scope
	$(LIBRARY_COMPOSE) stop --timeout 60 api coordinator outbox
	$(LIBRARY_COMPOSE) stop --timeout 60 worker-ingestion worker-metadata worker-attributes worker-vision worker-embedding
	$(LIBRARY_COMPOSE) down --timeout 60

restart: library-existing
	@$(MAKE) booru-image-check
	@$(MAKE) down
	@$(MAKE) up

status:
	@$(MAKE) library-guard GUARD_MODE=scope
	$(LIBRARY_COMPOSE) ps -a

logs:
	@$(MAKE) library-guard GUARD_MODE=scope
	@case '$(LOG_TAIL)' in ''|*[!0-9]*) echo 'LOG_TAIL must be a nonnegative integer' >&2; exit 1;; esac
	@case '$(SERVICE)' in -*|*[!a-zA-Z0-9_-]*) echo 'SERVICE must be a single Compose service name' >&2; exit 1;; esac
	$(LIBRARY_COMPOSE) logs --no-color --tail '$(LOG_TAIL)' $(SERVICE)

# Role readiness and dependency probes are read-only. Not a substitute for a
# real upload, scanner rejection test, provider request or restore drill.
verify:
	@$(MAKE) library-guard GUARD_MODE=scope
	@set -e; for role in api coordinator outbox worker-embedding; do \
	  $(LIBRARY_COMPOSE) exec -T "$$role" /app -healthcheck; done
	$(LIBRARY_COMPOSE) exec -T moebooru curl -fsS -o /dev/null --max-time 5 'http://127.0.0.1:3000/post.json?limit=1'
	@$(MAKE) ingestion-check
	@$(MAKE) metadata-check
	$(if $(AI_ON),$(LIBRARY_COMPOSE) exec -T worker-attributes /app -healthcheck)
	$(if $(AI_ON),$(LIBRARY_COMPOSE) exec -T worker-vision /app -healthcheck)
	@echo 'verify: selected role and feature probes passed; run end-to-end acceptance separately.'

# Upgrade the checked-out revision only, after a verified backup. No git
# pull, database-role provisioning, credential rotation or destructive cleanup.
upgrade:
	@test '$(UPGRADE_CONFIRM)' = 1 || { echo 'upgrade: take and verify a backup, review release notes, then set UPGRADE_CONFIRM=1' >&2; exit 1; }
	@$(MAKE) library-existing
	@$(MAKE) booru-image
	@$(MAKE) up
