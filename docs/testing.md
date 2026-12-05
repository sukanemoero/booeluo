# Testing

booeluo has three levels of tests: unit tests that need nothing, integration tests against a real PostgreSQL and NATS, and an in-process end-to-end test of the whole pipeline.

- [Unit tests](#unit-tests)
- [Integration tests](#integration-tests)
- [End-to-end test](#end-to-end-test)
- [Isolation rules](#isolation-rules)
- [What is covered](#what-is-covered)

## Unit tests

```bash
make check      # gofmt check, go vet, go test ./..., go build ./..., compose file validation
make test       # go test ./...
make test-race  # go test -race ./...
```

`go test ./...` skips every test that needs a database or broker unless the variables below are set. `make check` also runs `compose config` through `podman compose` (or `CONTAINER_ENGINE=docker`), so a compose provider must be installed; nothing is started.

## Integration tests

| Variable | Needed for |
|---|---|
| `BOOELUO_TEST_POSTGRES_DSN` | all integration tests, e.g. `postgres://it:it@127.0.0.1:55432/it?sslmode=disable` |
| `BOOELUO_TEST_NATS_URL`, `BOOELUO_TEST_NATS_USER`, `BOOELUO_TEST_NATS_PASSWORD` | NATS tests (`internal/infrastructure/natsjs`); skipped when the URL is unset |
| `BOOELUO_TEST_E2E=1` | the end-to-end test only; set by `make test-e2e` and cleared by `make test-integration` |

Start a disposable PostgreSQL 18 with pgvector (the same image as Compose) and run the tests:

```bash
podman run -d --name booeluo-it-pg -p 127.0.0.1:55432:5432 \
  -e POSTGRES_USER=it -e POSTGRES_PASSWORD=it -e POSTGRES_DB=it \
  docker.io/pgvector/pgvector:0.8.7-pg18-bookworm@sha256:38681dc6eaf55308e2a4c6de392d131652dcfac70e1263e35cd9b5ea3fe39782
BOOELUO_TEST_POSTGRES_DSN='postgres://it:it@127.0.0.1:55432/it?sslmode=disable' make test-integration
podman rm -f booeluo-it-pg
```

The PostgreSQL role must be allowed to create schemas and, once per database, the `vector` extension.

To include the NATS tests, also start a disposable NATS server with JetStream:

```bash
podman run -d --name booeluo-it-nats -p 127.0.0.1:54222:4222 \
  docker.io/library/nats:2.15.3-alpine3.22@sha256:558394a23dd3c36f2d3a64b51865fd09908010e80a542cea5e75c2af543ed62a \
  -js --user it --pass itpass
BOOELUO_TEST_POSTGRES_DSN='postgres://it:it@127.0.0.1:55432/it?sslmode=disable' \
BOOELUO_TEST_NATS_URL=nats://127.0.0.1:54222 \
BOOELUO_TEST_NATS_USER=it BOOELUO_TEST_NATS_PASSWORD=itpass \
  make test-integration
podman rm -f booeluo-it-nats
```

`make test-integration` runs `go test -count=1 -race` over the PostgreSQL, NATS, coordinator, embedding, api, cleanup and staging packages.

## End-to-end test

```bash
BOOELUO_TEST_POSTGRES_DSN=... BOOELUO_TEST_NATS_URL=... \
BOOELUO_TEST_NATS_USER=it BOOELUO_TEST_NATS_PASSWORD=itpass \
  make test-e2e
```

`make test-e2e` runs the `TestE2E*` tests in `internal/modules/api`. They start the coordinator, outbox relay and embedding worker in the test process behind the real HTTP API, against real PostgreSQL and NATS. Run it on its own: it deletes and recreates the `IMAGEGRAPH_*` streams, so it must never run at the same time as `make test-integration` against the same NATS server.

## Isolation rules

- Use disposable services only. Never point the tests at a database or broker that holds real data.
- Each PostgreSQL test creates and drops its own schema, so PostgreSQL tests run in parallel and can share one database.
- The NATS tests and the end-to-end test delete and recreate the `IMAGEGRAPH_*` streams. The NATS tests run serially within their package, and `make test-integration` clears `BOOELUO_TEST_E2E` so the end-to-end test never shares the broker with them.

## What is covered

**Migrations and the PostgreSQL store** (`internal/infrastructure/postgres`): clean migration, no-op re-run, checksum tampering, unknown versions, concurrent runs, lock timeout, step identity immutability, the `0003` upgrade from `0002`; transaction rollback, request idempotency, uniqueness, competing claims, expired and fenced attempts, revision and cancel guards on results, effective-result uniqueness, vector validation, gapless event cursors under concurrent appends; outbox claims with expiry and fencing, backoff in database time, dead rows, release, concurrent publishers never claiming the same row; job retry semantics and refusals; staged-asset creation (replay and conflict roll back the new asset; eight concurrent same-key calls create one job and one asset), release conditions and release racing job creation.

**Coordinator** (`internal/modules/coordinator` and the scheduler store): repeated ticks without duplicate work or outbox rows, atomic rollback of a failed scheduling transaction, dependency settlement, restart with due retries, expired lease reclaim, stale and dead dispatch redispatch with the old generation fenced, exhausted budgets failing with `redispatch_exhausted`, lagging outbox reporting, two concurrent coordinators, supersede at queue, claim, redispatch and in the worker, restart resuming from the database.

**Embedding worker** (`internal/modules/embedding`, real runtime, handler, mock embedder and input adapter against PostgreSQL with in-memory deliveries): success with the deterministic vector; duplicate delivery, both sequential and while another attempt owns the lease; a stalled attempt whose lease expired, reclaimed and fenced at commit, with the stale generation acknowledged; cancel during the run and at commit; revision invalidated mid-run; superseded at claim; transient failures (retry_wait, acknowledged once) and permanent failures; hash mismatch (no embedding); malformed messages; database unavailable at commit (not acknowledged, recovered by reclaim).

**NATS JetStream** (`internal/infrastructure/natsjs`): provisioning (idempotent, verify-only, stream and consumer drift refused without modification); a queued step's outbox row published and consumed as a valid envelope with `Nats-Msg-Id`; republish after PubAck deduplicated; an unavailable broker (row stays pending with recorded attempt and backoff, then dead after max attempts); poison rows; the worker over JetStream (fixture → coordinator → outbox → worker with the vector stored and the message acknowledged, a duplicate publication acknowledged without a second result, a poison message terminated and not redelivered, shutdown drain finishing the in-flight attempt or recording `worker_shutdown` past the drain deadline).

**HTTP API** (`internal/modules/api` against PostgreSQL): no 202 when the accepting transaction fails before commit (injected trigger) and success on replay after the fault; replay after a lost response; idempotency conflicts; concurrent same-key requests creating one job; authentication and per-principal visibility; cancel and explicit retry; SSE resume across repeated disconnects while events are committed concurrently (no skipped or duplicated event), reset on a cursor ahead, `end` on a terminal job; readiness failing before migration and passing after. A unit test checks that `api/openapi.yaml` covers exactly the registered routes.

**Staged uploads and cleanup** (`internal/modules/api`, `internal/modules/cleanup`, `internal/infrastructure/staging`, with a real staging directory): an accepted upload with file, asset and job; replay and conflict without a second file; every rejection (size, format, mismatch, pixels, truncated header, quota) leaving no file or row; failures after the file was finalized (database error before COMMIT removes the file; an unknown COMMIT outcome keeps it, a replay returns the committed job, and cleanup removes an uncommitted orphan after the grace period); concurrent same-key uploads (one job, one file); cleanup of orphans and stale temporary files only after the grace period, release after retention with a later retry refused, referenced and retained inputs kept, foreign entries and symlink targets never touched.

**End to end** (`make test-e2e`): POST → succeeded snapshot with the result available, the SSE stream from `job.accepted` to `end`, replay and result reuse; and a staged PNG upload, submitted after the roles idled past the worker drain deadline, read by the worker from the then read-only staging directory, whose stored vector equals the mock embedding of the uploaded bytes.

**Configuration**: bounds, cross-role rules and the relationship between worker settings and the provisioned JetStream consumer are unit-tested in `internal/core/config`; the outbox retry bounds are tested against the jobs stream's duplicate window.

Not covered yet: systematic fault injection against a running Compose stack (killing containers, network partitions) and running against external PostgreSQL and NATS.
