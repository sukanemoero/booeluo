# Backup and restore (draft section for docs/operations.md)

P1 B5. A documented, coordinated, **quiesced** backup of one booeluo Compose
installation, and a restore that only ever creates a **new, disposable**
project. Tooling: [backup.sh](backup.sh), [restore.sh](restore.sh),
[lib.sh](lib.sh), Make fragment [backup.mk](backup.mk) (until it is included
by the top-level Makefile: `make -f Makefile -f deploy/backup/backup.mk
<target>`), drill [tests/backup/drill.sh](../../tests/backup/drill.sh).

There is no point-in-time recovery, no continuous archiving and no
zero-data-loss claim: a restore returns the installation to the **backup
point**; everything accepted after it is not in the backup.

## What a complete backup is

A database dump alone is not an image collection backup. The consistency
unit is the whole installation at one quiesced point:

| Part | Where | How it is backed up |
|---|---|---|
| Processing database (`booeluo_processing`: jobs, steps, outbox, assets, revisions, storage records, Booru bindings, metadata tables of later migrations) | `postgres` server | `pg_dump -Fc` of the **whole database** (every schema and table; tables added by later migrations, e.g. B4's 0008, are included without a change) |
| Moebooru database (`moebooru`: posts, md5 index, users incl. the service account and its API key) | `postgres-booru` (`POSTGRES_INSTANCES=2`) or the shared `postgres` | `pg_dump -Fc` of the whole database; the server is found per project (`postgres-booru` when that service exists) |
| Other non-template databases on those servers (e.g. the empty maintenance database `booru_admin`) | same | dumped too (generic), so nothing on a bundled server is silently skipped; only `postgres` is excluded |
| Moebooru originals (`data/image/…`, previews, `work/`) | volume `moebooru-data` | tar of the volume (numeric owners, permissions, ACLs, xattrs) + sorted sha256 list of every file |
| Retained staging files (unstored, pending, uncertain, unresolved, transformed originals) | volume `staging` | the same; the only copy of an upload until Moebooru holds a verified one |
| Any other named volume of the project (added later) | — | the same (every project volume except the three below) |
| JetStream (`nats-data`) | volume `nats-data` | **not backed up** (below) |
| PostgreSQL server data directories (`postgres-data`, `postgres-booru-data`) | volumes | not copied as files: the logical dumps replace them |
| Secret files, bootstrap state, local configuration | `BOOELUO_SECRETS_DIR`, `deploy/.bootstrap-state`, `deploy/.env`, `deploy/compose.override.yaml`, `deploy/config/booeluo.local.yaml`, `BOOELUO_CONFIG_FILE`, `BOOELUO_BOORU_CONFIG_FILE` | **separate** bundle (`make backup-secrets`), never in the data backup |

### Roles and grants

Role definitions (with password hashes) are cluster-wide and are **not** in
`pg_dump`; they are not dumped with `pg_dumpall --globals-only` either, so
no password hash ever lands in the data backup. Instead the restore
re-creates every role with the existing, explicit provisioning
(`make bootstrap` provisions `booeluo_migrator`/`booeluo_app` on the new
`postgres` volume, `make booru-provision` creates the Moebooru owner and
runtime roles and the `moebooru` database) from the restored secret files,
and `pg_restore` then restores object ownership, every `GRANT` and the
`ALTER DEFAULT PRIVILEGES` of the dump. The manifest records the object
owners and extensions of every database; `make processing-db-check` and
`make booru-check` verify the result (`restore-verify` runs both).

### JetStream is reconstructed, not restored

Decided with evidence (docs/architecture.md, *Delivery and recovery*) and
exercised in the drill:

- PostgreSQL is the source of truth. The broker holds only dispatch
  messages (identities, no data) and notifications; SSE replay reads
  PostgreSQL.
- Streams and consumers are created by `migrate -provision-nats`, which the
  restored stack's `migrate` runs on its new, empty broker volume.
- Outbox rows still `pending` at the backup point are published to the new
  broker by the outbox role.
- A step that was `queued` with its dispatch already `published` to the old
  broker is recovered by the coordinator's lost-dispatch rule: it is
  redispatched after `coordinator.stale_dispatch_after` (default **15m**,
  doubled per earlier redispatch) as a new dispatch generation. This uses
  one of `coordinator.max_redispatches` (default 3); a step whose budget is
  exhausted ends `redispatch_exhausted` and can be retried with
  `POST /v1/jobs/<id>/retry`. Set `BOOELUO_COORDINATOR_STALE_DISPATCH_AFTER`
  (minimum 30s) on the restored stack to recover sooner.
- A step still `running` (only when the drain timed out) has a lease in the
  dump; after the restore the lease is expired and the coordinator reclaims
  and retries it (one attempt is counted).
- Restoring an old broker volume would instead bring back stale messages
  next to a new consumer state; they would be fenced, but nothing would be
  gained. Copying it is therefore deliberately not done.

## Consistency boundary (quiesce)

`make backup` establishes one backup point for all parts:

1. **Stop `api`.** No new upload is accepted and nothing writes the staging
   volume (the api is its only writer and owns the cleanup loop). Clients
   get connection errors meanwhile; accepted uploads (202) are durable.
2. **Drain** (`BACKUP_DRAIN_TIMEOUT`, default 120s): the coordinator,
   outbox and workers keep running until no step is `running` and no outbox
   row is `pending` (two consecutive polls). Queued steps whose worker is
   not running stay queued (and are recovered as above). A timeout is
   recorded in the manifest (`quiesce.drained: false`) and the backup
   continues; `BACKUP_REQUIRE_DRAINED=1` aborts instead (and restarts
   everything).
3. **Stop every other long-running booeluo role** (coordinator, outbox,
   worker-embedding, worker-ingestion, and any role added later such as
   worker-metadata: every service that is not infrastructure, Moebooru or a
   one-shot). A worker stops fetching and finishes or hands back its attempt
   within `drain_deadline`. An upload whose outcome is unknown stays
   `uncertain` in the database and is reconciled by md5 later: Moebooru is
   stopped only **after** the worker, so the Moebooru database and the
   Processing database describe the same set of sends.
4. **Stop `moebooru`.** Its database and image directory no longer change.
5. Dump the databases (PostgreSQL keeps running) and copy the volumes.
6. **Start exactly the containers that were stopped** (Moebooru, roles,
   api last; `docker/podman start`, no recreation or build;
   `BACKUP_RESTART=0` leaves them stopped). The restart also runs when the
   backup fails; a failed backup directory is renamed `<id>.incomplete`.

Unresolved ingestion evidence (`booru_upload_operations`, `asset_storage`
with its reason) and pending accepted images (staged file + job) are part of
the Processing dump and the staging volume of the same point.

The downtime is the drain plus the copy time; uploads are refused for the
whole window. A live, non-quiesced backup is not supported in P1.

## Commands

```bash
export BACKUP_DIR=/srv/backup/booeluo           # private, outside the repository
export BACKUP_SECRETS_OUT=/srv/backup-secrets/booeluo   # private, NOT inside BACKUP_DIR (other media)
M='make -f Makefile -f deploy/backup/backup.mk'

$M backup-plan                                  # what would be stopped and copied (read-only)
$M backup                                       # prints the backup directory …/bk-<UTC time>-<random>
$M backup-secrets BACKUP_ID=bk-…                # separate secrets/config bundle, paired by id
$M backup-verify BACKUP_PATH=$BACKUP_DIR/bk-…   # SHA256SUMS + manifest
```

`BACKUP_PROJECT` defaults to `COMPOSE_PROJECT_NAME`, else `booeluo`. Both
output directories are created with mode 0700, every file with 0600; the
tools refuse directories inside the repository (so dumps and secrets can
never become committable files) and a secrets directory inside the data
directory. Secret values are never printed (only file names). The secrets
bundle is **not encrypted** by these tools: move it to separate, encrypted
storage (e.g. `gpg --encrypt`) yourself.

The data backup is sensitive too, and is protected the same way: it holds
the private images, and the Moebooru database contains the Moebooru users'
password hashes and the service account's API key (Moebooru stores it in
its `users` table). Neither tool decrypts, prints or extracts these values.

