# Processing PostgreSQL privilege model (included by the Makefile, at its end;
# docs/operations.md#processing-database-roles).
#
#   make processing-db-secrets                    create missing role secrets (add-only)
#   make processing-db-provision                  create/enforce the roles, grants and pgvector (explicit, privileged)
#   make processing-db-provision ADOPT_OWNER=booeluo_processing
#                                                 also adopt an existing installation: move the objects
#                                                 owned by that role to the migration role
#   make processing-db-check                      verify the model and both logins (read-only)
#
# Provisioning runs the one-shot Compose service db-provision
# (deploy/postgres/provision.sh) against the server the roles use
# (BOOELUO_POSTGRES_HOST/PORT/DATABASE/SCHEMA, default the bundled postgres,
# which must already be running and healthy: `make bootstrap`). It uses the
# administrator secret postgres_password; no other service receives it.
# Never drops or resets anything, never rotates a password, idempotent.
#
# BOOELUO_LEGACY_SUPERUSER=1 (environment or make command line) adds the
# overlay deploy/postgres/compose.legacy-superuser.yaml to $(COMPOSE): the P0
# wiring where migrate and every role log in as the superuser. Only for an
# existing installation until it is adopted; a warning is printed every time.

# Include guard: harmless when the fragment is also given with -f (tests run
# `make -f Makefile -f deploy/postgres/processing.mk ...`).
ifndef BOOELUO_PROCESSING_MK
BOOELUO_PROCESSING_MK := 1

PROCESSING_DB_SECRETS := postgres_migrator_password postgres_app_password

ifeq ($(BOOELUO_LEGACY_SUPERUSER),1)
$(warning WARNING: BOOELUO_LEGACY_SUPERUSER=1: migrate, api, coordinator, outbox and worker-embedding log in as the PostgreSQL SUPERUSER booeluo_processing (no ownership isolation; worker-ingestion and worker-metadata keep booeluo_app). Adopt the installation with `make processing-db-provision ADOPT_OWNER=booeluo_processing` and unset BOOELUO_LEGACY_SUPERUSER (docs/operations.md#adopting-an-existing-installation))
COMPOSE += -f deploy/postgres/compose.legacy-superuser.yaml
else ifneq ($(BOOELUO_LEGACY_SUPERUSER),)
$(error BOOELUO_LEGACY_SUPERUSER must be 1 or unset)
endif

.PHONY: processing-db-secrets processing-db-provision processing-db-check

# Same generator and modes as secrets-init: random alphanumeric values,
# private directory, world-readable files (container users differ from the
# host user). An existing file is never changed.
processing-db-secrets:
	@$(SECRET_FILES) init '$(SECRETS_DIR)' $(PROCESSING_DB_SECRETS)

# --no-deps: never starts (or creates) a database server; -T: no TTY.
ifneq ($(CHECK),1)
processing-db-provision:
	$(GATE_DB)
	@COMPOSE_PROFILES='$(COMPOSE_PROFILES)$(if $(COMPOSE_PROFILES),$(comma))provision' $(BIND_FILES) db-provision -- $(CORE_COMPOSE)
	@$(MAKE) processing-db-secrets
	@$(SECRET_FILES) prepare '$(SECRETS_DIR)' postgres_password $(PROCESSING_DB_SECRETS)
	@test -e '$(SECRETS_DIR)/postgres_password' || { echo "$(SECRETS_DIR)/postgres_password (administrator) is missing"; exit 1; }
	COMPOSE_PROFILES='$(COMPOSE_PROFILES)$(if $(COMPOSE_PROFILES),$(comma))provision' BOOELUO_PROVISION_ADOPT_OWNER='$(ADOPT_OWNER)' \
	  $(CORE_COMPOSE) run --rm --no-deps -T db-provision apply
endif

processing-db-check:
	@COMPOSE_PROFILES='$(COMPOSE_PROFILES)$(if $(COMPOSE_PROFILES),$(comma))provision' $(BIND_FILES) db-provision -- $(CORE_COMPOSE)
	@$(SECRET_FILES) prepare '$(SECRETS_DIR)' postgres_password $(PROCESSING_DB_SECRETS)
	COMPOSE_PROFILES='$(COMPOSE_PROFILES)$(if $(COMPOSE_PROFILES),$(comma))provision' $(CORE_COMPOSE) run --rm --no-deps -T db-provision check

# Added to `make compose-config`: renders the provisioning service and the
# legacy overlay too (nothing is read or started).
.PHONY: processing-compose-config
compose-config: processing-compose-config
processing-compose-config:
	COMPOSE_PROFILES=bundled,provision $(COMPOSE) config --quiet
	COMPOSE_PROFILES=bundled $(COMPOSE) -f deploy/postgres/compose.legacy-superuser.yaml config --quiet

# Preflight called sequentially by compose-up after topology and credentials.
# On a recorded local topology, restart a stopped postgres before checking
# roles. Never initialize an unrecorded database or provision roles here.
# External PostgreSQL and explicit legacy/diagnostic modes keep their own
# provisioning path; a failed engine query must never look like no container.
.PHONY: processing-db-preflight
processing-db-preflight:
	@if [ '$(BOOELUO_LEGACY_SUPERUSER)' = 1 ] || [ '$(PROCESSING_DB_PREFLIGHT)' = 0 ] || [ -z '$(LOCAL_PG)' ]; then exit 0; fi; \
	COMPOSE_PROFILES='$(COMPOSE_PROFILES)$(if $(COMPOSE_PROFILES),$(comma))provision' $(BIND_FILES) db-provision -- $(CORE_COMPOSE) || exit 1; \
	running="$$(COMPOSE_PROFILES=$(COMPOSE_PROFILES) $(CORE_COMPOSE) ps --status running -q postgres)" || { echo 'processing-db-preflight: cannot inspect postgres; check the selected engine and Compose project.' >&2; exit 1; }; \
	if [ -z "$$running" ]; then \
	  if [ -z '$(filter bundled bundled-postgres,$(subst $(comma), ,$(RECORDED_PROFILES)))' ]; then \
	    echo 'processing-db-preflight: postgres is not running and no local PostgreSQL topology is recorded. Run make bootstrap-plan, then make bootstrap; no migration was started.' >&2; exit 1; \
	  fi; \
	  COMPOSE_PROFILES=$(COMPOSE_PROFILES) $(CORE_COMPOSE) up -d --wait --wait-timeout 180 postgres || exit 1; \
	fi; \
	$(SECRET_FILES) prepare '$(SECRETS_DIR)' postgres_password $(PROCESSING_DB_SECRETS) || exit 1; \
	echo "processing-db-preflight: postgres is running; checking the Processing database roles (read-only)"; \
	out="$$(COMPOSE_PROFILES='$(COMPOSE_PROFILES)$(if $(COMPOSE_PROFILES),$(comma))provision' $(CORE_COMPOSE) run --rm --no-deps -T db-provision check 2>&1)" || { \
	  printf '%s\n' "$$out" | grep -E 'FAILED|ERROR|HINT' | sed 's/^/  /'; \
	  echo "processing-db-preflight: the Processing database roles are not provisioned (or the installation is not adopted); no application role was started or recreated."; \
	  echo "  run:  make processing-db-provision    (an installation from before the least-privilege roles: ADOPT_OWNER=booeluo_processing)"; \
	  echo "  or keep the legacy superuser wiring for now: BOOELUO_LEGACY_SUPERUSER=1 make compose-up"; \
	  echo "  docs/operations.md#adopting-an-existing-installation"; exit 1; }

endif
