# Reproducible developer commands for booeluo. Requires Go (see go.mod).
# compose-* targets use Podman by default (`podman compose`, which delegates to
# the installed compose provider). Use Docker with CONTAINER_ENGINE=docker.

GO               ?= go
CONTAINER_ENGINE ?= podman
# deploy/compose.override.yaml (git-ignored; template
# deploy/compose.override.example.yaml) is added when it exists. Compose
# reads deploy/.env (template deploy/.env.example) itself: deploy/ is the
# project directory.
COMPOSE_OVERRIDE := $(wildcard deploy/compose.override.yaml)
COMPOSE          ?= $(CONTAINER_ENGINE) compose -f deploy/compose.yaml $(if $(COMPOSE_OVERRIDE),-f $(COMPOSE_OVERRIDE))
# Secret files (git-ignored). BOOELUO_SECRETS_DIR (absolute) selects another
# directory, e.g. for a disposable test project; Compose reads the same
# variable (deploy/compose.yaml).
SECRETS_DIR := $(or $(BOOELUO_SECRETS_DIR),deploy/secrets)
# Topology recorded by `make bootstrap` (git-ignored; deploy/bootstrap.sh).
# BOOELUO_BOOTSTRAP_STATE selects another file (relative to the repo root).
BOOTSTRAP_STATE   := $(or $(BOOELUO_BOOTSTRAP_STATE),deploy/.bootstrap-state)
BOOTSTRAP_RECORDED := $(wildcard $(BOOTSTRAP_STATE))
RECORDED_PROFILES  := $(if $(BOOTSTRAP_RECORDED),$(shell sed -n 's/^profiles=//p' '$(BOOTSTRAP_STATE)'))
# Compose profiles for the bundled infrastructure (see deploy/compose.yaml).
# An explicit COMPOSE_PROFILES (command line or environment; empty = external
# PostgreSQL/NATS only) wins; otherwise the profiles recorded by
# `make bootstrap`, or bundled (postgres + nats) when nothing is recorded.
ifeq ($(origin COMPOSE_PROFILES),undefined)
ifneq ($(BOOTSTRAP_RECORDED),)
COMPOSE_PROFILES := $(RECORDED_PROFILES)
else
COMPOSE_PROFILES := bundled
endif
endif
# Runs deploy/bootstrap.sh with this Makefile's compose command. The counts
# POSTGRES_INSTANCES / NATS_INSTANCES reach it from the make command line or
# the environment (make exports both); their origin is reported in the plan.
BOOTSTRAP = COMPOSE='$(COMPOSE)' CONTAINER_ENGINE='$(CONTAINER_ENGINE)' \
  POSTGRES_INSTANCES_ORIGIN='$(origin POSTGRES_INSTANCES)' NATS_INSTANCES_ORIGIN='$(origin NATS_INSTANCES)' \
  deploy/bootstrap.sh

.PHONY: all check fmt fmt-check vet test test-race test-integration test-e2e test-acceptance test-storage-acceptance acceptance acceptance-isolated acceptance-topology acceptance-tlsauth build migrate compose-config compose-up compose-down secrets-init bootstrap bootstrap-plan bootstrap-check ingestion-up ingestion-down metadata-up metadata-down semantic-up semantic-down

all: check

# The read-only commands never compile tools, pull images, or initialize state.
# Host Go is one way for developers to build the CLI in advance.
.PHONY: booeluoctl config plan validate
booeluoctl:
	$(GO) build -o bin/booeluoctl ./cmd/booeluoctl

config plan validate:
	@test -x bin/booeluoctl || { echo "Build bin/booeluoctl first (make booeluoctl)." >&2; exit 1; }
	@set -- "$@"; \
	  if [ "$${CONFIG+x}" = x ]; then set -- "$$@" --config "$$CONFIG"; fi; \
	  if [ "$${ENV_FILE+x}" = x ]; then set -- "$$@" --env-file "$$ENV_FILE"; fi; \
	  exec bin/booeluoctl "$$@"

check: fmt-check vet test build compose-config

fmt:
	gofmt -w .

fmt-check:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

vet:
	$(GO) vet ./...

test:
	$(GO) test ./...

test-race:
	$(GO) test -race ./...

