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
- `internal/core/` holds the stable shared spine (configuration, lifecycle, logging). Feature modules and adapters are added by later branches only when needed.
- Configuration: `internal/core/config` is the shared loader and holds the settings common to every role. The final design is per-service: each role gets its own configuration schema, defaults, validation and file (for example `configs/api.yaml`), introduced in that role's feature branch and loaded through the shared loader. Each role resolves and validates only the dependencies it requires (`api`, `coordinator` and `migrate`: PostgreSQL; `outbox` and `worker-embedding`: PostgreSQL and NATS); there is no global mandatory dependency. During bootstrap, `configs/booeluo.example.yaml` is a shared secret-free example. Every key can be overridden by a `BOOELUO_*` environment variable. Passwords are never read from YAML; use `password_file` / `BOOELUO_*_PASSWORD_FILE` (preferred) or `BOOELUO_*_PASSWORD`.
- `Dockerfile` is a shared multi-stage build selected with `--build-arg SERVICE=<role>`; no role image is buildable until its `cmd/<role>` exists.

### Commands

```bash
make check          # gofmt check, go vet, go test, go build, compose config
make test-race      # go test -race ./...
make secrets-init   # create random local secrets in deploy/secrets/ (git-ignored, never overwritten)
make compose-up     # start PostgreSQL/pgvector and NATS JetStream; waits for health checks
make compose-down   # stop containers, keep durable volumes
```

`deploy/compose.yaml` currently runs only infrastructure: PostgreSQL 18 with pgvector and NATS JetStream, with durable named volumes, health checks, and host ports bound to `127.0.0.1` only (override with `BOOELUO_POSTGRES_HOST_PORT` / `BOOELUO_NATS_HOST_PORT`). Use `podman compose -p <name> -f deploy/compose.yaml ...` for an isolated project; volume names are project-scoped. `podman compose ... down -v` deletes data and should only be used deliberately. Image references are fully qualified (`docker.io/...`) so Podman never relies on short-name resolution.

Rootless Podman notes:

- Compose health checks (and therefore `up --wait`) are run by Podman through systemd user timers, and the default network's DNS (`aardvark-dns`) is started through the systemd user bus. Both need a normal logged-in systemd user session (`XDG_RUNTIME_DIR=/run/user/<uid>`).
- `restart: unless-stopped` restarts crashed containers; restarting containers after a reboot additionally requires `systemctl --user enable podman-restart.service`.
- Memory limits require the cgroup v2 memory controller to be delegated to the user (the default on current systemd distributions).

## Branches

- `main`: Default branch for stable baseline and reviewed changes.
- `dev`: Active development and integration.
