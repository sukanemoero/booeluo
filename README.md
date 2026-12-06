# booeluo

booeluo is an event-driven image processing engine, written in Go, for a personal illustration collection. The idea is to keep the images themselves in a [Moebooru](https://github.com/moebooru/moebooru) instance and let booeluo build everything derived from them: image embeddings first, and later AI observations and a knowledge graph that can be used to explore visual and semantic relationships between pictures. booeluo writes to the Booru only through its authorized HTTP API (uploads), never into Moebooru's database or image directory, and keeps its own derived data separately; it also reads each stored post's original metadata back through that API. The Moebooru deployment, its client, the storage ingestion pipeline and the metadata worker are described in [docs/booru.md](docs/booru.md).

## Status

This is early development. The processing pipeline runs end to end, but nothing useful comes out of it yet.

What works today:

- Submitting jobs over HTTP, either for a registered fixture image or for a small image uploaded to a temporary staging area.
- Durable job tracking in PostgreSQL, with work delivered to workers over NATS JetStream.
- An embedding worker that uses a deterministic mock embedder in place of a real model. The vectors are stable for the same input, but they are derived from a hash of the bytes and carry no semantic meaning.
- Job status over a REST API and live progress over Server-Sent Events.
- Opt-in permanent storage (P1): uploads with `?plan=p1-storage-v1` or `p1-storage-v2` are stored in a self-hosted, pinned Moebooru through its HTTP API and the stored original is verified; `p1-storage-v2` also records the post's source metadata as versioned snapshots.
- Coordinated backup and restore of the database, the Booru and the staging volume, and an in-place upgrade path from P0.

The current milestone (P1) is **Storage First**: before any AI work, images uploaded to booeluo are stored permanently in a self-hosted Moebooru and every stored original is verified. It is delivered in five reviewed steps:

| Step | Scope | State |
|---|---|---|
| B1 | Per-role PostgreSQL configuration, least-privilege Processing database roles, local bootstrap of zero, one or two PostgreSQL servers and external infrastructure | done |
| B2 | Pinned Moebooru deployment (own database roles, sign-ups disabled, service account) and a verified HTTP client | done |
| B3 | Storage ingestion pipeline (opt-in): `POST /v1/uploads?plan=p1-storage-v1` stages the image, `worker-ingestion` uploads it to Moebooru, reads the stored original back, and records the post binding, both hashes and whether Moebooru transformed the file. Uncertain uploads are reconciled instead of blindly repeated, and the staged original is kept until storage is verified | done |
| B4 | Metadata worker (opt-in): `POST /v1/uploads?plan=p1-storage-v2` stores the image like `p1-storage-v1` and then the new `worker-metadata` reads the post's original metadata (tags, the tag types Moebooru reports, source, rating, status, dimensions, MD5, upstream timestamps) through the Booru API into versioned snapshots: a new version only when the content digest changes, independent of Moebooru's change sequence and of image content revisions. Owners and admins can request a refresh (`POST /v1/jobs/{id}/metadata/refresh`). A post whose content was replaced in Moebooru is reported as a `content_conflict`; handling such a replacement is deferred | done |
| B5 | Storage acceptance: storage fault matrix against a real Moebooru (`make test-storage-acceptance`), deployment topology matrix (`make acceptance-topology`), TLS/authentication failure paths (`make acceptance-tlsauth`), coordinated backup and restore into a new project (`make backup` / `make restore`), the in-place upgrade from P0, and a security review (never-sent storage uploads discarded after the retention, a per-principal staging quota, a metadata refresh cooldown, admin names withheld from client event streams) | done ([acceptance.md](docs/acceptance.md)) |

Without the opt-in `ingestion` and `metadata` profiles the stack behaves as before (P0 plan `p0-embedding-v1`, the default for uploads). Not there yet: handling of content replaced in the Booru (reported as `content_conflict`), a read-only Booru credential for the metadata worker, real embedding or vision models, search, the knowledge graph and a web UI. Expect breaking changes to the API, the database schema and the configuration.

[docs/acceptance.md](docs/acceptance.md) has a detailed breakdown of what is implemented and what has actually been tested for P0 and P1, including the crash, outage and storage fault scenarios, and what is unmet or deferred.

[docs/security.md](docs/security.md) describes the threat model, the security controls, the known gaps and how to report a security problem.

## What it does

You submit a job for an image. booeluo records the job and its execution plan in PostgreSQL, schedules each step, hands the work to a worker through a message queue, stores the result and reports progress along the way. Right now the only plan has a single step, computing an embedding, but the scheduler already handles multi-step plans with dependencies, retries, cancellation and explicit re-runs of failed jobs.

## How it works

booeluo runs as a few small, separate processes that share one PostgreSQL database:

```mermaid
flowchart LR
  client[HTTP client] --> api[api]
  api --> pg[(PostgreSQL + pgvector)]
  api --> staging[(staging volume)]
  coord[coordinator] <--> pg
  pg --> outbox[outbox publisher]
  outbox --> nats[(NATS JetStream)]
  nats --> worker[worker-embedding]
  worker --> pg
  staging -. read-only .-> worker
  fixtures[(fixtures volume)] -. read-only .-> worker
  nats --> ingest[worker-ingestion]
  ingest --> pg
  staging -. read-only .-> ingest
  ingest -- HTTP API --> booru[Moebooru]
  nats --> meta[worker-metadata]
  meta --> pg
  meta -- HTTP API, reads --> booru
```

- **api** accepts jobs and uploads, and serves job status and event streams. It only talks to PostgreSQL, so status keeps working while NATS is down.
- **coordinator** decides which steps are ready to run. When a step is due, it writes a dispatch message to an outbox table in the same transaction.
- **outbox** publishes committed outbox rows to JetStream and marks them as published once the broker acknowledges them.
- **worker-embedding** pulls dispatches, claims the step in the database, reads the input file, computes the embedding and commits the result.
- **worker-ingestion** (opt-in, storage plan) uploads a staged image to Moebooru through its HTTP API with a dedicated service account, reads the stored original back to verify it, and binds the asset revision to the Moebooru post. It never touches Moebooru's database or image directory.
- **worker-metadata** (opt-in, storage plan `p1-storage-v2` and refreshes) reads the source metadata of a stored post through the Booru HTTP API with the same service account (reads only) and records a versioned snapshot. Tag or rating changes never touch the stored image, and a metadata failure never undoes successful storage.
- **migrate** is a one-shot command that applies schema migrations, seeds the provider profile, registers fixtures and creates the JetStream streams.

PostgreSQL is the source of truth for jobs, steps, results and events. JetStream only carries notifications, so delivery is at least once and every consumer is idempotent. Job submission is idempotent too: each request carries an `Idempotency-Key`, and repeating it returns the same job. A worker holds a time-limited lease on the step it is running, and every write it makes is fenced by that lease, so a stalled or duplicate worker can never overwrite the result of a newer attempt. If a lease expires or a message is lost, the coordinator notices from the database state and schedules the step again.

[docs/architecture.md](docs/architecture.md) covers the job lifecycle, delivery and recovery in detail.

## Getting started

You need:

- Go 1.27.4 or newer (see [go.mod](go.mod)) for building and testing.
- Podman with `podman compose`, or Docker with Docker Compose. The compose provider must be Docker Compose v2.20.2 or later.
- `curl`, and `jq` for the examples below.

Create the local secrets (database and broker passwords, API tokens) and start the stack:

```bash
make secrets-init
make compose-up
```

`make secrets-init` writes random values to `deploy/secrets/` and never overwrites existing files. `make compose-up` builds the images, starts PostgreSQL, NATS, the one-shot `migrate` service and the four roles (the opt-in ingestion and metadata workers are started separately, see below), and waits until every service reports healthy. With Docker, use `make compose-up CONTAINER_ENGINE=docker`. With rootless Podman, health checks and service-name DNS need a normal systemd user session (see [docs/operations.md](docs/operations.md#rootless-podman)).

To choose which local servers run, use `make bootstrap-plan` (prints the topology, changes nothing) and `make bootstrap POSTGRES_INSTANCES=0|1|2 NATS_INSTANCES=0|1` (default 1 and 1) before `make compose-up`. `0` means an external server; `2` adds a separate PostgreSQL server for Booru. The chosen topology is recorded, and later count changes are refused instead of silently pointing roles at an empty database (see [Bootstrap](docs/operations.md)).

The API listens on `http://127.0.0.1:8080` (set `BOOELUO_API_HOST_PORT` to change the host port). The `migrate` service registers one small test image, `images/gradient-4x4.ppm`, so you can submit a job for it straight away:

```bash
TOKEN=$(cat deploy/secrets/api_client_token)

JOB=$(curl -s -X POST http://127.0.0.1:8080/v1/jobs \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: demo-1' \
  -d '{"source_key":"images/gradient-4x4.ppm"}' | jq -r .id)

curl -s http://127.0.0.1:8080/v1/jobs/$JOB -H "Authorization: Bearer $TOKEN" | jq
```

The first request returns `202 Accepted`. Sending it again with the same `Idempotency-Key` returns `200` and the same job.

You can also upload an image (PNG, JPEG or PPM, up to 16 MiB by default). The body is the raw image, not a multipart form:

```bash
curl -s -X POST http://127.0.0.1:8080/v1/uploads \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: image/x-portable-pixmap' \
  -H 'Idempotency-Key: upload-1' \
  --data-binary @testdata/fixtures/images/gradient-4x4.ppm | jq
```

Use `Content-Type: image/png` or `image/jpeg` for other formats. Uploaded files live in a bounded scratch area and are removed once no job needs them; this is not permanent image storage.

To follow a job's events (the stream replays past events, then closes with an `end` event once the job is finished):

```bash
curl -N http://127.0.0.1:8080/v1/jobs/$JOB/events -H "Authorization: Bearer $TOKEN"
```

To store uploads permanently in the Booru and read their metadata back, start Moebooru, the ingestion worker and the metadata worker (all opt-in) and select the storage plan:

```bash
make booru-secrets-init booru-image booru-provision booru-up   # docs/booru.md
make ingestion-up                                              # worker-ingestion (profile ingestion)
make metadata-up                                               # worker-metadata (profile metadata)

curl -s -X POST 'http://127.0.0.1:8080/v1/uploads?plan=p1-storage-v2' \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: image/png' \
  -H 'Idempotency-Key: store-1' \
  --data-binary @my-image.png | jq
```

Storage and metadata are opt-in: without `make ingestion-up` / `make metadata-up` (Compose profiles `ingestion` and `metadata`) nothing is sent to the Booru. `make ingestion-down` and `make metadata-down` remove just those workers. The job's `storage` object (`GET /v1/jobs/<id>`) reports the Moebooru post, the upload and stored hashes and whether the stored file was transformed; its `metadata` object reports the metadata state and version and, when your own upload created the post, the tags and other source fields. `p1-storage-v1` stores without reading metadata. Owners can ask for fresh metadata with `POST /v1/jobs/<id>/metadata/refresh` (non-admins at most once per `api.metadata_refresh_min_interval`, default 1 minute, per image). See [Storage ingestion](docs/operations.md#storage-ingestion) and [Source metadata](docs/operations.md#source-metadata).

Staged originals of storage uploads stay in the staging volume until Moebooru holds a verified copy, so back up the Booru, the staging volume and the database together: `make backup` / `make restore` ([Backup and restore](docs/operations.md#backup-and-restore)). To move an existing P0 installation to P1 in place, follow [Upgrading from P0](docs/operations.md#upgrading-from-p0).

Admin endpoints such as `/metrics` and `/v1/workers` use the token in `deploy/secrets/api_admin_token`. The full API is described in [api/openapi.yaml](api/openapi.yaml).

Stop the stack with:

```bash
make compose-down
```

This keeps the database, broker and staging volumes. See [docs/operations.md](docs/operations.md) for external services, TLS, rootless Podman and other details of running the stack.

## Configuration

All roles read one YAML file (`-config` flag or `BOOELUO_CONFIG`). Almost every setting can be overridden with a `BOOELUO_*` environment variable, for example `BOOELUO_LOG_LEVEL=debug`. Every secret (passwords, API tokens, TLS keys and certificates) can be given as a file or directly; files are recommended and win when both are set. A CloudNativePG-style secret directory and Kubernetes-style TLS directories can be mounted as well. TLS is off by default and can be enabled separately for PostgreSQL, NATS and the API listener. Each role can refine the shared `postgres` block with its own optional `api.postgres`, `coordinator.postgres`, `outbox.postgres`, `embedding.postgres`, `ingestion.postgres` or `metadata.postgres` block (own pool size, host alias or credentials, but always the same Processing database), and every binary's `-print-config` shows the redacted effective settings with the source of each value. The bundled PostgreSQL and NATS containers are optional and selected with Compose profiles, so you can point the roles at existing services instead.

[configs/booeluo.example.yaml](configs/booeluo.example.yaml) is a commented example for local runs, and [docs/configuration.md](docs/configuration.md) lists every section, its limits and the environment overrides. For Compose, local changes go into three git-ignored files with committed templates: `deploy/.env` (Compose knobs), `deploy/config/booeluo.local.yaml` (application settings) and `deploy/compose.override.yaml` (extra mounts); see [Local Compose files](docs/configuration.md#local-compose-files).

## Development

```bash
make check      # gofmt check, go vet, unit tests, build, compose file validation
make test       # unit tests only
make test-race  # unit tests with the race detector
```

Unit tests need no services. Integration tests run against a disposable PostgreSQL 18 with pgvector and, optionally, a disposable NATS server:

```bash
BOOELUO_TEST_POSTGRES_DSN='postgres://it:it@127.0.0.1:55432/it?sslmode=disable' \
BOOELUO_TEST_NATS_URL=nats://127.0.0.1:54222 \
BOOELUO_TEST_NATS_USER=it BOOELUO_TEST_NATS_PASSWORD=itpass \
  make test-integration
```

`make test-e2e` runs the whole pipeline in one process, from an HTTP request to the stored result and the event stream. It uses the same variables, resets the JetStream streams, and must not run at the same time as `make test-integration` against the same NATS server. Never point these tests at a database or broker that holds real data. [docs/testing.md](docs/testing.md) explains how to start the test services and what the tests cover.

`make test-acceptance` and `make acceptance` run the real binaries and the Compose stack, including crash and outage scenarios, as a separate test project. The P1 suites are `make test-storage-acceptance` (storage fault matrix against a disposable Moebooru), `make acceptance-topology`, `make acceptance-tlsauth` and the backup drill `tests/backup/drill.sh`; see [docs/testing.md](docs/testing.md#suites-and-gates-at-a-glance) for what each needs.

## Project layout

```text
api/            OpenAPI specification of the HTTP API
cmd/            one main package per binary: api, coordinator, outbox, worker-embedding, worker-ingestion, worker-metadata, migrate, booru-config
configs/        example configuration
deploy/         Compose files, the configuration used in Compose, NATS config, PostgreSQL provisioning, the Moebooru image, backup and restore, local secrets
docs/           architecture, configuration, operations, testing and acceptance notes
internal/
  core/           configuration, lifecycle, logging, the job model and message contracts
  infrastructure/ PostgreSQL, NATS JetStream, fixture and staging file adapters
  modules/        api, coordinator, outbox, embedding (with the mock embedder), ingestion, metadata and staging cleanup
  runtime/        shared worker runtime (fetch, claim, lease renewal, commit, ack), role health listeners and heartbeats
tests/          acceptance runners and fault-injection tests (P0 and the P1 storage matrix), topology and TLS/auth runners, the backup drill, bootstrap/Compose render tests, Booru tests, database privilege tests
testdata/       small synthetic test fixtures
Dockerfile      shared multi-stage build for all role images
Makefile        build, test and Compose commands
```

## Roadmap

Roughly in this order:

1. **Storage First (P1):** configuration and infrastructure (B1), Moebooru deployment and client (B2), storage ingestion (B3), original metadata worker (B4) and storage acceptance with fault matrix, backup/restore drill and security review (B5) are done; the final acceptance run is pending. Deferred: handling content replaced in the Booru, a read-only Booru credential for the metadata worker.
2. Prometheus-based monitoring.
3. Real embedding and vision models, recognition workers.
4. Consistency checks between the Booru and the derived data, vector search and the knowledge graph.
5. A web interface.

## Branches

- `main` is the stable branch.
- `dev` is where work is integrated before it reaches `main`.