# Integration tests (real PostgreSQL 18 + pgvector, and NATS JetStream).
# Requires BOOELUO_TEST_POSTGRES_DSN, e.g.
#   postgres://user:pass@127.0.0.1:5432/db?sslmode=disable
# Each test creates and drops its own schema; the role must be allowed to
# create schemas and (once per database) the vector extension.
# NATS tests additionally need BOOELUO_TEST_NATS_URL, BOOELUO_TEST_NATS_USER
# and BOOELUO_TEST_NATS_PASSWORD (skipped otherwise). They delete and
# recreate the IMAGEGRAPH_* streams: use a disposable NATS server only.
test-integration:
	@test -n "$$BOOELUO_TEST_POSTGRES_DSN" || { echo "BOOELUO_TEST_POSTGRES_DSN is required"; exit 1; }
	# BOOELUO_TEST_E2E is cleared: the e2e test and the natsjs tests both reset
	# the IMAGEGRAPH_* streams and must never share a broker concurrently.
	# -p 1: the natsjs and outbox suites reset the same JetStream streams, so
	# packages run one at a time. -parallel 4 and the modest per-test pools
	# keep the shared PostgreSQL within its memory limit (C1: OOM at 2 GiB).
	BOOELUO_TEST_E2E= $(GO) test -p 1 -parallel 4 -count=1 -race ./cmd/migrate/ ./internal/infrastructure/postgres/... ./internal/infrastructure/natsjs/... ./internal/modules/coordinator/... ./internal/modules/embedding/... ./internal/modules/api/... ./internal/modules/cleanup/... ./internal/infrastructure/staging/... ./internal/modules/outbox/... ./internal/runtime/... ./internal/modules/pipeline/... ./internal/modules/knowledgesvc/... ./internal/modules/writeback/... ./internal/modules/lifecycle/... ./internal/modules/s5wire/... ./tests/s4regions/...

# In-process end-to-end tests (HTTP -> coordinator -> outbox -> JetStream ->
# worker -> HTTP/SSE) for a fixture job and a staged upload. Needs the PostgreSQL and NATS variables
# of test-integration; it resets the IMAGEGRAPH_* streams, so it runs on its
# own, never concurrently with the natsjs tests.
test-e2e:
	@test -n "$$BOOELUO_TEST_POSTGRES_DSN" -a -n "$$BOOELUO_TEST_NATS_URL" || { echo "BOOELUO_TEST_POSTGRES_DSN and BOOELUO_TEST_NATS_URL are required"; exit 1; }
	BOOELUO_TEST_E2E=1 $(GO) test -count=1 -race -run '^TestE2E' ./internal/modules/api/

build:
	$(GO) build ./...

# One-shot schema migration binary: bin/migrate -config <file> [-verify] [-create-schema] [-provision-nats]
migrate:
	$(GO) build -o bin/migrate ./cmd/migrate