The backup directory:

```text
bk-<id>/
  manifest.json            identity, versions, images, migrations, counts, summaries, files
  SHA256SUMS               every file of the directory
  db/<server>/<database>.pgdump      pg_dump custom format
  volumes/<volume>.tar               file copy of the volume
  volumes/<volume>.sha256            sorted "sha256  ./path" of every regular file
  volumes/<volume>.other             non-regular entries (symlinks, …), normally empty
```

### Manifest (`manifest_version: 1`)

| Key | Content |
|---|---|
| `backup_id`, `project`, `complete` | identity; `complete` is written last |
| `timestamps` | `started`, `quiesced` (the backup point), `copied`, `finished` (UTC) |
| `source` | `git_sha` and `git_dirty` of the checkout running the tool, engine, kernel |
| `topology` | PostgreSQL servers present; Processing database and schema |
| `quiesce` | `drained`, the services stopped per group |
| `images[]` | per container: service, state at backup, image reference, image id, repo digests |
| `moebooru.pins` | from the image: Moebooru commit, Debian snapshot, base images |
| `databases[]` | server, database, owner, administrator, server and pg_dump versions, dump file, **row count of every table**, `schema_migrations` rows (Processing: version, name, checksum; Moebooru: versions), **state summaries** (group counts of every `state`/`status` column: jobs, job_steps, outbox, asset_storage, booru_upload_operations, …), extensions, object owners |
| `volumes[]` | volume key, archive, file list and its sha256, regular file count, other entries, total bytes |
| `not_backed_up` | the skipped volumes with the reason; secrets/config pointer |
| `files[]` | path, sha256 and size of every dump and archive |

