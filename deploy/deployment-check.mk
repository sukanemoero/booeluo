# Shared read-only preflight. Included after the existing deployment fragments.
CHECK ?= 0
ifneq ($(CHECK),0)
ifneq ($(CHECK),1)
$(error CHECK must be 0 or 1)
endif
endif

# Do not allow an unsupported goal to execute in check-only mode, including
# combinations with otherwise valid deployment goals and implicit default goals.
DEPLOY_CHECK_GOALS := bootstrap bootstrap-recover compose-up core-up compose-down core-stop-semantic ai-start-configured ai-up ai-recreate ai-down ingestion-up ingestion-down metadata-up metadata-down semantic-up semantic-down processing-db-provision booru-image booru-provision booru-up booru-down install up down restart upgrade start stop rebuild redeploy reset cleanup
ifeq ($(CHECK),1)
ifeq ($(strip $(MAKECMDGOALS)),)
$(error CHECK=1 requires an explicit supported target; see make help)
endif
ifneq ($(strip $(filter-out $(DEPLOY_CHECK_GOALS),$(MAKECMDGOALS))),)
$(error CHECK=1 unsupported for $(filter-out $(DEPLOY_CHECK_GOALS),$(MAKECMDGOALS)); no operation executed)
endif
endif

# IMPORT_AI is invocation-scoped. Validate the mode before starting
# anything; updates/restarts are separate from first initialization.
define check-ai-import-mode
$(if $(filter 1,$(IMPORT_AI)),@test '$(AI_ON):$(AI_MODE)' = 'true:managed' || { echo 'IMPORT_AI=1 requires enabled Managed AI (BOOELUO_AI_ENABLED=true, BOOELUO_AI_MODE=managed).' >&2; exit 1; })
endef
# Keep the diagnostic in a shell conditional: a literal comma inside a Make
# if-function argument splits its branches even when shell-quoted.
define reject-ai-import-update
@if [ '$(IMPORT_AI)' = 1 ]; then echo 'IMPORT_AI=1 is for initial install/up/ai-up, not rebuild/restart/upgrade. Initialize separately with make ai-up IMPORT_AI=1.' >&2; exit 1; fi
endef

# env accepts the existing Compose prefix, including Booru's env assignments,
# without eval. Use the exact profile/overlay family selected by the operation.
define deploy-gate
	@bash deploy/deployment-check.sh '$@' '$(CONTAINER_ENGINE)' '$(GO)' '$(3)' '$(4)' -- env COMPOSE_PROFILES='$(2)' $(1)
endef
GATE_CORE = $(call deploy-gate,$(CORE_COMPOSE),$(CORE_PROFILES),pin,wait)
GATE_AI = $(call deploy-gate,$(COMPOSE),$(UP_PROFILES),pin,wait)
GATE_BOORU = $(call deploy-gate,$(BOORU_COMPOSE),$(call BOORU_PROFILES,booru),none,wait)
GATE_PROVISION = $(call deploy-gate,$(BOORU_PROVISION_ENV) $(BOORU_COMPOSE),$(call BOORU_PROFILES,booru-provision),none,wait)
GATE_INGESTION = $(call deploy-gate,$(BOORU_COMPOSE),$(call BOORU_PROFILES,booru$(comma)ingestion),pin,wait)
GATE_METADATA = $(call deploy-gate,$(BOORU_COMPOSE),$(call BOORU_PROFILES,booru$(comma)metadata),pin,wait)
GATE_LIBRARY = $(call deploy-gate,$(LIBRARY_COMPOSE),$(LIBRARY_PROFILES),pin,wait)
GATE_CONTROL = $(call deploy-gate,$(LIBRARY_COMPOSE),$(LIBRARY_PROFILES),none,query)
GATE_HOST = $(call deploy-gate,$(CORE_COMPOSE),$(CORE_PROFILES),host,query)
GATE_DB = $(call deploy-gate,$(CORE_COMPOSE),$(COMPOSE_PROFILES),none,query)
GATE_CORE_CONTROL = $(call deploy-gate,$(CORE_COMPOSE),$(CORE_SEMANTIC_PROFILES),none,query)