# Validates the Compose file with and without the bundled infrastructure,
# with a non-default PostgreSQL schema, with the TLS overlay plus TLS
# settings, with the committed .env and override templates, and with the
# acceptance overlays, and with the opt-in ingestion and metadata profiles
# (alone and with the Booru overlay; placeholder paths and ports; nothing is
# read or started). A local deploy/compose.override.yaml is included when present.
# Then every bootstrap topology, POSTGRES_INSTANCES 0|1|2 x NATS_INSTANCES
# 0|1 (profiles and checks of deploy/bootstrap.sh render; external
# placeholder hosts where no local server is selected; no state, volume or
# secret is read).
compose-config:
	COMPOSE_PROFILES= $(COMPOSE) config --quiet
	COMPOSE_PROFILES=bundled $(COMPOSE) config --quiet
	COMPOSE_PROFILES=bundled BOOELUO_POSTGRES_SCHEMA=booeluo_dev BOOELUO_MIGRATE_CREATE_SCHEMA=true $(COMPOSE) config --quiet
	COMPOSE_PROFILES=bundled,ingestion BOOELUO_SECRETS_DIR=/nonexistent/booeluo-secrets $(COMPOSE) config --quiet
	COMPOSE_PROFILES=bundled,booru,semantic BOOELUO_SECRETS_DIR=/nonexistent/booeluo-secrets \
	  $(COMPOSE) -f deploy/compose.booru.yaml config --quiet
	COMPOSE_PROFILES=bundled,booru,ingestion BOOELUO_SECRETS_DIR=/nonexistent/booeluo-secrets \
	  $(COMPOSE) -f deploy/compose.booru.yaml config --quiet
	COMPOSE_PROFILES=ingestion BOOELUO_SECRETS_DIR=/nonexistent/booeluo-secrets BOOELUO_POSTGRES_HOST=db.example.invalid \
	  BOOELUO_NATS_URL=nats://nats.example.invalid:4222 BOOELUO_BOORU_ENDPOINT=https://booru.example.invalid \
	  BOOELUO_INGESTION_POSTGRES_USER=booeluo_ingestion $(COMPOSE) config --quiet
	COMPOSE_PROFILES=bundled,metadata BOOELUO_SECRETS_DIR=/nonexistent/booeluo-secrets $(COMPOSE) config --quiet
	COMPOSE_PROFILES=bundled,booru,ingestion,metadata BOOELUO_SECRETS_DIR=/nonexistent/booeluo-secrets \
	  $(COMPOSE) -f deploy/compose.booru.yaml config --quiet
	COMPOSE_PROFILES=metadata BOOELUO_SECRETS_DIR=/nonexistent/booeluo-secrets BOOELUO_POSTGRES_HOST=db.example.invalid \
	  BOOELUO_NATS_URL=nats://nats.example.invalid:4222 BOOELUO_BOORU_ENDPOINT=https://booru.example.invalid \
	  BOOELUO_METADATA_POSTGRES_USER=booeluo_metadata $(COMPOSE) config --quiet
	COMPOSE_PROFILES=bundled-nats,ingestion,metadata BOOELUO_SECRETS_DIR=/nonexistent/booeluo-secrets BOOELUO_TLS_DIR=/nonexistent/booeluo-tls \
	  BOOELUO_POSTGRES_SSLMODE=verify-full BOOELUO_POSTGRES_SSLROOTCERT=/run/tls/pg-ca.pem \
	  BOOELUO_NATS_URL=tls://nats.internal:4222 BOOELUO_NATS_TLS_CA_FILE=/run/tls/nats-ca.pem \
	  BOOELUO_BOORU_ENDPOINT=https://booru.example.invalid BOOELUO_BOORU_TLS_CA_FILE=/run/tls/booru-ca.pem \
	  $(COMPOSE) -f deploy/compose.tls.yaml config --quiet
	COMPOSE_PROFILES=bundled-nats BOOELUO_TLS_DIR=/nonexistent/booeluo-tls \
	  BOOELUO_POSTGRES_SSLMODE=verify-full BOOELUO_POSTGRES_SSLROOTCERT=/run/tls/pg-ca.pem \
	  BOOELUO_NATS_URL=tls://nats.internal:4222 BOOELUO_NATS_TLS_CA_FILE=/run/tls/nats-ca.pem \
	  BOOELUO_API_TLS_CERT_FILE=/run/tls/api.pem BOOELUO_API_TLS_KEY_FILE=/run/tls/api.key \
	  $(COMPOSE) -f deploy/compose.tls.yaml config --quiet
	COMPOSE_PROFILES=bundled $(CONTAINER_ENGINE) compose --env-file deploy/.env.example -f deploy/compose.yaml \
	  -f deploy/compose.override.example.yaml config --quiet
	COMPOSE_PROFILES=bundled BOOELUO_ACC_SECRETS_DIR=/nonexistent/booeluo-acc BOOELUO_ACC_PG_PORT=55450 \
	  BOOELUO_ACC_NATS_PORT=54240 BOOELUO_ACC_NATS_MON_PORT=54241 BOOELUO_ACC_API_PORT=18090 \
	  $(COMPOSE) -f tests/acceptance/compose.acceptance.yaml -f tests/acceptance/compose.isolated.yaml config --quiet
	@set -e; for pg in 0 1 2; do for n in 0 1; do \
	  if [ $$pg = 0 ]; then ph="BOOELUO_POSTGRES_HOST=db.example.invalid"; else ph=; fi; \
	  if [ $$n = 0 ]; then nh="BOOELUO_NATS_URL=nats://nats.example.invalid:4222"; else nh=; fi; \
	  env -u BOOELUO_POSTGRES_HOST -u BOOELUO_NATS_URL -u BOOELUO_BOORU_POSTGRES_HOST -u BOOELUO_CONFIG_FILE \
	    -u BOOELUO_API_POSTGRES_HOST -u BOOELUO_COORDINATOR_POSTGRES_HOST -u BOOELUO_OUTBOX_POSTGRES_HOST -u BOOELUO_EMBEDDING_POSTGRES_HOST \
	    -u BOOELUO_INGESTION_POSTGRES_HOST -u BOOELUO_METADATA_POSTGRES_HOST \
	    $$ph $$nh BOOELUO_SECRETS_DIR=/nonexistent/booeluo-secrets POSTGRES_INSTANCES=$$pg NATS_INSTANCES=$$n \
	    $(BOOTSTRAP) render; \
	done; done