## Restore (into a new project only)

```bash
export COMPOSE_PROJECT_NAME=booeluo-restore1    # NEW project
export BOOELUO_SECRETS_DIR=/srv/restore1/secrets BOOELUO_BOOTSTRAP_STATE=/srv/restore1/bootstrap-state
export BOOELUO_API_HOST_PORT=18080 BOOELUO_POSTGRES_HOST_PORT=15432 BOOELUO_NATS_HOST_PORT=14222 \
       BOOELUO_BOORU_POSTGRES_HOST_PORT=15433   # two-server backups
$M restore-plan   BACKUP_PATH=$BACKUP_DIR/bk-…
$M restore        BACKUP_PATH=$BACKUP_DIR/bk-… RESTORE_SECRETS=$BACKUP_SECRETS_OUT/bk-…-secrets.tar
$M restore-verify BACKUP_PATH=$BACKUP_DIR/bk-…
```

Choose the target ports outside the defaults; on hosts with many outgoing
connections a port inside the kernel's ephemeral range
(`/proc/sys/net/ipv4/ip_local_port_range`, often 32768-60999) can be taken
by a connection between the check and the start (seen in the drill as
`rootlessport ... address already in use`); remove the half-created project
with `compose -p <project> down -v` and retry with other ports.

Refused (exit 3, nothing changed): the default project `booeluo`, the
backup's source project, a project with any container, volume or network
(also volumes/networks named `<project>_*`), an existing or non-empty
secrets directory or an existing state file (and the repository's
`deploy/secrets`), a missing or default host port (8080, 5432, 5433, 4222,
3000) or one already listening, a backup that fails its checksums, a backup
of an external broker, and a backup whose `localhost/` images are not
present locally (the restore never builds or pulls; build the recorded git
SHA first; a different image id is only warned about). Restoring over a
running collection is not possible with these tools; replacing a
production installation is a manual decision after a verified restore.

`restore` then:

1. verifies the secrets bundle and copies its secret files into the new
   secrets directory (0700; values never printed);
2. `make bootstrap` with the backup's topology (`POSTGRES_INSTANCES` 1 or 2,
   one local NATS) on new volumes: provisions the Processing roles;
3. `make booru-provision`: Moebooru roles and the empty `moebooru` database;
4. `pg_restore --single-transaction --exit-on-error` of every dumped
   database as the server administrator (a database that does not exist
   yet is created with its recorded owner);
