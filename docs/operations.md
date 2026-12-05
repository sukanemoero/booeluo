# Operations

How to run the booeluo stack with Compose, what the one-shot `migrate` step does, and how to observe a running system. Configuration keys are described in [configuration.md](configuration.md).

- [Running with Compose](#running-with-compose)
- [Rootless Podman](#rootless-podman)
- [Images](#images)
- [TLS in Compose](#tls-in-compose)
- [Database migrations](#database-migrations)
- [JetStream provisioning](#jetstream-provisioning)
- [Fixtures and provider profiles](#fixtures-and-provider-profiles)
- [Running a role outside Compose](#running-a-role-outside-compose)
- [Health and metrics](#health-and-metrics)
- [Known limits](#known-limits)

## Running with Compose

```bash
make secrets-init   # create random local secrets and API tokens in deploy/secrets/
make compose-up     # build the images and start everything
make compose-down   # stop the containers, keep the volumes
```

The `compose-*` targets use Podman by default (`podman compose`, which delegates to the installed compose provider). Set `CONTAINER_ENGINE=docker` to use Docker Compose. The compose provider must be Docker Compose v2.20.2 or later, because the Compose file uses `depends_on.required`.

[deploy/compose.yaml](../deploy/compose.yaml) defines:

| Service | What it is |
|---|---|
| `postgres` | PostgreSQL 18 with pgvector 0.8.7 (profiles `bundled`, `bundled-postgres`), volume `postgres-data`, host port `127.0.0.1:${BOOELUO_POSTGRES_HOST_PORT:-5432}` |
| `nats` | NATS 2.15.3 with JetStream (profiles `bundled`, `bundled-nats`), volume `nats-data`, host port `127.0.0.1:${BOOELUO_NATS_HOST_PORT:-4222}`; monitoring is not published |
| `migrate` | one-shot: migrations, profile seeding, fixture registration, JetStream provisioning |
| `api` | HTTP API, published on `127.0.0.1:${BOOELUO_API_HOST_PORT:-8080}` |
| `coordinator` | scheduling role |
| `outbox` | outbox publisher |
| `worker-embedding` | embedding worker |

- `make compose-up` runs `up -d --build --wait` with `COMPOSE_PROFILES=bundled`. The roles depend on `migrate` with `service_completed_successfully`, so they start only after it exited 0, and `--wait` accepts the exited one-shot service; a failed `migrate` makes `--wait` fail.
- Host ports are bound to `127.0.0.1` only. Do not publish PostgreSQL, NATS or the API on other interfaces without TLS and a reason.
- `BOOELUO_FIXTURE_DIR` (default `testdata/fixtures`, a small generated synthetic image) is mounted read-only at `/var/lib/booeluo/fixtures` into `migrate`, which registers `BOOELUO_FIXTURE_REF` (default `images/gradient-4x4.ppm`), and into `worker-embedding`.
- The named volume `staging` is mounted at `/var/lib/booeluo/staging`, read-write in `api` and read-only in `worker-embedding`. Uploads are enabled in [deploy/config/booeluo.compose.yaml](../deploy/config/booeluo.compose.yaml).
- Role containers run with a read-only root file system, no capabilities, `no-new-privileges`, as a non-root user (UID/GID 65532), with memory limits and `restart: unless-stopped`. Configuration is mounted at `/etc/booeluo/config.yaml` (`BOOELUO_CONFIG_FILE` selects another host file) and passwords and tokens as Compose secrets under `/run/secrets/`.
- `make compose-down` keeps the volumes. `podman compose -f deploy/compose.yaml down -v` deletes all data, including the database; use it only on purpose.
- Use `podman compose -p <name> -f deploy/compose.yaml ...` for an isolated project. Volume and network names are project-scoped, so a test project never touches the default project's data.
- `make compose-config` validates the Compose file without profiles, with `bundled`, and with the TLS overlay plus TLS variables; it starts nothing.

To use external PostgreSQL or NATS instead of the bundled containers, see [configuration.md](configuration.md#external-services-and-compose-profiles).

## Rootless Podman

- Compose health checks (and therefore `up --wait`) are run by Podman through systemd user timers, and the default network's DNS (`aardvark-dns`) is started through the systemd user bus. Both need a normal logged-in systemd user session (`XDG_RUNTIME_DIR=/run/user/<uid>`).
- `restart: unless-stopped` restarts crashed containers. Restarting containers after a reboot also requires `systemctl --user enable podman-restart.service`.
- Memory limits require the cgroup v2 memory controller to be delegated to the user, which is the default on current systemd distributions.
- Image references are fully qualified (`docker.io/...`, `localhost/...`), so Podman never relies on short-name resolution.

## Images

Role images are built from the shared [Dockerfile](../Dockerfile), selected with `--build-arg SERVICE=<role>` (`api`, `coordinator`, `outbox`, `worker-embedding` or `migrate`). The runtime image is `scratch`: one static binary, CA certificates, no shell, a non-root user and an exec-form entrypoint.

Compose always tags them explicitly as `localhost/booeluo/processing-<role>:${BOOELUO_IMAGE_TAG:-0.1.0-p0}`; `latest` is never used. Third-party images (pgvector, NATS, the Go build image) are pinned by version tag and digest. No credentials are baked into an image.

## TLS in Compose

The overlay [deploy/compose.tls.yaml](../deploy/compose.tls.yaml) bind-mounts `BOOELUO_TLS_DIR` read-only at `/run/tls` in `api`, `migrate`, `coordinator`, `outbox` and `worker-embedding`. Reference the files by their `/run/tls/...` paths. The files, including private keys, must be readable by the container user 65532.

```bash
BOOELUO_TLS_DIR=$HOME/booeluo-tls \
BOOELUO_POSTGRES_HOST=db.internal BOOELUO_POSTGRES_SSLMODE=verify-full BOOELUO_POSTGRES_SSLROOTCERT=/run/tls/pg-ca.pem \
BOOELUO_NATS_URL=tls://nats.internal:4222 BOOELUO_NATS_TLS_CA_FILE=/run/tls/nats-ca.pem \
  podman compose -f deploy/compose.yaml -f deploy/compose.tls.yaml up -d --build --wait
```

Add `BOOELUO_API_TLS_CERT_FILE=/run/tls/api.pem BOOELUO_API_TLS_KEY_FILE=/run/tls/api.key` to serve the API over HTTPS. The TLS settings themselves are described in [configuration.md](configuration.md#tls).

## Database migrations

The schema is defined by versioned SQL files embedded in the binaries (`internal/infrastructure/postgres/migrations/NNNN_name.sql`). Migrations run only through the one-shot `migrate` command, never during application startup:

```bash
go run ./cmd/migrate -config configs/booeluo.example.yaml           # apply pending migrations
go run ./cmd/migrate -config configs/booeluo.example.yaml -verify   # check only; non-zero exit if not up to date
make migrate                                                        # build bin/migrate
```

- Each migration runs in its own transaction together with its `schema_migrations` record (version, name, SHA-256 checksum). A database-wide advisory lock serializes concurrent runs; re-running is a no-op. A migrator waits at most `-lock-timeout` (default 60s) for a concurrent run and then fails without applying anything.
- The migrator refuses to run (and `-verify` fails) when an applied migration's checksum differs from the embedded file, when the database records a migration the binary does not know, or when applied versions have a gap. Never edit an applied migration; add a new, higher-numbered file.
- Long-running roles verify the schema at startup. The api reports not ready until it passes; the other roles refuse to start.
- Migrations apply to the connection's current schema. `0001_init` creates the `vector` extension in `public`, so the migrating role must be allowed to create it (the Compose database owner is).
- `migrate -h` prints all flags.

The tables are summarized in [architecture.md](architecture.md#database-schema).

## JetStream provisioning

Streams and the consumer are created by an explicit one-shot step, never implicitly by long-running roles:

```bash
go run ./cmd/migrate -config configs/booeluo.example.yaml -provision-nats           # migrate, then create or check streams and consumer
go run ./cmd/migrate -config configs/booeluo.example.yaml -verify -provision-nats   # check only
```

Plain `migrate` never needs NATS. With `-provision-nats` it creates missing streams and consumers, accepts existing ones whose managed fields match (descriptions and server metadata are ignored), and fails with a list of differences on incompatible drift without changing anything. Changing a stream or consumer is a deliberate operator migration. Concurrent provisioners are safe. The outbox and the worker verify the topology at startup and refuse to run if it is missing or incompatible.

The desired configuration sets every behaviour-relevant field explicitly, including those left at their safe values: for streams the subjects, retention, storage, discard policy, all limits, duplicate window, replicas, compression, placement, mirrors/sources/transforms/republish, sealed, no-ack, rollup, deny delete/purge, direct get and message TTL/counter/batch/schedule features; for the consumer the durable name, filters, deliver/ack/replay policy, AckWait, MaxDeliver, backoff, MaxAckPending, MaxWaiting, pull request bounds, replicas, the absence of push settings, headers-only, memory storage, inactive threshold (never removed), rate limit, sampling, start position, priority settings and pause. The values are listed in [architecture.md](architecture.md#jetstream-topology).

## Fixtures and provider profiles

Fixtures are registered explicitly, never from message or request paths:

```bash
go run ./cmd/migrate -config configs/booeluo.example.yaml \
  -fixture-root testdata/fixtures -register-fixture images/gradient-4x4.ppm
```

- The reference must be a clean relative path inside the root. Traversal, symbolic links, non-regular files and files over `-fixture-max-bytes` (default 64 MiB) are rejected. The file's SHA-256 and size are verified and stored with the relative reference only.
- Re-registering identical content is a no-op; different content under the same reference is a conflict. Re-registering a reference whose revision was invalidated (or whose asset was deleted) fails with exit status 1 and does not revive it.
- Fixtures must be small, synthetic, non-private files.

`migrate -seed-profiles` registers the built-in `mock-embedding-v1` provider profile. It is idempotent; a different definition under the same ID fails, since profiles are immutable. Workers verify the profile at startup and refuse to start without it.

In Compose, the `migrate` service runs `-provision-nats -seed-profiles -fixture-root /var/lib/booeluo/fixtures -register-fixture ${BOOELUO_FIXTURE_REF:-images/gradient-4x4.ppm}`.

## Running a role outside Compose

Every role takes `-config <file>` (or `BOOELUO_CONFIG`). The example configuration points at the loopback ports of the bundled PostgreSQL and NATS and at the secrets in `deploy/secrets/`, so you can start only the infrastructure from Compose and run a role from the source tree:

```bash
make secrets-init
podman compose -f deploy/compose.yaml --profile bundled up -d postgres nats
go run ./cmd/migrate -config configs/booeluo.example.yaml -provision-nats -seed-profiles \
  -fixture-root testdata/fixtures -register-fixture images/gradient-4x4.ppm
go run ./cmd/api -config configs/booeluo.example.yaml
```

Keep in mind that the example file leaves `api.uploads` disabled and `worker.staging_root` unset, and that `worker.fixture_root` is the relative path `testdata/fixtures`.

## Health and metrics

Only the api role has an HTTP endpoint:

- `GET /health/live` (no authentication): 200 while the process serves.
- `GET /health/ready` (no authentication): 200 when PostgreSQL answers and the schema is verified, otherwise 503 with `database_unavailable` or `schema_not_ready`. NATS is not a dependency of the api.
- `GET /metrics` (admin token): Prometheus text format 0.0.4.
- `GET /v1/workers` (admin token): lease owners derived from active step leases.

The api image has no shell or HTTP client, so Compose cannot run a health check for it; probe the endpoints from the host:

```bash
curl -s http://127.0.0.1:8080/health/ready
curl -s http://127.0.0.1:8080/metrics -H "Authorization: Bearer $(cat deploy/secrets/api_admin_token)"
```

The coordinator, outbox and worker have no health endpoint. They log a summary of their counters at shutdown, and exit non-zero on unrecoverable errors so the container runtime restarts them. Their state is visible through the durable-state gauges on the api's `/metrics`.

Metrics on `/metrics`:

- HTTP: `booeluo_api_http_requests_total{route,method,code}`, `booeluo_api_http_request_duration_seconds` (histogram by route pattern).
- Jobs: `booeluo_api_jobs_accepted_total`, `booeluo_api_jobs_replayed_total`, `booeluo_api_idempotency_conflicts_total`.
- SSE: `booeluo_api_sse_connections`, `booeluo_api_sse_events_sent_total`, `booeluo_api_sse_resets_total`, `booeluo_api_sse_rejected_total`.
- Durable state, read at scrape time: `booeluo_jobs{state}`, `booeluo_job_steps{state}`, `booeluo_outbox_pending`, `booeluo_outbox_dead`, `booeluo_outbox_oldest_pending_age_seconds`, `booeluo_job_steps_oldest_queued_age_seconds`, `booeluo_worker_lease_owners`, `booeluo_api_database_stats_up`.
- Uploads: `booeluo_api_uploads_accepted_total`, `booeluo_api_uploads_rejected_total{reason}`, `booeluo_api_upload_bytes_total`, `booeluo_api_upload_files_discarded_total`, `booeluo_api_upload_files_kept_total`.
- Staging: `booeluo_staging_used_bytes`, `booeluo_staging_reserved_bytes`, `booeluo_staging_quota_bytes`, `booeluo_staging_files`, `booeluo_staging_temp_files`, `booeluo_staging_unexpected_entries`, and the cleanup counters `booeluo_staging_cleanup_runs_total`, `booeluo_staging_cleanup_failed_runs_total`, `booeluo_staging_cleanup_temps_removed_total`, `booeluo_staging_cleanup_released_total`, `booeluo_staging_cleanup_released_files_removed_total`, `booeluo_staging_cleanup_orphans_removed_total`, `booeluo_staging_cleanup_inactive_removed_total`.

Labels are route patterns, methods, status codes, states and rejection reasons only; job, step, worker and request IDs never appear.

## Known limits

- Every role runs as a single replica. Multiple coordinators or outbox publishers are safe by design and tested, but multi-host operation and high availability are not claimed. Scaling the api would additionally need shared staging storage.
- Each `/metrics` scrape runs exact `GROUP BY` counts over `jobs`, `job_steps` and `outbox`. It is admin-only and bounded by `api.request_timeout`, but scrape it at a modest interval.
- `/health/ready` is unauthenticated and queries PostgreSQL on every call; the port is published on loopback only.
- An admin listing filtered by `state` across all principals has no matching index and scans `jobs` by creation time.
- Authentication attempts are not rate limited.
- There is no automatic retention for job events or results.
- The staging volume has no size limit of its own; `api.uploads.quota_bytes` must stay below the free space of its file system.
- Running against external PostgreSQL and NATS is supported by configuration but has not yet been tested end to end.