# Creates local secret files (database and broker passwords, API bearer
# tokens) with random values if they do not exist yet.
# Never overwrites existing secrets. The directory is private to the current
# user; the files are world-readable so the container users (which differ from
# the host user) can read the bind-mounted secrets. Values are alphanumeric
# and start with a letter, as NATS config variable resolution requires.
secrets-init:
	@mkdir -p '$(SECRETS_DIR)'; chmod 700 '$(SECRETS_DIR)'; for f in postgres_password postgres_migrator_password postgres_app_password nats_password api_admin_token api_client_token; do \
	  p="$(SECRETS_DIR)/$$f"; \
	  if [ -e "$$p" ]; then echo "$$p exists, keeping it"; \
	  else v="p$$(LC_ALL=C tr -dc 'A-Za-z0-9' < /dev/urandom | head -c 47)"; \
	    printf '%s\n' "$$v" > "$$p" && chmod 644 "$$p" && echo "created $$p"; fi; \
	done

# Builds the role images (explicit tags, never latest) and starts the stack:
# bundled PostgreSQL and NATS (COMPOSE_PROFILES, default "bundled"), the
# one-shot migrate (migrations, profile seeding, fixture registration,
# JetStream provisioning), then the api, coordinator, outbox and
# worker-embedding, which all depend on migrate with
# service_completed_successfully. --wait accepts the exited migrate (exit 0)
# and waits until postgres, nats and every role report healthy (role health
# checks run `/app -healthcheck`; needs an engine that runs health checks,
# e.g. Podman with a systemd user session). Docker Compose v2.20.2+ provider.
#
# When `make bootstrap` recorded a topology, its profiles are used (so a
# second PostgreSQL server is started and stopped with the rest) and the
# recorded topology is checked against the current environment first
# (bootstrap-check; refuses e.g. an external-only topology whose roles still
# point at the bundled service names).
compose-up: $(if $(BOOTSTRAP_RECORDED),bootstrap-check) secrets-init
	COMPOSE_PROFILES=$(COMPOSE_PROFILES) $(COMPOSE) up -d --build --wait

# Stops containers but keeps volumes (durable data). Remove volumes manually
# with `$(COMPOSE) down -v` only when intended. Uses the recorded bootstrap
# profiles when present, so no bundled server is left running.
compose-down:
	COMPOSE_PROFILES=$(COMPOSE_PROFILES) $(COMPOSE) down

# Local infrastructure bootstrap (deploy/bootstrap.sh, docs/operations.md):
#   make bootstrap-plan [POSTGRES_INSTANCES=0|1|2] [NATS_INSTANCES=0|1]
#   make bootstrap      [POSTGRES_INSTANCES=0|1|2] [NATS_INSTANCES=0|1]
# Counts are local servers (default 1/1): validated first, then a redacted
# plan is printed; bootstrap creates missing secrets (never rotates them),
# starts only the selected PostgreSQL/NATS servers, waits until healthy and
# records the topology in $(BOOTSTRAP_STATE). Precedence: make command line >
# environment > recorded state > default; deploy/.env is not read for counts.
# A count change against the recorded state or existing volumes is refused
# unless BOOTSTRAP_TRANSITION=1 (no data is migrated or deleted).
bootstrap-plan:
	@$(BOOTSTRAP) plan

bootstrap:
	@$(BOOTSTRAP) apply

bootstrap-check:
	@$(BOOTSTRAP) check
	@if [ '$(COMPOSE_PROFILES)' != '$(RECORDED_PROFILES)' ]; then echo "bootstrap: warning: explicit COMPOSE_PROFILES='$(COMPOSE_PROFILES)' differs from the recorded profiles '$(RECORDED_PROFILES)'"; fi

