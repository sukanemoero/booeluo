# Reproducible developer commands for booeluo. Requires Go (see go.mod).
# compose-* targets use Podman by default (`podman compose`, which delegates to
# the installed compose provider). Use Docker with CONTAINER_ENGINE=docker.

GO               ?= go
CONTAINER_ENGINE ?= podman
COMPOSE          ?= $(CONTAINER_ENGINE) compose -f deploy/compose.yaml

.PHONY: all check fmt fmt-check vet test test-race build compose-config compose-up compose-down secrets-init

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

build:
	$(GO) build ./...

compose-config:
	$(COMPOSE) config --quiet

# Creates local secret files with random values if they do not exist yet.
# Never overwrites existing secrets. The directory is private to the current
# user; the files are world-readable so the container users (which differ from
# the host user) can read the bind-mounted secrets. Values are alphanumeric
# and start with a letter, as NATS config variable resolution requires.
secrets-init:
	@chmod 700 deploy/secrets; for f in postgres_password nats_password; do \
	  p="deploy/secrets/$$f"; \
	  if [ -e "$$p" ]; then echo "$$p exists, keeping it"; \
	  else v="p$$(LC_ALL=C tr -dc 'A-Za-z0-9' < /dev/urandom | head -c 32)"; \
	    printf '%s\n' "$$v" > "$$p" && chmod 644 "$$p" && echo "created $$p"; fi; \
	done

compose-up: secrets-init
	$(COMPOSE) up -d --wait

# Stops containers but keeps volumes (durable data). Remove volumes manually
# with `$(COMPOSE) down -v` only when intended.
compose-down:
	$(COMPOSE) down
