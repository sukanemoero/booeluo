# Booru (Moebooru) deployment

booeluo stores images permanently in a self-hosted
[Moebooru](https://github.com/moebooru/moebooru) instance. This document is
the reference for that Booru: how its image is built and pinned, how it is
configured, provisioned, secured and backed up, how the storage ingestion
worker (`worker-ingestion`) uploads to it, and how the metadata worker
(`worker-metadata`) reads source metadata from it. It is written for
operators who run the Booru next to the booeluo processing stack
("Processing" below). To install booeluo itself, start with
[installation.md](installation.md); the job-level design of storage and
metadata is in [architecture.md](architecture.md#storage-flow).

Contents:

- [Quick start (local)](#quick-start-local)
- [Image and pins](#image-and-pins)
- [Configuration](#configuration)
- [Secrets](#secrets)
- [Database provisioning and privileges](#database-provisioning-and-privileges)
- [Storage ingestion](#storage-ingestion)
- [Source metadata](#source-metadata)
- [Accounts](#accounts)
- [Registration disabled](#registration-disabled)
- [Exposure](#exposure)
- [Operational notes and limits](#operational-notes-and-limits)
- [Persistence and backup](#persistence-and-backup)
- [Tests](#tests)
- [Not verified](#not-verified)

Files:

| Path | Purpose |
|---|---|
| `deploy/moebooru/Containerfile` | Moebooru image (pinned source, base, APT snapshot; `booru-config` built in a Go stage) |
| `deploy/moebooru/entrypoint.sh` | `server`, `setup`, `migrate`, `accounts`, `provision`, `check` |
| `deploy/moebooru/local_config.rb` | native Moebooru settings (no secrets; secrets are read from files) |
| `deploy/moebooru/booeluo_signup_guard.rb` | Rails initializer: registration refused in the application |
| `deploy/moebooru/setup_accounts.rb` | one-shot account task (administrator + service account) |
| `deploy/moebooru/provision.sh`, `provision.sql` | one-shot database/role provisioning (server admin credential) |
| `deploy/moebooru/booeluo.booru.compose.yaml` | booeluo configuration mounted into the Moebooru containers (example `booru:` block) |
| `deploy/moebooru/booru.mk` | make targets (`booru-*`) |
| `deploy/moebooru/compose.publish.yaml` | optional loopback-only publish overlay |
| `deploy/compose.booru.yaml` | Compose overlay with the Moebooru services (opt-in profiles) |
| `tests/booru/` | render/plan tests and env-gated live tests |

## Quick start (local)

For a first installation, follow [Installation](installation.md), which configures and starts the API and storage services without requiring a browser build. For upload and processing examples, see [Getting Started](started.md). This page describes Moebooru-specific settings and advanced deployments. A custom native database configuration can be copied to `deploy/config/moebooru.local.yaml` (Git-ignored) and selected with `BOOELUO_BOORU_CONFIG_FILE=./config/moebooru.local.yaml`. Use the explicit external-server provisioning variables below when the database is external.

This assumes the processing stack is already installed and running
([installation.md](installation.md)); the initial secrets and Processing commands are only
repeated here for completeness.

```bash
make booru-secrets-init                 # add-only Moebooru secrets
make bootstrap                          # or POSTGRES_INSTANCES=2 for a separate Booru server
make compose-up                         # Processing stack (unchanged)
make booru-plan                         # redacted plan: server, admin role, secrets (names only)
make booru-image                        # builds localhost/booeluo/moebooru:fc5b4e28-b2-wb2
make booru-provision                    # explicit, one-shot: database + roles (server admin credential)
make booru-up                           # moebooru-setup (migrations + accounts), then moebooru
make ingestion-up                       # optional: worker-ingestion (profile ingestion), see below
```

`booru.mk` is a fragment included by the top-level Makefile (standalone:
`make -f Makefile -f deploy/moebooru/booru.mk <target>`). The Compose
commands are those of `make compose-*` plus `-f deploy/compose.booru.yaml`.
The local override is applied after the Booru overlays. Make uses the same
`BOOELUO_MOEBOORU_IMAGE_TAG` and optional `BOOELUO_MOEBOORU_HOST_PORT`
from the invoking environment or `deploy/.env` for the plan and service
commands. With `CONTAINER_ENGINE=docker`, `make booru-image` runs
`docker buildx build --load` for the pinned linux/amd64 image; this works
with builders that do not automatically load their output into the engine.
`booru-provision` and `booru-up` check that the selected image exists locally.

Topology selection (`BOORU_DB_SERVER`, default from the recorded bootstrap
state):

| Bootstrap | Moebooru database on | Provisioning credential | Moebooru containers |
|---|---|---|---|
| `POSTGRES_INSTANCES=1` | shared `postgres` server, database `moebooru` | `booeluo_processing` (bundled administrator, secret `postgres_password`) | `booru.postgres.host: postgres` |
| `POSTGRES_INSTANCES=2` | `postgres-booru`, database `moebooru` | `booru_admin` (secret `booru_postgres_password`) | `BOOELUO_BOORU_POSTGRES_HOST=postgres-booru` (set by `booru.mk` unless already set) |
| external | external server | `BOORU_DB_SERVER=external BOORU_DB_ADMIN_USER=… BOORU_DB_ADMIN_SECRET=<file in secrets dir>` | `booru.postgres.host` in `BOOELUO_BOORU_CONFIG_FILE` |

In every topology Moebooru uses its **own database** `moebooru`, schema
`public` only, never the Processing database. Sharing one physical database
or schema with Processing is not supported (Moebooru uses generic table
names in `public`).

## Image and pins

| Pin | Value |
|---|---|
| Upstream source | `moebooru/moebooru` commit `fc5b4e2810d799075cfc28b350d6a819ea8f3100` (fetched by full commit id in the build; `git rev-parse HEAD` must equal the pin, else the build fails) |
| Ruby base | `docker.io/library/ruby:3.4.13-trixie@sha256:67082bbcc8e239ef10a7c91bce965201dd0926c4bda9875ad1fffe22f62e98b6` — the linux/amd64 manifest of the multi-arch index `sha256:f27392919e908fcde59839b4d2f126e520a27a27318266d58c332d4e6c59bdef` (Debian 13 trixie) |
| Go build stage | the repository `Dockerfile`'s `GO_IMAGE` (`golang:1.27.4-trixie@sha256:0265811751813d84b20ece57dc7af6c2f9832595c5e8dc3d138f05aca9f9bf28`), same flags (`CGO_ENABLED=0 -trimpath -buildvcs=false -ldflags="-s -w"`); a test keeps both in sync |
| Platform | every stage `FROM --platform=linux/amd64`; build with `--platform linux/amd64` |
| APT | `snapshot.debian.org` timestamp `20261205T000000Z` for `debian` (trixie, trixie-updates) and `debian-security` (trixie-security); `apt-get upgrade` + install from that snapshot only |
| Gems | upstream `Gemfile.lock`, `BUNDLE_DEPLOYMENT=1 BUNDLE_FROZEN=1` (Bundler 2.6.9 as locked) |
| npm | upstream `package-lock.json`, `npm ci` (integrity-checked); `node_modules` removed after the asset build |

Installed Debian packages (name, version, architecture) are recorded in the
image at `/usr/share/doc/booeluo-moebooru/dpkg-packages.txt`; the pins at
`/usr/share/doc/booeluo-moebooru/pins.txt` and `.../moebooru-commit`:

```bash
podman run --rm --entrypoint cat localhost/booeluo/moebooru:<tag> /usr/share/doc/booeluo-moebooru/dpkg-packages.txt
```

### APT signature verification and `Check-Valid-Until: no`

The sources keep `Signed-By: /usr/share/keyrings/debian-archive-keyring.pgp`
(the keyring shipped in the pinned base image); there is no `trusted=yes`,
`--allow-unauthenticated` or insecure-repository option. `InRelease`
signatures and every `Packages`/`.deb` hash are verified as usual.

`Check-Valid-Until: no` is needed because a snapshot's `trixie-updates` and
`trixie-security` `Release` files carry `Valid-Until` about one week after
the snapshot (e.g. 2026-12-11 for `20261205T000000Z`); afterwards a frozen
snapshot can never pass the freshness check. That check protects a *live*
mirror against freeze/replay attacks (being served an old, validly signed
state). Here the old state is chosen deliberately by the pinned timestamp,
so disabling only the expiry check does not weaken signature or hash
verification. The consequence is that security updates arrive only by
moving the timestamp (below).

### Reproducibility

Two consecutive `--no-cache --pull=always` builds were compared when the
image was introduced (installed packages, gems, application files). Image ids differ
(build timestamps); bit-for-bit reproducibility is not claimed.

### Refreshing pins (security updates)

1. Pick a new snapshot timestamp `YYYYMMDDTHHMMSSZ` (e.g. today 00:00 UTC);
   check it resolves:
   `curl -fsSIL https://snapshot.debian.org/archive/debian-security/<ts>/dists/trixie-security/InRelease`.
2. Resolve the current base: `podman manifest inspect docker.io/library/ruby:3.4-trixie`
   and take the `linux/amd64` manifest digest (record the index digest in
   the comment). Keep Debian trixie; a Ruby minor change needs a Moebooru
   check (`.ruby-version`/Gemfile).
3. Update `RUBY_IMAGE` and `DEBIAN_SNAPSHOT` in `deploy/moebooru/Containerfile`
   (the snapshot should not be older than the base image's own snapshot,
   see its `/etc/apt/sources.list.d/debian.sources` comment, or `upgrade`
   could fail on downgrades). Go: follow the repository `Dockerfile`.
4. Build with a new tag: `make booru-image BOOELUO_MOEBOORU_IMAGE_TAG=<new> BOORU_BUILD_FLAGS='--no-cache --pull=always'`.
5. Diff `dpkg-packages.txt` of the old and new image, run `go test ./tests/booru/`
   and the live tests against a disposable project, then switch
   `BOOELUO_MOEBOORU_IMAGE_TAG` and `make booru-up` (setup reruns
   migrations; a new upstream commit needs its own review of migrations,
   routes touched by the signup guard and `local_config.rb` keys).

## Configuration

The Moebooru containers mount a booeluo configuration read-only at
`/etc/booeluo/config.yaml` (default `deploy/moebooru/booeluo.booru.compose.yaml`,
override `BOOELUO_BOORU_CONFIG_FILE`):

```yaml
booru:
  enabled: true
  adapter: moebooru
  instance_id: local-moebooru            # stable collection identity
  endpoint: http://moebooru:3000         # internal, backend network
  auth:
    username: booeluo_service            # created by the setup task
    api_key_file: /run/secrets/moebooru_service_api_key
  postgres:                              # runtime role (DML only)
    host: postgres                       # postgres-booru with POSTGRES_INSTANCES=2
    port: 5432
    database: moebooru
    user: moebooru_app
    sslmode: disable
    password_file: /run/secrets/moebooru_app_password
  migration:
    postgres:                            # owner role (native migrations)
      user: moebooru_owner
      password_file: /run/secrets/moebooru_owner_password
```

* `booru-config` (`cmd/booru-config`, built into the image) resolves
  `booru.postgres` (or `booru.migration.postgres` with `-migration`) and
  execs Rails with `MB_DATABASE_URL` in the process environment only; it is
  never written to a file and there is no `config/database.yml`. `BOOELUO_*`
  variables are removed from the Rails environment.
  `booru.migration.postgres` inherits endpoint, database, schema and TLS,
  never credentials, and its user must differ from the runtime user.
* Environment overrides passed through to the Moebooru containers only:
  `BOOELUO_BOORU_POSTGRES_{HOST,PORT,DATABASE,USER,SSLMODE,SSLROOTCERT,PASSWORD_FILE}`,
  `BOOELUO_BOORU_MIGRATION_POSTGRES_{USER,PASSWORD_FILE}`. TLS material
  must be files (mount them with a local override).
* A Processing role that talks to Moebooru (adapter: `worker-ingestion`
  and `worker-metadata`) needs only
  `booru.{enabled,adapter,instance_id,endpoint,auth,http,tls}` and the
  `moebooru_service_api_key` secret; it never resolves `booru.postgres`.
  The Processing Compose configuration (`deploy/config/booeluo.compose.yaml`)
  carries exactly that client block (no `postgres`/`migration`); every other
  role ignores it and never reads the key. One file may hold both the
  Processing settings and the full `booru:` block (then set
  `BOOELUO_BOORU_CONFIG_FILE` to the same file).
* **Keep the service account name and instance identity in step:** the
  setup task creates the account from `booru.auth.username` of the
  *Moebooru* configuration, the worker authenticates with
  `booru.auth.username` of the *Processing* configuration (both default
  `booeluo_service`; `BOOELUO_BOORU_AUTH_USERNAME` overrides the worker's).
  `booru.instance_id` (default `local-moebooru`) is recorded with every
  post binding; never change it for an existing collection.
* Native settings (`local_config.rb`, environment of the Moebooru
  containers): `MB_APP_NAME` (`BOOELUO_MOEBOORU_APP_NAME`, default
  `booeluo`), `MB_SERVER_HOST`/`MB_URL_BASE` (`BOOELUO_MOEBOORU_SERVER_HOST`,
  `BOOELUO_MOEBOORU_URL_BASE`, default `moebooru:3000` /
  `http://moebooru:3000`; used for absolute URLs such as the `location` of
  an upload response), `RAILS_LOG_LEVEL`, `RAILS_MAX_THREADS`
  (`BOOELUO_MOEBOORU_THREADS`, default 3). `password_salt` and
  `secret_key_base` are read from secret files. Mail delivery, memcached,
  New Relic and email activation are off.

## Secrets

Created add-only by `make booru-secrets-init` in `BOOELUO_SECRETS_DIR`
(default `deploy/secrets/`, git-ignored); an existing file is never
overwritten. None of them is mounted into a Processing role except
`moebooru_service_api_key`, which only `worker-ingestion` and
`worker-metadata` (read use) receive.

| Secret | Mounted into | Notes |
|---|---|---|
| `moebooru_secret_key_base` | moebooru, moebooru-setup | Rails sessions/cookies |
| `moebooru_password_salt` | moebooru, moebooru-setup | **never rotate**: it invalidates every Moebooru password |
| `moebooru_app_password` | moebooru, moebooru-setup, moebooru-provision | runtime role |
| `moebooru_owner_password` | moebooru-setup, moebooru-provision | owner role (migrations) |
| `moebooru_admin_password` | moebooru-setup | initial administrator (creation only) |
| `moebooru_service_api_key` | moebooru-setup, worker-ingestion, worker-metadata | service account API key (creation only in setup; authentication of the ingestion worker and of the metadata worker's reads) |
| `booru_db_admin_password` | moebooru-provision | file `${BOOELUO_BOORU_DB_ADMIN_SECRET}`: `booru_postgres_password` or `postgres_password` |

## Database provisioning and privileges

`make booru-provision` runs `moebooru-provision` once (profile
`booru-provision`, never started by `up`), connected with the server's
administrative credential to the maintenance database. It is idempotent
and never drops anything, never resets a password, never changes an
existing role or database owner — differences fail the step with a
message instead:

* roles `moebooru_owner` and `moebooru_app`: `LOGIN NOSUPERUSER NOCREATEDB
  NOCREATEROLE NOREPLICATION NOBYPASSRLS NOINHERIT`; neither is a member of
  the other. Passwords are sent as SCRAM-SHA-256 verifiers computed in the
  container (no plaintext in server logs or `pg_stat_activity`).
* database `moebooru` owned by `moebooru_owner` (UTF8, template0);
  `REVOKE ALL ON DATABASE … FROM PUBLIC`; `moebooru_app` gets `CONNECT,
  TEMPORARY`. TEMPORARY is required: Moebooru's post activation
  (`app/models/post/status_methods.rb`) uses a temporary sequence.
* schema `public` (owned by `pg_database_owner` on PostgreSQL 15+, i.e. the
  owner role); `REVOKE CREATE … FROM PUBLIC`; `moebooru_app` gets `USAGE`.
  No other schema may exist in the database.
* `ALTER DEFAULT PRIVILEGES FOR ROLE moebooru_owner IN SCHEMA public`:
  tables `SELECT, INSERT, UPDATE, DELETE`; sequences `USAGE, SELECT,
  UPDATE`; functions `EXECUTE` — plus the same grants on existing objects.
  No `TRUNCATE`, `REFERENCES`, `TRIGGER` or DDL.
* afterwards both roles must log in with their configured secrets
  (`booru-config`), and the runtime role must have no `CREATE` on the
  database or schema.

`moebooru-setup` runs on every `booru-up`: `rails db:prepare` as
`moebooru_owner` (`booru-config exec -migration`; an empty database is
loaded from `db/structure.sql` with `psql`, otherwise pending migrations
run), then the account task as `moebooru_app`. The server runs as
`moebooru_app`; it never holds the owner or administrator secrets.
Verified live: uploads, reads, tag edits (triggers), the temporary
sequence and reading `schema_migrations` (185 rows at the pinned revision)
work as `moebooru_app` (Rails does not check for pending migrations when the
production server boots; `db:prepare` in `moebooru-setup` does, as the
owner), and
`CREATE`/`ALTER`/`DROP`/`TRUNCATE`/`CREATE FUNCTION`/`CREATE SCHEMA`/
`CREATE INDEX`/`DISABLE TRIGGER` fail with SQLSTATE 42501.

On the shared server (`POSTGRES_INSTANCES=1`) the Processing containers log
in with least-privilege roles ([operations.md](operations.md#processing-database-roles)):
`migrate` as `booeluo_migrator`, the long-running roles (`worker-ingestion`
included) as `booeluo_app`. Neither is a superuser, and both provisioning
steps revoke `PUBLIC`'s `CONNECT`: the Processing logins cannot connect to
`moebooru`, and `moebooru_owner`/`moebooru_app` cannot connect to the
Processing database. The remaining exceptions, both explicit:

* the server's administrator `booeluo_processing` (secret
  `postgres_password`) is a superuser and can read every database. Only
  `postgres`, `db-provision` and, on the shared server, `moebooru-provision`
  use it;
* the **legacy superuser mode** (`BOOELUO_LEGACY_SUPERUSER=1`, for an
  installation that is not adopted yet; [security.md](security.md#accepted-risks-and-known-gaps))
  makes `migrate` and the P0 roles (`api`, `coordinator`, `outbox`,
  `worker-embedding`) log in as that superuser, which can then technically
  read the Moebooru database. (`worker-ingestion` and `worker-metadata`
  keep `booeluo_app` even then.)

Use `POSTGRES_INSTANCES=2` or an external server where separation from the
Processing administrator matters. Processing containers never get Moebooru
database or administrator credentials; `worker-ingestion` and
`worker-metadata` get only the service account's API key.

## Storage ingestion

Storing an image permanently is a job of the storage plan
`p1-storage-v1` (one step, `ingestion`), executed by the opt-in role
`worker-ingestion` (Compose profile `ingestion`, `make ingestion-up`;
running it: [operations.md](operations.md#storage-ingestion)). Uploads
without `?plan=` keep the P0 plan (`api.uploads.default_plan`, default
`p0-embedding-v1`); old jobs are never reinterpreted.

```text
POST /v1/uploads?plan=p1-storage-v1  ->  staged original (staged_upload) + job
  coordinator -> outbox -> JetStream (IMAGEGRAPH_JOBS, consumer worker-ingestion) -> worker-ingestion
    -> Moebooru HTTP API (upload, post lookup, original readback)
    -> post binding + verified stored content in the Processing database
```

The worker talks to Moebooru only through its HTTP API with the service
account (`username` + `api_key`); it never touches Moebooru's database or
image directory. The storage plan accepts PNG and JPEG (PPM is refused).
**No tags, rating or source are sent** (verified live at the pinned
revision: a post created this way has no tags at all); booeluo never
writes metadata to Moebooru. The metadata worker only *reads* the metadata that exists in
Moebooru ([Source metadata](#source-metadata)). The worker never sends a URL for Moebooru to download.

### One attempt

```mermaid
flowchart TD
  A[verify staged bytes] -->|mismatch| F1[step failed, file kept]
  A --> B[load or create upload operation]
  B -->|already stored| R[commit recorded result again]
  B --> C{earlier send may have reached Moebooru?}
  C -->|yes| L[md5 lookup]
  L -->|post found| V
  L -->|not found| W{upload_timeout + visibility_window passed?}
  W -->|no| T1[transient retry: booru_reconcile_wait]
  W -->|yes| S
  C -->|no| S{send budget max_sends left?}
  S -->|no| U[unresolved: admin reconcile needed]
  S -->|yes| K[committed, fenced 'sending' checkpoint]
  K --> H[HTTP upload, no tags]
  H -->|200 new post / 423 duplicate| V[verify: read post + original back]
  H -->|invalid input / unauthorized| F2[failed, permanent]
  H -->|unavailable before body sent| T2[transient retry]
  H -->|timeout, connection loss or any other status after body sent| UC[uncertain: transient retry]
  V -->|content matches| OK[one fenced commit: binding, storage stored, events]
  V -->|contradicts or deleted post| U
```

1. Verify the staged input (size and SHA-256 of the asset revision) before
   anything else; a mismatch fails the step and keeps the file.
2. Load or create the durable **upload operation** (one per asset revision
   and Booru instance; it survives attempts, retries and restarts). Already
   stored: commit the recorded result again (replay).
3. If an earlier send may have reached Moebooru (storage `uploading` or `uncertain`),
   **reconcile first** (below) instead of sending.
4. Record the send (`sending`, send count, fencing token) in a committed,
   lease-fenced write **before** the HTTP request, then upload. The
   operation row (`booru_upload_operations`) keeps `send_count`,
   `last_send_at` and `last_fencing_token` of the **last** send only:
   earlier sends' tokens and times are overwritten, so the token identifies
   the latest sending attempt, not every one. The per-send history is the
   job's `storage.uploading` events (step, attempt, send number), not the
   operation row:

   | Moebooru answer | Result |
   |---|---|
   | 200 with a post id | new post (`created`) |
   | 423 duplicate with the existing post id | existing post (`duplicate_existing`); with no tags sent, the existing post is not changed |
   | invalid input / unauthorized | `failed` (nothing was created; permanent step failure) |
   | unavailable / throttled before the body was sent | transient retry with backoff (`ingestion.worker.retry_backoff_*`) |
   | timeout or connection loss after the body was sent | `uncertain`: transient retry; reconciled (lookup) first, re-sent only after `booru.http.upload_timeout` + `ingestion.visibility_window` |
   | any other status, including every 5xx (500, 502, 503, ...) after the body was sent | `uncertain`, like a timeout: a 5xx does not prove that Moebooru created nothing (a proxy or the application may fail after the post was committed) |

   Treating a 5xx answer to an upload as possibly sent is deliberate: it
   is never retried as "nothing happened". If the post never becomes
   visible and the send budget runs out, the storage ends `unresolved` and
   needs the administrator reconcile (below); that is the intended,
   conservative outcome, not a bug. (A 5xx on a read — lookup, post or
   original — is plain `unavailable`: reads create nothing.)

5. **Verify:** read the post (md5, size, status, width, height), read the
   stored original back through the internal endpoint, compute its SHA-256
   and md5, and require the md5 to equal the one Moebooru reports. The post
   must also hold the submitted image, not merely some image (otherwise
   `unresolved`, code `booru_content_mismatch`): a PNG must read back
   byte-identical (`stored_sha256` = `upload_sha256`; Moebooru stores PNG
   unchanged), and the post's width and height must equal those parsed from
   the staged bytes — for a JPEG they may also be swapped (Moebooru reports
   swapped dimensions for EXIF orientations 5-8). A post found by md5
   lookup must have exactly the submitted md5.
6. Commit in one fenced transaction: post binding, storage `stored`,
   operation verified, job events (`storage.stored`, plus
   `storage.transformed` when applicable). The job then completes.

### Retries and reconciliation

There is no idempotency key in the Moebooru API and **no exactly-once
claim**. Instead an uncertain send is never repeated blindly:

* the next attempt looks the post up by the md5 of the submitted bytes; a
  hit is verified and bound (`reconciled`);
* until `booru.http.upload_timeout` (default 5m) **plus**
  `ingestion.visibility_window` (default 30s) have passed since the last
  send, the attempt only looks up and retries later (transient
  `booru_reconcile_wait`): the earlier send may still be in flight for up
  to the upload timeout, and Moebooru commits an in-flight upload about a
  second after it completes. The waiting attempt hands the remaining wait
  (plus 1s of slack) to the worker runtime as a minimum retry delay
  (`worker.TransientAfter`, `Failure.RetryAfter`): the step's `retry_wait`
  due time is max(backoff, remaining wait), so the next attempt starts
  only once a re-send is allowed. The waiting attempt still counts as an
  attempt (the attempt counter and `max_attempts` are unchanged), but
  each send now costs at most three attempts — the send, one wait, the
  re-send's lookup — so the default `max_sends` 3 fits the step's 8
  attempts: a send whose post never appears ends `unresolved` on the send
  limit, not with `attempts_exhausted`. Before this, the wait used only the
  full-jitter backoff, and the attempts could run out after two sends.
  `ingestion.worker.retry_backoff_base` (default 30s, max 5m) still spaces
  out the other transient failures;
* after that, the worker re-sends the **identical bytes without
  tags**. Moebooru's unique index on the stored md5 and its deterministic
  transformation make this safe: it either creates the post once or answers
  423 with the existing post id. Without tags it leaves an existing post's
  tags unchanged, with one upstream exception verified live: when the
  existing post has **no tags at all** (for example a post an earlier
  tagless upload created), Moebooru's duplicate handling assigns its default
  `tagme` to it (recorded in its tag history under the service account). A stale attempt that was fenced out but still completed
  its HTTP upload is attached the same way;
* sends are bounded by `ingestion.max_sends` (default 3) across all
  attempts of one operation. When they are exhausted, or the evidence
  contradicts itself (reported md5 differs from the readback, the post is
  deleted, verification is refused), storage becomes **`unresolved`**: the
  step fails permanently with `upload_unresolved`, the evidence (bounded,
  no secrets) is kept and the staged original is retained.

`POST /v1/jobs/<id>/retry` is refused while the storage is `uncertain` or
`unresolved`; an administrator resolves it with
`POST /v1/jobs/<id>/storage/reconcile` and `acknowledge_duplicate_risk`
([operations.md](operations.md#storage-ingestion), `api/openapi.yaml`). The
reconcile applies only when a send may have created a post (storage
`uncertain`/`unresolved`, or not `stored`/`failed` after a recorded send);
a `failed` or `pending` storage without any send answers `409
reconcile_not_applicable` and is retried with the plain retry. An upload
whose post is already known (`verification_pending`) keeps that post: the
reconciled attempt only verifies and binds it. The reconcile is audited as
a job event.

**Deleted post (dead end).** Moebooru keeps the md5 of a deleted post in its
unique index. If a post with the same stored content was deleted in
Moebooru, a new upload of that image is answered with the deleted post, so
verification ends `unresolved` (`booru_post_deleted`), and reconciling only
reaches the same post again. booeluo never undeletes or edits posts: the
operator either restores (undeletes) the post in Moebooru and then
reconciles, or disposes of the input (the job stays failed and its staged
original is retained until removed deliberately, see below). Cancellation never deletes a Moebooru
post; a binding that was confirmed is still recorded when the job ends
canceled.

### Content transformation

Moebooru strips JPEG comment, IPTC, XMP and thumbnail segments (`jhead`,
deterministic), so a JPEG with such segments is stored with different
bytes and a different md5; PNG is stored byte-identical (verified live at
the pinned revision, `tests/booru/live_test.go`). booeluo never modifies
the user's bytes. It records three values separately: `upload_sha256` (the
submitted bytes = the asset revision), `stored_sha256` (the bytes read
back) and `booru_md5` (reported by Moebooru), and reports
`transformed = stored_sha256 ≠ upload_sha256` as a fact, not as
corruption. `GET /v1/jobs/<id>` shows them in its `storage` object (owner
and administrators only; no file paths, Booru URLs or credentials).

### Staging retention

The staged original is the only copy until Moebooru holds a verified one.
The api's cleanup loop releases a storage-plan input only when all of these
hold: storage is `stored` and verified, no job or reader still needs it,
`api.uploads.cleanup.retention` has elapsed, and — for a **transformed**
upload — `api.uploads.cleanup.release_transformed` is `true` (default
**false**: the submitted bytes of transformed uploads are kept until a
retention policy is approved). Uncertain and unresolved inputs, and inputs
whose upload sent anything to Moebooru, are never released automatically.
Releasing the staged file does not delete the asset (it lives on as a
Booru-backed asset). A full staging area answers 507/503 and never evicts
a retained input; plan `api.uploads.quota_bytes` accordingly.

**Never-sent uploads are discarded.** A canceled or failed upload that
never sent anything — every job bound to it ended `canceled` or `failed`,
no upload operation recorded a send (`send_count` 0, a withdrawn pre-send
attempt included) or is `sending`, `uncertain`, `uploaded`, `verified` or
`unresolved`, and its storage record is absent, `pending` or `failed` — is
discarded once idle (no job change, database time) for a window that
depends on how its jobs ended: `api.uploads.cleanup.retention` (default
24h) when every bound job was `canceled`, and the longer
`api.uploads.cleanup.failed_unsent_retention` (default 168h, never shorter
than the retention) when any bound job `failed`, also next to canceled
ones. A failure without a send usually has an operator-side cause
(Booru credentials or endpoint misconfigured, no ingestion worker until
the attempts ran out) and the staged file may be the user's only copy, so
it stays retryable for that week. On discard the revision is invalidated,
the asset deleted, `staging.discarded` is appended to its jobs, the job's
`storage.staging` reads `discarded` and the file is removed. Within the
window it can still be retried; afterwards a retry or reconcile is
`422 input_invalidated`. The discard re-checks all of this, the window
included, under the locks of the jobs, asset, revision, upload operations and
storage record (the order of retry, reconcile and the fenced send
checkpoint), so a retry that commits first keeps the input and nothing that
may have reached Moebooru is ever discarded. This bounds what a client can
pin by uploading with `?plan=p1-storage-v1`/`v2` and canceling at once
(also while no ingestion worker runs: canceling a pending job ends it);
the per-principal staging quota
(`api.uploads.max_bytes_per_principal`, `max_files_per_principal`) bounds
it in the meantime.

**Other unreleased inputs have no expiry.** Uncertain or unresolved
uploads, uploads that sent anything and then failed, and transformed
uploads while `release_transformed` is false are retained indefinitely and
count against `api.uploads.quota_bytes` (and their owner's per-principal
share). Operators resolve or remove such inputs deliberately (after
deciding the upload is not needed); there is no automatic retention for
them.

### Access and exposure

* Access to a stored image through booeluo is decided by the booeluo asset
  and its owner, never by the post: the same bytes uploaded by two
  principals bind two assets to one post, and neither sees the other's
  asset.
* A `duplicate_existing` binding (Moebooru answered 423) would tell the
  uploader that someone uploaded the same image before. For non-admin
  callers the API therefore omits `post_id` and `provenance` of such a
  binding (job snapshot and event stream); the storage state is still
  shown. Administrators see both.
* **Moebooru itself has no such boundary.** Every stored original lies
  under `/data/` at an md5-derived path that Moebooru serves to anyone who
  can reach it ([Exposure](#exposure)), and posts are listed to anonymous
  readers. Keep `moebooru` on the private backend network.
* The service account is Privileged (30): with its API key one can upload
  and edit posts in Moebooru. booeluo uses it only for upload, post
  lookup/read and original readback; treat `moebooru_service_api_key` as a
  write credential for the whole collection. `worker-metadata` uses the
  same key for post reads only — **by convention** (its code calls only
  the metadata read), not by a Moebooru permission: the key it holds could
  upload and edit. Its reads are GET requests (`post.json`), so the key
  travels in the query string: Moebooru filters it from its own log, but a
  proxy between booeluo and Moebooru would not. A read-only path for
  `worker-metadata` is a deferred hardening item: a second Moebooru account
  would not give one (even a Member-level account can edit posts), so it
  needs anonymous reads or a proxy that only forwards `GET post.json`
  ([security.md](security.md#accepted-risks-and-known-gaps)).
* Metadata snapshots follow the same rule as `post_id`: a non-admin sees
  the snapshot content (tags, tag types, source, rating, status,
  dimensions, MD5) only when its own upload created the post; otherwise
  the job shows only the metadata state, the attempt and success times and
  the error code — no version, observation time or digest, also not in its
  event stream ([Source metadata](#source-metadata)).

## Source metadata

The original metadata of a stored post is read through the Booru
API by the opt-in role `worker-metadata` (Compose profile `metadata`,
`make metadata-up`; running it:
[operations.md](operations.md#source-metadata)) and recorded as versioned
snapshots in the Processing database. It is the `metadata` step of two
plans:

* `p1-storage-v2` — `ingestion`, then `metadata`
  (`POST /v1/uploads?plan=p1-storage-v2`; recommended for storage). The
  metadata step runs only after verified permanent storage.
* `p1-metadata-refresh-v1` — `metadata` only, for a job whose input is
  already stored, created by the explicit refresh request
  `POST /v1/jobs/{id}/metadata/refresh` (owner or admin; at most one refresh
  per revision in progress; request and responses per
  [api/openapi.yaml](../api/openapi.yaml)).

`p1-storage-v1` keeps its meaning (storage only), and the default upload
plan stays `p0-embedding-v1`. No AI worker is involved in either plan.

**Shared posts, per-revision view.** Snapshot versions belong to the post
and are shared by every asset revision bound to it, but each revision shows
the version its own last successful metadata step applied. When another
revision's refresh records a newer version of the same post, this revision
keeps showing its earlier version (state `available`) until it is
refreshed itself (verified live: the creator's job kept version 1 after
another principal's refresh recorded version 3). Request a refresh to see
the post's current metadata.

```text
worker-metadata  ->  GET <endpoint>/post.json?tags=id:<post> deleted:all&api_version=2&include_tags=1
                     (service account, read only)
  -> {"posts": [...], "tags": {name: type}}
  -> md5 check against the verified stored original
  -> snapshot digest -> new version only when the digest changed
```

**What is recorded** (as reported, bounded, never invented): Booru
instance and post ID, tags in Moebooru's order (at most 1000, each at most
200 bytes; an empty tag list is valid and recorded as available metadata,
not as missing), the tag types Moebooru reports for those tags, source
(at most 1000 bytes), rating, post status, width and height, file size and
extension, MD5, upstream `created_at`/`updated_at` and change sequence,
plus the observation time and the provenance of the attempt (job, step,
attempt, fencing token). Strings are untrusted data: stored and returned
as data, never interpreted; a source URL is never fetched. Moebooru's tag
string is split on ASCII whitespace only, as Moebooru itself does, so a
Unicode space inside a tag (U+00A0, U+3000) stays part of that tag; a tag,
tag type or extension containing a control character (including U+0085)
is refused as `metadata_value_invalid` and recorded as a failed refresh
(verified live at fc5b4e28: Moebooru accepts such tags).

**Tag types.** Moebooru returns tag types only with `api_version=2` and
`include_tags=1`, from its Rails cache (expiry one day). They are passed
through exactly as reported (for example `general`, `artist`,
`copyright`, `character`, `circle`, `faults`); a tag without a reported
type is left untyped, never guessed. A type changed in Moebooru may
therefore show up to a day late, and a refresh within that time can
record the old type.

**Versions and change detection.** A snapshot is identified by the
SHA-256 of its canonical source fields (not the observation time or
provenance). An observation identical to the post's current snapshot
creates no new version; only its observation time and the revision's last
success advance (repeated refreshes and duplicate deliveries are
idempotent). Any difference — tags, tag types, rating, source, status,
dimensions, … — creates version + 1, also back to an earlier state
(A → B → A records three versions). booeluo does **not** rely on
Moebooru's change sequence for detection: it is not bumped by source-only
edits (verified against the pinned revision), and the digest still detects them.

**Stale observations.** Two attempts on the same post (for example two
revisions bound to it, or a refresh racing another one) may commit out of
order. A different digest therefore replaces the current snapshot only if
the observation is not *superseded* (`internal/core/metadata.Superseded`):

* the monotone signals — change sequence and upstream `updated_at`, each
  compared only when both sides report it — clearly say it is older (one
  is lower and the other is not higher); or
* nothing orders them (equal or not reported) and the read that created
  the current version started after this observation's read: a later read
  has already been recorded. Read starts are compared, not commit times,
  so a read that started later is recorded even if an older read commits
  after it. Both are database time: each attempt takes its read start
  (`FetchedAt`) from `clock_timestamp()` in its fenced binding read
  (`Target.ReadAt`, before the Booru request), and each version stores it
  as `fetch_started_at`. The worker's clock is never used, so clock skew
  between hosts does not matter. Times are compared at microsecond
  precision (PostgreSQL `timestamptz`); equal read starts are not
  superseded.

Contradictory signals (one higher, one lower) record a new version. A
superseded observation creates no version: the revision points at the
**current** version, only its `last_attempt_at` advances (its
`last_success_at` is kept — a revision without one takes the time the
current version was last confirmed), the step succeeds and
`metadata.unchanged` carries `superseded_observation: true` and the
current digest. Metadata
versions are separate from image content revisions: a tag, rating or
source change never invalidates the verified stored original or results
derived from it.

**Availability states** per asset revision: `not_acquired`, `available`,
`stale` (available, last success older than
`api.metadata_stale_after`, default 30 days; derived when read, nothing refreshes automatically), `failed`
(last attempt failed; an earlier snapshot stays readable) and
`content_conflict`.

**Content conflict.** If Moebooru reports an MD5 that differs from the
revision's verified stored MD5, the post now holds different content
(replaced in Moebooru). That is not a metadata update: no snapshot is
applied, the revision becomes `content_conflict` (with the reported MD5),
the storage stays as verified, and the step fails permanently with
`metadata_content_conflict`. booeluo does **not** handle content
replacement yet (it would need a new content revision,
re-verification and stale-result protection): this acceptance item is
deferred. Inspect the post in Moebooru by hand.

**Deleted, missing or unreachable posts** never imply that the stored
original was deleted, and storage is never reset, re-uploaded or deleted
by metadata work. An unreachable Booru is retried with backoff (at most 6
attempts); a post whose status is `deleted` is recorded as reported.

**Shared posts.** One post may back several asset revisions (identical
bytes uploaded by different principals). The snapshots belong to the post
and are shared; availability and access are per asset revision and
principal ([Access and exposure](#access-and-exposure)).

## Accounts

`setup_accounts.rb` (run by `moebooru-setup`; accounts are never created
over HTTP):

* administrator `BOOELUO_MOEBOORU_ADMIN_NAME` (default `booeluo_admin`),
  level Admin (50), password from `moebooru_admin_password` (creation only).
* service account `booru.auth.username` (default `booeluo_service`), level
  `BOOELUO_MOEBOORU_SERVICE_LEVEL` (default **30, Privileged**; 33
  Contributor accepted; higher refused). 30 is the minimum for which
  uploads are `active` (`post_controller.rb`: `is_privileged_or_higher?`)
  and the Member daily limit (`member_post_limit` 16, `is_member_or_lower?`)
  does not apply — verified with 17 uploads. Its API key is the
  `moebooru_service_api_key` secret, set at creation; its password is
  random and unknown (it authenticates with `username` + `api_key` form
  fields only).

Repeatable: existing accounts are never reset, re-keyed or elevated. A
service account whose API key or level differs from the configuration
fails setup (exit 3; Moebooru does not start) and is reported; an
administrator whose password or level differs only warns. To change one
deliberately, use the Moebooru UI/admin pages, or adjust the secret to the
real value; then rerun `make booru-up`.

## Registration disabled

`CONFIG["enable_signups"] = false` only hides the signup links in the
upstream views. The initializer `booeluo_signup_guard.rb` prepends a
`before_action` to `UserController#create` and `#signup` — on the pinned
revision the only actions that create accounts (`POST user/create`, any
format; `GET/POST user/signup`). It runs before CSRF verification and
authentication and answers 403 (`{"success":false,"reason":"account
registration is disabled"}` for JSON, XML equivalent, plain text
otherwise). Email activation stays off, so `activate_user` and
`resend_confirmation` are not defined; `invites` and admin pages change
existing accounts only. Verified live (`tests/booru/live_test.go`) with
otherwise valid requests carrying a real CSRF token and session cookie
from the login page (control: the same token makes a login persist, a
forged one does not), every format/path, as anonymous and logged-in
administrator, with the `users` row count unchanged.

## Exposure

* `moebooru` has no published port; it is reachable only on the Compose
  `backend` network at `http://moebooru:3000`. `BOOELUO_MOEBOORU_HOST_PORT`
  adds `deploy/moebooru/compose.publish.yaml` (`127.0.0.1:<port>` only).
* **Originals are not access-controlled by Moebooru.** Everything under
  `/data/` — active, pending, deleted and orphaned files — is served to
  anyone who can reach the service, with long public cache headers, at
  md5-derived paths. Keep it on the private network; a future public
  front end (e.g. Caddy) must not mount `/data/` broadly and needs its own
  authorization. No reverse proxy is deployed or tested here.
* Moebooru has no request body limit and downloads `source` URLs
  server-side (`max_image_size` 256 MiB): clients (the adapter) must bound
  uploads and never send a URL source. Signups are off; the API accepts
  `username` + `api_key` (form fields) from any network peer.
* Containers: read-only root, `cap_drop: ALL`, `no-new-privileges`, uid
  1000, tmpfs `/tmp`, `/app/tmp/cache`, `/app/tmp/pids`; memory/pids limits
  (moebooru 1g/256, setup 768m/128, provision 512m/128). Readiness:
  `GET /post.json?limit=1` (touches the database; 500 while it is down).

## Operational notes and limits

- **Keep `booru.endpoint` on the private backend network.** Reads send the service account's API key as a query parameter (Moebooru's `post.json` accepts GET only), over plain HTTP unless the endpoint is https. Moebooru filters it from its own log (`[FILTERED]`, verified live), but any proxy between booeluo and Moebooru would log it.
- **Registration is closed in two layers:** the controller guard refuses `UserController#create` and `#signup` (every format and alias), and a model-level `before_create` guard refuses every new `User` row unless the one-shot setup task opened its account-setup block. On the pinned revision those two actions are the only account-creating paths (the other `User.new` calls only render forms; the admin actions edit existing users).
- **Changing `MB_ADMIN_NAME`** after the first setup creates an additional Admin account with the new name; the old one is not changed or removed.
- **Do not run Moebooru with `RAILS_LOG_LEVEL=debug`:** ActiveRecord SQL logging can then include the API key and password hashes. Debug logging is unsupported.
- **`make booru-up`** starts the `moebooru` service and its dependencies; if the `postgres` service definition changed since it was started, Compose may recreate it. Run `make compose-up` (with its preflight) first after any Processing change.
- **Originals:** `OpenOriginal` is bounded end to end by `booru.http.request_timeout` (default 30s); very large originals on a slow link need a larger timeout.

## Persistence and backup

Volume `moebooru-data` at `/var/lib/moebooru`: `data/` (= `public/data`:
`image/`, `preview/`, …) and `work/` (= `tmp/work`, upload scratch; on the
same file system because uploads are renamed from `work` into `data`). Post
records live in the `moebooru` database. Back up both together (database
dump + volume); restoring one without the other leaves missing originals or
orphan files. `make backup` does exactly that, at one quiesced point together
with the Processing database and the staging volume (worker-ingestion and
worker-metadata are stopped before Moebooru, so both databases describe the
same sends and snapshots), and `make restore` restores it into a new project
only ([operations.md, *Backup and restore*](operations.md#backup-and-restore)).
Verified: posts and originals survive `restart`, container
removal/recreation and database container recreation on the same volumes;
backup and restore into a new project with the Moebooru database on
`postgres-booru` and on the shared `postgres` server (drill
`tests/backup/drill.sh`: posts, md5s, original files and their sha256,
accounts and the service API key, tag edits and metadata refreshes on the
restored stack). Upgrades between Moebooru revisions are not verified.

## Tests

* `go test ./tests/booru/` — render/plan tests (no containers started):
  opt-in profiles, secret/env scoping of every service (no Booru secret or
  `BOOELUO_BOORU_*` variable in Processing roles), exposure, hardening,
  readiness, add-only secrets, plan topology selection, refusals before any
  container command, Containerfile pinning rules.
* `make booru-compose-config` — renders shared, `postgres-booru`, external
  and published variants; `make compose-config` also renders the
  `ingestion` and `metadata` profiles with and without this overlay.
* `go test ./tests/bootstrap/` — `worker-ingestion` is opt-in, hardened like
  `worker-embedding`, mounts staging read-only and receives only
  `moebooru_service_api_key` plus the Booru client variables (never
  `BOOELUO_BOORU_POSTGRES_*`); `worker-metadata` is opt-in, hardened like
  `worker-ingestion`, has no staging or fixture mount and receives the same
  key and client variables; no other Processing service receives either.
* `go test ./internal/core/config/` — ingestion and metadata defaults,
  bounds, env overrides and the shared Compose configuration for every
  role.
* Live (`BOOELUO_BOORU_LIVE=1`, disposable project; see `tests/booru/live_test.go`):
  CSRF control, signup guard matrix + user count, login, API uploads (PNG
  byte-identical; EXIF+comment JPEG stored with a different md5 because
  `jhead` strips the comment), duplicate 423, md5/id lookup, original
  readback hash, tag edit, authenticated read, no daily limit, runtime-role
  DDL refusal, schema/extension/ownership layout, Processing containers
  without Booru secrets/variables, posts from earlier runs re-verified
  (`BOOELUO_BOORU_LIVE_STATE`).

## Not verified

The storage ingestion path end to end against the real service (upload,
duplicate, lost response, crash and outage scenarios) and the metadata path
(v2 storage then metadata, outages, content conflict, invalid key,
untrusted TLS) are covered by the P1 storage fault matrix
(`make test-storage-acceptance`, [acceptance.md](acceptance.md#p1-storage-fault-matrix)),
and tag/rating/source changes, source-only edits and tag types by
manual runs during development and the live adapter tests, not by the tests above.
TLS to PostgreSQL from the Moebooru containers (supported by `booru-config`
via file paths, not exercised), an external PostgreSQL server, Docker as
the engine (only Podman 6.2 with the docker-compose provider), multi-worker
Puma, memcached, reverse proxies, Moebooru upgrades, backup/restore with an
external Moebooru or an external PostgreSQL server (bundled servers only; see
[operations.md](operations.md#backup-and-restore)), bit-for-bit reproducible
images.

## Automatic additive tag writeback

The normal bundled image now includes guard v2 (`fc5b4e28-b2-wb2`). Its
additive-only endpoint checks the expected tags under the post lock and
preserves the existing set. Unverified or stock upstream endpoints block
automatic sending. See [Automatic tag writeback](writeback.md) for upgrade,
settings and disposable concurrency acceptance. Manual BFF edits remain a
separate capability.

## Engine compatibility

Use the same engine, Compose project and recorded topology for every Booru target. The managed credential generator/preflight prepares the individual files on SELinux hosts; ordinary Booru configuration binds use shared read-only labels. Recheck existing secrets after restoration. See [SELinux](operations.md#selinux); do not bypass the writeback guard or change database privileges to fix a host mount error.
