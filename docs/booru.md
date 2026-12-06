# Booru (Moebooru) deployment

P1 B2. booeluo stores images in a self-hosted [Moebooru](https://github.com/moebooru/moebooru)
instance. This document covers the local deployment: the image, its pins,
configuration, database provisioning, accounts, exposure and operations.
The Booru HTTP client of the Processing roles (adapter) is documented with
the adapter.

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

```bash
make bootstrap                          # or POSTGRES_INSTANCES=2 for a separate Booru server
make compose-up                         # Processing stack (unchanged)
make booru-plan                         # redacted plan: server, admin role, secrets (names only)
make booru-secrets-init                 # add-only Moebooru secrets
make booru-image                        # builds localhost/booeluo/moebooru:fc5b4e28-b2
make booru-provision                    # explicit, one-shot: database + roles (server admin credential)
make booru-up                           # moebooru-setup (migrations + accounts), then moebooru
```

`booru.mk` is a fragment included by the top-level Makefile (standalone:
`make -f Makefile -f deploy/moebooru/booru.mk <target>`). The Compose
commands are those of `make compose-*` plus `-f deploy/compose.booru.yaml`.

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

Two consecutive `--no-cache --pull=always` builds are compared in the B2
evidence (installed packages, gems, application files). Image ids differ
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
* A Processing role that talks to Moebooru (adapter) needs only
  `booru.{enabled,adapter,instance_id,endpoint,auth,http,tls}` and the
  `moebooru_service_api_key` secret; it never resolves `booru.postgres`.
  One file may hold both the Processing settings and this `booru:` block
  (then set `BOOELUO_BOORU_CONFIG_FILE` to the same file).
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
overwritten. None of them is mounted into a Processing role.

| Secret | Mounted into | Notes |
|---|---|---|
| `moebooru_secret_key_base` | moebooru, moebooru-setup | Rails sessions/cookies |
| `moebooru_password_salt` | moebooru, moebooru-setup | **never rotate**: it invalidates every Moebooru password |
| `moebooru_app_password` | moebooru, moebooru-setup, moebooru-provision | runtime role |
| `moebooru_owner_password` | moebooru-setup, moebooru-provision | owner role (migrations) |
| `moebooru_admin_password` | moebooru-setup | initial administrator (creation only) |
| `moebooru_service_api_key` | moebooru-setup | service account API key (creation only); also for the adapter role |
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

On the shared server the Processing role `booeluo_processing` is still the
bundled superuser (see `docs/security.md`, temporary exception), so it can
technically read the Moebooru database there; use `POSTGRES_INSTANCES=2`
or an external server where that matters. Processing containers never get
Moebooru credentials.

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
orphan files. Verified: posts and originals survive `restart`, container
removal/recreation and database container recreation on the same volumes.
Upgrades between Moebooru revisions and backup/restore are not verified.

## Tests

* `go test ./tests/booru/` — render/plan tests (no containers started):
  opt-in profiles, secret/env scoping of every service (no Booru secret or
  `BOOELUO_BOORU_*` variable in Processing roles), exposure, hardening,
  readiness, add-only secrets, plan topology selection, refusals before any
  container command, Containerfile pinning rules.
* `make booru-compose-config` — renders shared, `postgres-booru`, external
  and published variants.
* Live (`BOOELUO_BOORU_LIVE=1`, disposable project; see `tests/booru/live_test.go`):
  CSRF control, signup guard matrix + user count, login, API uploads (PNG
  byte-identical; EXIF+comment JPEG stored with a different md5 because
  `jhead` strips the comment), duplicate 423, md5/id lookup, original
  readback hash, tag edit, authenticated read, no daily limit, runtime-role
  DDL refusal, schema/extension/ownership layout, Processing containers
  without Booru secrets/variables, posts from earlier runs re-verified
  (`BOOELUO_BOORU_LIVE_STATE`).

## Not verified

TLS to PostgreSQL from the Moebooru containers (supported by `booru-config`
via file paths, not exercised), an external PostgreSQL server, Docker as
the engine (only Podman 6.2 with the docker-compose provider), multi-worker
Puma, memcached, reverse proxies, Moebooru upgrades, backup/restore,
bit-for-bit reproducible images.
