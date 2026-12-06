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
# Compose profiles for the bundled infrastructure (see deploy/compose.yaml).
# Set COMPOSE_PROFILES= (empty) to use external PostgreSQL/NATS only.
COMPOSE_PROFILES ?= bundled

.PHONY: all check fmt fmt-check vet test test-race test-integration test-e2e test-acceptance acceptance acceptance-isolated build migrate compose-config compose-up compose-down secrets-init

all: check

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
	BOOELUO_TEST_E2E= $(GO) test -count=1 -race ./cmd/migrate/ ./internal/infrastructure/postgres/... ./internal/infrastructure/natsjs/... ./internal/modules/coordinator/... ./internal/modules/embedding/... ./internal/modules/api/... ./internal/modules/cleanup/... ./internal/infrastructure/staging/...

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
# acceptance overlays (placeholder paths and ports; nothing is read or
# started). A local deploy/compose.override.yaml is included when present.
compose-config:
	COMPOSE_PROFILES= $(COMPOSE) config --quiet
	COMPOSE_PROFILES=bundled $(COMPOSE) config --quiet
	COMPOSE_PROFILES=bundled BOOELUO_POSTGRES_SCHEMA=booeluo_dev BOOELUO_MIGRATE_CREATE_SCHEMA=true $(COMPOSE) config --quiet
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

# Creates local secret files (database and broker passwords, API bearer
# tokens) with random values if they do not exist yet.
# Never overwrites existing secrets. The directory is private to the current
# user; the files are world-readable so the container users (which differ from
# the host user) can read the bind-mounted secrets. Values are alphanumeric
# and start with a letter, as NATS config variable resolution requires.
secrets-init:
	@chmod 700 deploy/secrets; for f in postgres_password nats_password api_admin_token api_client_token; do \
	  p="deploy/secrets/$$f"; \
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
compose-up: secrets-init
	COMPOSE_PROFILES=$(COMPOSE_PROFILES) $(COMPOSE) up -d --build --wait

# Stops containers but keeps volumes (durable data). Remove volumes manually
# with `$(COMPOSE) down -v` only when intended.
compose-down:
	COMPOSE_PROFILES=$(COMPOSE_PROFILES) $(COMPOSE) down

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
