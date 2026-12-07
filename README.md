# booeluo

A self-hosted personal illustration library and event-driven image processing system.

booeluo uses [Moebooru](https://github.com/moebooru/moebooru) as the authority for original images and native Booru metadata. Go services handle validated uploads, durable background jobs, provider-backed analysis, search and derived data. A React/TypeScript Web UI talks to the Go API. Processing never writes directly to Moebooru's database or image directory.

## Start here

**First installation:** follow [docs/installation.md](docs/installation.md) from top to bottom. It explains prerequisites, commands, expected results, the first stored image and safe troubleshooting. No external AI account or API key is required to get the basic stack and private image library running.

| I want to... | Read |
|---|---|
| Install from an empty Linux machine | [Installation guide](docs/installation.md) |
| Open the modern browser UI | [Local Web UI step by step](docs/ui-development.md#local-web-ui-step-by-step) |
| Install and operate the native image library | [Booru deployment](docs/booru.md) |
| Change ports, database hosts or other settings | [Configuration](docs/configuration.md) |
| Restart, troubleshoot, back up or upgrade | [Operations](docs/operations.md) |
| Understand the security boundaries | [Security](docs/security.md) |

The Makefile defaults to Podman; Docker is supported through `CONTAINER_ENGINE=docker` with a compatible Docker Compose v2 provider. The beginner guide uses one host, one bundled PostgreSQL server and one bundled NATS server. Moebooru stores its own data in a separate database. All default host ports are loopback-only.

## Current status

- The durable processing pipeline, storage ingestion, upload security gate and native metadata are implemented.
- Semantic analysis, real provider adapters, retrieval/reranking, regions, comparison, graph, Atlas, lifecycle tracking, and the Web UI are implemented with partial live acceptance. Default Compose is not yet a complete real-provider or browser-UI installer.
- The existing writeback ledger is off by default; production sends are refused. The automatic OR writeback change has not been integrated on the current baseline.
- Root config v2 is a read-only CLI preview. Migration 0025 introduces the native budget schema, not a new provider execution path.
- Human-account integration, RBAC and personal favorites management remain future work.

See [historical acceptance evidence](docs/acceptance.md) and the [latest semantic/live handoffs](docs/acceptance.md#semantic-booru-acceptance) for verified scope and remaining gaps. A feature being implemented is not proof that all deployment paths pass. Expect breaking changes in `dev`.

## How it fits together

```mermaid
flowchart LR
  UI[Web UI / API client] --> API[Go API]
  API --> PG[(Processing PostgreSQL + pgvector)]
  API --> Stage[Staging / upload receipts]
  PG --> Coord[Coordinator]
  Coord --> PG
  PG --> Outbox
  Outbox --> NATS[(NATS JetStream)]
  NATS --> Ingest[Ingestion + security gate]
  NATS --> Metadata[Metadata worker]
  NATS --> AI[Embedding / attributes / vision]
  Stage --> Ingest
  Ingest -->|HTTP upload and verify| Booru[Moebooru]
  Metadata -->|HTTP read| Booru
  Booru --> Native[(Originals + native database)]
  Ingest --> PG
  Metadata --> PG
  AI --> PG
```

PostgreSQL is the durable source of Processing job state. JetStream carries work notifications; leases and idempotent fenced commits protect against duplicate or stale execution. Storage is verified before staged originals are released. See [Architecture](docs/architecture.md).

## Development and documentation

| Reference | Contents |
|---|---|
| [Architecture](docs/architecture.md) | Components, plans, job lifecycle and recovery |
| [Configuration](docs/configuration.md) | YAML, environment variables, secrets and Compose settings |
| [Operations](docs/operations.md) | Bootstrap, health, recovery, backup and upgrade |
| [Booru](docs/booru.md) | Pinned native image board, storage and metadata |
| [UI development](docs/ui-development.md) | Web build, sessions, media and local development |
| [Testing](docs/testing.md) | Unit, integration, E2E and isolated acceptance tests |
| [Acceptance](docs/acceptance.md) | Historical results and outstanding verification |
| [Security](docs/security.md) | Threat model, limitations and reporting |
| [OpenAPI](api/openapi.yaml) | HTTP API contract |
| [Backup reference](deploy/backup/README.md) | Backup and restore format, guards and drill |

Developers use the Go version specified in `go.mod`. To check code without starting the production stack:

```bash
make fmt-check vet test build
make test-race
make compose-config
# With Node.js and pnpm installed:
make web-install
make web-test web-build
```

Follow [testing.md](docs/testing.md) before any integration or live tests. Never test against a database, broker or image collection containing real user data.

`main` is the stable branch; work is integrated on `dev` first. **All repository Markdown documentation must be written in English**, including README, guides, ADRs, handoffs and agent instructions. Keep operational guides beginner-friendly, preserve historical test evidence, and distinguish implemented code from verified deployment behavior.

## Security

Keep the default loopback exposure, credentials and backups private. Moebooru's original-file URLs are not fully access-controlled. Do not expose the native service publicly or disable upload verification, external-transfer approval, or guarded-writeback requirements to make an installation succeed. For reporting, see [docs/security.md](docs/security.md#reporting-issues).
