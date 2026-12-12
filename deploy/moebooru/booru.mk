# Booru (Moebooru) deployment targets (P1 B2). Included by the top-level
# Makefile after its own variables (COMPOSE, CONTAINER_ENGINE, SECRETS_DIR,
# COMPOSE_PROFILES, BOOTSTRAP_STATE); standalone:
#   make -f Makefile -f deploy/moebooru/booru.mk <target>
# Walkthrough: docs/booru.md.
#
#   booru-plan          redacted plan: image, DB server, admin role, secrets (names only)
#   booru-secrets-init  create the Moebooru secrets add-only (never rotates)
#   booru-image         build localhost/booeluo/moebooru:$(MOEBOORU_IMAGE_TAG)
#   booru-provision     one-shot DB/role provisioning with the server admin credential
#   booru-up            start moebooru-setup (migrations + accounts) and moebooru
#   booru-down          stop and remove the Moebooru containers (volumes kept)
#   booru-check         redacted effective native DB settings (runtime + migration)
#   booru-compose-config  validate the Compose overlay renders (nothing started)
#
# Variables (make command line or environment):
#   BOOELUO_MOEBOORU_IMAGE_TAG  image tag (default fc5b4e28-b2-wb2; never latest)
#   BOORU_BUILD_FLAGS           extra build flags, e.g. --no-cache --pull=always
#   BOORU_DB_SERVER             postgres | postgres-booru | external
#                               (default: postgres-booru when `make bootstrap`
#                               recorded POSTGRES_INSTANCES=2, else postgres)
#   BOORU_DB_ADMIN_USER         administrative role (postgres-booru: booru_admin;
#                               postgres: booeluo_processing; external: required)
#   BOORU_DB_ADMIN_SECRET       its secret file name in $(SECRETS_DIR)
#                               (booru_postgres_password | postgres_password; external: required)
#   BOOELUO_BOORU_CONFIG_FILE   booeluo configuration for the Moebooru containers
#                               (default deploy/moebooru/booeluo.booru.compose.yaml)
#   BOOELUO_MOEBOORU_HOST_PORT  publish Moebooru on 127.0.0.1:<port> (default: not published)

# Use the same tag and optional loopback port in Make and Compose.
MOEBOORU_IMAGE_TAG := $(or $(if $(filter undefined,$(origin BOOELUO_MOEBOORU_IMAGE_TAG)),$(call dotenv,BOOELUO_MOEBOORU_IMAGE_TAG),$(BOOELUO_MOEBOORU_IMAGE_TAG)),fc5b4e28-b2-wb2)
MOEBOORU_HOST_PORT := $(if $(filter undefined,$(origin BOOELUO_MOEBOORU_HOST_PORT)),$(call dotenv,BOOELUO_MOEBOORU_HOST_PORT),$(BOOELUO_MOEBOORU_HOST_PORT))
MOEBOORU_IMAGE     := localhost/booeluo/moebooru:$(MOEBOORU_IMAGE_TAG)
BOORU_BUILD_FLAGS  ?=
# Non-default Docker Buildx drivers do not necessarily load the image.
# Moebooru uses pull_policy: never, so explicitly load the single-platform build.
BOORU_BUILD = $(if $(filter docker,$(notdir $(CONTAINER_ENGINE))),buildx build --load,build)
BOORU_OVERLAYS = -f deploy/compose.booru.yaml $(if $(MOEBOORU_HOST_PORT),-f deploy/moebooru/compose.publish.yaml)
BOORU_COMPOSE = BOOELUO_MOEBOORU_IMAGE_TAG='$(MOEBOORU_IMAGE_TAG)' $(if $(MOEBOORU_HOST_PORT),BOOELUO_MOEBOORU_HOST_PORT='$(MOEBOORU_HOST_PORT)') $(BOORU_DB_ENV) \
  $(if $(and $(COMPOSE_OVERRIDE),$(findstring -f $(COMPOSE_OVERRIDE),$(CORE_COMPOSE))),$(subst -f $(COMPOSE_OVERRIDE),$(BOORU_OVERLAYS) -f $(COMPOSE_OVERRIDE),$(CORE_COMPOSE)),$(CORE_COMPOSE) $(BOORU_OVERLAYS))

