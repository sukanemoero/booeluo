PYTHON ?= python3
CONFIG ?= booeluo.yaml
CHANNEL ?= stable
BACKUP_DEST ?= backups
CTL := $(PYTHON) -B bin/booeluo-ctl -c $(CONFIG)
SIMPLE := validate preflight install plan pull render pki-init install-quadlets stage provision migrate \
	up down restart status doctor clamav-check clamav-update

.PHONY: help $(SIMPLE) backup security-status security-unseal security-logs build-caddy sync-digests test check
.DEFAULT_GOAL := help

help:
	@echo "Booeluo (CONFIG=$(CONFIG))"
	@echo "  install            first installation, safe to repeat"
	@echo "  up down restart    daily use; up never migrates, down keeps all data"
	@echo "  status doctor      state and configuration checks"
	@echo "  validate plan      check the configuration, show what would run"
	@echo "  backup             dump managed databases to BACKUP_DEST"
	@echo "  security-status    also security-unseal, security-logs (booeluo-security)"
	@echo "  build-caddy        Caddy with the Cloudflare DNS plugin, for tls_mode cf_dns"
	@echo "  sync-digests       update the lockfile from upstream releases (CHANNEL=stable|dev)"
	@echo "  test check         unit tests; everything CI runs"
	@echo "Single steps of install: preflight pull render install-quadlets provision migrate"

$(SIMPLE):
	@$(CTL) $@

backup:
	@$(CTL) backup --dest $(BACKUP_DEST)

security-status security-unseal security-logs:
	@$(CTL) security $(@:security-%=%)

build-caddy:
	@./scripts/build-caddy.sh

sync-digests:
	@./scripts/sync-digests.sh --channel $(CHANNEL)

test:
	@$(PYTHON) -B -m unittest discover -s tests

check:
	@./scripts/check.sh
