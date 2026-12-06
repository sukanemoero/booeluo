# booeluo

booeluo is an event-driven image processing engine, written in Go, for a personal illustration collection. The images themselves live in a self-hosted [Moebooru](https://github.com/moebooru/moebooru) instance, which booeluo talks to only through its HTTP API. booeluo builds everything derived from those images and keeps it in its own database: image embeddings today, and later AI observations and a knowledge graph for exploring visual and semantic relationships between pictures.

It is a single-host, early-stage project. The processing pipeline, durable job handling and permanent storage work end to end; the embedding model is still a mock, so nothing semantically useful comes out of it yet.

## Key features

- **Durable jobs and plans.** Jobs, their execution plans, steps, results and events are stored in PostgreSQL (with pgvector), the single source of truth. Plans can have multiple steps with dependencies, retries, cancellation and explicit re-runs.
- **Reliable delivery.** Work is published through a transactional outbox to NATS JetStream. Delivery is at least once, every consumer is idempotent, and lost messages or expired leases are recovered from database state.
- **Fenced worker leases.** A worker holds a time-limited lease on its step and every write is fenced by it, so a stalled or duplicate worker can never overwrite a newer attempt.
- **REST API with live progress.** Idempotent job submission (`Idempotency-Key`), raw image uploads into a bounded staging area, job status over REST and live progress over Server-Sent Events.
- **Opt-in permanent storage.** The `p1-storage-v1` and `p1-storage-v2` plans upload images to a pinned Moebooru, read the stored original back and verify it. Uncertain uploads are reconciled rather than blindly repeated.
- **Versioned source metadata.** `p1-storage-v2` reads each stored post's tags, rating, source and other fields back from Moebooru into versioned snapshots, with owner-requested refreshes.
- **Backup, restore and upgrade.** Coordinated backup and restore of the database, the Booru and the staging volume, and an in-place upgrade path from P0.
- **Least privilege.** Per-role PostgreSQL logins with only the privileges each role needs, a separate database and roles for Moebooru, and a threat model with documented gaps.
- **Mock embeddings, for now.** The embedding worker uses a deterministic mock: vectors are stable for the same bytes but derived from a hash and carry no meaning.

## How it works

booeluo runs as a few small, separate processes that share one PostgreSQL database:

```mermaid
flowchart LR
  client[HTTP client] --> api[api]
  api --> pg[(PostgreSQL + pgvector)]
  api --> staging[(staging volume)]
  migrate[migrate, one-shot] -.-> pg
  migrate -.-> nats
  coord[coordinator] <--> pg
  pg --> outbox[outbox]
  outbox --> nats[(NATS JetStream)]
  nats --> emb[worker-embedding]
  nats --> ingest[worker-ingestion]
  nats --> meta[worker-metadata]
  emb --> pg
  ingest --> pg
  meta --> pg
  staging -. read-only .-> emb
  staging -. read-only .-> ingest
  ingest -- HTTP API: upload, verify --> booru[Moebooru]
  meta -- HTTP API: read --> booru
```

| Role | Responsibility |
|---|---|
| `api` | Accepts jobs and uploads, serves job status and event streams. Talks only to PostgreSQL, so status works while NATS is down. |
| `coordinator` | Decides which steps are ready and writes dispatch messages to the outbox table in the same transaction. |
| `outbox` | Publishes committed outbox rows to JetStream and marks them published once acknowledged. |
| `worker-embedding` | Claims a step, reads the input and stores the (mock) embedding. |
| `worker-ingestion` | Opt-in. Uploads a staged image to Moebooru, reads the stored original back and binds the asset to the post. |
| `worker-metadata` | Opt-in. Reads a stored post's source metadata through the Booru API and records a versioned snapshot. |
| `migrate` | One-shot: applies schema migrations, seeds provider profiles and fixtures, creates the JetStream streams. |

**Job lifecycle.** A client submits a job (or an upload) to `api`, which records the job and its plan in PostgreSQL. The `coordinator` finds steps whose dependencies are satisfied and writes a dispatch to the outbox in the same transaction; `outbox` publishes it to JetStream. A worker pulls the dispatch, claims the step under a lease, does the work and commits the result fenced by that lease; the coordinator then dispatches the next step, and the job's state follows from its steps until all are terminal. Every transition is recorded as an event that clients can follow over SSE. booeluo never writes into Moebooru's database or image directory; storage is verified before a staged original is released. See [docs/architecture.md](docs/architecture.md) for the full lifecycle, delivery and recovery design.

## Project status

| Milestone | State |
|---|---|
| P0: fixture-backed embedding pipeline with staged uploads, single-host Compose | done |
| P1: Storage First, permanent verified storage in Moebooru before any AI work | done |

P1 was delivered in five steps:

| Step | Scope |
|---|---|
| B1 | Per-role PostgreSQL configuration, least-privilege database roles, bootstrap of zero, one or two PostgreSQL servers |
| B2 | Pinned Moebooru deployment (own database roles, sign-ups disabled, service account) and a verified HTTP client |
| B3 | Storage ingestion pipeline (`p1-storage-v1`) with read-back verification and reconciliation of uncertain uploads |
| B4 | Metadata worker (`p1-storage-v2`) with versioned source-metadata snapshots and refreshes |
| B5 | Storage acceptance: fault, topology and TLS/auth matrices, backup/restore drill, P0 upgrade and a security review |

What was verified, and how, is recorded in [docs/acceptance.md](docs/acceptance.md).

Not there yet: handling content replaced inside Moebooru (detected and reported as `content_conflict` only), a read-only Booru credential for the metadata worker, Prometheus-based monitoring, real embedding and vision models, consistency checks between the Booru and derived data, vector search, the knowledge graph and a web UI. **Expect breaking changes** to the API, the database schema and the configuration.

## Getting started

You need Linux with Podman (or Docker) and Docker Compose v2.20.2 or later as the compose provider, GNU make, git, and `curl` and `jq` for the examples; the images are built inside containers, so Go is only needed for development. The minimal local stack is:

```bash
make secrets-init   # random local passwords and tokens in deploy/secrets/
make compose-up     # build, start and wait until every service is healthy
```

The API then listens on `http://127.0.0.1:8080`. [docs/installation.md](docs/installation.md) walks through the whole setup step by step: first job, uploads, the opt-in Booru storage, and stopping the stack.

## Documentation

| Document | Contents |
|---|---|
| [docs/installation.md](docs/installation.md) | Step-by-step installation guide for a first local setup |
| [docs/operations.md](docs/operations.md) | Running the stack: Compose, bootstrap, storage, TLS, health, backup, upgrades |
| [docs/configuration.md](docs/configuration.md) | Every configuration section, environment overrides, secrets and local Compose files |
| [docs/architecture.md](docs/architecture.md) | Components, job lifecycle, delivery, recovery, storage and metadata flows |
| [docs/booru.md](docs/booru.md) | The Moebooru deployment, its client, storage ingestion and the metadata worker |
| [docs/security.md](docs/security.md) | Threat model, security controls, known gaps and how to report issues |
| [docs/testing.md](docs/testing.md) | Test suites, the services they need and what they cover |
| [docs/acceptance.md](docs/acceptance.md) | What P0 and P1 have actually been verified to do, and what is deferred |
| [api/openapi.yaml](api/openapi.yaml) | OpenAPI specification of the HTTP API |
| [deploy/backup/README.md](deploy/backup/README.md) | Backup and restore reference: contents, format, trust model, drill |
| [tests/acceptance/STORAGE.md](tests/acceptance/STORAGE.md) | Storage fault matrix, topology and TLS/auth acceptance runners |

[configs/booeluo.example.yaml](configs/booeluo.example.yaml) is a commented example configuration.

## Development

```bash
make check      # gofmt check, go vet, unit tests, build, Compose file validation
make test       # unit tests only
make test-race  # unit tests with the race detector
```

Unit tests need no services. Integration (`make test-integration`), end-to-end (`make test-e2e`) and acceptance suites (`make test-acceptance`, `make test-storage-acceptance`, `make acceptance-topology`, `make acceptance-tlsauth`) need disposable PostgreSQL, NATS or a Compose project; [docs/testing.md](docs/testing.md) explains what each one needs. Never point tests at a database or broker that holds real data.

`main` is the stable branch; work is integrated on `dev` first.

## Repository layout

```text
api/            OpenAPI specification
cmd/            one main package per binary: api, coordinator, outbox, worker-embedding,
                worker-ingestion, worker-metadata, migrate, booru-config
configs/        example configuration
deploy/         Compose files, Compose configuration, NATS and PostgreSQL provisioning,
                the Moebooru image, backup and restore, local secrets
docs/           installation, operations, configuration, architecture and other guides
internal/
  core/           configuration, lifecycle, logging, the job model and message contracts
  infrastructure/ PostgreSQL, NATS JetStream, Moebooru, fixture and staging adapters
  modules/        api, coordinator, outbox, embedding, ingestion, metadata, cleanup
  runtime/        shared worker runtime, health listeners and heartbeats
tests/          acceptance, fault-injection, topology, backup, bootstrap, Booru and privilege tests
testdata/       small synthetic fixtures
Dockerfile      shared multi-stage build for all role images
Makefile        build, test, Compose, Booru and backup commands
```

## Security

See [docs/security.md](docs/security.md) for the threat model and known gaps, and its [Reporting issues](docs/security.md#reporting-issues) section for how to report a security problem.
