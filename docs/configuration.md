# Configuration

All booeluo binaries read one YAML file, given with `-config <file>` or the `BOOELUO_CONFIG` environment variable. [configs/booeluo.example.yaml](../configs/booeluo.example.yaml) is a commented example for local runs, and [deploy/config/booeluo.compose.yaml](../deploy/config/booeluo.compose.yaml) is the file mounted into the Compose containers.

- [How configuration is loaded](#how-configuration-is-loaded)
- [Secrets](#secrets)
- [Sections](#sections)
- [Cross-section rules](#cross-section-rules)
- [TLS](#tls)
- [External services and Compose profiles](#external-services-and-compose-profiles)

## How configuration is loaded

- The file is decoded strictly: unknown keys, multiple YAML documents and files over 1 MiB are rejected.
- Built-in defaults apply to keys the file leaves out; they are listed in the tables below. Connection settings (host, database, user, URL, passwords, API principals) have no defaults and must be configured.
- Every key listed below can be overridden with an environment variable named `BOOELUO_` plus the upper-cased path, for example `BOOELUO_POSTGRES_HOST`, `BOOELUO_WORKER_CONCURRENCY` or `BOOELUO_API_SSE_MAX_DURATION`. Durations use Go syntax (`30s`, `5m`), lists are comma-separated (`BOOELUO_API_UPLOADS_ALLOWED_FORMATS=png,jpeg`). The API principal list itself is YAML only; each principal's token file can be overridden with `BOOELUO_API_PRINCIPAL_<NAME>_TOKEN_FILE` (name upper-cased).
- A variable that is set but empty is an error, so a typo cannot silently fall back to a default.
- Each role resolves and validates only what it needs. `api`, `coordinator` and `migrate` use PostgreSQL; `outbox` and `worker-embedding` use PostgreSQL and NATS; `migrate -provision-nats` also loads NATS. Role sections (`outbox:`, `coordinator:`, `worker:`, `api:`, and `health:` for the three roles without an HTTP API) are validated only for the roles that use them, so one shared file can hold all of them.
- All validation errors are reported together at startup, and the process exits non-zero.

## Secrets

Passwords and API tokens are never read from YAML; a `password` key in the file is rejected.

| Secret | Preferred | Alternatives |
|---|---|---|
| PostgreSQL password | `postgres.password_file` / `BOOELUO_POSTGRES_PASSWORD_FILE` | `BOOELUO_POSTGRES_PASSWORD` |
| NATS password | `nats.password_file` / `BOOELUO_NATS_PASSWORD_FILE` | `BOOELUO_NATS_PASSWORD` |
| API bearer tokens | `api.principals[].token_file` / `BOOELUO_API_PRINCIPAL_<NAME>_TOKEN_FILE` | none |

Setting both a password file and the direct variable is rejected as ambiguous. Secret files are limited to 4 KiB, and secret values never appear in errors or logs.

`make secrets-init` creates `deploy/secrets/postgres_password`, `nats_password`, `api_admin_token` and `api_client_token` with random alphanumeric values (starting with a letter, as NATS variable resolution requires). It never overwrites an existing file. The directory is made private to your user, while the files are world-readable so the container users can read the bind-mounted secrets. Only the `*.example` templates in that directory are committed.

## Sections

The ranges below are enforced at startup.

### `log`

| Key | Default | Allowed |
|---|---|---|
| `level` | `info` | `debug`, `info`, `warn`, `error` |
| `format` | `json` | `json`, `text` |

### `shutdown`

| Key | Default | Allowed |
|---|---|---|
| `timeout` | `30s` | 1s .. 10m; graceful drain deadline after SIGTERM/SIGINT |

### `postgres`

| Key | Default | Notes |
|---|---|---|
| `host` | none | required |
| `port` | `5432` | 1 .. 65535 |
| `database`, `user` | none | identifiers |
| `schema` | `public` | schema holding the processing tables; `^[a-z_][a-z0-9_]{0,62}$`, not `pg_*` or `information_schema`; see [Database schema](#database-schema) |
| `sslmode` | `disable` | see [TLS](#postgresql) |
| `sslrootcert`, `sslcert`, `sslkey` | empty | see [TLS](#postgresql) |
| `max_conns` | `10` | 1 .. 100 |
| `password_file` | none | see [Secrets](#secrets) |

#### Database schema

`postgres.schema` (`BOOELUO_POSTGRES_SCHEMA`) selects the PostgreSQL schema (namespace) that holds the processing tables and the `schema_migrations` history. Every role connects with the search path `"<schema>", public`: the schema first, quoted, then `public`, where the `pgvector` extension lives (just `public` for the default). This connection setting overrides any database or role default (`ALTER ROLE ... SET search_path`, the server's `"$user", public`). The name is validated strictly (lowercase letters, digits and `_`, at most 63 bytes, not a system schema), so it never needs quoting rules and is never interpolated as raw SQL. The setting applies to every role that uses PostgreSQL, which are all of them today; set the same value for `migrate` and the roles of one environment.

Sharing one database across environments: give each environment its own schema (for example `booeluo_dev` and `booeluo_staging`) with the same database and user, or different users. Each schema has its own tables, migration history, jobs, outbox and embeddings; nothing is visible across schemas. What is shared:

- the `vector` extension in `public` (created once per database by the first `migrate`);
- the migration advisory lock, which is database-wide, so `migrate` runs of different schemas run one after the other;
- connection limits, resources and backups of the database. The JetStream streams are not separated by schema: environments sharing a database still need separate NATS servers (or accounts).

A missing schema is never silently replaced by `public` (PostgreSQL itself skips missing schemas, and schemas the user has no `USAGE` on, on the search path): `migrate` fails with exit status 1, `migrate -verify` and role startup fail, and the `schema` health check reports `schema_missing`. Create the schema beforehand (`CREATE SCHEMA booeluo_staging AUTHORIZATION booeluo_processing;`) or run `migrate -create-schema` once (see [operations.md](operations.md#database-migrations)).

Required privileges:

| Who | Needs |
|---|---|
| `migrate` | `CREATE` on the database for `-create-schema` (only when the schema is missing); `USAGE` and `CREATE` on the schema (owning it is simplest); once per database, the right to create the `vector` extension in `public` (see below) |
| roles (`api`, `coordinator`, `outbox`, `worker-embedding`) | `USAGE` on the schema and on `public`; `SELECT`, `INSERT`, `UPDATE`, `DELETE` on its tables and `USAGE` on its sequences. The Compose setup uses one database owner for everything. |

pgvector: migration `0001_init` runs `CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA public` in every schema it migrates. Once the extension exists this is a no-op, but the first run needs the right to create the extension and `CREATE` on `public`. Since PostgreSQL 15, ordinary roles no longer have `CREATE` on `public` by default, so unless `migrate` runs as the database owner (as in Compose), an administrator creates the extension beforehand: `CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA public;`.

A failed `migrate -create-schema` run can leave the newly created schema empty (the schema is created before the migrations run, and a failing migration rolls back only its own transaction). That is harmless: a retry finds the schema, uses it as is and applies the migrations.

### `nats`

| Key | Default | Notes |
|---|---|---|
| `url` | none | `nats://host:port` or `tls://host:port`; credentials in the URL are rejected |
| `user` | none | identifier |
| `password_file` | none | see [Secrets](#secrets) |
| `tls.ca_file`, `tls.cert_file`, `tls.key_file`, `tls.server_name` | empty | see [TLS](#nats) |
| `connect_timeout` | `5s` | 1s .. 1m per connection attempt |
| `reconnect_wait` | `2s` | 100ms .. 1m, plus client jitter |
| `max_reconnects` | `60` | 1 .. 10000 |

The connection is named after the role and connects only to the configured server (discovered cluster URLs are ignored). The initial connection is not retried: the role exits non-zero and the container runtime restarts it. After a lost connection it reconnects at most `max_reconnects` times, then exits non-zero. Publishes are not buffered while disconnected; they fail fast and the outbox retries from the database.

### `outbox` (outbox role only)

| Key | Default | Allowed |
|---|---|---|
| `batch_size` | `16` | 1 .. 500 rows claimed per iteration |
| `poll_interval` | `1s` | 100ms .. 1m idle wait |
| `publish_timeout` | `5s` | 500ms .. 1m, publish plus PubAck wait |
| `claim_ttl` | `2m` | 5s .. 5m; must exceed `batch_size` × `publish_timeout` |
| `max_attempts` | `20` | 1 .. 1000 failed publishes, then the row is dead |
| `backoff_base` | `1s` | 100ms .. 1m; capped exponential backoff with jitter |
| `backoff_max` | `5m` | `backoff_base` .. 5m, so every retry stays within the JetStream duplicate window |

At startup the outbox also requires `shutdown.timeout` to exceed `publish_timeout` plus its 10s store timeout.

### `coordinator` (coordinator role only)

| Key | Default | Allowed |
|---|---|---|
| `poll_interval` | `1s` | 100ms .. 1m idle wait between ticks |
| `batch_size` | `64` | 1 .. 1000 candidates per phase per tick |
| `reclaim_batch_size` | `64` | 1 .. 1000 expired leases reclaimed per tick |
| `stale_dispatch_after` | `15m` | 30s .. 24h; keep it above AckWait 60s × MaxDeliver 10 plus queueing delay |
| `max_redispatches` | `3` | 0 .. 100 lost dispatches per step, then `redispatch_exhausted` |
| `retry_backoff_base` | `2s` | 100ms .. 1h; backoff before a step whose lease expired is due again |
| `retry_backoff_max` | `5m` | `retry_backoff_base` .. 24h |

### `worker` (worker-embedding role only)

The bounds follow the provisioned JetStream consumer (AckWait 60s, MaxDeliver 10, MaxAckPending 64, MaxRequestExpires 30s); a unit test checks them.

| Key | Default | Allowed |
|---|---|---|
| `concurrency` | `1` | 1 .. 64 attempts in flight |
| `lease_duration` | `30s` | 5s .. 10m database lease per attempt |
| `renew_interval` | `10s` | 500ms .. 30s and at most `lease_duration` / 2 |
| `handler_timeout` | `2m` | 1s .. 10m |
| `store_timeout` | `5s` | 500ms .. 1m per database call or ack; at most `lease_duration` − `renew_interval` |
| `fetch_max_wait` | `10s` | 500ms .. 30s per pull request |
| `nak_delay` | `5s` | 100ms .. 5m redelivery delay after a database or commit error |
| `drain_deadline` | `15s` | 1s .. 5m |
| `retry_backoff_base` | `2s` | 100ms .. 1h; backoff before a transiently failed step is retried (full jitter) |
| `retry_backoff_max` | `5m` | `retry_backoff_base` .. 24h |
| `fixture_root` | `/var/lib/booeluo/fixtures` | read-only registered fixtures |
| `staging_root` | empty | optional; read-only staged uploads (the api's `api.uploads.staging_root`) |
| `max_input_bytes` | `67108864` (64 MiB) | 1 .. 1 GiB per input read |

Additional rules for the worker role:

- `fetch_max_wait` + `renew_interval` + `store_timeout` must be below 60s (the consumer's AckWait).
- `shutdown.timeout` must exceed `drain_deadline` + 2 × `store_timeout`.
- `postgres.max_conns` must be at least 2 × `concurrency` + 1.

### `health` (coordinator, outbox and worker-embedding)

| Key | Default | Allowed |
|---|---|---|
| `listen_address` | empty (disabled) | loopback `host:port` only: `127.0.0.0/8`, `::1` or `localhost`, port 1..65535 |

A small HTTP listener with `GET /health/live` (200 while the role's main loop makes progress, independent of dependencies) and `GET /health/ready` (200 when the role is live and its dependencies are available; otherwise 503 with the name of the failed check; cached for one second). The exact conditions per role are in [operations.md](operations.md#health-and-metrics). It exists for the container health check: `<role> -healthcheck` loads the same configuration, probes this endpoint and exits 0 or 1. The endpoints are unauthenticated, so non-loopback addresses are rejected. The api ignores this section; its `-healthcheck` probes `/health/ready` on its own `api.listen_address`. Compose sets `BOOELUO_HEALTH_LISTEN_ADDRESS` per role (127.0.0.1:9101 coordinator, :9102 outbox, :9103 worker-embedding); processes that share a network namespace need distinct ports.

### `api` (api role only)

| Key | Default | Allowed |
|---|---|---|
| `listen_address` | `127.0.0.1:8080` | Compose sets `0.0.0.0:8080` inside the container |
| `principals` | none | 1 .. 32 entries of `name` (`^[a-z][a-z0-9_]{0,31}$`), `role` (`client` or `admin`), `token_file` |
| `tls.cert_file`, `tls.key_file` | empty | see [TLS](#api-listener) |
| `max_body_bytes` | `16384` | 1 KiB .. 1 MiB per JSON request body |
| `read_header_timeout` | `5s` | 1s .. 1m, at most `read_timeout` |
| `read_timeout` | `15s` | 1s .. 5m; also bounds upload bodies |
| `write_timeout` | `30s` | 1s .. 5m; lifted for SSE streams |
| `idle_timeout` | `1m` | 1s .. 10m |
| `request_timeout` | `10s` | 1s .. 2m, below `write_timeout` |
| `default_page_size` | `20` | 1 .. `max_page_size` |
| `max_page_size` | `100` | 1 .. 500 |
| `sse.poll_interval` | `1s` | 100ms .. 30s database polling per stream |
| `sse.keepalive_interval` | `15s` | 1s .. 5m and at least `sse.poll_interval` |
| `sse.max_duration` | `30m` | 1m .. 24h per stream |
| `sse.max_connections` | `64` | 1 .. 10000 concurrent streams |
| `sse.batch_size` | `100` | 1 .. 1000 events per poll |

Tokens must be 32 .. 1024 printable ASCII characters and unique per principal. A `client` submits and sees its own jobs; an `admin` sees all jobs and may call `/v1/workers` and `/metrics`.

#### `api.uploads`

Staged uploads (`POST /v1/uploads`) and the staging cleanup loop. See [architecture.md](architecture.md#staged-uploads) for the behaviour.

| Key | Default | Allowed |
|---|---|---|
| `enabled` | `false` | the Compose configuration enables it |
| `staging_root` | empty | absolute, existing, writable directory; required when enabled |
| `max_bytes` | `16777216` (16 MiB) | 64 B .. 256 MiB per upload |
| `max_pixels` | `16777216` (4096²) | 1 .. 268435456 (2²⁸) |
| `allowed_formats` | `[png, jpeg, ppm]` | subset of `png`, `jpeg`, `ppm` |
| `quota_bytes` | `1073741824` (1 GiB) | `max_bytes` .. 1 TiB; finalized files plus uploads in progress |
| `cleanup.interval` | `1m` | 1s .. 1h between cleanup ticks |
| `cleanup.orphan_grace` | `1h` | 10m .. 7d before unregistered or stale temporary files are removed |
| `cleanup.retention` | `24h` | 1m .. 90d after the last job activity before an unreferenced input is released |
| `cleanup.batch_size` | `100` | 1 .. 1000 removals and releases per tick |

The staging volume is not size-limited by Compose; keep `quota_bytes` below the free space of its file system.

## Cross-section rules

- `worker.max_input_bytes` must be at least `api.uploads.max_bytes`, or the worker could not read accepted uploads. When one file configures both (uploads enabled and `worker.staging_root` set, as the Compose configuration does), the loader rejects a violation for both the api and the worker role. With separate files per role, keep it by hand.
- `worker.staging_root` must point at the same directory (volume) as `api.uploads.staging_root`; the worker mounts it read-only.

## TLS

TLS is off by default for every connection and can be enabled independently. Certificate files are read when the connection or pool is created, so a missing or invalid file fails startup. Private keys must be unencrypted PEM. Server verification is never disabled.

### PostgreSQL

| Setting (YAML / env) | Meaning |
|---|---|
| `sslmode` / `BOOELUO_POSTGRES_SSLMODE` | `disable` (default), `allow`, `prefer`, `require`, `verify-ca`, `verify-full` |
| `sslrootcert` / `BOOELUO_POSTGRES_SSLROOTCERT` | CA bundle used to verify the server; optional, `verify-*` otherwise uses the system trust store |
| `sslcert` + `sslkey` / `BOOELUO_POSTGRES_SSLCERT` + `BOOELUO_POSTGRES_SSLKEY` | client certificate and key for certificate authentication; set both or neither |

Configuring TLS files while `sslmode` is `disable` is rejected, so TLS can never be silently skipped. Use `verify-full` for databases outside the private Compose network.

### NATS

TLS is enabled exactly by a `tls://` URL.

| Setting (YAML / env) | Meaning |
|---|---|
| `url` / `BOOELUO_NATS_URL` | `nats://host:port` (plain) or `tls://host:port` (TLS 1.2 or later) |
| `tls.ca_file` / `BOOELUO_NATS_TLS_CA_FILE` | CA bundle used to verify the server; optional, the system trust store is used otherwise |
| `tls.cert_file` + `tls.key_file` / `BOOELUO_NATS_TLS_CERT_FILE` + `BOOELUO_NATS_TLS_KEY_FILE` | client certificate and key for mutual TLS; set both or neither |
| `tls.server_name` / `BOOELUO_NATS_TLS_SERVER_NAME` | host name verified in the server certificate (default: the URL host) |

Any `tls.*` setting with a `nats://` URL is rejected. A server that itself requires TLS still upgrades a `nats://` connection, verified against the system trust store.

### API listener

Set both `api.tls.cert_file` and `api.tls.key_file` (or `BOOELUO_API_TLS_CERT_FILE` and `BOOELUO_API_TLS_KEY_FILE`) to serve HTTPS directly (TLS 1.2 or later). Otherwise the API serves plain HTTP, and the usual alternative is a TLS-terminating reverse proxy in front of the loopback listener.

In Compose, certificate files are mounted with the overlay [deploy/compose.tls.yaml](../deploy/compose.tls.yaml); see [operations.md](operations.md#tls-in-compose).

## External services and Compose profiles

The bundled PostgreSQL and NATS containers are optional and selected with Compose profiles:

| Profile | Starts |
|---|---|
| `bundled` (default of `make compose-up`) | `postgres` and `nats` |
| `bundled-postgres` | only `postgres` |
| `bundled-nats` | only `nats` |
| none | only `migrate` and the roles, which must reach external services |

The role containers mount [deploy/config/booeluo.compose.yaml](../deploy/config/booeluo.compose.yaml), which targets the bundled services. To use external ones, start without the corresponding profile and point the roles at them with environment variables. Compose passes each supported variable through only when it is set in the invoking shell; otherwise the value from the mounted file applies.

Pass-through variables for every role container (`migrate` included): `BOOELUO_LOG_LEVEL`, `BOOELUO_LOG_FORMAT`, `BOOELUO_POSTGRES_HOST`, `BOOELUO_POSTGRES_PORT`, `BOOELUO_POSTGRES_DATABASE`, `BOOELUO_POSTGRES_USER`, `BOOELUO_POSTGRES_SCHEMA`, `BOOELUO_POSTGRES_SSLMODE`, `BOOELUO_POSTGRES_SSLROOTCERT`, `BOOELUO_POSTGRES_SSLCERT`, `BOOELUO_POSTGRES_SSLKEY`, `BOOELUO_NATS_URL`, `BOOELUO_NATS_USER`, `BOOELUO_NATS_TLS_CA_FILE`, `BOOELUO_NATS_TLS_CERT_FILE`, `BOOELUO_NATS_TLS_KEY_FILE`, `BOOELUO_NATS_TLS_SERVER_NAME`. In addition, the `api` service passes the `BOOELUO_API_*` settings (including TLS and uploads, but not `BOOELUO_API_UPLOADS_STAGING_ROOT`), the `coordinator` the `BOOELUO_COORDINATOR_*` settings and `worker-embedding` the `BOOELUO_WORKER_*` timing and size settings (not the fixture or staging roots, which are fixed by the volume mounts). The outbox section can only be changed through the mounted file. `BOOELUO_HEALTH_LISTEN_ADDRESS` is set by Compose itself for `coordinator`, `outbox` and `worker-embedding` (see below).

Compose-level variables: `BOOELUO_CONFIG_FILE` (host configuration file to mount instead of the default), `BOOELUO_IMAGE_TAG`, `BOOELUO_API_HOST_PORT`, `BOOELUO_POSTGRES_HOST_PORT`, `BOOELUO_NATS_HOST_PORT`, `BOOELUO_FIXTURE_DIR`, `BOOELUO_FIXTURE_REF`, `BOOELUO_TLS_DIR`, `BOOELUO_MIGRATE_CREATE_SCHEMA` (`true` makes the `migrate` service run with `-create-schema=true`; default `false`), and `BOOELUO_COORDINATOR_HEALTH_ADDRESS`, `BOOELUO_OUTBOX_HEALTH_ADDRESS`, `BOOELUO_WORKER_HEALTH_ADDRESS` (each role's loopback readiness listener, default `127.0.0.1:9101`, `:9102`, `:9103`; they must stay loopback addresses).

Because the variables are passed through, a variable you exported for a local `go run` (for example `BOOELUO_POSTGRES_HOST=127.0.0.1`) also reaches the containers. Passwords for external services go into `deploy/secrets/postgres_password` and `deploy/secrets/nats_password`.

```bash
# External PostgreSQL, bundled NATS
BOOELUO_POSTGRES_HOST=db.internal BOOELUO_POSTGRES_SSLMODE=verify-full \
  podman compose -f deploy/compose.yaml --profile bundled-nats up -d --build

# Both external
BOOELUO_POSTGRES_HOST=db.internal BOOELUO_NATS_URL=tls://nats.internal:4222 \
  make compose-up COMPOSE_PROFILES=
```

Start order: `migrate` waits for `postgres` and `nats` to be healthy, and `api`, `coordinator`, `outbox` and `worker-embedding` wait for `migrate` to exit 0 (`service_completed_successfully`); the roles also wait for the bundled services they use to be healthy. All `depends_on` entries on `postgres` and `nats` are marked `required: false`, so a disabled profile does not block anything and the roles connect to the external services instead. `make compose-up` (`up --wait`) then waits until every role's health check passes, which with external services means they are reachable, migrated and, for NATS, connected. Running against external services has been validated with `make compose-config` but not yet exercised end to end.