# Database server of the Moebooru database.
BOORU_RECORDED_PG := $(if $(wildcard $(BOOTSTRAP_STATE)),$(shell sed -n 's/^postgres_instances=//p' '$(BOOTSTRAP_STATE)'))
BOORU_DB_SERVER ?= $(if $(filter 2,$(BOORU_RECORDED_PG)),postgres-booru,postgres)
ifeq ($(BOORU_DB_SERVER),postgres-booru)
BOORU_DB_ADMIN_USER   ?= booru_admin
BOORU_DB_ADMIN_SECRET ?= booru_postgres_password
# The committed booru configuration targets `postgres`; point the Moebooru
# containers at postgres-booru unless the caller already chose a host.
ifeq ($(BOOELUO_BOORU_POSTGRES_HOST),)
BOORU_DB_ENV := BOOELUO_BOORU_POSTGRES_HOST=postgres-booru
endif
else ifeq ($(BOORU_DB_SERVER),postgres)
BOORU_DB_ADMIN_USER   ?= booeluo_processing
BOORU_DB_ADMIN_SECRET ?= postgres_password
else ifneq ($(BOORU_DB_SERVER),external)
$(error BOORU_DB_SERVER must be postgres, postgres-booru or external, not '$(BOORU_DB_SERVER)')
endif
BOORU_PROVISION_ENV = BOOELUO_BOORU_DB_ADMIN_USER='$(BOORU_DB_ADMIN_USER)' BOOELUO_BOORU_DB_ADMIN_SECRET='$(BOORU_DB_ADMIN_SECRET)'
# Profiles: the recorded/explicit infrastructure profiles plus the Booru ones.
comma := ,
BOORU_PROFILES = $(COMPOSE_PROFILES)$(if $(COMPOSE_PROFILES),$(comma))$(1)

BOORU_SECRETS := moebooru_secret_key_base moebooru_password_salt moebooru_owner_password \
  moebooru_app_password moebooru_admin_password moebooru_service_api_key

.PHONY: booru-plan booru-secrets-init booru-image booru-provision booru-up booru-down booru-check booru-compose-config booru-require-admin

booru-plan:
	@echo "booru plan (no secret values; nothing is changed)"
	@echo "  image            $(MOEBOORU_IMAGE)"
	@echo "  database server  $(BOORU_DB_SERVER)$(if $(BOORU_RECORDED_PG), (bootstrap recorded POSTGRES_INSTANCES=$(BOORU_RECORDED_PG)))"
	@echo "  admin role       $(or $(BOORU_DB_ADMIN_USER),<BOORU_DB_ADMIN_USER required>) (secret $(SECRETS_DIR)/$(or $(BOORU_DB_ADMIN_SECRET),<BOORU_DB_ADMIN_SECRET required>))"
	@echo "  config           $(or $(BOOELUO_BOORU_CONFIG_FILE),deploy/moebooru/booeluo.booru.compose.yaml)$(if $(BOORU_DB_ENV), with $(BOORU_DB_ENV))"
	@echo "  profiles         $(call BOORU_PROFILES,booru)"
	@echo "  published        $(if $(MOEBOORU_HOST_PORT),127.0.0.1:$(MOEBOORU_HOST_PORT),no (backend network only))"
	@for f in $(BOORU_SECRETS); do if [ -e '$(SECRETS_DIR)'/$$f ]; then s=exists; else s=missing; fi; echo "  secret           $(SECRETS_DIR)/$$f ($$s)"; done

# Add-only: an existing file is never overwritten (rotating the salt would
# invalidate every Moebooru password; the API key and DB passwords are also
# stored in Moebooru/PostgreSQL and are never changed by these targets).
booru-secrets-init:
	@$(SECRET_FILES) init '$(SECRETS_DIR)' $(BOORU_SECRETS)

ifneq ($(CHECK),1)
booru-image:
	$(GATE_BOORU)
	$(CONTAINER_ENGINE) $(BOORU_BUILD) --platform linux/amd64 $(BOORU_BUILD_FLAGS) \
	  --build-context moebooru=deploy/moebooru -f deploy/moebooru/Containerfile -t '$(MOEBOORU_IMAGE)' .
endif

# Fail before trying to provision or start a local-only image that was not built.
.PHONY: booru-image-check
booru-image-check:
	@$(CONTAINER_ENGINE) image inspect '$(MOEBOORU_IMAGE)' >/dev/null || { echo 'booru: required local image $(MOEBOORU_IMAGE) is unavailable; verify the engine and run make booru-image.' >&2; exit 1; }

