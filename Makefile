PYTHON ?= python3
CONFIG ?= booeluo.yaml
CHANNEL ?= stable
CTL := $(PYTHON) -B bin/booeluo-ctl -c $(CONFIG)
SIMPLE := install up down restart status doctor validate preflight plan pull render pki-init install-quadlets \
	stage provision migrate clamav-check clamav-update

.PHONY: help help-all $(SIMPLE) sync upgrade logs backup restore uninstall security-status security-unseal \
	security-logs build-caddy sync-digests test check
.DEFAULT_GOAL := help

help:
	@echo "Booeluo (CONFIG=$(CONFIG))"
	@echo "  make install           set up everything from nothing; stops on conflicts, safe to repeat"
	@echo "  make sync              apply the current configuration and versions (DRY=1 only shows changes)"
	@echo "  make upgrade           get the newest version of this repository, then sync"
	@echo "  make up | down         start, stop; data stays"
	@echo "  make status | doctor   what is running; what is wrong and how to fix it"
	@echo "  make logs S=core       log of a service (F=1 follows)"
	@echo "  make backup            save the databases"
	@echo "  make restore FROM=...  replace the databases with a backup"
	@echo "  make uninstall         remove the services, keep all data (PURGE=1 deletes the data too)"
	@echo "  make help-all          single steps and maintainer commands"

help-all: help
	@echo ""
	@echo "Single steps: validate preflight plan pull render install-quadlets stage provision migrate restart pki-init"
	@echo "Security:     security-status security-unseal security-logs"
	@echo "ClamAV:       clamav-update clamav-check"
	@echo "Caddy:        build-caddy (Cloudflare DNS plugin, for tls_mode cf_dns)"
	@echo "Maintainers:  test check sync-digests (CHANNEL=stable|dev)"

$(SIMPLE):
	@$(CTL) $@

sync:
	@$(CTL) sync $(if $(DRY),--dry-run)

upgrade:
	@git pull --ff-only
	@$(MAKE) --no-print-directory sync

logs:
	@$(CTL) logs $(if $(F),--follow) -- "$(or $(S),$(error usage: make logs S=core))"

backup:
	@$(CTL) backup $(if $(BACKUP_DEST),--dest "$(BACKUP_DEST)")

restore:
	@$(CTL) restore -- "$(or $(FROM),$(error usage: make restore FROM=<archive>))"

uninstall:
	@$(CTL) uninstall $(if $(PURGE),--purge)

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
