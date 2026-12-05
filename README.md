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
- `internal/core/` holds the stable shared spine (configuration, lifecycle, logging) and `internal/core/jobs`, the processing domain contract: step states and the legal transition table, aggregate job status, error categories and typed errors, retry backoff, provider profiles, asset content references, vector validation and request hashing. It has no infrastructure dependencies.
- `internal/infrastructure/` holds adapters: `postgres` (pool, transactions, migrations and the durable job primitives) and `fixturefs` (confined, verified fixture file reads). Consumers define the small interfaces they need; adapters expose concrete stores (`AssetStore`, `ProfileStore`, `JobStore`, `StepStore`) wired in `cmd/*`. Feature modules are added by later branches only when needed.
- Configuration: `internal/core/config` is the shared loader and holds the settings common to every role. The final design is per-service: each role gets its own configuration schema, defaults, validation and file (for example `configs/api.yaml`), introduced in that role's feature branch and loaded through the shared loader. Each role resolves and validates only the dependencies it requires (`api`, `coordinator` and `migrate`: PostgreSQL; `outbox` and `worker-embedding`: PostgreSQL and NATS); there is no global mandatory dependency. During bootstrap, `configs/booeluo.example.yaml` is a shared secret-free example. Every key can be overridden by a `BOOELUO_*` environment variable. Passwords are never read from YAML; use `password_file` / `BOOELUO_*_PASSWORD_FILE` (preferred) or `BOOELUO_*_PASSWORD`.
- `Dockerfile` is a shared multi-stage build selected with `--build-arg SERVICE=<role>`; no role image is buildable until its `cmd/<role>` exists.

### Commands

```bash
make check          # gofmt check, go vet, go test, go build, compose config
make test-race      # go test -race ./...
make secrets-init   # create random local secrets in deploy/secrets/ (git-ignored, never overwritten)
make compose-up     # start PostgreSQL/pgvector and NATS JetStream; waits for health checks
make compose-down   # stop containers, keep durable volumes
make migrate        # build bin/migrate
make test-integration  # PostgreSQL integration tests; requires BOOELUO_TEST_POSTGRES_DSN
```

`deploy/compose.yaml` currently runs only infrastructure: PostgreSQL 18 with pgvector and NATS JetStream, with durable named volumes, health checks, and host ports bound to `127.0.0.1` only (override with `BOOELUO_POSTGRES_HOST_PORT` / `BOOELUO_NATS_HOST_PORT`). Use `podman compose -p <name> -f deploy/compose.yaml ...` for an isolated project; volume names are project-scoped. `podman compose ... down -v` deletes data and should only be used deliberately. Image references are fully qualified (`docker.io/...`) so Podman never relies on short-name resolution.

### Database migrations

The schema is defined by versioned SQL files embedded in the binaries (`internal/infrastructure/postgres/migrations/NNNN_name.sql`). Migrations run only through the one-shot `cmd/migrate` command, never during application startup:

```bash
BOOELUO_CONFIG=configs/booeluo.example.yaml go run ./cmd/migrate           # apply pending migrations
BOOELUO_CONFIG=configs/booeluo.example.yaml go run ./cmd/migrate -verify   # check only; non-zero exit if not up to date
```

- Each migration runs in its own transaction together with its `schema_migrations` record (version, name, SHA-256 checksum). A database-wide PostgreSQL advisory lock serializes concurrent runs; re-running is a no-op.
- The migrator refuses to run (and `-verify` fails) when an applied migration's checksum differs from the embedded file, when the database records a migration unknown to the binary, or when applied versions have a gap. Never edit an applied migration; add a new, higher-numbered file.
- Application roles call `Migrator.Verify` at startup and must report not ready on `ErrSchemaNotMigrated` / `ErrSchemaIncompatible`.
- Migrations apply to the connection's current schema. `0001_init` creates the `vector` extension in `public` (`CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA public`), so the migrating role must be allowed to create it (the Compose database owner is).

Schema overview (`0001_init`): `assets` / `asset_revisions` (source type `fixture|staged_mock`, verified SHA-256 and size, safe relative storage reference, revision lifecycle, asset generation), immutable `provider_profiles`, `jobs` (request identity unique per principal + scope + idempotency key and bound to a request hash, bound asset revision/generation, immutable plan, aggregate state, per-job event cursor), `job_steps` (unique per job and name, dependencies, state, attempts, lease owner/expiry, fencing token, dispatch generation, due time, error), `job_events` (gapless per-job `seq`), `outbox` (unique `message_id`, subject, versioned JSON payload, publish status and retry/claim metadata) and `embeddings` (pgvector, one effective result per asset revision + profile, dimension enforced against the profile, attempt provenance). State vocabularies and invariants are CHECK constraints; leases and due times use database time.

