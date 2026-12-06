# Backup and restore targets (deploy/backup/README.md). Meant to be included
# by the top-level Makefile after the Booru fragment (it uses COMPOSE,
# CONTAINER_ENGINE, SECRETS_DIR and BOOTSTRAP_STATE); until then run it
# standalone:
#   make -f Makefile -f deploy/backup/backup.mk <target> ...
#
#   backup-plan      what a backup of BACKUP_PROJECT would stop and copy (read-only)
#   backup           quiesced, coordinated backup into BACKUP_DIR/<backup-id>/ (stops the
#                    api, drains, stops the roles and Moebooru, dumps, copies, restarts)
#   backup-secrets   SEPARATE bundle of the secret files and local configuration into
#                    BACKUP_SECRETS_OUT/<BACKUP_ID>-secrets.tar (mode 0600, not encrypted)
#   backup-verify    check BACKUP_PATH against its SHA256SUMS and manifest
#   restore-plan     verify BACKUP_PATH and every restore guard; print the plan (read-only)
#   restore          restore BACKUP_PATH (+ RESTORE_SECRETS) into a NEW project
#                    COMPOSE_PROJECT_NAME with its own secrets dir, state file and ports
#   restore-verify   semantic verification of the restored project (read-only)
#
# Variables (make command line or environment):
#   BACKUP_PROJECT      project to back up (default: COMPOSE_PROJECT_NAME, else booeluo)
#   BACKUP_DIR          parent directory for backups (required; outside the repository)
#   BACKUP_SECRETS_OUT  parent directory for secrets bundles (required; outside the
#                       repository and outside BACKUP_DIR)
#   BACKUP_PATH         one backup directory (backup-verify, restore-*)
#   RESTORE_SECRETS     secrets bundle of that backup (restore)
#   further knobs: see the headers of deploy/backup/backup.sh and restore.sh
#
# The restore targets refuse the default project `booeluo`, the source
# project, any project that already has containers, volumes or networks, an
# existing secrets directory or state file, and default or busy ports.

ifndef BOOELUO_BACKUP_MK
BOOELUO_BACKUP_MK := 1

BACKUP_PROJECT ?= $(or $(COMPOSE_PROJECT_NAME),booeluo)
BACKUP_ENV = CONTAINER_ENGINE='$(CONTAINER_ENGINE)' BACKUP_PROJECT='$(BACKUP_PROJECT)' \
  BOOELUO_SECRETS_DIR='$(abspath $(SECRETS_DIR))' BOOELUO_BOOTSTRAP_STATE='$(BOOTSTRAP_STATE)'
# Restore: the Processing compose command plus the Booru overlay. The
# secrets directory and state file are the restore target's own, taken from
# the environment (deploy/backup/restore.sh refuses them when missing).
RESTORE_ENV = CONTAINER_ENGINE='$(CONTAINER_ENGINE)' COMPOSE_BASE='$(COMPOSE) -f deploy/compose.booru.yaml'

.PHONY: backup-plan backup backup-secrets backup-verify restore-plan restore restore-verify

backup-plan:
	@$(BACKUP_ENV) deploy/backup/backup.sh plan

backup:
	@$(BACKUP_ENV) deploy/backup/backup.sh backup

backup-secrets:
	@$(BACKUP_ENV) deploy/backup/backup.sh secrets

backup-verify:
	@CONTAINER_ENGINE='$(CONTAINER_ENGINE)' deploy/backup/backup.sh verify

restore-plan:
	@$(RESTORE_ENV) deploy/backup/restore.sh plan

restore:
	@$(RESTORE_ENV) deploy/backup/restore.sh restore

restore-verify:
	@$(RESTORE_ENV) deploy/backup/restore.sh verify

endif
