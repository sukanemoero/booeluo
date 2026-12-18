# Backup and restore targets (docs/operations.md#backup-and-restore,
# reference deploy/backup/README.md). Included by the top-level Makefile
# after the Booru fragment (it uses COMPOSE, CONTAINER_ENGINE, SECRETS_DIR and
# BOOTSTRAP_STATE).
#
#   backup-plan      what a backup of BACKUP_PROJECT would stop and copy (read-only)
#   backup           quiesced, coordinated backup into BACKUP_DIR/<backup-id>/ (stops the
#                    api, drains, stops the roles and Moebooru, dumps, copies, restarts)
#   backup-secrets   SEPARATE bundle of the secret files and local configuration into
#                    BACKUP_SECRETS_OUT/<BACKUP_ID>-secrets.tar (mode 0600, not encrypted)
#   backup-verify    check BACKUP_PATH against its SHA256SUMS and manifest (and
#                    BACKUP_EXPECT_SHA256, the digest `backup` printed, when given)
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

BACKUP_PROJECT ?= $(or $(if $(filter undefined,$(origin COMPOSE_PROJECT_NAME)),$(call dotenv,COMPOSE_PROJECT_NAME),$(COMPOSE_PROJECT_NAME)),booeluo)
BACKUP_ENV = CONTAINER_ENGINE='$(CONTAINER_ENGINE)' BACKUP_PROJECT='$(BACKUP_PROJECT)' \
  BACKUP_DEPLOY_ENV_FILE='$(abspath $(COMPOSE_ENV_FILE))' \
  BOOELUO_SECRETS_DIR='$(abspath $(SECRETS_DIR))' BOOELUO_BOOTSTRAP_STATE='$(BOOTSTRAP_STATE)'
# Restore: deploy/backup/restore.sh builds its own compose command
# (deploy/compose.yaml + deploy/compose.booru.yaml with an explicit, empty env
# file): deploy/compose.override.yaml and .env of this checkout are
# never inherited. The secrets directory and state file are the restore
# target's own, taken from the environment (restore.sh refuses them when
# missing). BACKUP_EXPECT_SHA256 (the digest printed by `backup`) is passed
# through from the command line or the environment.
RESTORE_ENV = CONTAINER_ENGINE='$(CONTAINER_ENGINE)' $(if $(BACKUP_EXPECT_SHA256),BACKUP_EXPECT_SHA256='$(BACKUP_EXPECT_SHA256)')

.PHONY: backup-plan backup backup-secrets backup-verify restore-plan restore restore-verify

backup-plan:
	@$(BACKUP_ENV) deploy/backup/backup.sh plan

ifneq ($(CHECK),1)
backup:
	@$(BACKUP_ENV) deploy/backup/backup.sh backup
endif

backup-secrets:
	@$(BACKUP_ENV) deploy/backup/backup.sh secrets

backup-verify:
	@CONTAINER_ENGINE='$(CONTAINER_ENGINE)' $(if $(BACKUP_EXPECT_SHA256),BACKUP_EXPECT_SHA256='$(BACKUP_EXPECT_SHA256)') deploy/backup/backup.sh verify

restore-plan:
	@$(RESTORE_ENV) deploy/backup/restore.sh plan

ifneq ($(CHECK),1)
restore:
	@$(RESTORE_ENV) deploy/backup/restore.sh restore
endif

restore-verify:
	@$(RESTORE_ENV) deploy/backup/restore.sh verify

endif