Execution primitives (`postgres.StepStore`, used by later Coordinator/Worker branches):

- Every transaction that changes a job's steps locks the job row first, then the step, serializing cancel, completion and reclaim per job.
- `Queue`: `pending` (dependencies succeeded) or due `retry_wait` → `queued`, new dispatch generation and outbox row in the same transaction.
- `Claim`: only a `queued` step with the matching dispatch generation; increments `attempt` and the fencing token and sets the lease from database time. Concurrent claims: exactly one wins.
- `Renew`, `CompleteEmbedding`, `Fail`: require the same owner, fencing token and dispatch generation and an unexpired lease; otherwise `ErrFenced` / `ErrStaleDispatch` / `ErrLeaseLost` and nothing changes. Completion additionally requires the bound asset revision to be active with the accepted generation (`ErrInputInvalidated`) and a finite, non-zero vector of the profile dimension (`ErrInvalidVector`). If cancellation was requested, cancel wins: the step becomes `canceled` and no result is written.
- One effective embedding per asset revision + profile: the first committed result stays effective; a later successful completion for the same pair reuses it (`Reused`) instead of adding a row.
- Retry policy: transient failures go to `retry_wait` (due after a caller-supplied capped exponential backoff, `jobs.RetryPolicy`) while `attempt < max_attempts`; permanent failures and exhausted attempts are `failed`.
- Expired leases (`ReclaimExpired`): the expired attempt counts toward `max_attempts`. A `running` step goes to `retry_wait` (or `failed`, code `lease_expired`, when attempts are exhausted); `cancel_requested` becomes `canceled`. Reclaim bumps the fencing token, so the old holder is fenced immediately.

### Fixture registration

Fixtures are registered explicitly, never from message or request paths. `cmd/migrate` can register files under a fixture root after migrating:

```bash
go run ./cmd/migrate -config <file> -fixture-root testdata/fixtures -register-fixture images/sample.png
```

The reference must be a clean relative path inside the root; traversal, symbolic links, non-regular files and files over `-fixture-max-bytes` (default 64 MiB) are rejected. The file's SHA-256 and size are verified and stored with the relative reference only. Re-registering identical content is a no-op; different content under the same reference is a conflict. Fixtures must be small, synthetic, non-private files.

### Integration tests

`go test ./...` skips PostgreSQL tests unless `BOOELUO_TEST_POSTGRES_DSN` is set. Run them against a disposable PostgreSQL 18 + pgvector instance (never a database holding real data):

```bash
podman run -d --name booeluo-it-pg -p 127.0.0.1:55432:5432 \
  -e POSTGRES_USER=it -e POSTGRES_PASSWORD=it -e POSTGRES_DB=it \
  docker.io/pgvector/pgvector:0.8.7-pg18-bookworm@sha256:38681dc6eaf55308e2a4c6de392d131652dcfac70e1263e35cd9b5ea3fe39782
BOOELUO_TEST_POSTGRES_DSN='postgres://it:it@127.0.0.1:55432/it?sslmode=disable' make test-integration
podman rm -f booeluo-it-pg
```

Each test creates and drops its own schema, so tests run in parallel. They cover migrations (clean, no-op re-run, checksum tamper, unknown versions, concurrent runs), transaction rollback, request idempotency, uniqueness, competing claims, expired and fenced attempts, revision/cancel result guards, effective-result uniqueness, vector validation and gapless event cursors under concurrent appends.

Rootless Podman notes:

- Compose health checks (and therefore `up --wait`) are run by Podman through systemd user timers, and the default network's DNS (`aardvark-dns`) is started through the systemd user bus. Both need a normal logged-in systemd user session (`XDG_RUNTIME_DIR=/run/user/<uid>`).
- `restart: unless-stopped` restarts crashed containers; restarting containers after a reboot additionally requires `systemctl --user enable podman-restart.service`.
- Memory limits require the cgroup v2 memory controller to be delegated to the user (the default on current systemd distributions).

## Branches

- `main`: Default branch for stable baseline and reviewed changes.
- `dev`: Active development and integration.