# Read-only prerequisite inspection. Never use the existing 'prepare' command
# here: it can chmod/relabel files, and some *-preflight targets create secrets
# or transient containers. Missing application secrets on a fresh install
# are handled by the existing install-plan/bootstrap-plan instead.
define require-secret-files
	@set -e; for f in $(1); do \
	  test -f '$(SECRETS_DIR)'/$$f && test -r '$(SECRETS_DIR)'/$$f && test -s '$(SECRETS_DIR)'/$$f || { \
	    echo "[FAIL] SEC-001 Missing, empty or unreadable secret: $$f; restore it or follow the installation guide." >&2; exit 1; }; \
	done; echo '[PASS] SEC-001 Required secret files present (contents not read).'
endef
define require-library-scope
	@test -z '$(SERVICE)' || { echo '[FAIL] LIFE-004 This operation manages the complete library; omit SERVICE.' >&2; exit 1; }
endef
define check-complete
	@echo 'CHECK ONLY: $@ not executed. No containers, images, volumes, secrets or database state were changed. Live checks were not run.'
endef

.PHONY: help
help:
	@printf '%s\n' 'booeluo deployment and operations' \
	  '  check / test-deployment / test-deployment-live / test-deployment-stack' \
	  '  doctor / install-plan / install / up / down / restart / upgrade' \
	  '  install-plan IMPORT_AI=1; install INSTALL_CONFIRM=1 IMPORT_AI=1 (first managed import)' \
	  '  up IMPORT_AI=1 / ai-up IMPORT_AI=1 (explicit initial managed import on an existing library)' \
	  '  redeploy / upgrade UPGRADE_CONFIRM=1 (checked-out revision; no Git fetch or import)' \
	  '  bootstrap / compose-up / booru-up / ingestion-up / metadata-up / ai-up' \
	  '  ai-up / ai-status / ai-down (AI-only lifecycle on an installed library)' \
	  '  ai-managed-key-init-existing (explicit first enable after storage-only installation; DB authority check)' \
	  '  ai-import (initial release; optional AI_IMPORT_DRAFT_ONLY=1 or AI_IMPORT_REVIEW=...)' \
	  '  ai-import-check (mounted source/authority and candidate preflight; no inference)' \
	  '  ai-import-preview (optional read-only preview)' \
	  '  start / stop / restart SERVICE=name / rebuild / redeploy' \
	  '  reset CHECK=1 / cleanup CHECK=1 (destructive apply intentionally unavailable)' \
	  '  status [FORMAT=json] / logs [SERVICE=name] / stats / verify' \
	  '  CHECK=1: read-only validation and plan for supported mutating targets' \
	  '  container-engine (print effective CLI without contacting it)' \
	  '  CONTAINER_ENGINE=podman|docker (make argument > shell > deploy/.env > podman)'

ifeq ($(CHECK),1)
.PHONY: $(DEPLOY_CHECK_GOALS)
bootstrap bootstrap-recover:
	@$(if $(filter bootstrap-recover,$@),BOOTSTRAP_RECOVER=1 )$(BOOTSTRAP) validate
	$(check-complete)

compose-up core-up:
	$(if $(filter compose-up,$@),$(check-ai-import-mode))
	$(GATE_CORE)
	$(if $(BOOTSTRAP_RECORDED),@$(MAKE) CHECK=0 bootstrap-check)
	$(call require-secret-files,$(CORE_REQUIRED_SECRETS))
	$(if $(and $(filter compose-up,$@),$(AI_ON)),$(GATE_AI))
	$(if $(and $(filter compose-up,$@),$(AI_ON)),@$(MAKE) CHECK=0 ai-require-file)
	$(check-complete)

ai-start-configured ai-up ai-recreate semantic-up:
	$(check-ai-import-mode)
	@$(MAKE) CHECK=0 ai-require-enabled ai-require-file
	$(GATE_AI)
	$(call require-secret-files,$(CORE_REQUIRED_SECRETS) $(DEPLOY_APP_SECRETS))
	$(if $(filter legacy,$(AI_MODE)),@test -d '$(AI_SECRETS_HOST)' || { echo '[FAIL] AI-001 Provider key directory missing.' >&2; exit 1; })
	$(if $(filter managed,$(AI_MODE)),@$(MAKE) CHECK=0 ai-managed-key-check)
	$(if $(BOOTSTRAP_RECORDED),@$(MAKE) CHECK=0 bootstrap-check)
	$(check-complete)

