PYTHON ?= python3
CONFIG ?= booeluo.yaml
CHANNEL ?= stable
BACKUP_DEST ?= backups
CTL := $(PYTHON) -B bin/booeluo-ctl -c $(CONFIG)

.PHONY: help validate plan render verify pki-init install-quadlets pull provision migrate up down restart status doctor backup openbao-status openbao-init openbao-unseal clamav-check sync-digests test

help:
	@echo "Booeluo Distribution Lifecycle Targets (CONFIG=$(CONFIG)):"
	@echo "  validate          Validate booeluo.yaml and image lockfile"
	@echo "  plan              Print start order, pinned images, and external exclusions"
	@echo "  render            Generate configs + Rootless Podman Quadlets + security audit"
	@echo "  verify            Audit rendered directory against Rootless Podman security baseline"
	@echo "  pki-init          Create offline Root CA + leaf certs (root key never mounted)"
	@echo "  install-quadlets  Install Quadlets into ~/.config/containers/systemd & daemon-reload"
	@echo "  pull              Pull @sha256-pinned images via Podman"
	@echo "  provision         Explicitly start managed DBs/NATS and run idempotent SQL provisioning"
	@echo "  migrate           Explicitly run one-shot schema migrations (never run by up)"
	@echo "  up / down         Start or stop managed services (external infra untouched)"
	@echo "  restart / status  Restart or inspect managed systemd user units"
	@echo "  doctor            Run host, PKI hygiene, ClamAV freshness & unseal safety checks"
	@echo "  backup            Dump managed PostgreSQL instances + config/lockfile archive"
	@echo "  openbao-*         openbao-status | openbao-init | openbao-unseal (GPG-only)"
	@echo "  clamav-check      Verify offline ClamAV signatures <= 48h old"
	@echo "  sync-digests      Sync lockfile from GitHub Actions artifacts (CHANNEL=stable|dev)"
	@echo "  test              Run full unit & topology security-baseline test suite"

validate:
	@$(CTL) validate

plan:
	@$(CTL) plan

render:
	@$(CTL) render

verify:
	@$(CTL) verify --dir rendered/booeluo

pki-init:
	@$(CTL) pki-init

install-quadlets:
	@$(CTL) install-quadlets

pull:
	@$(CTL) pull

provision:
	@$(CTL) provision

migrate:
	@$(CTL) migrate

up:
	@$(CTL) up

down:
	@$(CTL) down

restart:
	@$(CTL) restart

status:
	@$(CTL) status

doctor:
	@$(CTL) doctor

backup:
	@$(CTL) backup --dest $(BACKUP_DEST)

openbao-status:
	@$(CTL) openbao status

openbao-init:
	@$(CTL) openbao init

openbao-unseal:
	@$(CTL) openbao unseal

clamav-check:
	@$(CTL) clamav-check

sync-digests:
	@./scripts/sync-digests.sh --channel $(CHANNEL)

test:
	@$(PYTHON) -B -m unittest discover -s tests -v