# Storage ingestion worker (Compose profile `ingestion`, opt-in;
# docs/operations.md#storage-ingestion). Starts worker-ingestion (and its
# dependency migrate) next to the running stack, with the Booru overlay
# deploy/compose.booru.yaml so the moebooru service and the
# moebooru_service_api_key secret are defined: run `make booru-up` first
# (docs/booru.md). Uses the recorded/explicit infrastructure profiles plus
# booru,ingestion. ingestion-down stops and removes only worker-ingestion.
ingestion-up:
	@test -s '$(SECRETS_DIR)/moebooru_service_api_key' || { echo "ingestion: $(SECRETS_DIR)/moebooru_service_api_key is missing (make booru-secrets-init, docs/booru.md)"; exit 1; }
	COMPOSE_PROFILES='$(call BOORU_PROFILES,booru$(comma)ingestion)' $(BOORU_COMPOSE) up -d --build --wait clamav worker-ingestion

ingestion-down:
	COMPOSE_PROFILES='$(call BOORU_PROFILES,booru$(comma)ingestion)' $(BOORU_COMPOSE) rm -s -f worker-ingestion clamav

# Source metadata worker (Compose profile `metadata`, opt-in;
# docs/operations.md#source-metadata). Starts worker-metadata (and its
# dependency migrate) next to the running stack, with the Booru overlay like
# ingestion-up (run `make booru-up` first). It reads the metadata of posts
# that worker-ingestion stored (plan p1-storage-v2) and of explicit refreshes;
# it never uploads. Uses the recorded/explicit infrastructure profiles plus
# booru,metadata. metadata-down stops and removes only worker-metadata.
metadata-up:
	@test -s '$(SECRETS_DIR)/moebooru_service_api_key' || { echo "metadata: $(SECRETS_DIR)/moebooru_service_api_key is missing (make booru-secrets-init, docs/booru.md)"; exit 1; }
	COMPOSE_PROFILES='$(call BOORU_PROFILES,booru$(comma)metadata)' $(BOORU_COMPOSE) up -d --build --wait worker-metadata

metadata-down:
	COMPOSE_PROFILES='$(call BOORU_PROFILES,booru$(comma)metadata)' $(BOORU_COMPOSE) rm -s -f worker-metadata

# Semantic workers (Compose profile `semantic`, opt-in; plans
# p2-semantic-v1/v2): worker-attributes (measurements, derivatives,
# snapshot) and worker-vision (provider vision; needs providers.config_file,
# the provider key and the campaign ledger, see deploy/compose.yaml). Needs
# the Booru overlay like ingestion-up (run `make booru-up` first).
semantic-up:
	@test -s '$(SECRETS_DIR)/moebooru_service_api_key' || { echo "semantic: $(SECRETS_DIR)/moebooru_service_api_key is missing (make booru-secrets-init, docs/booru.md)"; exit 1; }
	COMPOSE_PROFILES='$(call BOORU_PROFILES,booru$(comma)semantic)' $(BOORU_COMPOSE) up -d --build --wait worker-attributes worker-vision

semantic-down:
	COMPOSE_PROFILES='$(call BOORU_PROFILES,booru$(comma)semantic)' $(BOORU_COMPOSE) rm -s -f worker-attributes worker-vision

# Acceptance tests (tests/acceptance, docs/acceptance.md). Every target
# requires an explicit test project name, BOOELUO_ACC_PROJECT=booeluo-acc-<name>
# (the scripts refuse anything else), and touches only that project's
# containers and volumes.
#
# acceptance: Compose stack in the normal environment (service DNS, engine
# health checks, `up --wait`): build, start, end-to-end check, restart,
# check again, then remove the test project with its volumes.
acceptance:
	@test -n "$$BOOELUO_ACC_PROJECT" || { echo "BOOELUO_ACC_PROJECT=booeluo-acc-<name> is required"; exit 1; }
	BOOELUO_ACC_MODE=normal BOOELUO_ACC_COMPOSE="$${BOOELUO_ACC_COMPOSE:-$(CONTAINER_ENGINE) compose}" tests/acceptance/stack.sh run

# acceptance-isolated: the same in an environment without container DNS or
# health check scheduling (host networking + loopback ports, health checks
# run by the script; tests/acceptance/compose.isolated.yaml).
acceptance-isolated:
	@test -n "$$BOOELUO_ACC_PROJECT" || { echo "BOOELUO_ACC_PROJECT=booeluo-acc-<name> is required"; exit 1; }
	BOOELUO_ACC_MODE=isolated BOOELUO_ACC_COMPOSE="$${BOOELUO_ACC_COMPOSE:-$(CONTAINER_ENGINE) compose}" tests/acceptance/stack.sh run