booru-require-admin:
	@test -n '$(BOORU_DB_ADMIN_USER)' -a -n '$(BOORU_DB_ADMIN_SECRET)' || { echo "booru: BOORU_DB_SERVER=external needs BOORU_DB_ADMIN_USER and BOORU_DB_ADMIN_SECRET"; exit 1; }
	@test -s '$(SECRETS_DIR)/$(BOORU_DB_ADMIN_SECRET)' || { echo "booru: administrative secret $(SECRETS_DIR)/$(BOORU_DB_ADMIN_SECRET) is missing"; exit 1; }

# Explicit, one-shot, with the server's administrative credential. Starts
# the selected bundled server if needed (its profile must be active).
ifneq ($(CHECK),1)
booru-provision: booru-require-admin booru-image-check
	$(GATE_PROVISION)
	@COMPOSE_PROFILES='$(call BOORU_PROFILES,booru-provision)' $(BIND_FILES) moebooru-provision -- env $(BOORU_PROVISION_ENV) $(BOORU_COMPOSE)
	@$(SECRET_FILES) prepare '$(SECRETS_DIR)' '$(BOORU_DB_ADMIN_SECRET)' moebooru_owner_password moebooru_app_password
	@$(PREPARE_OPTIONAL_SECRETS)
	COMPOSE_PROFILES='$(call BOORU_PROFILES,booru-provision)' $(BOORU_PROVISION_ENV) $(BOORU_COMPOSE) run --rm moebooru-provision
endif

ifneq ($(CHECK),1)
booru-up: booru-image-check
	$(GATE_BOORU)
	@COMPOSE_PROFILES='$(call BOORU_PROFILES,booru)' $(BIND_FILES) -- env $(BOORU_COMPOSE)
	@$(SECRET_FILES) prepare '$(SECRETS_DIR)' $(BOORU_SECRETS)
	@$(PREPARE_OPTIONAL_SECRETS)
	COMPOSE_PROFILES='$(call BOORU_PROFILES,booru)' $(BOORU_COMPOSE) up -d $(DEPLOY_WAIT) moebooru
endif

ifneq ($(CHECK),1)
booru-down:
	$(GATE_BOORU)
	COMPOSE_PROFILES='$(call BOORU_PROFILES,booru)' $(BOORU_COMPOSE) rm -s -f moebooru moebooru-setup
endif

booru-check:
	@COMPOSE_PROFILES='$(call BOORU_PROFILES,booru)' $(BIND_FILES) moebooru-setup -- env $(BOORU_COMPOSE)
	@$(SECRET_FILES) prepare '$(SECRETS_DIR)' $(BOORU_SECRETS)
	@$(PREPARE_OPTIONAL_SECRETS)
	COMPOSE_PROFILES='$(call BOORU_PROFILES,booru)' $(BOORU_COMPOSE) run --rm --no-deps moebooru-setup check
	COMPOSE_PROFILES='$(call BOORU_PROFILES,booru)' $(BOORU_COMPOSE) run --rm --no-deps moebooru-setup check -migration

# Renders the overlay (placeholder secrets directory; nothing is read or
# started): shared server, postgres-booru, external, loopback publish.
booru-compose-config:
	COMPOSE_PROFILES=bundled,booru,booru-provision BOOELUO_SECRETS_DIR=/nonexistent/booeluo-secrets \
	  $(COMPOSE) -f deploy/compose.booru.yaml config --quiet
	COMPOSE_PROFILES=bundled,bundled-postgres-booru,booru,booru-provision BOOELUO_SECRETS_DIR=/nonexistent/booeluo-secrets \
	  BOOELUO_BOORU_POSTGRES_HOST=postgres-booru BOOELUO_BOORU_DB_ADMIN_USER=booru_admin \
	  $(COMPOSE) -f deploy/compose.booru.yaml config --quiet
	COMPOSE_PROFILES=booru BOOELUO_SECRETS_DIR=/nonexistent/booeluo-secrets BOOELUO_BOORU_POSTGRES_HOST=db.example.invalid \
	  $(COMPOSE) -f deploy/compose.booru.yaml config --quiet
	COMPOSE_PROFILES=bundled,booru BOOELUO_SECRETS_DIR=/nonexistent/booeluo-secrets BOOELUO_MOEBOORU_HOST_PORT=18300 \
	  $(COMPOSE) -f deploy/compose.booru.yaml -f deploy/moebooru/compose.publish.yaml config --quiet
