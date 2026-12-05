# booeluo

A modular, event-driven semantic Booru engine written in Go.

booeluo is designed to organize a personal illustration collection and explore visual and semantic relationships through image embeddings, AI observations, and a knowledge graph. Moebooru owns the collection; the processing engine owns the derived understanding.

> Status: Early development (P0). The architecture below is the confirmed P0 direction; it is not yet fully implemented or validated.

## Architecture (P0)

P0 proves the core path `API -> PostgreSQL -> Coordinator -> Outbox -> JetStream -> Embedding Worker -> PostgreSQL -> API/SSE` with a registered fixture asset and a deterministic mock embedding provider.

```mermaid
flowchart TD
  C[CLI / HTTP client] --> A[API x1]
  A --> P[(Processing PostgreSQL / pgvector)]
  A --> S[(Fixture / staging volume)]
  D[Coordinator x1] <--> P
  P --> O[Outbox Publisher x1]
  O --> N[(NATS JetStream)]
  N --> E[Embedding Worker x1]
  E --> S
  E --> M[Deterministic Mock Embedder]
  E --> P
  P --> A
```

- One Go monorepo and `go.mod`; independently buildable, role-specific binaries and container images: `api`, `coordinator`, `outbox`, `worker-embedding`, plus a one-shot `migrate` command.
- Each role runs as its own OS process and container, one replica each in P0. Compose (Podman Compose by default; Docker Compose also works) manages container lifecycle; there is no custom process supervisor, scaling controller, load balancer or Kubernetes deployment in P0.
- PostgreSQL owns durable job state, immutable execution plans, results and replayable events. JetStream only delivers work. Jobs and outbox records are transactional; delivery is at least once, protected by database idempotency, leases, fencing and bounded retries.
- The Coordinator decides what is eligible to run; Workers execute; the Outbox Publisher publishes committed records. No Worker-to-Worker RPC or implicit downstream scheduling.
- Moebooru will own permanent image storage; the processing engine never writes to its database. P0 uses only Processing-owned fixture and staged test inputs, and private images are never sent to external services.

## Design Principles

- Fishbone-style modular architecture: a stable core spine (contracts, validated configuration, job invariants, lifecycle) with cohesive feature modules and replaceable adapters, wired by constructor injection in `cmd/*`.
- Per-service configuration: each role has its own configuration schema, defaults and validation, built on the shared configuration loader.
- Durable jobs, transactional outbox, at-least-once delivery and idempotent, fenced processing.
- Every accepted job binds an immutable execution plan with pinned provider profile and pipeline versions.
- Separate data ownership for Booru originals and processing-derived data.
- Required safety and durability mechanisms cannot be disabled by configuration; optional features report disabled/blocked/unsupported truthfully.

## Development Roadmap

1. P0: Compose-managed API, Coordinator, Outbox and Embedding Worker with a deterministic mock embedder, durable jobs, JetStream, REST API and SSE status; then bounded staged mock uploads and fault-injection acceptance.
2. P1: Ingestion (initially mock Booru), metadata and recognition workers.
3. Later: real AI providers and Moebooru integration, integrity reconciliation, vector search, knowledge graph and a custom web interface.

## Development

The repository is a single Go module (`github.com/sukanemoero/booeluo`). Requirements: Go 1.27.4 (see `go.mod`) and, for local infrastructure, Podman with `podman compose` (the default; set `CONTAINER_ENGINE=docker` to use Docker Compose v2 instead).

### Layout and conventions