# test-acceptance: process-level fault injection (built role binaries against
# a dedicated PostgreSQL and NATS container pair named <project>-pg and
# <project>-nats, removed afterwards). Never shares a broker with
# test-integration or test-e2e. RUN=<regexp> selects scenarios.
test-acceptance:
	@test -n "$$BOOELUO_ACC_PROJECT" || { echo "BOOELUO_ACC_PROJECT=booeluo-acc-<name> is required"; exit 1; }
	BOOELUO_ACC_ENGINE="$${BOOELUO_ACC_ENGINE:-$(CONTAINER_ENGINE)}" tests/acceptance/faults.sh '$(or $(RUN),^TestAcc)'

# test-storage-acceptance: storage fault matrix (tests/acceptance/STORAGE.md):
# role binaries incl. worker-ingestion and worker-metadata as processes
# against a dedicated PostgreSQL/NATS pair and a disposable Moebooru (image
# from booru-image, tag BOOELUO_ACC_MOEBOORU_IMAGE_TAG, default the booru.mk
# tag), all removed afterwards. RUN=<regexp> selects scenarios.
test-storage-acceptance:
	@test -n "$$BOOELUO_ACC_PROJECT" || { echo "BOOELUO_ACC_PROJECT=booeluo-acc-<name> is required"; exit 1; }
	BOOELUO_ACC_ENGINE="$${BOOELUO_ACC_ENGINE:-$(CONTAINER_ENGINE)}" \
	BOOELUO_ACC_MOEBOORU_IMAGE_TAG="$${BOOELUO_ACC_MOEBOORU_IMAGE_TAG:-$(MOEBOORU_IMAGE_TAG)}" \
	  tests/acceptance/storage.sh run '$(or $(RUN),^TestAccStorage)'

# acceptance-topology: POSTGRES_INSTANCES x NATS_INSTANCES matrix in
# disposable Compose projects (tests/topology/topology.sh); TOPO_PREFIX
# (booeluo-[acc-]<name>) is required, TOPO_CASES selects cases.
acceptance-topology:
	@test -n "$$TOPO_PREFIX" || { echo "TOPO_PREFIX=booeluo-[acc-]<name> is required"; exit 1; }
	CONTAINER_ENGINE=$(CONTAINER_ENGINE) TOPO_MOEBOORU_IMAGE_TAG="$${TOPO_MOEBOORU_IMAGE_TAG:-$(MOEBOORU_IMAGE_TAG)}" \
	  tests/topology/topology.sh run

# acceptance-tlsauth: PostgreSQL/NATS TLS and authentication failure paths
# (tests/topology/tlsauth.sh): migrate and outbox against disposable TLS
# servers with disposable certificates; CASES=<names> selects cases.
acceptance-tlsauth:
	@test -n "$$TLSAUTH_PREFIX" || { echo "TLSAUTH_PREFIX=booeluo-tlsauth-<name> is required"; exit 1; }
	CONTAINER_ENGINE=$(CONTAINER_ENGINE) tests/topology/tlsauth.sh run $(CASES)

# Processing PostgreSQL privilege model (db-provision, legacy overlay); it
# extends COMPOSE and compose-up, so it is included last.
include deploy/postgres/processing.mk

# Booru (Moebooru) deployment targets (opt-in Compose overlay
# deploy/compose.booru.yaml; docs/booru.md). Uses the variables above.
include deploy/moebooru/booru.mk

# Coordinated backup and restore into a new project (deploy/backup/README.md,
# docs/operations.md#backup-and-restore).
include deploy/backup/backup.mk
compose-config: booru-compose-config

# ---- Web UI (web/; React + TypeScript + Vite, pnpm). docs/ui-development.md.
# web-e2e runs Playwright against a running API (default the local mock
# stack on 127.0.0.1:55760); tokens are read at run time from the files named
# by BOOELUO_E2E_CLIENT_TOKEN_FILE / BOOELUO_E2E_ADMIN_TOKEN_FILE.
PNPM ?= pnpm
.PHONY: web-install web-build web-test web-e2e
web-install:
	cd web && $(PNPM) install --frozen-lockfile
web-build:
	cd web && $(PNPM) run build
web-test:
	cd web && $(PNPM) run typecheck && $(PNPM) run lint && $(PNPM) run test
web-e2e:
	cd web && $(PNPM) run e2e
