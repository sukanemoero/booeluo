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
	@mkdir -p '$(SECRETS_DIR)'; chmod 700 '$(SECRETS_DIR)'; for f in $(PROCESSING_DB_SECRETS); do \
	  p="$(SECRETS_DIR)/$$f"; \
	  if [ -e "$$p" ]; then echo "$$p exists, keeping it"; \
	  else v="p$$(LC_ALL=C tr -dc 'A-Za-z0-9' < /dev/urandom | head -c 47)"; \
	    (set -C; printf '%s\n' "$$v" > "$$p") && chmod 644 "$$p" && echo "created $$p"; fi; \
	done

# --no-deps: never starts (or creates) a database server; -T: no TTY.
processing-db-provision: processing-db-secrets
	@test -e '$(SECRETS_DIR)/postgres_password' || { echo "$(SECRETS_DIR)/postgres_password (administrator) is missing"; exit 1; }
	COMPOSE_PROFILES=$(COMPOSE_PROFILES) BOOELUO_PROVISION_ADOPT_OWNER='$(ADOPT_OWNER)' \
	  $(COMPOSE) run --rm --no-deps -T db-provision apply

processing-db-check:
	COMPOSE_PROFILES=$(COMPOSE_PROFILES) $(COMPOSE) run --rm --no-deps -T db-provision check

# Added to `make compose-config`: renders the provisioning service and the
# legacy overlay too (nothing is read or started).
.PHONY: processing-compose-config
compose-config: processing-compose-config
processing-compose-config:
	COMPOSE_PROFILES=bundled,provision $(COMPOSE) config --quiet
	COMPOSE_PROFILES=bundled $(COMPOSE) -f deploy/postgres/compose.legacy-superuser.yaml config --quiet

# Preflight of `make compose-up` (added to its prerequisites; it also gets the
# role secrets, which compose-up mounts). When the bundled postgres is already
# running (an existing installation), the read-only check must pass before
# any container is recreated; otherwise compose-up stops, changes nothing and
# prints the explicit next step. Skipped in legacy mode, with
# PROCESSING_DB_PREFLIGHT=0, and when postgres is not running (a new or an
# external server: migrate then fails on its own if the roles are missing).
.PHONY: processing-db-preflight
compose-up: processing-db-preflight
processing-db-preflight: processing-db-secrets
	@if [ '$(BOOELUO_LEGACY_SUPERUSER)' = 1 ] || [ '$(PROCESSING_DB_PREFLIGHT)' = 0 ]; then exit 0; fi; \
	if [ -z "$$(COMPOSE_PROFILES=$(COMPOSE_PROFILES) $(COMPOSE) ps --status running -q postgres 2>/dev/null)" ]; then exit 0; fi; \
	echo "processing-db-preflight: postgres is running; checking the Processing database roles (read-only)"; \
	out="$$(COMPOSE_PROFILES=$(COMPOSE_PROFILES) $(COMPOSE) run --rm --no-deps -T db-provision check 2>&1)" || { \
	  printf '%s\n' "$$out" | grep -E 'FAILED|ERROR|HINT' | sed 's/^/  /'; \
	  echo "processing-db-preflight: the Processing database roles are not provisioned (or the installation is not adopted); nothing was changed."; \
	  echo "  run:  make processing-db-provision    (an installation from before the least-privilege roles: ADOPT_OWNER=booeluo_processing)"; \
	  echo "  or keep the legacy superuser wiring for now: BOOELUO_LEGACY_SUPERUSER=1 make compose-up"; \
	  echo "  docs/operations.md#adopting-an-existing-installation"; exit 1; }

endif