5. creates every backed-up volume as `<project>_<volume>` (with the Compose
   project labels) and extracts the archive;
6. **data verification before anything writes:** the row count of every
   table of every database, all `schema_migrations` rows and the sha256 list
   of every volume must equal the manifest, otherwise it stops;
7. starts the services that were running at the backup point (with their
   Compose profiles, `--no-build --wait`): `migrate` (migrations verified,
   JetStream provisioned fresh), Moebooru setup (migrations, accounts
   checked against the restored secrets), the roles and Moebooru.

`restore-verify` (read-only, re-runnable) checks on the running project:
migrations of every database; for every `stored` asset revision its bound
post exists in Moebooru with the recorded md5 and its original file in
`moebooru-data` has the recorded `stored_sha256` and md5; every
`booru_posts` row has its post; every unreleased staged input (pending,
uncertain, unresolved, failed, transformed) is present with its revision
sha256; backup-point vs current state summaries and every non-stored storage
record (pending/unresolved, with reason); metadata tables (B4) when present;
`make processing-db-check` and `make booru-check` (roles, grants, logins);
JetStream streams and consumers; every long-running service healthy.

After a restore, services that were stopped at the backup point (e.g. a
worker an operator had stopped) are not started; start them explicitly.
Old instances appear as stale in `GET /v1/system/health` until the
heartbeat retention removes them.

## Drill

`tests/backup/drill.sh` runs the whole procedure against two disposable
projects (`<prefix>` and `<prefix>r`) on loopback ports it is given, with
secrets, state and backups in a scratch directory outside the repository:

```bash
make booru-image BOOELUO_MOEBOORU_IMAGE_TAG=<tag>
export DRILL_PREFIX=booeluo-b5bk DRILL_DIR=/tmp/claude/booeluo-b5bk/drill DRILL_PORT_BASE=59000 DRILL_IMAGE_TAG=<tag>
tests/backup/drill.sh all     # up, content, backup, restore, verify, post
# DRILL_POSTGRES_INSTANCES=1: Moebooru on the shared postgres server (default 2: postgres-booru)
tests/backup/drill.sh down    # remove both projects with their volumes, and the scratch files
```

Content: two PNGs (stored, staging released by a 1-minute retention), a
JPEG with a comment segment (stored **transformed**, staging retained), an
unresolved upload (the post of a stored PNG is marked deleted in the source
Moebooru, then the same bytes are uploaded again: `booru_post_deleted`), and
a pending accepted image (worker-ingestion stopped, so its dispatch exists
only in the source broker). After the restore the drill checks the guards
(source/default project, busy/default port, existing secrets directory,
tampered backup are all refused), runs `restore-verify`, compares every
job's storage facts with the source, starts worker-ingestion on the
restored stack (the pending image is redispatched on the new broker and
stored), uploads a new image and a duplicate of a restored post, and finally
shows the source stack still storing images.

## Limitations

- No point-in-time recovery, no WAL archiving, no incremental backups; data
  accepted after the backup point is lost on restore. No zero-loss claim.
- Requires downtime for uploads (and processing) during the drain and copy.
- Bundled servers only: an external PostgreSQL server, an external broker
  or an external Moebooru are not handled (use the provider's own backup
  for those, with the same quiesce order).
- Restore needs the original secrets bundle: Moebooru's password salt and
  the service account's API key are checked against the restored database.
- A non-`public` Processing schema (`BOOELUO_POSTGRES_SCHEMA`) is not
  exercised: provisioning creates that schema before `pg_restore`, which
  then fails on `CREATE SCHEMA`; restore such a database manually.
- Verified topologies: `POSTGRES_INSTANCES=2` and `=1` with one bundled
  NATS, public Processing schema, committed configuration files.
- The restore is verified into a new project on the same host and engine
  (rootless Podman); a different host, engine or PostgreSQL major version is
  not verified.
- The secrets bundle is not encrypted by the tools.
- Backups are full copies; their size grows with the image collection;
  there is no retention or rotation of backups.
- Volumes are copied with a helper container from the local PostgreSQL
  image (`--network none`); files are read as container root, so the copy
  includes files of every owner in those volumes.