- `cmd/<role>/main.go` (added as roles become runnable) is the composition root: it loads `internal/core/config` for its role, builds the logger with `internal/core/logging`, wires concrete adapters by constructor injection, and runs long-lived work under `internal/core/lifecycle` (SIGINT/SIGTERM, bounded graceful shutdown). No other package reads global configuration or installs global state.
- `internal/core/` holds the stable shared spine (configuration, lifecycle, logging) and `internal/core/jobs`, the processing domain contract: step states and the legal transition table, aggregate job status, error categories and typed errors, retry backoff, provider profiles, asset content references, vector validation and request hashing. `internal/core/messaging` holds the broker-independent message contracts: the versioned dispatch envelope with its strict decoder, and the outbox record / publish acknowledgement types. Neither has infrastructure dependencies.
- `internal/infrastructure/` holds adapters: `postgres` (pool, transactions, migrations and the durable job and outbox primitives), `natsjs` (NATS JetStream connection, topology provisioning, PubAck publisher; the only package importing nats.go), `fixturefs` (confined, verified fixture file reads, and the worker's read-only input adapter `Inputs`; `natsjs.PullConsumer` is the worker's broker source) and `staging` (the api's staging storage of mock uploads: temporary files, durable finalize, quota, confined removal and scans). `internal/core/media` sniffs and header-decodes accepted image formats; `internal/core/staged` holds the staging contract types. Consumers define the small interfaces they need; adapters expose concrete stores (`AssetStore`, `ProfileStore`, `JobStore`, `StepStore`, `OutboxStore`) wired in `cmd/*`.
- `internal/modules/` holds feature modules: `api` (the HTTP API), `outbox` (the outbox publisher loop), `coordinator` (scheduling ticks), `embedding` (the embedding step handler, with the deterministic mock provider in `embedding/mock`) and `cleanup` (the staging reconciliation loop run by the api role). A module depends on its own small interfaces and on `internal/core` (and the worker runtime's handler contract) only.
- `internal/runtime/worker` is the shared, image-agnostic worker runtime: bounded fetch, claim, lease renewal, handler deadline, fenced commit, ack mapping and graceful drain. Step-specific work is a `worker.Handler`; handlers never publish downstream work.
- Configuration: `internal/core/config` is the shared loader and holds the settings common to every role. The final design is per-service: each role gets its own configuration schema, defaults, validation and file (for example `configs/api.yaml`), introduced in that role's feature branch and loaded through the shared loader. Each role resolves and validates only the dependencies it requires (`api`, `coordinator` and `migrate`: PostgreSQL; `outbox` and `worker-embedding`: PostgreSQL and NATS); there is no global mandatory dependency. An invocation may explicitly require more (`migrate -provision-nats` also loads NATS). Role-specific sections (currently `outbox:`, `coordinator:`, `worker:` and `api:`) are validated only for their role. During bootstrap, `configs/booeluo.example.yaml` is a shared secret-free example. Every key can be overridden by a `BOOELUO_*` environment variable. Passwords are never read from YAML; use `password_file` / `BOOELUO_*_PASSWORD_FILE` (preferred) or `BOOELUO_*_PASSWORD`.
- `Dockerfile` is a shared multi-stage build selected with `--build-arg SERVICE=<role>`; no role image is buildable until its `cmd/<role>` exists.

### Commands

```bash
make check          # gofmt check, go vet, go test, go build, compose config
make test-race      # go test -race ./...
make secrets-init   # create random local secrets and API tokens in deploy/secrets/ (git-ignored, never overwritten)
make compose-up     # build role images, start PostgreSQL/pgvector, NATS JetStream, migrate (one-shot), api, coordinator, outbox and worker-embedding
make compose-down   # stop containers, keep durable volumes
make migrate        # build bin/migrate
make test-integration  # PostgreSQL (+ NATS when configured) integration tests; requires BOOELUO_TEST_POSTGRES_DSN
make test-e2e       # in-process HTTP -> worker -> HTTP/SSE end-to-end test; PostgreSQL + NATS variables
```

`deploy/compose.yaml` runs PostgreSQL 18 with pgvector and NATS JetStream (durable named volumes, health checks, host ports bound to `127.0.0.1` only; override with `BOOELUO_POSTGRES_HOST_PORT` / `BOOELUO_NATS_HOST_PORT`), the one-shot `migrate` service (migrations, provider profile seeding, fixture registration, then JetStream provisioning), the `api` role (PostgreSQL only, published on `127.0.0.1:${BOOELUO_API_HOST_PORT:-8080}`), the `coordinator` role (PostgreSQL only), the `outbox` role and the `worker-embedding` role; the roles start only after `migrate` completed successfully (`service_completed_successfully`). Use `podman compose -p <name> -f deploy/compose.yaml ...` for an isolated project; volume names are project-scoped. `podman compose ... down -v` deletes data and should only be used deliberately. Image references are fully qualified (`docker.io/...`) so Podman never relies on short-name resolution.

Role images are built from the shared `Dockerfile` and always tagged explicitly: `localhost/booeluo/processing-<role>:${BOOELUO_IMAGE_TAG:-0.1.0-p0}` (Compose `build:` without `image:` would tag `:latest`, which is never used). Third-party images are pinned by version tag and digest. Role containers run read-only, without capabilities, as a non-root user, with configuration mounted from `deploy/config/booeluo.compose.yaml` (`BOOELUO_CONFIG_FILE` selects another host file) and passwords as Compose secrets from `deploy/secrets/`. The coordinator, outbox and worker have no health check (no HTTP endpoint); the API exposes `/health/live` and `/health/ready`, but its `scratch` image has no client to run a Compose health check, so probe them from the host. The TLS overlay (`deploy/compose.tls.yaml`) mounts `/run/tls` into `api`, `migrate`, `coordinator`, `outbox` and `worker-embedding`; the coordinator additionally passes `BOOELUO_COORDINATOR_*` and the worker `BOOELUO_WORKER_*` overrides through. `BOOELUO_FIXTURE_DIR` (default `testdata/fixtures`, a small generated synthetic fixture) is mounted read-only at `/var/lib/booeluo/fixtures` into `migrate` (which registers `BOOELUO_FIXTURE_REF`, default `images/gradient-4x4.ppm`) and `worker-embedding`. The named volume `staging` is mounted at `/var/lib/booeluo/staging` read-write in `api` (staged uploads are enabled in `deploy/config/booeluo.compose.yaml`; `BOOELUO_API_UPLOADS_*` pass through) and read-only in `worker-embedding`; the role images create that mount point owned by the container user, so a new volume is writable while every root file system stays read-only.

The compose provider must be Docker Compose v2.20.2 or later (`depends_on.required` was added in v2.20.2; verified with Docker Compose 5.8.1 as the `podman compose` provider). `make compose-up` runs `up -d --build --wait`: in Docker Compose 5.8.1 (`pkg/compose/up.go` / `start.go`, `getDependencyCondition`) `--wait` checks a service that another service depends on with `service_completed_successfully` for successful completion instead of running/healthy, so the exited one-shot `migrate` (exit 0) satisfies `--wait`, while a failed `migrate` makes it fail. Services disabled by a profile are skipped by dependency waits (`DisabledServices` in compose-go v2.17.0). This was checked against the upstream source; `compose up` itself was not run in this environment.

### Compose profiles and external services

The bundled infrastructure is optional and selected with Compose profiles:

| Profile | Starts |
|---|---|
| `bundled` (default of `make compose-up`) | `postgres` and `nats` |
| `bundled-postgres` | only `postgres` |
| `bundled-nats` | only `nats` |
| none | only the roles (`migrate`, `outbox`), using external services |

`make compose-up` uses `COMPOSE_PROFILES=bundled`, so one command starts everything. To use external services, point the roles at them with environment variables and start without the corresponding profile. The role containers receive each supported `BOOELUO_*` variable only when it is set in the invoking shell (pass-through); otherwise the value from the mounted configuration file applies, which targets the bundled services:

```bash
# External PostgreSQL, bundled NATS
BOOELUO_POSTGRES_HOST=db.internal BOOELUO_POSTGRES_SSLMODE=verify-full \
  podman compose -f deploy/compose.yaml --profile bundled-nats up -d --build
# Both external
BOOELUO_POSTGRES_HOST=db.internal BOOELUO_NATS_URL=tls://nats.internal:4222 \
  podman compose -f deploy/compose.yaml up -d --build      # or: make compose-up COMPOSE_PROFILES=
```

Pass-through variables: `BOOELUO_LOG_LEVEL`, `BOOELUO_LOG_FORMAT`, `BOOELUO_POSTGRES_HOST`, `_PORT`, `_DATABASE`, `_USER`, `_SSLMODE`, `_SSLROOTCERT`, `_SSLCERT`, `_SSLKEY`, `BOOELUO_NATS_URL`, `BOOELUO_NATS_USER`, `BOOELUO_NATS_TLS_CA_FILE`, `_CERT_FILE`, `_KEY_FILE`, `_SERVER_NAME`; plus `BOOELUO_CONFIG_FILE` (host configuration file to mount), `BOOELUO_IMAGE_TAG` and `BOOELUO_API_HOST_PORT`. The `api` service also passes every `BOOELUO_API_*` setting (including `BOOELUO_API_TLS_CERT_FILE` / `_KEY_FILE`) through and sets `BOOELUO_API_LISTEN_ADDRESS=0.0.0.0:8080` inside the container. A variable exported for a local `go run` (for example `BOOELUO_POSTGRES_HOST=127.0.0.1`) therefore also reaches the containers, and a variable set to an empty string is rejected at startup. Passwords for external services go into `deploy/secrets/postgres_password` / `nats_password`. The `depends_on` entries on `postgres` / `nats` are `required: false`, so a disabled profile does not block the roles; full external-service verification is part of the reliability branch.

TLS certificate files are mounted with the optional overlay `deploy/compose.tls.yaml`, which bind-mounts `BOOELUO_TLS_DIR` read-only at `/run/tls`; reference the files by their `/run/tls/...` paths. The files (including private keys) must be readable by the container user 65532:

```bash
BOOELUO_TLS_DIR=$HOME/booeluo-tls \
BOOELUO_POSTGRES_HOST=db.internal BOOELUO_POSTGRES_SSLMODE=verify-full BOOELUO_POSTGRES_SSLROOTCERT=/run/tls/pg-ca.pem \
BOOELUO_NATS_URL=tls://nats.internal:4222 BOOELUO_NATS_TLS_CA_FILE=/run/tls/nats-ca.pem \
  podman compose -f deploy/compose.yaml -f deploy/compose.tls.yaml up -d --build --wait
```

`make compose-config` validates the Compose file without profiles, with `bundled`, and with the TLS overlay plus TLS variables.

### External PostgreSQL and TLS

Every role reaches PostgreSQL only through configuration, so the bundled Compose database can be replaced by an external one (for example `BOOELUO_POSTGRES_HOST=db.internal`, `BOOELUO_POSTGRES_PORT`, `BOOELUO_POSTGRES_DATABASE`, `BOOELUO_POSTGRES_USER`, `BOOELUO_POSTGRES_PASSWORD_FILE`).

TLS is off by default (`sslmode: disable`) and fully configurable:

| Setting (YAML / env) | Meaning |
|---|---|
| `sslmode` / `BOOELUO_POSTGRES_SSLMODE` | `disable` (default), `allow`, `prefer`, `require`, `verify-ca`, `verify-full` |
| `sslrootcert` / `BOOELUO_POSTGRES_SSLROOTCERT` | CA bundle used to verify the server; optional, `verify-*` otherwise uses the system trust store |
| `sslcert` + `sslkey` / `BOOELUO_POSTGRES_SSLCERT` + `BOOELUO_POSTGRES_SSLKEY` | Client certificate and unencrypted PEM key for certificate authentication; set both or neither |

Configuring TLS files while `sslmode` is `disable` is rejected so TLS can never be silently skipped. Certificate files are read when the pool is created; a missing or invalid file fails startup. Use `verify-full` for databases outside the private Compose network.

### NATS configuration and TLS

Roles that use NATS (`outbox`, `worker-embedding`, and `migrate -provision-nats`) read the `nats:` section; credentials are a user plus a password from `password_file` / `BOOELUO_NATS_PASSWORD_FILE` (never logged, never embedded in the URL; a URL with credentials is rejected). The connection is named after the role, connects only to the configured server (discovered cluster URLs are ignored), and is bounded: `connect_timeout` (default 5s) per attempt, no retry of the initial connection (the role exits non-zero and the container runtime restarts it), `reconnect_wait` (default 2s, plus jitter) and at most `max_reconnects` (default 60) attempts after a lost connection, after which the role exits non-zero. Publishes are not buffered while disconnected; they fail fast and the outbox retries from the database.

TLS is off by default and fully configurable. The rule is explicit: **TLS is enabled exactly by a `tls://` URL.**

| Setting (YAML / env) | Meaning |
|---|---|
| `url` / `BOOELUO_NATS_URL` | `nats://host:port` (plain) or `tls://host:port` (TLS, minimum TLS 1.2) |
| `tls.ca_file` / `BOOELUO_NATS_TLS_CA_FILE` | CA bundle used to verify the server; optional, the system trust store is used otherwise |
| `tls.cert_file` + `tls.key_file` / `BOOELUO_NATS_TLS_CERT_FILE` + `BOOELUO_NATS_TLS_KEY_FILE` | Client certificate and unencrypted PEM key for mutual TLS; set both or neither |
| `tls.server_name` / `BOOELUO_NATS_TLS_SERVER_NAME` | Host name verified in the server certificate (default: the URL host) |

Any `tls.*` setting with a `nats://` URL is rejected at startup, so TLS settings can never be silently ignored. Certificate files are read when the connection is created; a missing or invalid file fails startup. Server verification is never disabled. (A server that itself requires TLS still upgrades a `nats://` connection, verified against the system trust store.)

### JetStream topology and provisioning

| Resource | Configuration |
|---|---|
| Stream `IMAGEGRAPH_JOBS` | subjects `imagegraph.jobs.*`, WorkQueuePolicy, file storage, max 256 MiB / 1,000,000 messages / 7 days, max message 16 KiB, DiscardNew (a full stream rejects publishes; rows stay pending), duplicate window 10 minutes, 1 replica |
| Stream `IMAGEGRAPH_EVENTS` | subjects `imagegraph.events.>`, LimitsPolicy, file storage, max 256 MiB / 1,000,000 messages / 24 hours, max message 16 KiB, DiscardOld, duplicate window 2 minutes; notifications only, SSE replay reads PostgreSQL |
| Consumer `worker-embedding` on `IMAGEGRAPH_JOBS` | durable pull consumer, filter `imagegraph.jobs.embedding`, AckExplicit, AckWait 60s, MaxDeliver 10, MaxAckPending 64, MaxWaiting 128, max fetch batch 64, deliver all |

Provisioning is an explicit one-shot step, never done implicitly by long-running roles:

```bash
BOOELUO_CONFIG=configs/booeluo.example.yaml go run ./cmd/migrate -provision-nats           # migrate, then create/check streams and consumer
BOOELUO_CONFIG=configs/booeluo.example.yaml go run ./cmd/migrate -verify -provision-nats   # check only
```

The desired configurations set every behavior-relevant field explicitly, including the ones left at their safe values: streams compare subjects, retention, storage, discard (and discard-new-per-subject), all limits including max messages per subject and max consumers, duplicate window, replicas, compression, placement, mirror/sources/transforms/republish, sealed, no-ack, rollup headers, deny delete/purge, direct get, message TTL/counter/atomic/batch/schedule features; the consumer compares durable name, filters, deliver/ack/replay policy, AckWait, MaxDeliver, backoff, MaxAckPending, MaxWaiting, pull request bounds (batch 64, expires 30s, 1 MiB), replicas, push settings (must be absent: pull consumer), headers-only, memory storage, inactive threshold (0, never removed), rate limit, sampling, start position, priority settings and pause (a consumer paused until a future time is drift).

Plain `migrate` never needs NATS. With `-provision-nats` it creates missing streams/consumers, accepts existing ones whose managed fields match (descriptions and server metadata are ignored), and fails with a list of differences on incompatible drift **without updating anything**; changing a stream or consumer is a deliberate operator migration. Concurrent provisioners are safe. The outbox role verifies the topology at startup and refuses to run if it is missing or incompatible. In Compose, the `migrate` service runs `-provision-nats`.

### Dispatch messages

Dispatch messages on `imagegraph.jobs.<step>` carry the versioned envelope (`internal/core/messaging`, `schema_version` 1):

```json
{"schema_version":1,"message_id":"<uuid>","job_id":"<uuid>","step_id":"<uuid>","asset_id":"<uuid>","asset_revision":1,
 "dispatch_generation":1,"step":"embedding","profile_id":"mock-embedding-v1","trace_id":"<uuid>"}
```

They contain identities only: no image bytes, vectors, URLs, file paths or credentials. The decoder is strict: at most 4 KiB, a single flat JSON object, every field required and non-null, no unknown or duplicate fields (names match exactly and case-sensitively, so `JOB_ID` is rejected rather than aliased to `job_id`), lowercase UUIDs, positive revision and generation, valid step and profile IDs (profile required for `embedding`), and the subject must match the step. Unknown `schema_version` values are rejected as unsupported. `postgres.DispatchMessage(traceID)` is the `StepStore.Queue` message builder that writes this envelope into the outbox row; an empty `traceID` uses the job's persisted `trace_id` (migration 0003), so every dispatch of a job carries the same trace ID. Messages are notifications: workers load authoritative state from PostgreSQL and check the dispatch generation.

### Outbox publisher

`cmd/outbox` (role `outbox`, `outbox:` config section) publishes committed outbox rows (`internal/modules/outbox`, `postgres.OutboxStore`, `natsjs.Publisher`). Delivery is **at least once; there is no exactly-once claim**:

- Claim: up to `batch_size` due `pending` rows (oldest due first) with `FOR UPDATE SKIP LOCKED`, setting `claimed_by` (unique per process) and `claim_expires_at = clock_timestamp() + claim_ttl`. Concurrent publishers never claim the same row; an expired claim (crashed publisher) is claimable again.
- Validate: the payload is strictly decoded on its subject and must agree with the row's message ID, schema version, job and step. A malformed (poison) row is marked `dead` immediately and never published.
- Publish: `PublishMsg` with header `Nats-Msg-Id` = the row's `message_id` (stable across retries; a deliberate redispatch gets a new row and dispatch generation) and the expected stream, then wait for the PubAck (bounded by `publish_timeout`). Only after the PubAck is the row marked `published` (with `published_at`), and only by its current claimant.
- Publish errors are classified (`natsjs.ClassifyPublishError`):
  - Broker unusable (`messaging.ErrBrokerUnusable`): no stream answers for the subject (stream missing or JetStream unavailable), the subject is captured by a different stream than expected, stream not found, JetStream not enabled, invalid subject. No attempt is counted; the row and the rest of the batch are released and the relay stops, so the process exits non-zero, is restarted by the container runtime and re-verifies the topology at startup (a briefly unavailable JetStream therefore causes restarts, not dead rows).
  - Message rejected (`messaging.ErrMessageRejected`): the message exceeds the server's max payload or the stream's max message size. Only that row is marked `dead`.
  - Everything else is transient (timeouts, lost or closed connection, full stream, other API errors) and follows the failure path below.
- Failure (transient): `attempts + 1`, `next_attempt_at = clock_timestamp() + delay`, claim cleared, `last_error` recorded (truncated, no secrets). The delay is capped exponential backoff with equal jitter, uniform in [d/2, d] with d = min(`backoff_max`, `backoff_base` × 2^(attempt−1)); `backoff_max` is at most 5 minutes. After the first failed publish the rest of the batch is released without counting attempts. After any store failure the loop waits a poll interval before the next batch, so a failing database cannot cause a hot loop. When `attempts` reaches `max_attempts` the row becomes `dead` and an error is logged; dead rows are never retried automatically (recovery of the affected step is the Coordinator's job via database state).
- Crash between PubAck and the database mark, or a PubAck lost to a timeout: the row is republished with the same `Nats-Msg-Id`, and within the jobs stream's 10-minute duplicate window JetStream acknowledges it as a duplicate and stores nothing new. The configuration caps guarantee that every retry of a row happens inside the window: the longest gap between two publishes of one row is max(`claim_ttl` ≤ 5m, `backoff_max` ≤ 5m) + `publish_timeout` (≤ 1m) + `poll_interval` (≤ 1m) + 10s store timeout ≈ 7m10s < 10m (enforced by a unit test). Duplicates can still reach consumers (broker redelivery after AckWait up to MaxDeliver, operator replays, broker state loss), so **consumers must be idempotent** and must not rely on broker deduplication.
- Shutdown (SIGINT/SIGTERM): stop claiming, finish the row in flight (bounded by `publish_timeout` + 10s store timeout, which `shutdown.timeout` must exceed), release unattempted claims, close connections, exit 0. A claim in progress when shutdown begins runs to completion (bounded by the store timeout) and its rows are released rather than left to expire. The process handles signals from its first instruction through the end of the drain; a signal during startup exits 0, and a second signal terminates immediately. Losing NATS permanently (reconnects exhausted) or an unusable broker exits non-zero.
- Startup checks: configuration, schema version (`Migrator.Verify`) and JetStream topology (`Verify`); the outbox never migrates or provisions.

Counters (published, duplicates, failed, dead, mark failures, released) are kept in process and logged at shutdown; metrics export comes with the health/metrics endpoints of a later branch.

### Coordinator

`cmd/coordinator` (role `coordinator`, `coordinator:` config section, PostgreSQL only) advances durable job state (`internal/modules/coordinator`, `postgres.SchedulerStore`). It runs no provider code, decodes no images and keeps no scheduling state in memory: every tick re-reads PostgreSQL, so a restarted coordinator resumes exactly where the database is. It is the single owner of the transitions below; the API only creates jobs (pending steps) and workers only claim, renew, complete, fail or supersede their own attempts.

Execution plan: P0 jobs bind the fixed, versioned plan `p0-embedding-v1` (`jobs.P0EmbeddingPlan`): one `embedding` step bound to the pinned profile `mock-embedding-v1`, `max_attempts` 3. `Plan.NewJob` produces the `jobs.NewJob` (canonical plan document, steps, request hash over asset, revision, plan version and profile bindings, optional trace ID). Plans are Go values with ordered steps whose dependencies name earlier steps (acyclic); there is no workflow language. A synthetic multi-step plan is covered by tests.

Each tick runs four phases, each bounded by a batch size; a failing phase is logged and the others still run. The loop ticks again at once while a phase hit its batch limit, otherwise after `poll_interval`.

1. Reclaim expired leases (`reclaim_batch_size`): `running` -> `retry_wait` (due after capped exponential backoff with full jitter, `retry_backoff_base`/`_max`) or `failed` (`lease_expired`) when attempts are exhausted; `cancel_requested` -> `canceled`. The expired attempt counts toward `max_attempts`; the fencing token is bumped.
2. Settle blocked dependents: a `pending` step whose dependency is `failed`, `canceled` or `superseded` can never run. It becomes `canceled` with `dependency_failed` (a dependency failed, also transitively) or `dependency_canceled`, or `superseded` with `input_invalidated`, so the job reaches a truthful terminal aggregate (`jobs.SettleDependents`).
3. Recover lost dispatches (`jobs.RedispatchPolicy`). `job_steps.dispatch_message_id` names the outbox row of the step's current dispatch generation:
   - row `dead` (the outbox gave up): redispatch at once;
   - row `published` but the step still `queued` (never claimed: broker MaxDeliver or retention dropped it, stream loss) after `stale_dispatch_after` × 2^min(redispatches, 4) since the publish: redispatch;
   - row still `pending`: wait, the outbox is still retrying with its own bounded attempts; queued steps whose row has been pending longer than `stale_dispatch_after` are counted and logged as a warning every tick (outbox not publishing), never silently ignored.

   A redispatch is the `queued -> queued` transition: new dispatch generation, new outbox row and message ID, `redispatch_count + 1`, event `step.redispatched`. It does not consume a worker attempt (`attempt` counts claims) and the old message is fenced at claim (`ErrStaleDispatch`). Budget: `max_redispatches` per step (default 3, counted across attempts, reset only by an explicit job retry). A lost dispatch beyond the budget (or with no attempt left) fails the step: `queued -> failed`, code `redispatch_exhausted`, category `transient` (an explicit retry may succeed once the broker or workers recover). `stale_dispatch_after` (default 15m) should exceed the jobs consumer's redelivery span (AckWait 60s × MaxDeliver 10) plus normal queueing delay; under a long worker backlog a step can be redispatched needlessly (the duplicate is fenced) and eventually fail with `redispatch_exhausted`.
4. Queue due work: `pending` steps whose dependencies all succeeded and `retry_wait` steps whose due time passed (database time) -> `queued` with a new dispatch generation, `dispatched_at`, `dispatch_message_id` and the dispatch outbox row (envelope with the job's trace ID) in the same transaction. Jobs with a cancel request are skipped (cancellation owns them).

Input invalidation: whenever the coordinator would queue or redispatch a step, and whenever a worker claims one, the bound asset revision must still be active with the asset generation the job was accepted with. Otherwise the step becomes `superseded` (`input_invalidated`) instead; no attempt starts and no message is written. A running attempt that discovers invalidated input (`CompleteEmbedding` returns `ErrInputInvalidated`) records it with `StepStore.Supersede`, under the same owner/token/generation/lease fencing as completion and only when the database confirms the input is no longer active (otherwise `ErrInvalidTransition`); a cancel request wins.

Concurrency: candidates are selected without locks, then each candidate is handled in its own transaction that locks the job row with `FOR UPDATE SKIP LOCKED` (a job busy in another transaction is retried next tick), locks the step and re-checks every condition under the lock. Two coordinators can tick concurrently without double-queuing or double-redispatching (tested); P0 still runs one replica. A crash or shutdown mid-transaction rolls back that candidate completely (state, outbox row and events are one transaction); a candidate found no longer eligible is rolled back too. A failing candidate never stops the batch (all phases, including lease reclaim, continue and report joined errors). Transient database errors leave the candidate for the next tick; a deterministic failure to build or validate its dispatch message (invalid envelope or outbox message) is not retried: the step fails with `dispatch_invalid` (permanent), so it cannot starve later candidates. Plan validation and the envelope share one rule for which steps need a provider profile (`jobs.StepRequiresProfile`).

Explicit job retry (`JobStore.Retry`, exposed by the API in a later branch, which also owns authorization): only a `failed` job without a cancel request; failed steps and dependency-canceled steps go back to `pending` with a fresh budget (`attempt` and `redispatch_count` 0, error and dispatch record cleared) on the same immutable plan, profile bindings and step definitions; fencing token and dispatch generation are kept, so earlier messages and attempts stay fenced; succeeded steps keep their result. Refused with `ErrInputInvalidated` when the bound revision is no longer active, the asset generation moved or a step was superseded, with `ErrCanceled` after a cancel request, and with `ErrInvalidTransition` for succeeded, canceled, superseded or in-progress jobs and after `jobs.MaxJobRetries` (10) retries. `jobs.retry_count` is incremented; events `job.retried` and `step.reset` are recorded.

Logs carry `job_id`, `step_id`, `trace_id`, states, attempt and dispatch generation for every change. Counters (ticks, failed ticks, queued, redispatched, reclaimed, settled, failed, superseded) are logged at shutdown; metrics export comes with the health/metrics endpoints of a later branch. SIGINT/SIGTERM stop ticking and exit 0 within `shutdown.timeout`.

### Embedding worker

`cmd/worker-embedding` (role `worker-embedding`, `worker:` config section, PostgreSQL and NATS) consumes embedding dispatches from the durable pull consumer `worker-embedding` with the shared runtime (`internal/runtime/worker`), the embedding handler (`internal/modules/embedding`), the deterministic mock embedder and the read-only input adapter. One replica and one attempt in flight by default (`worker.concurrency`, up to 64 = the consumer's MaxAckPending). At startup it verifies the schema, the JetStream topology and that the provider profile `mock-embedding-v1` is registered with exactly the embedder's definition; it never migrates, provisions or registers anything.

Protocol per delivery (acknowledge only after a durable outcome):

| Situation | Durable effect | Broker action |
|---|---|---|
| Malformed / unsupported envelope, other step, envelope inconsistent with the step/job, unknown step | none | `Term` (reason logged; never redelivered) |
| Claim: stale dispatch generation | none (proof: newer generation) | `Ack` |
| Claim: step not claimable (terminal, `retry_wait`, ...) or canceled | none (proof: state) | `Ack` |
| Claim: input invalidated | step `superseded` committed by the claim | `Ack` |
| Claim: step owned by another live attempt | none | `Nak` with delay = `lease_duration` (never acked away) |
| Claim/read: database error | none | `Nak` with `nak_delay` |
| Handler result committed (`CompleteEmbedding`) | step `succeeded` + embedding | `Ack` |
| Commit: cancel requested meanwhile | step `canceled` (cancel wins), no result | `Ack` |
| Commit / handler: input invalidated | `Supersede` -> `superseded` | `Ack` |
| Handler transient failure, timeout (`handler_timeout`), panic | `Fail` -> `retry_wait` (due after `retry_backoff_*`, full jitter) or `failed` when attempts are exhausted | `Ack` (no second broker retry) |
| Handler permanent failure (e.g. `input_content_mismatch`) | `Fail` -> `failed` | `Ack` |
| `cancel_requested` seen on renewal | handler stopped; `Fail` -> `canceled` | `Ack` |
| Lease lost / fenced (renewal refused, or no confirmed renewal for lease − renew interval) | nothing committed | `Nak` |
| Commit, `Fail` or `Supersede` fails (database down, fenced, lease expired) or the commit panics | nothing committed | `Nak` (lease expiry + Coordinator reclaim recover) |
| Shutdown: attempt still running at `drain_deadline` | `Fail` (`worker_shutdown`, transient) -> `retry_wait` | `Ack` |

- Fetching: each of the `concurrency` slots pulls one message at a time, so a message is processed the moment it arrives and a freed slot fetches again immediately; outstanding pulls never exceed free capacity. `InProgress` is sent on receipt, before the claim.
- Renewal: every `renew_interval` (≤ `lease_duration`/2, ≤ AckWait/2) the attempt renews its database lease (`StepStore.Renew`, database time) and sends JetStream `InProgress`, so a running attempt is never redelivered. Lease loss is decided by the database; transient renewal errors are tolerated until `lease_duration` − `renew_interval` (monotonic clock) passes without confirmation, one interval before the database lease expires. A commit that panics is treated as a failed commit (`Nak`). All commits are fenced on owner, fencing token, dispatch generation, unexpired lease and active input.
- Shutdown (SIGINT/SIGTERM): stop fetching (an in-progress pull is canceled; messages already received are `Nak`ed unstarted; a message the server still sends to the canceled pull is redelivered after AckWait), let in-flight attempts finish within `drain_deadline`, then cancel them (recorded as above, bounded by `store_timeout`; the canceled attempt counts toward `max_attempts`), close connections, exit 0. `shutdown.timeout` must exceed `drain_deadline` + 2 × `store_timeout`.
- Inputs: only the immutable revision the job is bound to, read from `worker.fixture_root` (or `worker.staging_root` for `staged_mock`, optional) through `os.Root` confinement (no traversal, no symbolic links, regular files only, `max_input_bytes`). Size and SHA-256 are verified against the registered revision before any byte is used; a mismatch is a permanent failure `input_content_mismatch` and no embedding is computed. Registered fixtures and staged inputs are immutable: never overwrite a registered file in place. An in-place overwrite fails every step that reads it, by design (the bytes no longer match the revision the job is bound to); new content needs a new reference or an explicit new revision. A missing file is transient (`input_unavailable`, bounded by max attempts).
- Mock vectors (`mock-embedding-v1`: provider `booeluo-mock`, model `sha256-mock-embedding` `v1`, dimension 8, preprocessing `raw-bytes.v1`): `seed = SHA-256("booeluo/mock-embedding.v1" ‖ 0x00 ‖ profile fingerprint ‖ SHA-256(bytes))`; component *i* = `2·u_i/2^32 − 1` with `u_i` the first 4 bytes (big endian) of `SHA-256(seed ‖ uint32be(i))`, magnitude raised to at least 2^-10, then L2-normalized to float32. Same bytes and profile give the same vector; any change of either changes it; every component is finite, non-zero and normal (validated before commit).
- Configuration bounds follow the provisioned consumer (AckWait 60s, MaxDeliver 10, MaxAckPending 64, MaxRequestExpires 30s; a unit test checks them): `concurrency` 1..64, `renew_interval` ≤ 30s, `fetch_max_wait` ≤ 30s, `handler_timeout` ≤ 10m (AckWait × MaxDeliver), `store_timeout` ≤ `lease_duration` − `renew_interval`, `fetch_max_wait` + `renew_interval` + `store_timeout` < AckWait (60s), `postgres.max_conns` ≥ 2 × `concurrency` + 1. Every key has a `BOOELUO_WORKER_*` override.

### HTTP API

`cmd/api` (role `api`, `api:` config section, PostgreSQL only) serves the processing API; the contract is `api/openapi.yaml` (OpenAPI 3.1, with examples; a unit test checks it covers exactly the registered routes). Status reads, listings and event streams work while NATS is down. The process starts even when PostgreSQL is unreachable or not migrated: `/health/live` stays 200 and `/health/ready` is 503 until the database answers and `Migrator.Verify` passes.

| Method and path | Access | Success | Errors |
|---|---|---|---|
| `POST /v1/jobs` | client/admin | 202 + `Location` (new, committed), 200 + `Idempotent-Replayed: true` (replay) | 400, 401, 409 `idempotency_conflict`, 413, 415, 422 `asset_not_found` / `asset_inactive`, 500, 503 |
| `POST /v1/uploads` | client/admin | 202 + `Location` (staged and committed), 200 replay | 400, 401, 404 `uploads_disabled`, 409, 411 `length_required`, 413, 415, 422, 500, 503, 507 (see [Staged mock uploads](#staged-mock-uploads)) |
| `GET /v1/jobs` | own jobs; admin all | 200 page + `next_cursor` | 400, 401 |
| `GET /v1/jobs/{id}` | owner/admin | 200 snapshot (steps, result availability) | 401, 404 |
| `GET /v1/jobs/{id}/events` | owner/admin | 200 `text/event-stream` | 400, 401, 404, 503 `too_many_streams` |
| `POST /v1/jobs/{id}/retry` | owner/admin | 202 | 404, 409 `job_not_retryable` / `job_canceled`, 422 `input_invalidated` |
| `POST /v1/jobs/{id}/cancel` | owner/admin | 202 (idempotent) | 404, 409 `job_finished` |
| `GET /v1/workers` | admin | 200 | 401, 403 |
| `GET /metrics` | admin | 200 Prometheus text 0.0.4 | 401, 403 |
| `GET /health/live`, `GET /health/ready` | none | 200 | 503 (`ready`: `database_unavailable` / `schema_not_ready`) |

- Authentication: `Authorization: Bearer <token>`. `api.principals` lists each caller with a `name` (`^[a-z][a-z0-9_]{0,31}$`, stored with its jobs), a `role` (`client` or `admin`) and a `token_file` (override: `BOOELUO_API_PRINCIPAL_<NAME>_TOKEN_FILE`); tokens are never read from YAML. Tokens are 32..1024 printable ASCII characters, unique per principal; only their SHA-256 digests are kept and a presented token is compared with every digest in constant time. Missing/unknown token: 401 with `WWW-Authenticate`; a client on an admin endpoint: 403; another principal's job: 404 (existence is not revealed).
- `POST /v1/jobs` body: `{"asset_id": "<uuid>", "asset_revision": 1}` or `{"source_key": "images/gradient-4x4.ppm"}` (a registered fixture, resolved to its current revision); unknown fields, trailing data, wrong types and bodies over `api.max_body_bytes` are rejected. The job binds the fixed plan `p0-embedding-v1` (`Plan.NewJob`); its trace ID is the request ID. `Idempotency-Key` (1..128 printable ASCII, no spaces) is required and scoped to principal + endpoint (`POST/v1/jobs`); it is bound to the hash of the resolved asset ID, revision, plan version and profile bindings, so the same key with the same content returns the existing job (200, also after a lost response or a concurrent duplicate; exactly one job is created) and with different content is 409. 202 is sent only after the job, its steps and the `job.accepted` event committed; a failed commit returns 5xx and nothing is stored. The stored job is looked up by key before the asset is resolved again: a replay of the original body returns the job even after the fixture got a new revision or was deactivated (a `source_key` replay matches when the key still names the job's asset), and any other body under the key is 409 — never 422 — while a new key resolves the fixture's current revision.
- Snapshot: aggregate and step states, attempts, timestamps (UTC RFC 3339), safe error category and code (never the stored message), `trace_id`, `last_event_seq` and `result.available` (true only when every result-producing step succeeded and its effective embedding is stored; `produced_by_this_job` is false when an earlier job's result was reused). No progress percentage or ETA.
- Listing: newest first with an opaque keyset cursor (`limit` 1..`api.max_page_size`, default `api.default_page_size`; `state` filter). `next_cursor` is set whenever a page is full (the next page may be empty). Unknown or repeated query parameters are 400.
- Retry/cancel take no body. Retry calls `JobStore.Retry` (failed jobs only, original plan). Cancel calls `JobStore.RequestCancel` (pending/queued/retry_wait steps canceled, running steps `cancel_requested`); it never deletes an image or asset.
- Event stream: replays `job_events` from PostgreSQL by the per-job gapless `seq` (`id:` field), then polls every `api.sse.poll_interval` (one job-row read per poll, at most `api.sse.batch_size` events per query). Resume with `Last-Event-ID` (EventSource does this) or `?after=<seq>` (header wins); a reconnect never skips or repeats a committed event. A `reset` event (with `id:` = the cursor the stream continues from) is sent for a malformed `Last-Event-ID` (`invalid_cursor`, replay from 0), a cursor beyond the job's latest event (`cursor_ahead`, replay from 0) or removed events (`events_expired`; there is no retention job in P0, so only after manual cleanup) — refetch the snapshot, then apply the following events. When the job is terminal and drained an `end` event is sent and the stream closes (an explicit retry later appends events; reconnect with the last ID). `: keepalive` comments after `api.sse.keepalive_interval` of silence; at most `api.sse.max_duration` per stream (then reconnect) and `api.sse.max_connections` streams per process (503 beyond). Streams lift the server write timeout and set a per-write deadline; a disconnect or failed write ends the stream; shutdown closes all streams first.
- Workers: P0 has no heartbeat registry; `/v1/workers` lists lease owners derived from active step leases (idle workers are not listed; an expired lease is listed until the coordinator reclaims it) plus this API's readiness.
- Metrics (`/metrics`, admin, no new dependency): `booeluo_api_http_requests_total{route,method,code}`, `booeluo_api_http_request_duration_seconds` (histogram by route pattern), `booeluo_api_jobs_accepted_total`, `_jobs_replayed_total`, `_idempotency_conflicts_total`, `booeluo_api_sse_connections`, `_sse_events_sent_total`, `_sse_resets_total`, `_sse_rejected_total`, and durable-state gauges read at scrape time: `booeluo_jobs{state}`, `booeluo_job_steps{state}`, `booeluo_outbox_pending`, `booeluo_outbox_dead`, `booeluo_outbox_oldest_pending_age_seconds`, `booeluo_job_steps_oldest_queued_age_seconds`, `booeluo_worker_lease_owners`, `booeluo_api_database_stats_up`. Labels are route patterns, methods, status codes and states only; job, step, worker and request IDs never appear.
- Accepted P0 limits: each `/metrics` scrape runs `GROUP BY` counts over `jobs`, `job_steps` and `outbox` (exact, unbounded by table size; admin-only and bounded by `api.request_timeout`, so scrape it at a modest interval). `/health/ready` is unauthenticated and pings PostgreSQL and reads `schema_migrations` on every call (the port is published on loopback only). An admin listing filtered by `state` across all principals has no matching index (`jobs_created_idx` is scanned and filtered), which is fine at P0 volumes. Authentication attempts are not rate limited.
- Limits and safety: listen `127.0.0.1:8080` by default; `read_header_timeout` 5s, `read_timeout` 15s, `write_timeout` 30s, `idle_timeout` 1m, `request_timeout` 10s per non-stream request (must be below `write_timeout`), body 16 KiB, page size ≤ 100 (≤ 500). Every response has `X-Request-Id` (a client-supplied lowercase UUID is honored); errors are `{"error": {"code", "message", "request_id"}}` without internal error text, SQL or file paths; details are logged under the request ID. TLS is off by default: set `api.tls.cert_file` and `key_file` (or `BOOELUO_API_TLS_*`) to serve HTTPS directly (TLS 1.2+), or terminate TLS in a reverse proxy in front of the loopback listener.

```bash
make secrets-init && make compose-up
TOKEN=$(cat deploy/secrets/api_client_token)
curl -si -X POST http://127.0.0.1:8080/v1/jobs -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -H 'Idempotency-Key: demo-1' \
  -d '{"source_key":"images/gradient-4x4.ppm"}'            # 202 + Location (repeat: 200, same job)
curl -s http://127.0.0.1:8080/v1/jobs/<id> -H "Authorization: Bearer $TOKEN"
curl -sN http://127.0.0.1:8080/v1/jobs/<id>/events -H "Authorization: Bearer $TOKEN"     # replay + follow until "end"
curl -sN http://127.0.0.1:8080/v1/jobs/<id>/events -H "Authorization: Bearer $TOKEN" -H 'Last-Event-ID: 3'
curl -s 'http://127.0.0.1:8080/v1/jobs?limit=10' -H "Authorization: Bearer $TOKEN"
curl -s -X POST http://127.0.0.1:8080/v1/jobs/<id>/cancel -H "Authorization: Bearer $TOKEN"
curl -s http://127.0.0.1:8080/metrics -H "Authorization: Bearer $(cat deploy/secrets/api_admin_token)"
```

### Staged mock uploads

`POST /v1/uploads` (when `api.uploads.enabled`) stages a small image as a **mock** input (`staged_mock` asset) and accepts a `p0-embedding-v1` job for it, which then follows the same coordinator → outbox → worker path as a fixture job. Staging is Processing-owned, bounded scratch storage: it is **not permanent or backed-up image storage** and implies nothing about Booru storage (permanent originals belong to Moebooru, outside P0). Responses label the input with `"storage": "mock_staging", "permanent": false`; the internal storage key is never returned.

- Request: the raw image bytes as the body (no multipart) with `Content-Type` `image/png`, `image/jpeg` or `image/x-portable-pixmap` (`api.uploads.allowed_formats`), `Content-Length` (required: chunked bodies get 411 `length_required`, so every upload reserves exactly its declared size and slow chunked uploads cannot pin the quota) and `Idempotency-Key`. No query parameters.
- Limits, all checked before anything is stored: body ≤ `api.uploads.max_bytes` (default 16 MiB; `Content-Length` and `http.MaxBytesReader`, 413 `upload_too_large`); a body that ends before `Content-Length` bytes (client aborted, connection lost) is 400 `body_incomplete` and never accepted; the format is sniffed from magic bytes and must match `Content-Type` (415 `unsupported_image_format` / `content_type_mismatch`); only the header is decoded from the first 128 KiB (`png.DecodeConfig`, `jpeg.DecodeConfig`, a local PPM P3/P6 header parser that also accepts a comment right after the magic number; no pixel data is decompressed; 422 `invalid_image`, also for a width or height above 2³¹−1); width × height ≤ `api.uploads.max_pixels` (computed overflow-safe; default 4096², 422 `too_many_pixels`).
- Timeouts: the body is bounded by the server read timeout (`api.read_timeout`, so raise it for large uploads on slow links). `api.request_timeout` does not run while the body is received: the key lookup before the body and the database phase after it each get a fresh `request_timeout` (canceled when the client disconnects), and the write deadline is extended by `api.write_timeout` once the body was read. The header checks run before a file is created.
- Idempotency: scope principal + `POST/v1/uploads`, bound to the content identity (`jobs.UploadRequest`: SHA-256, size, detected format, plan version, profile bindings). The key is looked up before anything is written: under an existing key the body is only hashed (no file, no quota) and answered with 200 (same content, `Idempotent-Replayed: true`) or 409 (different content). Concurrent requests with the same key create exactly one job: the accepting transaction rolls back for the others, which remove their files and answer 200 or 409.
- Durability (POSIX semantics): the body is streamed to `<staging_root>/.tmp/<random>.part` while hashing and counting; the file is fsynced and closed, hard-linked to a generated key `<2 hex>/<32 hex>.<ext>` (random, never client-controlled; a link fails instead of replacing an existing file and a colliding key is retried; each asset revision owns its own file even for identical bytes; the staging file system must support hard links), the temporary name is removed, and the shard and temporary directories (and the root when a shard directory was created) are fsynced. Only then are the asset (`source_key` = storage reference), its revision (SHA-256, size, relative `storage_ref`) and the job committed in one transaction; 202 follows the commit. A failed transaction returns no 202: the file is removed at once when the failure happened before COMMIT and no revision references it; when the COMMIT outcome is unknown (`jobs.ErrCommitOutcomeUnknown`) the file is kept, a replay of the request returns the job if it committed, and otherwise the cleanup loop removes the orphan after the grace period.
- Quota: `api.uploads.quota_bytes` (default 1 GiB) bounds finalized files plus uploads in progress; each upload reserves its `Content-Length` before writing. The api is the only writer, so usage is accounted in process: measured by a walk at startup and resynchronized by every cleanup scan. Over quota: 507 `staging_quota_exceeded`; a full file system (ENOSPC/EDQUOT): 507 `insufficient_storage`; other storage errors: 503 `staging_unavailable` (all with `Retry-After`, nothing stored). The volume itself is not size-limited by Compose; keep the quota below the free space of its file system.
- Worker: reads the staged file read-only from `worker.staging_root` through `os.Root` and verifies size and SHA-256 against the revision before embedding, exactly like fixtures. `worker.max_input_bytes` must be ≥ `api.uploads.max_bytes`: when one file configures both (uploads enabled and `worker.staging_root` set, as the Compose file does) the loader rejects a violation for both roles; with separate files per role keep it by hand.
- Cleanup (owner: the api role, because it is the only writer of the staging volume; the coordinator never touches files). Every `api.uploads.cleanup.interval` (default 1m) one bounded tick (at most `batch_size` removals + releases, default 100) runs `internal/modules/cleanup`:
  1. stale temporary files older than `orphan_grace` (default 1h; at least 10m, longer than any upload can take) are removed;
  2. release: active staged revisions that no non-terminal job references (job states other than succeeded/failed/canceled/superseded) and that were idle for `retention` (default 24h; no job bound to them changed and they were not created within it, in database time) are released (oldest first, continuing after the previous tick's last candidate and wrapping around, so candidates that keep failing cannot starve the others) in a locked transaction that re-checks those conditions and marks the revision invalidated and the asset deleted; then the file is removed. Terminal jobs therefore keep their input for `retention` so a failed job can still be retried explicitly; after release a retry answers 422 `input_invalidated` and the job snapshot and its results stay readable. Release and job creation on the same input serialize on the asset row lock, so an input is never released while a job references it;
  3. orphans: finalized files older than `orphan_grace` with no staged revision in the database are removed, and so are files of inactive (released or invalidated) revisions that no non-terminal job references.
  Only names of the generated layout that are regular files are touched (symbolic links and foreign entries are counted as `booeluo_staging_unexpected_entries` and left alone); fixtures live in another root and are never scanned. A file whose database state cannot be read is kept.
- Metrics (api `/metrics`): `booeluo_api_uploads_accepted_total`, `booeluo_api_uploads_rejected_total{reason}`, `booeluo_api_upload_bytes_total`, `booeluo_api_upload_files_discarded_total`, `booeluo_api_upload_files_kept_total`, `booeluo_staging_used_bytes`, `_reserved_bytes`, `_quota_bytes`, `_files`, `_temp_files`, `_unexpected_entries`, and `booeluo_staging_cleanup_{runs,failed_runs,temps_removed,released,released_files_removed,orphans_removed,inactive_removed}_total`.
- Configuration (`api.uploads`, validated for the api role only; env `BOOELUO_API_UPLOADS_*`): `enabled` (default false), `staging_root` (absolute, existing, writable; required when enabled; Compose: `/var/lib/booeluo/staging`), `max_bytes` 64 B..256 MiB, `max_pixels` 1..2²⁸, `allowed_formats` ⊆ {png, jpeg, ppm}, `quota_bytes` max_bytes..1 TiB, `cleanup.interval` 1s..1h, `cleanup.orphan_grace` 10m..7d, `cleanup.retention` 1m..90d, `cleanup.batch_size` 1..1000.

```bash
TOKEN=$(cat deploy/secrets/api_client_token)
curl -si -X POST http://127.0.0.1:8080/v1/uploads -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: image/png' -H 'Idempotency-Key: upload-1' --data-binary @small.png   # 202 + Location (repeat: 200)
```

`0004_api_listing` adds the listing indexes `jobs (principal, created_at DESC, id DESC)` and `jobs (created_at DESC, id DESC)`.

### Database migrations

The schema is defined by versioned SQL files embedded in the binaries (`internal/infrastructure/postgres/migrations/NNNN_name.sql`). Migrations run only through the one-shot `cmd/migrate` command, never during application startup:

```bash
BOOELUO_CONFIG=configs/booeluo.example.yaml go run ./cmd/migrate           # apply pending migrations
BOOELUO_CONFIG=configs/booeluo.example.yaml go run ./cmd/migrate -verify   # check only; non-zero exit if not up to date
```

- Each migration runs in its own transaction together with its `schema_migrations` record (version, name, SHA-256 checksum). A database-wide PostgreSQL advisory lock serializes concurrent runs; re-running is a no-op. A migrator waits at most `-lock-timeout` (default 60s, polling `pg_try_advisory_lock`, since advisory locks ignore `lock_timeout`) for a concurrent run and then fails without applying anything; releasing the lock is bounded too. `migrate -h` prints usage and exits 0.
- The migrator refuses to run (and `-verify` fails) when an applied migration's checksum differs from the embedded file, when the database records a migration unknown to the binary, or when applied versions have a gap. Never edit an applied migration; add a new, higher-numbered file.
- Application roles call `Migrator.Verify` at startup and must report not ready on `ErrSchemaNotMigrated` / `ErrSchemaIncompatible`.
- Migrations apply to the connection's current schema. `0001_init` creates the `vector` extension in `public` (`CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA public`), so the migrating role must be allowed to create it (the Compose database owner is).

`0002_job_steps_immutable` adds a trigger rejecting updates of a step's `job_id`, `name`, `depends_on`, `profile_id` and `max_attempts`; only execution state changes after creation.

`0003_coordinator` adds `jobs.trace_id` (uuid, random by default or supplied with the job, immutable by trigger; carried by every dispatch envelope), `jobs.retry_count`, and on `job_steps` the dispatch record `dispatched_at` (required while `queued`), `dispatch_message_id` (outbox row of the current generation) and `redispatch_count` (0..100), plus a partial index on queued steps. Existing queued rows are backfilled (`dispatched_at` from `updated_at`, `dispatch_message_id` from the step's latest outbox row). It applies on top of 0002 and on a fresh database (both tested).

Schema overview (`0001_init`): `assets` / `asset_revisions` (source type `fixture|staged_mock`, verified SHA-256 and size, safe relative storage reference, revision lifecycle, asset generation), immutable `provider_profiles`, `jobs` (request identity unique per principal + scope + idempotency key and bound to a request hash, bound asset revision/generation, immutable plan, aggregate state, per-job event cursor), `job_steps` (unique per job and name, dependencies, state, attempts, lease owner/expiry, fencing token, dispatch generation, due time, error), `job_events` (gapless per-job `seq`), `outbox` (unique `message_id`, subject, versioned JSON payload, publish status and retry/claim metadata) and `embeddings` (pgvector, one effective result per asset revision + profile, dimension enforced against the profile, attempt provenance). State vocabularies and invariants are CHECK constraints; leases and due times use database time.

Step state machine (`jobs` transition table): `pending -> queued | canceled | failed | superseded`, `queued -> running | queued | canceled | failed | superseded`, `running -> succeeded | retry_wait | failed | cancel_requested | superseded`, `retry_wait -> queued | canceled | failed | superseded`, `cancel_requested -> canceled`. Branch 04 added `queued -> queued` (redispatch), `queued -> failed` (redispatch budget exhausted), `pending/retry_wait/queued -> failed` (`dispatch_invalid`: the dispatch message can never be built), `pending/queued/retry_wait -> superseded` (input invalidated) and uses `pending -> canceled` for blocked dependents. Terminal states are never left by the runtime; the explicit job retry is a separate, authorized operation.

Execution primitives (`postgres.StepStore`, used by later Coordinator/Worker branches):

- Every transaction that changes a job's steps locks the job row first, then the step, serializing cancel, completion and reclaim per job.
- `Queue`: `pending` (dependencies succeeded) or due `retry_wait` → `queued`, new dispatch generation, dispatch time and message ID and outbox row in the same transaction; build the row with `postgres.DispatchMessage` (versioned dispatch envelope, see [Dispatch messages](#dispatch-messages)). Invalidated input supersedes the step instead (`ErrInputInvalidated`). The Coordinator uses the batch form (`SchedulerStore.QueueDue`).
- `Claim`: only a `queued` step with the matching dispatch generation; increments `attempt` and the fencing token and sets the lease from database time. Concurrent claims: exactly one wins. If the bound input is no longer active the step is superseded and `ErrInputInvalidated` returned (no attempt starts).
- `Supersede`: the owning attempt records invalidated input (`superseded`, `input_invalidated`), see [Coordinator](#coordinator).
- `Renew`, `CompleteEmbedding`, `Fail`: require the same owner, fencing token and dispatch generation and an unexpired lease; otherwise `ErrFenced` / `ErrStaleDispatch` / `ErrLeaseLost` and nothing changes. Completion additionally requires the bound asset revision to be active with the accepted generation (`ErrInputInvalidated`) and a finite, non-zero vector of the profile dimension without subnormal components (`ErrInvalidVector`, also for pgvector input errors 22003/22P02 and the profile-dimension foreign key). If cancellation was requested, cancel wins: the step becomes `canceled` and no result is written.
- One effective embedding per asset revision + profile: the first committed result stays effective; a later successful completion for the same pair reuses it (`Reused`) instead of adding a row.
- Database errors map to domain errors: deadlocks (40P01) and serialization failures (40001) to `ErrRetryable` (nothing committed; retry the whole operation), unique and immutability violations to `ErrConflict`, foreign key violations for missing referenced rows to `ErrNotFound`.
- Request idempotency: `NewJob.RequestHash` must be built with `jobs.JobRequest.Hash`, which covers the asset ID, asset revision, plan version, the step -> profile bindings and any outcome-changing request options (none in P0). Principal, scope and idempotency key are the key itself and are not hashed.
- Retry policy: transient failures go to `retry_wait` (due after a caller-supplied capped exponential backoff, `jobs.RetryPolicy`) while `attempt < max_attempts`; permanent failures and exhausted attempts are `failed`.
- Expired leases (`ReclaimExpired`): the expired attempt counts toward `max_attempts`. A `running` step goes to `retry_wait` (or `failed`, code `lease_expired`, when attempts are exhausted); `cancel_requested` becomes `canceled`. Reclaim bumps the fencing token, so the old holder is fenced immediately.

### Fixture registration

Fixtures are registered explicitly, never from message or request paths. `cmd/migrate` can register files under a fixture root after migrating:

```bash
go run ./cmd/migrate -config <file> -fixture-root testdata/fixtures -register-fixture images/sample.png
```

Provider profiles are seeded explicitly too: `migrate -seed-profiles` registers the built-in `mock-embedding-v1` profile (idempotent; a different definition under the same ID fails, since profiles are immutable). Workers verify the profile at startup and refuse to start without it. Compose runs `migrate -provision-nats -seed-profiles -fixture-root /var/lib/booeluo/fixtures -register-fixture images/gradient-4x4.ppm`.

The reference must be a clean relative path inside the root; traversal, symbolic links, non-regular files and files over `-fixture-max-bytes` (default 64 MiB) are rejected. The file's SHA-256 and size are verified and stored with the relative reference only. Re-registering identical content is a no-op; different content under the same reference is a conflict; re-registering a reference whose revision was invalidated (or whose asset was deleted) fails with `ErrInputInvalidated` (exit status 1) and does not revive it. Fixtures must be small, synthetic, non-private files.

### Integration tests

`go test ./...` skips PostgreSQL tests unless `BOOELUO_TEST_POSTGRES_DSN` is set. Run them against a disposable PostgreSQL 18 + pgvector instance (never a database holding real data):

```bash
podman run -d --name booeluo-it-pg -p 127.0.0.1:55432:5432 \
  -e POSTGRES_USER=it -e POSTGRES_PASSWORD=it -e POSTGRES_DB=it \
  docker.io/pgvector/pgvector:0.8.7-pg18-bookworm@sha256:38681dc6eaf55308e2a4c6de392d131652dcfac70e1263e35cd9b5ea3fe39782
BOOELUO_TEST_POSTGRES_DSN='postgres://it:it@127.0.0.1:55432/it?sslmode=disable' make test-integration
podman rm -f booeluo-it-pg
```

Each PostgreSQL test creates and drops its own schema, so tests run in parallel. They cover migrations (clean, no-op re-run, checksum tamper, unknown versions, concurrent runs, lock timeout, step identity immutability), transaction rollback, request idempotency, uniqueness, competing claims, expired and fenced attempts, revision/cancel result guards, effective-result uniqueness, vector validation and gapless event cursors under concurrent appends, the outbox primitives (claims with expiry and fencing, backoff in database time, dead rows, release, concurrent publishers never claiming the same row) and the coordinator (migration 0003 upgrade from 0002, repeated ticks without duplicate work or outbox rows, atomic rollback of a failed scheduling transaction, dependency settlement, restart with due retries, expired lease reclaim, stale and dead dispatch redispatch with the old generation fenced, exhausted budgets failing with `redispatch_exhausted`, lagging outbox reporting, two concurrent coordinators, supersede at queue/claim/redispatch/worker, job retry semantics and refusals). `internal/modules/coordinator` adds end-to-end tick tests (restart resumes from the database, concurrent coordinators). `internal/modules/api` runs the HTTP API against PostgreSQL: no 202 when the accepting transaction fails before commit (injected trigger) and success on replay after the fault, replay after a lost response, idempotency conflict, concurrent same-key requests creating one job, authentication and per-principal visibility, cancel and explicit retry, SSE resume with repeated disconnects while events are committed concurrently (no skipped or duplicated event), reset on a cursor ahead, `end` on a terminal job, and readiness failing before migration and passing after; staged uploads against PostgreSQL and a real staging directory: accepted upload with file, asset and job, replay and conflict without a second file, every rejection (size, format, mismatch, pixels, truncated header, quota) leaving no file or row, failures after the file was finalized (database error before COMMIT: file removed; COMMIT outcome unknown: file kept, replay returns the committed job, cleanup removes the uncommitted orphan after the grace period), concurrent same-key uploads (one job, one file), and cleanup (orphans and stale temporary files only after the grace period, release after retention with retry then refused, referenced and retained inputs, foreign entries and symlink targets never touched). The PostgreSQL package also tests `CreateStaged` (replay/conflict roll back the new asset; eight concurrent same-key calls create one job and one asset), lookups, release conditions and release racing job creation. `make test-e2e` (PostgreSQL + NATS, `BOOELUO_TEST_E2E=1`) runs coordinator, outbox relay and worker in-process behind the HTTP API: POST -> succeeded snapshot with the result available, SSE from `job.accepted` to `end`, replay and result reuse; and a staged PNG upload (after the roles idled beyond the worker drain deadline) read by the worker from the then read-only staging directory, whose stored vector equals the mock embedding of the uploaded bytes. `internal/modules/embedding` runs the real worker runtime, handler, mock embedder and input adapter against PostgreSQL with in-memory deliveries: success with the deterministic vector, duplicate delivery (sequential and while another attempt owns the lease), stalled attempt with expired lease reclaimed and fenced at commit plus the stale old generation acknowledged, cancel during the run and at commit, revision invalidated mid-run, superseded at claim, transient (retry_wait, acknowledged once) and permanent failures, hash mismatch (no embedding), malformed message and database unavailable at commit (not acknowledged, recovered by reclaim).

NATS integration tests (`internal/infrastructure/natsjs`, including the outbox end to end) additionally need a disposable NATS server with JetStream; they delete and recreate the `IMAGEGRAPH_*` streams and run serially:

```bash
podman run -d --name booeluo-it-nats -p 127.0.0.1:54222:4222 \
  docker.io/library/nats:2.15.3-alpine3.22@sha256:558394a23dd3c36f2d3a64b51865fd09908010e80a542cea5e75c2af543ed62a \
  -js --user it --pass itpass
BOOELUO_TEST_POSTGRES_DSN=... BOOELUO_TEST_NATS_URL=nats://127.0.0.1:54222 \
  BOOELUO_TEST_NATS_USER=it BOOELUO_TEST_NATS_PASSWORD=itpass make test-integration
podman rm -f booeluo-it-nats
```

They cover provisioning (idempotent, verify-only, stream and consumer drift refused without modification), the end-to-end path from a queued step's outbox row to a consumed and validated envelope with `Nats-Msg-Id`, republish after PubAck deduplicated, an unavailable broker (row stays pending with recorded attempt and backoff, then dead after max attempts) and poison rows, plus the worker over JetStream: fixture -> coordinator -> outbox relay -> worker with the vector persisted and the message acknowledged, a duplicate publication acknowledged without a second result, a poison message terminated and not redelivered, and shutdown drain (in-flight attempt finished and acknowledged; past the drain deadline recorded as `worker_shutdown` retry).

Rootless Podman notes:

- Compose health checks (and therefore `up --wait`) are run by Podman through systemd user timers, and the default network's DNS (`aardvark-dns`) is started through the systemd user bus. Both need a normal logged-in systemd user session (`XDG_RUNTIME_DIR=/run/user/<uid>`).
- `restart: unless-stopped` restarts crashed containers; restarting containers after a reboot additionally requires `systemctl --user enable podman-restart.service`.
- Memory limits require the cgroup v2 memory controller to be delegated to the user (the default on current systemd distributions).

## Branches

- `main`: Default branch for stable baseline and reviewed changes.
- `dev`: Active development and integration.
