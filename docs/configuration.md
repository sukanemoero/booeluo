# Configuration

This document is the reference for every booeluo configuration setting: how the YAML file, environment variables and secrets are resolved, each section's keys, defaults and allowed ranges, TLS, and how Compose passes settings to the containers. For a first installation follow [installation.md](installation.md) and come back here only to change a setting.

All booeluo binaries read one YAML file, given with `-config <file>` or the `BOOELUO_CONFIG` environment variable. [configs/booeluo.example.yaml](../configs/booeluo.example.yaml) is a commented example for local runs, and [deploy/config/booeluo.compose.yaml](../deploy/config/booeluo.compose.yaml) is the file mounted into the Compose containers.

- [Where to change settings](#where-to-change-settings)
- [How configuration is loaded](#how-configuration-is-loaded)
- [Local Compose files](#local-compose-files)
- [Secrets](#secrets)
- [Sections](#sections)
- [Cross-section rules](#cross-section-rules)
- [TLS](#tls)
- [External services and Compose profiles](#external-services-and-compose-profiles)

## Where to change settings

For the normal personal-library installation, copy the three local templates as described in [Installation](installation.md#step-2-choose-your-settings). The examples contain no secret values. No edits are necessary if you accept the defaults.

| File | Purpose | Common changes |
|---|---|---|
| `deploy/.env` | Host-side choices | Published ports, chosen application YAML, TLS directory |
| `deploy/config/booeluo.local.yaml` | Application settings | Login policy, storage limits, internal service connections, optional AI |
| `deploy/compose.override.yaml` | Container mounts | Web build, certificates, service secrets; normally keep the library template unchanged |
| `deploy/secrets/` | Private credential files | Generated passwords and login tokens; never commit them |
| `deploy/config/providers.local.yaml` | Future provider configuration | Connection and model routing, copied from the reference example only when deployment support is ready |

### Example: change the browser port

Open `deploy/.env` and change `BOOELUO_API_HOST_PORT=8080` to `BOOELUO_API_HOST_PORT=8090`. Start or recreate the API with the same local configuration and open https://127.0.0.1:8090. Do not change the internal API listen port or the database hostnames.

### Example: allow administrator sign-in

Open `deploy/config/booeluo.local.yaml` and change only `api.session.allow_admin` from `false` to `true`. Recreate the API with the same Compose files; use the private admin token to sign in. The default client token is sufficient for normal library use. Keep secure cookies enabled.

### Example: image upload limits

The normal limit is 16 MiB and 16,777,216 pixels. The API upload limit, security-gate limit, scanner stream limit, decoder bounds and worker input limit must remain compatible. Do not increase just the API limit; see the role settings and [Cross-section rules](#cross-section-rules). Large-image support should be planned, not achieved by bypassing the scanner.

### AI provider and writeback status

The standard installation intentionally leaves `providers.config_file` empty. Actual provider-backed execution still uses a mandatory external campaign ledger; the current scratch images do not include its Python runtime. The native ledger schema is not yet a wired replacement. There is no complete supported one-click AI deployment or Web UI provider setup at present.

The [provider reference template](../deploy/config/providers.example.yaml) contains the reviewed OpenRouter connection and model defaults. It is not loaded automatically. The model and routing values are tied to reviewed immutable profiles: arbitrary replacement models may fail startup checks. Price values are the repository's recorded snapshot, not a current price quote. When the deployment path is ready, the local provider file and key must be mounted into the API and provider workers, and the budget ledger must be operational. Do not enable the commented provider path simply by adding a key.

The reviewed paid text-reranker alternative is:

```yaml
rerank:
  id: or-qwen3-rerank-8b-zdr-v1
  model: qwen/qwen3-reranker-8b
  routing:
    only: [fireworks, primeintellect]
    data_collection: deny
    zdr: true
  prices:
    prompt_per_m: "0.20"
    snapshot: openrouter-2026-12-07
```

The provider file is a reference for configuration and development, not permission to spend money or transfer images. Keep external image transfer opt-in. Automatic AI tag writeback is off by default; do not bypass the production send restriction or guard.

### Root configuration preview

The version-2 root configuration example is a preview for the read-only `booeluoctl config`, `validate` and `plan` commands. It does not replace the live Compose installation settings yet. See [ADR 0002](adr/0002-root-config-w1-slice.md).

## How configuration is loaded

- The file is decoded strictly: unknown keys, multiple YAML documents and files over 1 MiB are rejected.
- Built-in defaults apply to keys the file leaves out; they are listed in the tables below. Connection settings (host, database, user, URL, passwords, API principals) have no defaults and must be configured.
- Every key listed below can be overridden with an environment variable named `BOOELUO_` plus the upper-cased path, for example `BOOELUO_POSTGRES_HOST`, `BOOELUO_WORKER_CONCURRENCY` or `BOOELUO_API_SSE_MAX_DURATION`. Durations use Go syntax (`30s`, `5m`), lists are comma-separated (`BOOELUO_API_UPLOADS_ALLOWED_FORMATS=png,jpeg`). The API principal list itself is YAML only; each principal's token can be overridden with `BOOELUO_API_PRINCIPAL_<NAME>_TOKEN_FILE` or `BOOELUO_API_PRINCIPAL_<NAME>_TOKEN` (name upper-cased).
- A variable that is set but empty is an error, so a typo cannot silently fall back to a default.
- Each role resolves and validates only what it needs. `api`, `coordinator` and `migrate` use PostgreSQL; `outbox` and `worker-embedding` use PostgreSQL and NATS; `worker-ingestion` and `worker-metadata` use PostgreSQL, NATS and the Booru HTTP client (`booru:`); `migrate -provision-nats` also loads NATS. Role sections (`outbox:`, `coordinator:`, `worker:`, `ingestion:`, `metadata:`, `api:`, and `health:` for the roles without an HTTP API) are validated only for the roles that use them, so one shared file can hold all of them.
- All validation errors are reported together at startup, and the process exits non-zero.

## Local Compose files

Three git-ignored files customize the Compose stack; each has a committed template:

| File (template) | Holds | Not for |
|---|---|---|
| `deploy/.env` ([deploy/.env.example](../deploy/.env.example)) | Compose-level knobs only: `BOOELUO_CONFIG_FILE`, `BOOELUO_IMAGE_TAG`, `BOOELUO_API_HOST_PORT`, `BOOELUO_POSTGRES_HOST_PORT`, `BOOELUO_BOORU_POSTGRES_HOST_PORT`, `BOOELUO_NATS_HOST_PORT`, `BOOELUO_FIXTURE_DIR`, `BOOELUO_FIXTURE_REF`, `BOOELUO_TLS_DIR`, `COMPOSE_PROFILES`, `BOOELUO_MIGRATE_CREATE_SCHEMA`, `BOOELUO_MIGRATE_POSTGRES_USER`, `BOOELUO_POSTGRES_ADMIN_USER`, `BOOELUO_POSTGRES_SCHEMA`, `BOOELUO_INGESTION_HEALTH_ADDRESS`, `BOOELUO_METADATA_HEALTH_ADDRESS` | secrets, application settings |
| `deploy/config/booeluo.local.yaml` ([booeluo.local.example.yaml](../deploy/config/booeluo.local.example.yaml)) | application settings (the YAML file of this page), selected with `BOOELUO_CONFIG_FILE=./config/booeluo.local.yaml` in `deploy/.env` | secret values |
| `deploy/compose.override.yaml` ([compose.override.example.yaml](../deploy/compose.override.example.yaml)) | structural Compose changes: extra mounts (a secret directory, a TLS directory), extra environment of a service | settings that fit the two files above |

Compose reads `deploy/.env` by itself because `deploy/` is the project directory of `-f deploy/compose.yaml`; relative paths in it resolve against `deploy/`. The Makefile adds `-f deploy/compose.override.yaml` to every compose command when the file exists; direct `podman compose` / `docker compose` calls must pass it explicitly. The acceptance runner (`tests/acceptance/stack.sh`) ignores `deploy/.env`.

Override merge rules ([Compose merge reference](https://docs.docker.com/reference/compose-file/merge/)): mappings such as `environment:` merge key by key; `volumes:` and `secrets:` entries merge by container target (same target replaces, others are appended) and `ports:` by host IP, published port, target and protocol; other lists are appended. To replace a whole list, tag it with `!override` (`!reset` removes it). Both tags need Docker Compose v2.24.4 or later as the provider (it bundles compose-go v2.0.0-rc.3, which introduced `!override`).

Precedence, highest first:

1. variables of the invoking shell (Compose interpolation and the `BOOELUO_*` pass-through variables),
2. `deploy/.env`,
3. the YAML configuration file,
4. built-in defaults.

Within the application configuration (items 1 to 3), a role's `<module>.postgres` settings and `BOOELUO_<MODULE>_POSTGRES_*` variables outrank the top-level `postgres` settings and `BOOELUO_POSTGRES_*` variables; see [Module overrides](#module-overrides-modulepostgres).

Within one secret setting a file always wins over a direct value (see below). A Makefile variable given on the command line (`make compose-up COMPOSE_PROFILES=`) is an environment variable of the compose process and therefore beats `deploy/.env`; note that the Makefile sets `COMPOSE_PROFILES=bundled` by default.

## Secrets

Every secret setting accepts both a **file** and a **direct value**:

| Secret | File (recommended) | Direct value | Directory |
|---|---|---|---|
| PostgreSQL password | `postgres.password_file` / `BOOELUO_POSTGRES_PASSWORD_FILE` | `postgres.password` / `BOOELUO_POSTGRES_PASSWORD` | `password` of `postgres.cnpg_secret_dir` (lowest, see below) |
| NATS password | `nats.password_file` / `BOOELUO_NATS_PASSWORD_FILE` | `nats.password` / `BOOELUO_NATS_PASSWORD` | |
| API bearer token | `api.principals[].token_file` / `BOOELUO_API_PRINCIPAL_<NAME>_TOKEN_FILE` | `api.principals[].token` / `BOOELUO_API_PRINCIPAL_<NAME>_TOKEN` | |
| PostgreSQL CA, client certificate, client key | `postgres.sslrootcert`, `sslcert`, `sslkey` / `BOOELUO_POSTGRES_SSLROOTCERT`, `_SSLCERT`, `_SSLKEY` | `postgres.sslrootcert_pem`, `sslcert_pem`, `sslkey_pem` / `BOOELUO_POSTGRES_SSLROOTCERT_PEM`, `_SSLCERT_PEM`, `_SSLKEY_PEM` | `ca.crt`, `tls.crt`, `tls.key` of `postgres.tls_dir` / `BOOELUO_POSTGRES_TLS_DIR` |
| NATS CA, client certificate, client key | `nats.tls.ca_file`, `cert_file`, `key_file` / `BOOELUO_NATS_TLS_CA_FILE`, `_CERT_FILE`, `_KEY_FILE` | `nats.tls.ca`, `cert`, `key` / `BOOELUO_NATS_TLS_CA`, `_CERT`, `_KEY` | `ca.crt`, `tls.crt`, `tls.key` of `nats.tls.dir` / `BOOELUO_NATS_TLS_DIR` |
| API listener certificate and key | `api.tls.cert_file`, `key_file` / `BOOELUO_API_TLS_CERT_FILE`, `_KEY_FILE` | `api.tls.cert`, `key` / `BOOELUO_API_TLS_CERT`, `_KEY` | `tls.crt`, `tls.key` of `api.tls.dir` / `BOOELUO_API_TLS_DIR` |

Rules (implemented once, in `internal/core/secrets`, for every setting and for future integrations):

- **File > directory key > direct value.** When more than one source is configured, the higher one is used and the role logs one warning at startup naming the setting and the sources (`postgres.password: file and direct value are both configured; using the file`), never a value. Within each kind, the environment variable replaces the YAML key.
- **Recommended:** files (Compose secrets under `/run/secrets/`, mounted directories) or values injected into the environment by an external secret store. Direct values in YAML are accepted but should not hold real secrets; the examples in this repository never do.
- **Environment values are not private.** A secret passed as an environment variable (direct passwords, tokens, inline PEM such as `BOOELUO_POSTGRES_SSLKEY_PEM`, `BOOELUO_NATS_TLS_KEY`, `BOOELUO_API_TLS_KEY`) is visible to anyone who can run `podman inspect` / `docker inspect` on the container, read `/proc/<pid>/environ` of the process (same user or root), or see the output of `compose config`, and it is inherited by child processes. Use files or secret directories for private keys and long-lived credentials; keep environment values for short-lived or low-impact settings.
- Passwords and tokens are single-line values: one trailing newline (`\n` or `\r\n`) is removed, anything else multi-line, empty or containing NUL is rejected; at most 4 KiB. TLS material is PEM text (surrounding whitespace trimmed, at least one PEM block, at most 1 MiB); private keys must be unencrypted. CA bundles must parse and certificate and key must match, checked at startup.
- Secret files and secret-directory keys must be regular files: they are opened non-blocking (`O_NONBLOCK`) and the opened descriptor is checked, so a FIFO, socket or device is rejected without blocking. The YAML configuration file is read the same way. A variable that is set but empty is an error.
- Secret values never appear in errors, warnings, logs, `%v` output or JSON.
- Everything is read once at startup (restart a role to pick up a rotated secret). Exception: when all PostgreSQL TLS material comes from plain files, the paths are handed to the PostgreSQL driver, which re-reads the client certificate for every new connection.

### Secret directories

A secret directory has one file per key. That is what a Compose bind mount of a directory provides, and it is also the layout of a mounted Kubernetes Secret, including the `..data` indirection (`password -> ..data/password`, `..data -> ..<timestamp>/`). Reads are confined to the directory (Go `os.Root`): symbolic links are followed only while they stay inside it, the final target must be a regular file, and keys are plain file names (no `/`, no leading dot, so `..data` itself can never be requested). A link that escapes the directory is an error.

**CloudNativePG-style application secret** (`postgres.cnpg_secret_dir` / `BOOELUO_POSTGRES_CNPG_SECRET_DIR`). CloudNativePG writes these keys into its `<cluster>-app` secret (type `kubernetes.io/basic-auth`): `username`, `user`, `password`, `dbname`, `host`, `port`, `pgpass`, `uri`, `jdbc-uri`, `fqdn-uri`, `fqdn-jdbc-uri` (source: [CloudNativePG, Connecting from an application](https://cloudnative-pg.io/docs/current/applications) and `CreateSecret` in [pkg/specs/secrets.go](https://github.com/cloudnative-pg/cloudnative-pg/blob/main/pkg/specs/secrets.go)). booeluo reads `username` (or `user`), `password`, `host`, `port` and `dbname`; `username` and `password` are required, the others optional, other keys are ignored. They fill `postgres.user`, `password`, `host`, `port` and `database` **only where these are not set explicitly**:

| Setting | Precedence (highest first) |
|---|---|
| host, port, database, user | `BOOELUO_POSTGRES_*` > YAML key > secret directory > default (port 5432) |
| password | password file (env > YAML) > direct password (env > YAML) > secret directory |

A role's `<module>.postgres` block takes precedence over all of these per setting and replaces the credential and TLS groups as a whole; see [Module overrides](#module-overrides-modulepostgres).

A key present in the YAML file counts as explicit even when it equals the default (`port: 5432`).

> **Compose:** the default stack sets these settings explicitly, so mounting a directory alone does not change the connection. [deploy/config/booeluo.compose.yaml](../deploy/config/booeluo.compose.yaml) sets `postgres.host`, `port`, `database` and `user`, and `deploy/compose.yaml` sets `BOOELUO_POSTGRES_PASSWORD_FILE` to the Compose secret. To take the connection from the directory, (1) use a local configuration without those four keys (copy [booeluo.local.example.yaml](../deploy/config/booeluo.local.example.yaml) to `deploy/config/booeluo.local.yaml`, delete them, and select it with `BOOELUO_CONFIG_FILE=./config/booeluo.local.yaml` in `deploy/.env`) or set `BOOELUO_POSTGRES_HOST`/`_PORT`/`_DATABASE`/`_USER` to the directory's values, and (2) point `BOOELUO_POSTGRES_PASSWORD_FILE` at the directory's `password` file in the override, as [compose.override.example.yaml](../deploy/compose.override.example.yaml) does. Any `BOOELUO_POSTGRES_HOST`/`_PORT`/`_DATABASE`/`_USER` in your shell or `deploy/.env` is passed through and wins too.

**TLS directory** (`postgres.tls_dir`, `nats.tls.dir`, `api.tls.dir`): the keys of a `kubernetes.io/tls` Secret, `tls.crt` and `tls.key` ([Kubernetes TLS Secrets](https://kubernetes.io/docs/concepts/configuration/secret/#tls-secrets)), plus `ca.crt` as used by cert-manager and CloudNativePG CA secrets. Each key is optional and is resolved per item: the directory must contain at least one key the setting uses, and certificate and key must be present together in the final result, so a directory with only `tls.crt` is fine when `key_file` (or the inline key) supplies the key. The api uses only `tls.crt` and `tls.key`; a directory with only `ca.crt` is rejected for the api with a clear error. Per item, the `*_file` setting wins over the directory key, which wins over inline PEM.

Compose example (directories exported from such Secrets, or created by hand):

```yaml
# deploy/compose.override.yaml (excerpt; see compose.override.example.yaml)
services:
  api:
    volumes:
      - /srv/booeluo/postgres-app:/run/secrets/postgres-app:ro   # username, password, host, port, dbname
      - /srv/booeluo/api-tls:/run/secrets/api-tls:ro             # tls.crt, tls.key
    environment:
      BOOELUO_POSTGRES_CNPG_SECRET_DIR: /run/secrets/postgres-app
      BOOELUO_POSTGRES_PASSWORD_FILE: /run/secrets/postgres-app/password
      BOOELUO_API_TLS_DIR: /run/secrets/api-tls
```

Single files can also be Compose secrets (`secrets:` with `file:`), mounted at `/run/secrets/<name>` and referenced by a `*_FILE` variable, as the passwords and tokens are by default. The directory layout matches what CloudNativePG/Kubernetes mount, but no Kubernetes manifests are provided: the supported deployment is Compose.

### Local secret files

Processing PostgreSQL credentials are three separate files ([operations.md](operations.md#processing-database-roles)): `postgres_password` (the bundled server's administrator, used only by the server and the provisioning step), `postgres_migrator_password` (`migrate`, role `booeluo_migrator`) and `postgres_app_password` (`api`, `coordinator`, `outbox`, `worker-embedding`, `worker-ingestion`, `worker-metadata`, role `booeluo_app`). `make bootstrap` and `make processing-db-secrets` (also run by `make processing-db-provision` and, with the Make fragment, by `make compose-up`) create the two role files add-only. Compose mounts each container's own file at `/run/secrets/postgres_password`, which is why the mounted configuration uses that path with `user: booeluo_app`; `migrate` overrides the user with `BOOELUO_MIGRATE_POSTGRES_USER` (default `booeluo_migrator`). `BOOELUO_POSTGRES_USER` (passed to the long-running roles) and `BOOELUO_MIGRATE_POSTGRES_USER` also name the roles that provisioning creates; `BOOELUO_POSTGRES_ADMIN_USER` (default `booeluo_processing`) names the administrator it logs in as.

`make secrets-init` creates `deploy/secrets/postgres_password`, `postgres_migrator_password`, `postgres_app_password`, `nats_password`, `api_admin_token` and `api_client_token` (48 characters each) with random alphanumeric values (starting with a letter, as NATS variable resolution requires). It never overwrites an existing file. The directory is made private to your user, while the files are world-readable so the container users can read the bind-mounted secrets. Only the `*.example` templates in that directory are committed. The Booru secrets are created separately by `make booru-secrets-init` ([booru.md](booru.md#secrets)).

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
| `sslrootcert`, `sslcert`, `sslkey` | empty | files; see [TLS](#postgresql) |
| `sslrootcert_pem`, `sslcert_pem`, `sslkey_pem`, `tls_dir` | empty | inline PEM / TLS directory; see [Secrets](#secrets) |
| `max_conns` | `10` | 1 .. 100 |
| `password_file`, `password` | none | see [Secrets](#secrets) |
| `cnpg_secret_dir` | empty | CloudNativePG-style secret directory; see [Secret directories](#secret-directories) |

#### Database schema

`postgres.schema` (`BOOELUO_POSTGRES_SCHEMA`) selects the PostgreSQL schema (namespace) that holds the processing tables and the `schema_migrations` history. Every role connects with the search path `"<schema>", public`: the schema first, quoted, then `public`, where the `pgvector` extension lives (just `public` for the default). This connection setting overrides any database or role default (`ALTER ROLE ... SET search_path`, the server's `"$user", public`). The name is validated strictly (lowercase letters, digits and `_`, at most 63 bytes, not a system schema), so it never needs quoting rules and is never interpolated as raw SQL. The setting applies to every role that uses PostgreSQL, which are all of them today; set the same value for `migrate` and the roles of one environment.

Sharing one database across environments: give each environment its own schema (for example `booeluo_dev` and `booeluo_staging`) with the same database and user, or different users. Each schema has its own tables, migration history, jobs, outbox and embeddings; nothing is visible across schemas. What is shared:

- the `vector` extension in `public` (created once per database by the first `migrate`);
- the migration advisory lock, which is database-wide, so `migrate` runs of different schemas run one after the other;
- connection limits, resources and backups of the database. The JetStream streams are not separated by schema: environments sharing a database still need separate NATS servers (or accounts).

A missing schema is never silently replaced by `public` (PostgreSQL itself skips missing schemas, and schemas the user has no `USAGE` on, on the search path): `migrate` fails with exit status 1, `migrate -verify` and role startup fail, and the `schema` health check reports `schema_missing`. Create the schema beforehand (`make processing-db-provision` with `BOOELUO_POSTGRES_SCHEMA=booeluo_staging` creates it owned by the migration role, or `CREATE SCHEMA booeluo_staging AUTHORIZATION booeluo_migrator;`) or run `migrate -create-schema` once (see [operations.md](operations.md#database-migrations)).

Required privileges:

| Who | Needs |
|---|---|
| `migrate` | `CREATE` on the database for `-create-schema` (only when the schema is missing); `USAGE` and `CREATE` on the schema (owning it is simplest); once per database, the right to create the `vector` extension in `public` (see below) |
| long-running roles (`api`, `coordinator`, `outbox`, `worker-embedding`, `worker-ingestion`, `worker-metadata`) | `USAGE` on the schema and on `public`; `SELECT`, `INSERT`, `UPDATE`, `DELETE` on its tables and `USAGE` on its sequences. No DDL, no `TRUNCATE`, no ownership. |

Compose provisions exactly this: the migration role `booeluo_migrator` (no superuser) owns the schema objects, and the runtime role `booeluo_app` gets the role privileges through default privileges of the migration role, so later migrations need no manual grants (see [operations.md](operations.md#processing-database-roles)).

pgvector: migration `0001_init` runs `CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA public` in every schema it migrates. Once the extension exists this is a no-op, but the first run needs the right to create the extension and `CREATE` on `public`. Since PostgreSQL 15, ordinary roles no longer have `CREATE` on `public` by default, so an administrator creates the extension beforehand: `CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA public;` (in Compose the provisioning step does).

A failed `migrate -create-schema` run can leave the newly created schema empty (the schema is created before the migrations run, and a failing migration rolls back only its own transaction). That is harmless: a retry finds the schema, uses it as is and applies the migrations.

#### Module overrides (`<module>.postgres`)

The top-level `postgres` block is the shared Processing baseline and keeps its resolution unchanged. A role may refine it with its own optional block; each role reads only its own block and its own `BOOELUO_<MODULE>_POSTGRES_*` variables:

| Block | Role | Environment variables |
|---|---|---|
| `api.postgres` | `api` | `BOOELUO_API_POSTGRES_*` |
| `coordinator.postgres` | `coordinator` | `BOOELUO_COORDINATOR_POSTGRES_*` |
| `outbox.postgres` | `outbox` | `BOOELUO_OUTBOX_POSTGRES_*` |
| `embedding.postgres` | `worker-embedding` | `BOOELUO_EMBEDDING_POSTGRES_*` |
| `ingestion.postgres` | `worker-ingestion` | `BOOELUO_INGESTION_POSTGRES_*` |
| `metadata.postgres` | `worker-metadata` | `BOOELUO_METADATA_POSTGRES_*` |
| `booru.postgres` | none (Moebooru's own database, deployment layer only) | `BOOELUO_BOORU_POSTGRES_*` (never read by a role) |

`migrate` has no block: it always uses the top-level `postgres` settings, with its own fixed pool of 2 connections (`postgres.max_conns` sizes only the long-running roles' pools).

A block accepts every key of `postgres` (`host`, `port`, `database`, `user`, `schema`, `sslmode`, `sslrootcert`, `sslrootcert_pem`, `sslcert`, `sslcert_pem`, `sslkey`, `sslkey_pem`, `tls_dir`, `max_conns`, `password_file`, `password`, `cnpg_secret_dir`); the variable is the upper-cased key, for example `BOOELUO_API_POSTGRES_MAX_CONNS`, `BOOELUO_EMBEDDING_POSTGRES_HOST`, `BOOELUO_API_POSTGRES_PASSWORD_FILE` or `BOOELUO_API_POSTGRES_SSLKEY_PEM`. A missing block, `{}` and a `postgres:` key with no value are the same: the role resolves exactly as without overrides. A key that is present is explicit even with a zero or default value (`port: 5432`); an explicit empty value (`host: ""`, `host:` with no value) or a set but empty variable is an error naming the module setting (`api.postgres.host is set but empty`), and so is an invalid value (`api.postgres.port "0" must be an integer between 1 and 65535`).

Precedence per setting for a role with a block, highest first:

| Setting | Precedence (highest first) |
|---|---|
| host, port, database, user | `BOOELUO_<MODULE>_POSTGRES_*` > `<module>.postgres.*` > `<module>.postgres.cnpg_secret_dir` > the resolved baseline (`BOOELUO_POSTGRES_*` > `postgres.*` > `postgres.cnpg_secret_dir` > default) |
| schema, sslmode, max_conns | `BOOELUO_<MODULE>_POSTGRES_*` > `<module>.postgres.*` > the resolved baseline (`BOOELUO_POSTGRES_*` > `postgres.*` > default) |
| credential group: password, password_file, cnpg_secret_dir | if the block sets any of them (YAML or variable): only the module's own sources, password file > direct password (variable over YAML in each) > the module's secret directory; otherwise the baseline's credentials unchanged |
| TLS group: sslrootcert, sslcert, sslkey, their `_pem` forms, tls_dir | if the block sets any of them: only the module's own TLS settings (file > directory key > inline); otherwise the baseline's TLS material unchanged |

Module YAML therefore outranks a baseline environment variable (the more specific scope wins): with `api.postgres.max_conns: 20` and `BOOELUO_POSTGRES_MAX_CONNS=7` the api uses 20 and every other role 7.

Rules:

- **Groups are replaced whole.** When a block sets any credential (or TLS) setting, no baseline source of that group is resolved or read: not `postgres.password_file`, `BOOELUO_POSTGRES_PASSWORD`, `postgres.cnpg_secret_dir`, nor the baseline TLS files, inline PEM or directory. Secrets of different scopes are never mixed. If the baseline takes host, port, user or database only from `postgres.cnpg_secret_dir`, a block that replaces the credential group must set those itself (and `postgres.database` must then be set explicitly); the loader says so.
- **Client certificates are bound to their target.** A block that changes host, port, database or user while inheriting the baseline client certificate and key is rejected; set the block's own TLS settings (a CA alone is enough when no client certificate is wanted). An inherited CA is fine.
- **Same logical database.** Every Processing role and `migrate` use the same logical writable database and schema. A block's `database` (also from its secret directory) and `schema` must equal the baseline's, otherwise startup fails (`api.postgres.database "x" must equal postgres.database "y"`). A different host or port may be an alias or proxy of the same database; the loader cannot prove that two endpoints reach the same database, so keep them pointing at the same server. `BOOELUO_POSTGRES_SCHEMA` still applies to every role.
- Validation runs on the role's effective settings: the worker rule `max_conns >= 2 x worker.concurrency + 1` uses the effective value and names `embedding.postgres.max_conns` when the block set it (for worker-ingestion: `ingestion.worker.concurrency` and `ingestion.postgres.max_conns`; for worker-metadata: `metadata.worker.concurrency` and `metadata.postgres.max_conns`).
- Warnings name the module setting (`api.postgres.password: file and direct value are both configured; using the file`).

**`booru.postgres`** configures Moebooru's own database for the deployment/native-configuration layer; no Go role opens a pool with it. Every role only checks its shape (no empty values, well-formed literals) and never looks up its variables or reads its secret files or directories. It inherits only endpoint settings from the baseline: `host`, `port`, `sslmode`, and (unless it sets any TLS setting) the baseline's `sslrootcert` path and inline `sslrootcert_pem`. It never inherits `user`, `database`, `schema`, `max_conns`, the credential group, `tls_dir` or a client certificate/key; `database`, `user` and a password source are required. The resolver is `config.ResolveBooruPostgres`.

**Diagnostics.** Every role accepts `-print-config`: it loads and validates the configuration for its role, prints the effective settings (YAML) and exits 0 without connecting to anything. PostgreSQL settings are printed per setting with their source: `default`, `yaml:<path>`, `env:<NAME>`, `cnpg:<dir>` or `inherited:postgres.<field>` (a block left the setting to the baseline). Secret values are never printed (`[REDACTED]`). At startup each role logs one `postgres configuration` line with the effective host, port, database, schema, user, sslmode, max_conns and their sources.

```yaml
# Independent pool sizes, one shared database
postgres:
  host: postgres
  database: booeluo_processing
  user: booeluo_app
  password_file: /run/secrets/postgres_password
api:
  postgres:
    max_conns: 20
embedding:
  postgres:
    max_conns: 5
    user: booeluo_embedding                          # its own role ...
    password_file: /run/secrets/embedding_password   # ... and credentials
```

### `nats`

| Key | Default | Notes |
|---|---|---|
| `url` | none | `nats://host:port` or `tls://host:port`; credentials in the URL are rejected |
| `user` | none | identifier |
| `password_file`, `password` | none | see [Secrets](#secrets) |
| `tls.ca_file`, `tls.cert_file`, `tls.key_file`, `tls.server_name` | empty | see [TLS](#nats) |
| `tls.ca`, `tls.cert`, `tls.key`, `tls.dir` | empty | inline PEM / TLS directory; see [Secrets](#secrets) |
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

### `ingestion` (worker-ingestion role only)

The storage ingestion worker (Compose service `worker-ingestion`, profile `ingestion`): it uploads storage-plan inputs to the Booru, reads them back and binds them ([booru.md](booru.md#storage-ingestion)). It also requires the [`booru`](#booru-roles-that-require-the-booru) client block, PostgreSQL and NATS; its own PostgreSQL refinement is `ingestion.postgres` ([Module overrides](#module-overrides-modulepostgres)). Every other role ignores the section, and worker-ingestion ignores the `worker` section.

`ingestion.worker` has the keys, bounds and rules of [`worker`](#worker-worker-embedding-role-only) (same JetStream consumer contract), reported as `ingestion.worker.*`, with these differences: `staging_root` is **required** (the staging volume, read-only), `fixture_root` is unused (accepted and ignored), `handler_timeout` defaults to `6m` because one attempt may upload (`booru.http.upload_timeout`, default 5m) and then read the post and its original back (`booru.http.request_timeout`, default 30s), and `retry_backoff_base` defaults to `30s` to space out transient Booru failures. An uncertain upload may be re-sent only after `booru.http.upload_timeout` + `visibility_window`; the attempt that finds it not yet allowed (`booru_reconcile_wait`) asks the runtime to retry no earlier than that (the retry delay is max(backoff, remaining wait + 1s), capped at 24h), so `retry_backoff_*` no longer has to be sized to that wait. Attempt budget: each send costs at most three of the step's 8 attempts (send, one wait, re-send), so `max_sends` above 3 can end with `attempts_exhausted` (unresolved) instead of the send limit; the wait itself adds up to `upload_timeout` + `visibility_window` of latency per uncertain send, independent of `max_attempts`.

| Key | Environment | Default | Allowed |
|---|---|---|---|
| `worker.concurrency` | `BOOELUO_INGESTION_WORKER_CONCURRENCY` | `1` | 1 .. 64 |
| `worker.lease_duration` | `BOOELUO_INGESTION_WORKER_LEASE_DURATION` | `30s` | 5s .. 10m |
| `worker.renew_interval` | `BOOELUO_INGESTION_WORKER_RENEW_INTERVAL` | `10s` | 500ms .. 30s and at most `lease_duration` / 2 |
| `worker.handler_timeout` | `BOOELUO_INGESTION_WORKER_HANDLER_TIMEOUT` | `6m` | 1s .. 10m; must exceed `booru.http.upload_timeout` + `booru.http.request_timeout` |
| `worker.store_timeout` | `BOOELUO_INGESTION_WORKER_STORE_TIMEOUT` | `5s` | 500ms .. 1m; at most `lease_duration` − `renew_interval` |
| `worker.fetch_max_wait` | `BOOELUO_INGESTION_WORKER_FETCH_MAX_WAIT` | `10s` | 500ms .. 30s |
| `worker.nak_delay` | `BOOELUO_INGESTION_WORKER_NAK_DELAY` | `5s` | 100ms .. 5m |
| `worker.drain_deadline` | `BOOELUO_INGESTION_WORKER_DRAIN_DEADLINE` | `15s` | 1s .. 5m |
| `worker.retry_backoff_base` | `BOOELUO_INGESTION_WORKER_RETRY_BACKOFF_BASE` | `30s` | 100ms .. 1h (full jitter) |
| `worker.retry_backoff_max` | `BOOELUO_INGESTION_WORKER_RETRY_BACKOFF_MAX` | `5m` | `retry_backoff_base` .. 24h |
| `worker.staging_root` | `BOOELUO_INGESTION_WORKER_STAGING_ROOT` | none | **required**; the api's `api.uploads.staging_root` volume, mounted read-only |
| `worker.max_input_bytes` | `BOOELUO_INGESTION_WORKER_MAX_INPUT_BYTES` | `67108864` (64 MiB) | 1 .. 1 GiB per input read |
| `visibility_window` | `BOOELUO_INGESTION_VISIBILITY_WINDOW` | `30s` | 1s .. 10m; after an uncertain send, the post is only looked up until `booru.http.upload_timeout` + `visibility_window` after that send; then a tagless re-send of the identical bytes is allowed |
| `max_sends` | `BOOELUO_INGESTION_MAX_SENDS` | `3` | 1 .. 10 sends of one upload operation across all attempts; then the storage becomes `unresolved` |

Additional rules (reported for worker-ingestion):

- `ingestion.worker.fetch_max_wait` + `renew_interval` + `store_timeout` must be below 60s (the consumer's AckWait).
- `shutdown.timeout` must exceed `ingestion.worker.drain_deadline` + 2 × `ingestion.worker.store_timeout`.
- `postgres.max_conns` (or `ingestion.postgres.max_conns`) must be at least 2 × `ingestion.worker.concurrency` + 1.
- `booru.enabled` must be true (the role cannot run without the Booru).
- `ingestion.worker.handler_timeout` must exceed `booru.http.upload_timeout` + `booru.http.request_timeout` (checked by worker-ingestion at startup; it refuses to start otherwise): an attempt must have room to verify after a full-length upload.

The Compose configuration sets the whole section explicitly. The worker's loopback readiness address is `health.listen_address` (Compose: `127.0.0.1:9104`, `BOOELUO_INGESTION_HEALTH_ADDRESS`).

### `metadata` (worker-metadata role only)

The source metadata worker (Compose service `worker-metadata`, profile `metadata`): it reads the original metadata of stored posts through the Booru API and records versioned snapshots ([booru.md](booru.md#source-metadata)). It runs the `metadata` step of the plans `p1-storage-v2` and `p1-metadata-refresh-v1`. It also requires the [`booru`](#booru-roles-that-require-the-booru) client block (read use only: it never uploads, edits or deletes), PostgreSQL and NATS; its own PostgreSQL refinement is `metadata.postgres` ([Module overrides](#module-overrides-modulepostgres)). Every other role ignores the section, and worker-metadata ignores the `worker` and `ingestion` sections.

`metadata.worker` has the keys, bounds and rules of [`worker`](#worker-worker-embedding-role-only) (same JetStream consumer contract), reported as `metadata.worker.*`, with these differences: `fixture_root`, `staging_root` and `max_input_bytes` are unused (accepted and ignored; the worker never reads image inputs and has no environment variable for them), and `retry_backoff_base` defaults to `30s` because a transient failure is usually an unreachable Booru: the step's 6 attempts should span an outage of minutes instead of being spent within seconds (the backoff uses full jitter, so this is an average, not a guaranteed minimum; a job whose attempts ran out during a long outage is recovered with `POST /v1/jobs/{id}/retry` or a metadata refresh — storage is never affected).

| Key | Environment | Default | Allowed |
|---|---|---|---|
| `worker.concurrency` | `BOOELUO_METADATA_WORKER_CONCURRENCY` | `1` | 1 .. 64 |
| `worker.lease_duration` | `BOOELUO_METADATA_WORKER_LEASE_DURATION` | `30s` | 5s .. 10m |
| `worker.renew_interval` | `BOOELUO_METADATA_WORKER_RENEW_INTERVAL` | `10s` | 500ms .. 30s and at most `lease_duration` / 2 |
| `worker.handler_timeout` | `BOOELUO_METADATA_WORKER_HANDLER_TIMEOUT` | `2m` | 1s .. 10m; must exceed `booru.http.request_timeout` + 2 × `metadata.worker.store_timeout` |
| `worker.store_timeout` | `BOOELUO_METADATA_WORKER_STORE_TIMEOUT` | `5s` | 500ms .. 1m; at most `lease_duration` − `renew_interval` |
| `worker.fetch_max_wait` | `BOOELUO_METADATA_WORKER_FETCH_MAX_WAIT` | `10s` | 500ms .. 30s |
| `worker.nak_delay` | `BOOELUO_METADATA_WORKER_NAK_DELAY` | `5s` | 100ms .. 5m |
| `worker.drain_deadline` | `BOOELUO_METADATA_WORKER_DRAIN_DEADLINE` | `15s` | 1s .. 5m |
| `worker.retry_backoff_base` | `BOOELUO_METADATA_WORKER_RETRY_BACKOFF_BASE` | `30s` | 100ms .. 1h (full jitter) |
| `worker.retry_backoff_max` | `BOOELUO_METADATA_WORKER_RETRY_BACKOFF_MAX` | `5m` | `retry_backoff_base` .. 24h |

Additional rules (reported for worker-metadata):

- `metadata.worker.fetch_max_wait` + `renew_interval` + `store_timeout` must be below 60s (the consumer's AckWait).
- `shutdown.timeout` must exceed `metadata.worker.drain_deadline` + 2 × `metadata.worker.store_timeout`.
- `postgres.max_conns` (or `metadata.postgres.max_conns`) must be at least 2 × `metadata.worker.concurrency` + 1.
- `booru.enabled` must be true (the role cannot run without the Booru).
- `metadata.worker.handler_timeout` must exceed `booru.http.request_timeout` + 2 × `metadata.worker.store_timeout` (configuration error, also checked by worker-metadata at startup): an attempt reads its stored binding, reads the post with its tag types in one bounded request and may record a failure before the commit.

The Compose configuration sets the whole section explicitly. The worker's loopback readiness address is `health.listen_address` (Compose: `127.0.0.1:9105`, `BOOELUO_METADATA_HEALTH_ADDRESS`).

### `health`

| Key | Roles | Default | Allowed |
|---|---|---|---|
| `listen_address` | coordinator, outbox, worker-embedding, worker-ingestion, worker-metadata | empty (disabled) | loopback `host:port` only: `127.0.0.0/8`, `::1` or `localhost`, port 1..65535 |
| `heartbeat_interval` | api, coordinator, outbox, worker-embedding, worker-ingestion, worker-metadata | `10s` | 1s .. 5m |
| `stale_after` | same | 3 × `heartbeat_interval` | 2 × `heartbeat_interval` .. 1h |
| `retention` | same (applied by the coordinator) | `24h` | 10m .. 30d, at least 2 × `stale_after` |
| `instance_label` | same | empty | `^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$` |

`listen_address` is a small HTTP listener with `GET /health/live` (200 while the role's main loop makes progress, independent of dependencies) and `GET /health/ready` (200 when the role is live and its dependencies are available; otherwise 503 with the name of the failed check; cached for one second). The exact conditions per role are in [operations.md](operations.md#health-and-metrics). It exists for the container health check: `<role> -healthcheck` loads the same configuration, probes this endpoint and exits 0 or 1. The endpoints are unauthenticated, so non-loopback addresses are rejected. The api ignores this key; its `-healthcheck` probes `/health/ready` on its own `api.listen_address`. Compose sets `BOOELUO_HEALTH_LISTEN_ADDRESS` per role (127.0.0.1:9101 coordinator, :9102 outbox, :9103 worker-embedding, :9104 worker-ingestion, :9105 worker-metadata); processes that share a network namespace need distinct ports.

The other keys configure the heartbeat every long-running role records in PostgreSQL for the admin view `GET /v1/system/health` (see [operations.md](operations.md#system-health-view)): how often (`heartbeat_interval`), when an instance that stopped refreshing is shown as stale (`stale_after`, recorded with each row, so roles may use different values), how long rows of stopped and stale instances are kept (`retention`; the coordinator deletes older rows) and an optional label shown with the instance (`instance_label`; host names are never recorded, the instance ID is a random UUID). Environment overrides: `BOOELUO_HEALTH_HEARTBEAT_INTERVAL`, `BOOELUO_HEALTH_STALE_AFTER`, `BOOELUO_HEALTH_RETENTION`, `BOOELUO_HEALTH_INSTANCE_LABEL`. `migrate` ignores the section.

### `api` (api role only)

| Key | Default | Allowed |
|---|---|---|
| `listen_address` | `127.0.0.1:8080` | Compose sets `0.0.0.0:8080` inside the container |
| `principals` | none | 1 .. 32 entries of `name` (`^[a-z][a-z0-9_]{0,31}$`), `role` (`client` or `admin`), `token_file` (recommended) or `token` |
| `tls.cert_file`, `tls.key_file` | empty | see [TLS](#api-listener) |
| `tls.cert`, `tls.key`, `tls.dir` | empty | inline PEM / TLS directory; see [Secrets](#secrets) |
| `max_body_bytes` | `16384` | 1 KiB .. 1 MiB per JSON request body |
| `read_header_timeout` | `5s` | 1s .. 1m, at most `read_timeout` |
| `read_timeout` | `15s` | 1s .. 5m; also bounds upload bodies |
| `write_timeout` | `30s` | 1s .. 5m; lifted for SSE streams |
| `idle_timeout` | `1m` | 1s .. 10m |
| `metadata_stale_after` | `720h` (30 days) | 1m .. 87600h; source metadata whose last successful observation is older is reported as `stale` in job snapshots (derived when read; nothing refreshes automatically — use `POST /v1/jobs/{id}/metadata/refresh`). Environment `BOOELUO_API_METADATA_STALE_AFTER`; Go duration syntax only (`720h`, not `30d`) |
| `metadata_refresh_min_interval` | `1m` | 0 .. 24h; per asset revision cooldown of a non-admin's `POST /v1/jobs/{id}/metadata/refresh`: a new refresh while the revision's last metadata attempt or refresh request is younger is `429 metadata_refresh_too_soon` with `Retry-After` (a key replay and an in-progress refresh are still returned). `0` disables it; admins are exempt. Environment `BOOELUO_API_METADATA_REFRESH_MIN_INTERVAL` |
| `request_timeout` | `10s` | 1s .. 2m, below `write_timeout` |
| `default_page_size` | `20` | 1 .. `max_page_size` |
| `max_page_size` | `100` | 1 .. 500 |
| `sse.poll_interval` | `1s` | 100ms .. 30s database polling per stream |
| `sse.keepalive_interval` | `15s` | 1s .. 5m and at least `sse.poll_interval` |
| `sse.max_duration` | `30m` | 1m .. 24h per stream |
| `sse.max_connections` | `64` | 1 .. 10000 concurrent streams |
| `sse.batch_size` | `100` | 1 .. 1000 events per poll |

Tokens must be 32 .. 1024 printable ASCII characters and unique per principal. A `client` submits and sees its own jobs; an `admin` sees all jobs and may call `/v1/workers`, `/v1/system/health` and `/metrics`.

#### `api.uploads`

Staged uploads (`POST /v1/uploads`) and the staging cleanup loop. See [architecture.md](architecture.md#staged-uploads) for the behaviour.

| Key | Default | Allowed |
|---|---|---|
| `default_plan` | `p0-embedding-v1` | plan of an upload without `?plan=`; the storage plans are selected explicitly with `?plan=p1-storage-v1` (storage only) or `?plan=p1-storage-v2` (storage, then source metadata; recommended for new storage uploads) (see `api/openapi.yaml`). `p1-metadata-refresh-v1` is never an upload plan: refresh jobs are created only by the refresh endpoint |
| `enabled` | `false` | the Compose configuration enables it |
| `staging_root` | empty | absolute, existing, writable directory; required when enabled |
| `max_bytes` | `16777216` (16 MiB) | 64 B .. 256 MiB per upload |
| `max_pixels` | `16777216` (4096²) | 1 .. 268435456 (2²⁸) |
| `allowed_formats` | `[png, jpeg, ppm]` | subset of `png`, `jpeg`, `ppm` |
| `quota_bytes` | `1073741824` (1 GiB) | `max_bytes` .. 1 TiB; finalized files plus uploads in progress |
| `max_bytes_per_principal` | `0` (derived: `max(max_bytes, quota_bytes / 4)`) | `0` or `max_bytes` .. `quota_bytes`; staged bytes one non-admin principal may hold (its retained inputs plus its uploads in progress), so one client cannot fill the global quota; beyond it `507 staging_principal_quota_exceeded`. Admins are bound by `quota_bytes` only. Environment `BOOELUO_API_UPLOADS_MAX_BYTES_PER_PRINCIPAL` |
| `max_files_per_principal` | `0` (derived: `10000`) | `0` or 1 .. 1048576 staged inputs per non-admin principal, counted like `max_bytes_per_principal`. Environment `BOOELUO_API_UPLOADS_MAX_FILES_PER_PRINCIPAL` |
| `cleanup.interval` | `1m` | 1s .. 1h between cleanup ticks |
| `cleanup.orphan_grace` | `1h` | 10m .. 7d before unregistered or stale temporary files are removed |
| `cleanup.retention` | `24h` | 1m .. 90d after the last job activity before an unreferenced input is released |
| `cleanup.failed_unsent_retention` | `168h` | `cleanup.retention` .. 8760h (0 is refused) after the last job activity before a storage-plan upload that never sent anything to the Booru but has a `failed` job is discarded (one whose jobs were all canceled uses `cleanup.retention`), so the operator can fix the cause (Booru credentials or endpoint, a missing ingestion worker) and retry first ([booru.md](booru.md#staging-retention)). Raising `cleanup.retention` above it requires raising this key too. Environment `BOOELUO_API_UPLOADS_CLEANUP_FAILED_UNSENT_RETENTION` |
| `cleanup.batch_size` | `100` | 1 .. 1000 removals and releases per tick |
| `cleanup.release_transformed` | `false` | release the staged original of a storage-plan upload that Moebooru stored transformed (e.g. a JPEG whose metadata it stripped); by default those originals are kept until a retention policy is approved ([booru.md](booru.md#staging-retention)) |

The staging volume is not size-limited by Compose; keep `quota_bytes` below the free space of its file system.

The per-principal bounds count a principal's staged inputs whose files are retained (P0 inputs until released; storage-plan inputs until released after verified storage or discarded) plus its uploads in progress in the api process. The upload is checked before anything is written (against the database and the in-progress uploads, under one lock) and again in the transaction that accepts it (serialized per principal), so concurrent uploads of one principal cannot exceed the bound together. A storage-plan upload that never sent anything to the Booru is discarded, and stops counting, after `cleanup.retention` when all its jobs were canceled or after `cleanup.failed_unsent_retention` when one failed ([booru.md](booru.md#staging-retention)); an uncertain or unresolved one keeps counting until an operator resolves it.

#### `api.session`, `api.cors`, `api.ui` (browser UI)

Browser login and UI hosting (S7a). Everything is off by default. The details are in [ui-development.md](ui-development.md).

| Key | Default | Allowed |
|---|---|---|
| `session.enabled` | `false` | enables `POST /v1/session`, which exchanges a principal token for an `HttpOnly`, `SameSite=Strict` session cookie with CSRF protection for unsafe methods |
| `session.ttl` | `12h` | 1m .. 720h absolute session lifetime |
| `session.idle_timeout` | `2h` | 1m .. `session.ttl` |
| `session.allow_admin` | `false` | allow administrator sessions; otherwise admins use bearer tokens only |
| `session.admin_ttl` | `1h` | 1m .. `session.ttl` |
| `session.secure_cookie` | `true` | `false` only on a loopback listener without TLS (local development) |
| `session.max_sessions` | `1024` | 1 .. 100000 in memory; the least recently used session is evicted |
| `session.max_login_failures` | `10` | 1 .. 1000 failed logins per client address per minute before `429` |
| `cors.allowed_origins` | `[]` | exact lower-case `scheme://host[:port]` origins allowed cross-origin with credentials (empty: same origin only) |
| `ui.dir` | empty | absolute directory containing a built SPA (`index.html` required) to serve from the API's origin with a strict CSP |

#### `api.booru`, `api.media`, `api.system` (backend for the UI)

| Key | Default | Allowed |
|---|---|---|
| `booru.enabled` | `false` | serves `/v1/booru/*` through the Moebooru adapter. The `booru` section becomes required for the api role |
| `booru.edits` | `off` | `off`, `guarded` (needs the writeback guard patch on the Booru; edits send the `booeluo_expected_tags` precondition) or `unguarded` (best-effort `change` check; refused while `writeback.production` is true, so disposable Booru only). Deleting is administrator only, a soft delete, and refused for a post bound to an active asset without an open deletion intent |
| `media.artifact_root` | empty | absolute directory of derivatives (the same as `attributes.artifact_root`); enables `media/sample` and region crops |
| `media.max_bytes` | `67108864` | 1 MiB .. 1 GiB per artifact body |
| `system.nats_monitors` | `[]` | up to 16 `{backend, url}` NATS monitoring endpoints (loopback, private or single-label service host) read by `GET /v1/system/messaging` for streams and consumers |

### `booru` (roles that require the Booru)

The Booru (Moebooru) HTTP client. Its settings are resolved and validated only for a role that requires the Booru dependency: `worker-ingestion` and `worker-metadata`. For every other role the block is ignored: no `BOOELUO_BOORU_*` variable is looked up and no Booru secret file is read. The Compose configuration carries the client block (`enabled`, `instance_id: local-moebooru`, `endpoint: http://moebooru:3000`, `auth.username: booeluo_service`, `auth.api_key_file: /run/secrets/moebooru_service_api_key`); Compose passes the client variables below and mounts the key only into `worker-ingestion` and `worker-metadata` (which uses it for reads only). `booru.postgres` and `booru.migration.postgres` are Moebooru's own database settings, used only by the deployment layer (`booru-config`, see [`postgres`](#postgres)); no role ever resolves them, whether or not it requires the Booru.

| Key | Environment | Default | Allowed |
|---|---|---|---|
| `enabled` | `BOOELUO_BOORU_ENABLED` | `false` | when false nothing else is read or validated and the client refuses to start |
| `adapter` | `BOOELUO_BOORU_ADAPTER` | `moebooru` | `moebooru` only |
| `instance_id` | `BOOELUO_BOORU_INSTANCE_ID` | none | required; `^[a-z][a-z0-9_-]{0,62}$`; the stable collection identity: external post IDs are scoped by it, so never change it when the endpoint changes |
| `endpoint` | `BOOELUO_BOORU_ENDPOINT` | none | required; internal base URL for server-to-server calls: absolute `http` or `https`, optional path prefix, no credentials, query or fragment |
| `public_url` | `BOOELUO_BOORU_PUBLIC_URL` | empty | optional browser-facing origin, same rules; never used for server-to-server calls and not evidence that a file is public |
| `auth.username` | `BOOELUO_BOORU_AUTH_USERNAME` | none | required; the service account (no whitespace, at most 100 bytes) |
| `auth.api_key_file`, `auth.api_key` | `BOOELUO_BOORU_AUTH_API_KEY_FILE`, `BOOELUO_BOORU_AUTH_API_KEY` | none | required; see [Secrets](#secrets) (file > direct value, environment over YAML in each); no whitespace |
| `http.connect_timeout` | `BOOELUO_BOORU_HTTP_CONNECT_TIMEOUT` | `5s` | 100ms .. 1m, TCP connect and TLS handshake |
| `http.request_timeout` | `BOOELUO_BOORU_HTTP_REQUEST_TIMEOUT` | `30s` | 1s .. 10m per read, including reading an original to the end |
| `http.upload_timeout` | `BOOELUO_BOORU_HTTP_UPLOAD_TIMEOUT` | `5m` | 1s .. 1h per upload, including the response |
| `http.max_upload_bytes` | `BOOELUO_BOORU_HTTP_MAX_UPLOAD_BYTES` | `67108864` (64 MiB) | 1 .. 1 GiB; larger uploads are refused before anything is sent |
| `http.max_original_bytes` | `BOOELUO_BOORU_HTTP_MAX_ORIGINAL_BYTES` | `134217728` (128 MiB) | 1 .. 1 GiB per original read back |
| `http.max_response_bytes` | `BOOELUO_BOORU_HTTP_MAX_RESPONSE_BYTES` | `4194304` (4 MiB) | 4 KiB .. 64 MiB per JSON response |
| `tls.ca_file`, `tls.ca` | `BOOELUO_BOORU_TLS_CA_FILE`, `BOOELUO_BOORU_TLS_CA` | system roots | PEM CA bundle (file > inline); only with an `https` endpoint |
| `tls.server_name` | `BOOELUO_BOORU_TLS_SERVER_NAME` | endpoint host | only with an `https` endpoint |

Unset or zero timeouts and limits take the default. A variable that is set but empty is an error.

Behavior of the client (verified against the pinned Moebooru revision):

- **Authentication.** The account name and API key are sent as the request parameters `username` and `api_key`: multipart form fields on uploads, query parameters on reads (Moebooru's `post.json` is GET-only). Moebooru filters `api_key` from its own log (`[FILTERED]`), but a reverse proxy in front of it may log query strings: do not log them there, or reach Moebooru directly on the private network. The account needs level 30 (Privileged) or higher, otherwise uploads stay pending. The client never logs, and its errors never contain, the key, a credentialed URL or request/response bodies.
- **Transport.** TLS verification is always on. `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` are ignored: the client always connects directly to `endpoint`. API requests never follow redirects. Originals are read only from the endpoint's origin (scheme, host and port): a reported file URL or redirect to any other origin is refused, and no credentials are sent with original reads. Moebooru serves originals without any access control, which is why it must stay on a private network.
- **Uploads** go to `POST <endpoint>/post/create.json`, always with the file (a source URL is only an attribution string; empty files are refused because Moebooru would otherwise download an `http(s)` source itself). Tags must not contain whitespace and must not be Moebooru metatags (`pool:`, `-pool:`, `rating:`, `parent:`, `child:`, bare `q`/`s`/`e`). `md5=` is never sent (Moebooru deletes the new post when it differs, which JPEG metadata stripping causes). Outcomes: new post; duplicate (HTTP 423, the existing post, whose tags Moebooru merges with the submitted ones); invalid input (420, 424); throttled (421); unauthorized (403); unavailable (nothing sent: connection refused, DNS, TLS handshake); **uncertain** (anything after the request body may have reached Moebooru: timeout, connection loss, 5xx, an unexpected or unparsable answer). An uncertain upload may still create a post, possibly visible only a moment later; it is never retried blindly.
- **Stored content.** Moebooru strips JPEG comment/IPTC/XMP segments and the EXIF thumbnail before storing, so the reported MD5 (and the bytes served) can differ from the uploaded bytes; other formats are stored unchanged. Lookups by content use the stored MD5.

## Cross-section rules

- `worker.max_input_bytes` must be at least `api.uploads.max_bytes`, or the worker could not read accepted uploads. When one file configures both (uploads enabled and `worker.staging_root` set, as the Compose configuration does), the loader rejects a violation for both the api and the worker role. With separate files per role, keep it by hand.
- `worker.staging_root` must point at the same directory (volume) as `api.uploads.staging_root`; the worker mounts it read-only.
- `ingestion.worker.max_input_bytes` must be at least `api.uploads.max_bytes` (uploads enabled and `ingestion.worker.staging_root` set); checked for the api and worker-ingestion roles when one file configures both, like the rule above. `ingestion.worker.staging_root` must point at the same volume as `api.uploads.staging_root`.
- `booru.auth.username` must name the account the Moebooru setup task creates (`booru.auth.username` of the Moebooru containers' configuration, [booru.md](booru.md#configuration)).

## TLS

TLS is off by default for every connection and can be enabled independently. Each certificate, key and CA can come from a file, inline PEM or a TLS directory (see [Secrets](#secrets); file > directory > inline). All material is read and checked at startup, so a missing or invalid file fails startup. Private keys must be unencrypted PEM. Server verification is never disabled except where the sslmode asks for it (`allow`, `prefer`, `require` without a CA).

### PostgreSQL

| Setting (YAML / env) | Meaning |
|---|---|
| `sslmode` / `BOOELUO_POSTGRES_SSLMODE` | `disable` (default), `allow`, `prefer`, `require`, `verify-ca`, `verify-full` |
| `sslrootcert` / `BOOELUO_POSTGRES_SSLROOTCERT` | CA bundle used to verify the server; optional, `verify-*` otherwise uses the system trust store |
| `sslcert` + `sslkey` / `BOOELUO_POSTGRES_SSLCERT` + `BOOELUO_POSTGRES_SSLKEY` | client certificate and key for certificate authentication; set both or neither |
| `sslrootcert_pem`, `sslcert_pem`, `sslkey_pem`, `tls_dir` | the same as inline PEM or a TLS directory |

Configuring TLS material while `sslmode` is `disable` is rejected, so TLS can never be silently skipped. Use `verify-full` for databases outside the private Compose network.

When all material comes from files, the paths are handed to the PostgreSQL driver (pgx) with libpq semantics. With inline PEM or a TLS directory, booeluo builds the TLS configuration itself with the same semantics: `allow`/`prefer` encrypt without verification; `require` encrypts without verification, or verifies the chain like `verify-ca` when a CA is configured (as libpq does); `verify-ca` verifies the chain against the CA (system roots without one) but not the host name; `verify-full` verifies the chain and the host name. The SNI name is the host unless it is an IP address.

### NATS

TLS is enabled exactly by a `tls://` URL.

| Setting (YAML / env) | Meaning |
|---|---|
| `url` / `BOOELUO_NATS_URL` | `nats://host:port` (plain) or `tls://host:port` (TLS 1.2 or later) |
| `tls.ca_file` / `BOOELUO_NATS_TLS_CA_FILE` | CA bundle used to verify the server; optional, the system trust store is used otherwise |
| `tls.cert_file` + `tls.key_file` / `BOOELUO_NATS_TLS_CERT_FILE` + `BOOELUO_NATS_TLS_KEY_FILE` | client certificate and key for mutual TLS; set both or neither |
| `tls.server_name` / `BOOELUO_NATS_TLS_SERVER_NAME` | host name verified in the server certificate (default: the URL host) |
| `tls.ca`, `tls.cert`, `tls.key`, `tls.dir` | the same as inline PEM or a TLS directory |

Any `tls.*` setting with a `nats://` URL is rejected. A server that itself requires TLS still upgrades a `nats://` connection, verified against the system trust store.

### API listener

Set a certificate and its key to serve HTTPS directly (TLS 1.2 or later): `api.tls.cert_file` and `api.tls.key_file` (`BOOELUO_API_TLS_CERT_FILE`, `BOOELUO_API_TLS_KEY_FILE`), inline `api.tls.cert` and `api.tls.key` (`BOOELUO_API_TLS_CERT`, `BOOELUO_API_TLS_KEY`), or a TLS directory `api.tls.dir` (`BOOELUO_API_TLS_DIR`). Otherwise the API serves plain HTTP, and the usual alternative is a TLS-terminating reverse proxy in front of the loopback listener.

In Compose, certificate files are mounted with the overlay [deploy/compose.tls.yaml](../deploy/compose.tls.yaml); see [operations.md](operations.md#tls-in-compose).

## External services and Compose profiles

The bundled PostgreSQL and NATS containers are optional and selected with Compose profiles:

| Profile | Starts |
|---|---|
| `bundled` (default of `make compose-up`) | `postgres` and `nats` |
| `bundled-postgres` | only `postgres` |
| `bundled-nats` | only `nats` |
| `bundled-postgres-booru` | `postgres-booru`, a second, independent PostgreSQL server for Booru (selected by `make bootstrap POSTGRES_INSTANCES=2`; see [operations](operations.md)) |
| none | only `migrate` and the roles, which must reach external services |
| `ingestion` (role profile, opt-in) | additionally `worker-ingestion` (storage ingestion into the Booru; `make ingestion-up` adds it together with the Booru overlay, see [operations](operations.md#storage-ingestion)) |
| `metadata` (role profile, opt-in) | additionally `worker-metadata` (source metadata of stored posts; `make metadata-up` adds it together with the Booru overlay, see [operations](operations.md#source-metadata)) |

The role containers mount [deploy/config/booeluo.compose.yaml](../deploy/config/booeluo.compose.yaml), which targets the bundled services. To use external ones, start without the corresponding profile and point the roles at them with environment variables. Compose passes each supported variable through only when it is set in the invoking shell; otherwise the value from the mounted file applies.

Pass-through variables for every role container (`migrate` included): `BOOELUO_LOG_LEVEL`, `BOOELUO_LOG_FORMAT`, `BOOELUO_POSTGRES_HOST`, `BOOELUO_POSTGRES_PORT`, `BOOELUO_POSTGRES_DATABASE`, `BOOELUO_POSTGRES_USER`, `BOOELUO_POSTGRES_SCHEMA`, `BOOELUO_POSTGRES_SSLMODE`, `BOOELUO_POSTGRES_SSLROOTCERT`, `BOOELUO_POSTGRES_SSLCERT`, `BOOELUO_POSTGRES_SSLKEY`, `BOOELUO_POSTGRES_SSLROOTCERT_PEM`, `BOOELUO_POSTGRES_SSLCERT_PEM`, `BOOELUO_POSTGRES_SSLKEY_PEM`, `BOOELUO_POSTGRES_TLS_DIR`, `BOOELUO_POSTGRES_CNPG_SECRET_DIR`, `BOOELUO_NATS_URL`, `BOOELUO_NATS_USER`, `BOOELUO_NATS_TLS_CA_FILE`, `BOOELUO_NATS_TLS_CERT_FILE`, `BOOELUO_NATS_TLS_KEY_FILE`, `BOOELUO_NATS_TLS_CA`, `BOOELUO_NATS_TLS_CERT`, `BOOELUO_NATS_TLS_KEY`, `BOOELUO_NATS_TLS_DIR`, `BOOELUO_NATS_TLS_SERVER_NAME`, `BOOELUO_HEALTH_HEARTBEAT_INTERVAL`, `BOOELUO_HEALTH_STALE_AFTER`, `BOOELUO_HEALTH_RETENTION`, `BOOELUO_HEALTH_INSTANCE_LABEL`. Each role additionally receives only its own module override variables `BOOELUO_<MODULE>_POSTGRES_*` (`API` → `api`, `COORDINATOR` → `coordinator`, `OUTBOX` → `outbox`, `EMBEDDING` → `worker-embedding`, `INGESTION` → `worker-ingestion`, `METADATA` → `worker-metadata`; none for `migrate`), and no Processing role ever receives `BOOELUO_BOORU_POSTGRES_*` or `BOOELUO_BOORU_MIGRATION_*`; only `worker-ingestion` and `worker-metadata` receive the Booru client variables of the [`booru`](#booru-roles-that-require-the-booru) table (not the direct `BOOELUO_BOORU_AUTH_API_KEY` or `BOOELUO_BOORU_TLS_CA`). Passwords are not passed through: Compose sets `BOOELUO_*_PASSWORD_FILE` to its secrets, and a file wins over a direct value anyway. In addition, the `api` service passes the `BOOELUO_API_*` settings (including TLS, inline TLS and the TLS directory, and uploads, but not `BOOELUO_API_UPLOADS_STAGING_ROOT`), the `coordinator` the `BOOELUO_COORDINATOR_*` settings, `worker-embedding` the `BOOELUO_WORKER_*` timing and size settings (not the fixture or staging roots, which are fixed by the volume mounts), `worker-ingestion` the `BOOELUO_INGESTION_*` settings (not the staging root) and `worker-metadata` the `BOOELUO_METADATA_*` settings. The outbox section can only be changed through the mounted file. `BOOELUO_HEALTH_LISTEN_ADDRESS` is set by Compose itself for `coordinator`, `outbox`, `worker-embedding`, `worker-ingestion` and `worker-metadata` (see below).

Compose-level variables (put them in `deploy/.env`, see [Local Compose files](#local-compose-files)): `BOOELUO_CONFIG_FILE` (host configuration file to mount instead of the default), `BOOELUO_IMAGE_TAG`, `BOOELUO_API_HOST_PORT`, `BOOELUO_POSTGRES_HOST_PORT`, `BOOELUO_BOORU_POSTGRES_HOST_PORT` (loopback port of `postgres-booru`, default 5433), `BOOELUO_NATS_HOST_PORT`, `BOOELUO_FIXTURE_DIR`, `BOOELUO_FIXTURE_REF`, `BOOELUO_TLS_DIR`, `BOOELUO_MIGRATE_CREATE_SCHEMA` (`true` makes the `migrate` service run with `-create-schema=true`; default `false`), and `BOOELUO_COORDINATOR_HEALTH_ADDRESS`, `BOOELUO_OUTBOX_HEALTH_ADDRESS`, `BOOELUO_WORKER_HEALTH_ADDRESS`, `BOOELUO_INGESTION_HEALTH_ADDRESS`, `BOOELUO_METADATA_HEALTH_ADDRESS` (each role's loopback readiness listener, default `127.0.0.1:9101`, `:9102`, `:9103`, `:9104`, `:9105`; they must stay loopback addresses). `BOOELUO_SECRETS_DIR` (absolute path of the secret files, default `deploy/secrets`) is read by both make and Compose: export it in the shell, never set it in `deploy/.env`, which make does not read.

Because the variables are passed through, a variable you exported for a local `go run` (for example `BOOELUO_POSTGRES_HOST=127.0.0.1`) also reaches the containers, and so does one set in `deploy/.env`. Passwords for external services go into the secret files the roles mount: `deploy/secrets/postgres_app_password` and `postgres_migrator_password` for PostgreSQL ([Local secret files](#local-secret-files)) and `deploy/secrets/nats_password` (or a mounted secret directory, see [Secret directories](#secret-directories)).

```bash
# External PostgreSQL, bundled NATS
BOOELUO_POSTGRES_HOST=db.internal BOOELUO_POSTGRES_SSLMODE=verify-full \
  podman compose -f deploy/compose.yaml --profile bundled-nats up -d --build

# Both external
BOOELUO_POSTGRES_HOST=db.internal BOOELUO_NATS_URL=tls://nats.internal:4222 \
  make compose-up COMPOSE_PROFILES=
```

Start order: `migrate` waits for `postgres` and `nats` to be healthy, and `api`, `coordinator`, `outbox`, `worker-embedding` and the opt-in `worker-ingestion` and `worker-metadata` wait for `migrate` to exit 0 (`service_completed_successfully`); the roles also wait for the bundled services they use to be healthy. All `depends_on` entries on `postgres` and `nats` are marked `required: false`, so a disabled profile does not block anything and the roles connect to the external services instead. `make compose-up` (`up --wait`) then waits until every role's health check passes, which with external services means they are reachable, migrated and, for NATS, connected. Running against external services is exercised end to end by the topology matrix (cases with count 0, [testing.md](testing.md#topology-matrix)).