ai-down core-stop-semantic semantic-down compose-down:
	$(GATE_CORE_CONTROL)
	$(check-complete)

booru-image:
	$(GATE_BOORU)
	$(check-complete)

booru-provision:
	$(GATE_PROVISION)
	@$(MAKE) CHECK=0 booru-require-admin booru-image-check
	$(call require-secret-files,moebooru_owner_password moebooru_app_password)
	$(check-complete)

booru-up:
	$(GATE_BOORU)
	@$(MAKE) CHECK=0 booru-image-check
	$(call require-secret-files,$(BOORU_SECRETS))
	$(check-complete)

booru-down:
	$(GATE_BOORU)
	$(check-complete)

processing-db-provision:
	$(GATE_DB)
	$(call require-secret-files,postgres_password)
	@echo 'Role secrets absent on a fresh provisioning will be created only during apply.'
	$(check-complete)

ingestion-up:
	$(GATE_INGESTION)
	$(call require-secret-files,moebooru_service_api_key)
	$(check-complete)

metadata-up:
	$(GATE_METADATA)
	$(call require-secret-files,moebooru_service_api_key)
	$(check-complete)

ingestion-down:
	$(GATE_INGESTION)
	$(check-complete)

metadata-down:
	$(GATE_METADATA)
	$(check-complete)

install:
	$(GATE_LIBRARY)
	@$(MAKE) CHECK=0 install-plan
	$(if $(AI_ON),@$(MAKE) CHECK=0 ai-require-file)
	$(check-complete)

up upgrade redeploy:
	$(if $(filter up,$@),$(check-ai-import-mode),$(reject-ai-import-update))
	$(if $(filter redeploy,$@),$(require-library-scope))
	$(GATE_LIBRARY)
	@$(MAKE) CHECK=0 library-existing-plan
	$(if $(AI_ON),$(GATE_AI))
	$(if $(AI_ON),@$(MAKE) CHECK=0 ai-require-file)
	$(if $(and $(AI_ON),$(filter legacy,$(AI_MODE))),@test -d '$(AI_SECRETS_HOST)' || { echo '[FAIL] AI-001 Provider key directory missing.' >&2; exit 1; })
	$(if $(and $(filter up,$@),$(filter 1,$(IMPORT_AI))),@echo 'Initial import will check the actual active pointer after startup; legacy source is needed only if active=0.')
	$(if $(filter up,$@),@$(MAKE) CHECK=0 booru-image-check)
	$(check-complete)

down:
	$(GATE_CONTROL)
	@$(MAKE) CHECK=0 library-guard GUARD_MODE=scope
	$(check-complete)

start stop restart:
	$(if $(filter restart,$@),$(reject-ai-import-update))
	$(GATE_CONTROL)
	@$(MAKE) CHECK=0 library-guard GUARD_MODE=scope
	$(if $(and $(filter restart,$@),$(if $(SERVICE),,1)),@$(MAKE) CHECK=0 library-existing-plan,@bash deploy/lifecycle-control.sh plan-$(if $(filter restart,$@),restart,$@) '$(SERVICE)' '$(AI_ENABLED)' -- env $(LIBRARY_COMPOSE))
	$(check-complete)

rebuild:
	$(require-library-scope)
	$(GATE_LIBRARY)
	@$(MAKE) CHECK=0 library-guard GUARD_MODE=scope
	@echo 'Rebuild images only; no containers or volumes removed. Moebooru and Processing images are rebuilt by make rebuild.'
	$(check-complete)

reset cleanup:
	$(require-library-scope)
	$(GATE_CONTROL)
	@$(MAKE) CHECK=0 library-destructive-plan
	@echo '$@: destructive apply is disabled pending dedicated live acceptance and backup/restore verification.'
	$(check-complete)
endif
