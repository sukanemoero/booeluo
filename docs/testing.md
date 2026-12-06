# Testing

booeluo has four levels of tests: unit tests that need nothing, integration tests against a real PostgreSQL and NATS, an in-process end-to-end test of the whole pipeline, and acceptance tests that run the real binaries and containers, including fault injection.

- [Unit tests](#unit-tests)
- [Integration tests](#integration-tests)
- [End-to-end test](#end-to-end-test)
- [Acceptance tests](#acceptance-tests)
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
| `BOOELUO_TEST_POSTGRES_TLS_DSN`, `BOOELUO_TEST_POSTGRES_TLS_CA`, `BOOELUO_TEST_POSTGRES_TLS_OTHER_CA` | PostgreSQL TLS tests (`TestTLSIntegration*` in `internal/infrastructure/postgres`): a server with `ssl=on` whose certificate names a DNS host only (e.g. `localhost`) and that listens on 127.0.0.1; the DSN uses that host name (`postgres://u:p@localhost:port/db`), the CA files are the signing CA and an unrelated one. Covers CA files, inline PEM per sslmode (wrong CA and host mismatch rejected, verify-ca ignores the host), and a CloudNativePG-style secret directory with the `..data` layout. Skipped when unset |
| `BOOELUO_TEST_NATS_TLS_URL`, `_USER`, `_PASSWORD`, `_CA`, `_OTHER_CA` | NATS TLS test with an inline CA (`tls://localhost:port`); skipped when unset |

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

`make test-integration` runs `go test -count=1 -race` over the `migrate` command and the PostgreSQL, NATS, coordinator, embedding, api, cleanup and staging packages.

## End-to-end test

```bash
BOOELUO_TEST_POSTGRES_DSN=... BOOELUO_TEST_NATS_URL=... \
BOOELUO_TEST_NATS_USER=it BOOELUO_TEST_NATS_PASSWORD=itpass \
  make test-e2e
```

`make test-e2e` runs the `TestE2E*` tests in `internal/modules/api`. They start the coordinator, outbox relay and embedding worker in the test process behind the real HTTP API, against real PostgreSQL and NATS. Run it on its own: it deletes and recreates the `IMAGEGRAPH_*` streams, so it must never run at the same time as `make test-integration` against the same NATS server.

## Bootstrap tests

`go test ./tests/bootstrap/` (part of `make test`) runs `deploy/bootstrap.sh` and the bootstrap make targets against a fake container engine that logs every call and answers `volume inspect` from a file; `compose config` is rendered by the real `podman compose` (the tests skip when it is missing). They cover every topology (`POSTGRES_INSTANCES` 0/1/2 × `NATS_INSTANCES` 0/1), invalid counts, count precedence, idempotent reruns, refused count changes and state drift, missing or empty secrets next to initialized volumes, engine failures, volumes of other Compose projects and the per-role environment pass-through. Nothing is started.

They also render the opt-in `ingestion` profile (`TestIngestionWorkerService`, `TestProcessingEnvPassThrough`, `TestProcessingCredentialSeparation`): `worker-ingestion` appears only with the profile, has the hardening, limits, health check and restart policy of `worker-embedding`, mounts staging read-only, logs in as `booeluo_app`, listens for readiness on `127.0.0.1:9104`, and mounts exactly `postgres_app_password` (as its own login), `nats_password` and `moebooru_service_api_key`, with and without the Booru overlay. It alone receives the Booru HTTP client variables and `BOOELUO_INGESTION_POSTGRES_*`; no service receives `BOOELUO_BOORU_POSTGRES_*`, `BOOELUO_BOORU_MIGRATION_*` or a direct API key, no other Processing service mounts a Moebooru secret, and the Moebooru services never mount a Processing secret.

The opt-in `metadata` profile is rendered the same way (`TestMetadataWorkerService`, and `worker-metadata` in `TestProcessingEnvPassThrough` and `TestProcessingCredentialSeparation`): `worker-metadata` appears only with the profile, has the hardening, limits, health check, restart policy and dependencies of `worker-ingestion`, mounts only its configuration file (no staging or fixture volume), logs in as `booeluo_app`, listens for readiness on `127.0.0.1:9105`, mounts exactly `postgres_app_password` (as its own login), `nats_password` and `moebooru_service_api_key`, receives the Booru client variables, `BOOELUO_METADATA_*` and `BOOELUO_METADATA_POSTGRES_*` but no other worker's variables, gets `/run/tls` from the TLS overlay, and every other service renders identically with and without the profile.

`TestBootstrapLive` starts real servers and is skipped unless `BOOELUO_BOOTSTRAP_LIVE=1`. Give it its own project, ports and directory, never those of a running stack:

```bash
BOOELUO_BOOTSTRAP_LIVE=1 BOOELUO_BOOTSTRAP_LIVE_PROJECT=booeluo-b1boot \
BOOELUO_BOOTSTRAP_LIVE_PORT_BASE=56400 BOOELUO_BOOTSTRAP_LIVE_DIR=/tmp/booeluo-bootstrap-live \
  go test -count=1 -v -run TestBootstrapLive ./tests/bootstrap/
```

It bootstraps `<project>-pg1` (1/1) and `<project>-pg2` (2/1) to healthy, reruns them to show that secrets, volumes and containers are unchanged, shows that a count change is refused, and removes both projects with their volumes.

## Database privilege tests

`tests/dbprivileges` checks the Processing privilege model (docs/operations.md, Processing database roles) against a provisioned database: `booeluo_app` is denied DDL, TRUNCATE, trigger, schema, extension, role and administrative actions, and the live roles connect as `booeluo_app`. `tests/dbprivileges/adopt.sh` builds a P0-shaped installation owned by the old superuser, shows that the new wiring refuses it unchanged, adopts it with `make processing-db-provision ADOPT_OWNER=booeluo_processing` and runs the stack end to end. Both use their own disposable projects; see the script header for the required variables.

## Acceptance tests

The acceptance tests live in [tests/acceptance/](../tests/acceptance) and are skipped by `go test ./...` unless their gate variable is set. How to run them, and how they keep away from real data, is described in [operations.md](operations.md#acceptance-test-stack); the checklist with the latest results is [acceptance.md](acceptance.md).

| Command | Gate | What runs |
|---|---|---|
| `BOOELUO_ACC_PROJECT=booeluo-acc-<name> make test-acceptance` | `BOOELUO_TEST_ACCEPTANCE=1` (set by `faults.sh`) | `TestAcc*`: the five role binaries, built from the working tree, as real processes against a dedicated PostgreSQL and NATS container pair |
| `BOOELUO_ACC_PROJECT=booeluo-acc-<name> make acceptance` | `BOOELUO_ACC_STACK=1` (set by `stack.sh`) | `TestStackEndToEnd` against the Compose stack in the normal environment, before and after a restart |
| `BOOELUO_ACC_PROJECT=booeluo-acc-<name> make acceptance-isolated` | same | the same in isolated mode (host networking, script-run health checks) |

The fault scenarios inject faults deterministically instead of relying on timing:

- **Fault gates.** A trigger installed in the scenario's database makes one role's statement wait on an advisory lock held by the test, selected by the role's `application_name`. The test waits until `pg_stat_activity` shows the role blocked there, so the role's transaction is provably open at a known point (accepting a job, scheduling a step, committing a result, marking an outbox row published). After a crash the test also terminates the role's leftover database sessions, because PostgreSQL would otherwise let a statement held at the gate finish after the client died.
- **A TCP proxy** in front of the api or of one role's NATS connection drops responses (lost HTTP response) or everything (lost acknowledgement).
- **Container control** stops and starts the PostgreSQL or NATS container (`BOOELUO_ACC_ENGINE`, `BOOELUO_ACC_PG_CONTAINER`, `BOOELUO_ACC_NATS_CONTAINER`; those scenarios are skipped when unset).
- **Signals**: SIGKILL for crashes, SIGTERM for graceful shutdown with the exit code and duration checked.

The NATS container needs room for the two provisioned streams (256 MiB `max_bytes` each): JetStream refuses to create them with `insufficient storage resources available` when the file system holding the container storage has too little free space, and `migrate` then fails at the start of a scenario.

Assertions read durable state: rows in PostgreSQL (jobs, steps, attempts, events, outbox, embeddings), the JetStream stream and consumer state, and the API. The roles run with short but valid timings (10s lease, 3s drain deadline, 10s outbox claim TTL), so recovery happens in seconds; the one exception is the lost-ACK scenario, which waits for the consumer's fixed 60s AckWait.

| Scenario | Fault | Checked |
|---|---|---|
| `TestAccProcessesHappyPath` | none (after idling past the drain deadline) | fixture job and PPM upload succeed; SSE from `job.accepted` to `step.succeeded`; stored vectors equal the mock embedding of the bytes |
| `TestAccAPICrashBeforeCommit` | api SIGKILLed while its accepting transaction is open | the client gets no response; no job row; the replay is accepted (202) once and completes |
| `TestAccAPICrashAfterCommit` | response dropped by the proxy, api SIGKILLed after the commit | replay returns 200 with the committed job; one job |
| `TestAccCoordinatorCrashDuringScheduling` | coordinator SIGKILLed at the dispatch outbox insert | step still `pending`, no outbox row; after restart one outbox row, dispatch generation 1, job succeeds |
| `TestAccCoordinatorRestartRecoversDueWork` | coordinator and worker SIGKILLed during an attempt | nothing progresses while no coordinator runs (lease expired, step still `running`); the restarted coordinator reclaims, schedules the retry, and attempt 2 succeeds |
| `TestAccWorkerCrashAfterClaim` | worker SIGKILLed after the claim, before the result commit | `step.lease_expired`, attempt 2 succeeds, one `step.succeeded`, vector correct |
| `TestAccWorkerCrashAfterCommitBeforeAck` | result committed, ACK lost (proxy), worker SIGKILLed | the consumer had one unacknowledged delivery; it is redelivered and acknowledged without a new attempt; one result, one `step.running`, one `step.succeeded` |
| `TestAccOutboxCrashAfterPubAck` | outbox SIGKILLed after PubAck, before marking the row | stream holds the message; the row is still pending and claimed; after the claim TTL the restarted publisher republishes it (its counters: one publish, one broker-reported duplicate), the stream sequence stays 1 and the row is marked; one result |
| `TestAccNATSOutage` | NATS container stopped, job submitted, NATS started | 202 and status reads during the outage; outbox attempts and error recorded; `/health/ready` of outbox and worker is 503 with `failing: [nats, jetstream]`, api and coordinator 200; all still live; no role exits; the job completes after the restart and every role is ready again |
| `TestAccSystemHealth` | NATS container stopped and started; coordinator SIGKILLed and restarted; worker SIGTERMed | `GET /v1/system/health` (admin; a client token gets 403): all four roles ready; during the outage the outbox and worker instances are not ready with exactly `nats` and `jetstream` failing while api and coordinator stay ready; all ready again after the restart; the killed coordinator turns stale (role failing) and the restarted one makes the role ok with the stale row still listed; the stopped worker is `stopped`, not stale |
| `TestAccPostgresOutageDuringCommit` | PostgreSQL container stopped while the worker commits | every role's `/health/ready` is 503 naming `postgres` and `schema` (plus `profile` for the worker); all still live; no role exits; the interrupted commit is not visible as success; the job completes once after the restart |
| `TestAccSSEReconnectDuringCommits` | SSE client reconnects after every event while the job runs | the streamed sequence equals the durable event log, no gap or repeat |
| `TestAccGracefulShutdownUnderLoad` | SIGTERM to the worker (two slots) while one attempt is held in its commit, six uploads published during its drain; then SIGTERM to the other roles | the free slot claims none of the jobs published during the drain; the worker exits 0 within its drain and store budget with only the in-flight attempt running; every role exits 0; all jobs survive a repeated `migrate` and restart and succeed with correct vectors |
| `TestAccStagingAndInputFaults` | staging quota exhausted; fixture content changed; fixture file removed | 507 `staging_quota_exceeded` with no job, asset or file; mismatching input fails permanently at attempt 1 without an embedding; a missing input is retried and fails after 3 attempts |

## Isolation rules

- Use disposable services only. Never point the tests at a database or broker that holds real data.
- The acceptance runners refuse project names that do not start with `booeluo-acc-`, use their own containers, secrets and image tag, and remove only what they created.
- Each PostgreSQL test creates and drops its own schema, so PostgreSQL tests run in parallel and can share one database.
- The NATS tests, the end-to-end test and the fault scenarios delete and recreate the `IMAGEGRAPH_*` streams. The NATS tests run serially within their package, `make test-integration` clears `BOOELUO_TEST_E2E` so the end-to-end test never shares the broker with them, and `make test-acceptance` starts its own NATS container.

## What is covered

**Migrations and the PostgreSQL store** (`internal/infrastructure/postgres`, `cmd/migrate`): configurable schema (two schemas in one database migrated independently with `-create-schema`, data invisible across them, embeddings from a non-public schema, a missing schema failing `migrate` with exit status 1 without falling back to `public`, `schema_missing` and `schema_not_ready` from Verify, readiness and the health check), clean migration, no-op re-run, checksum tampering, unknown versions, concurrent runs, lock timeout, step identity immutability, the `0003` upgrade from `0002`; transaction rollback, request idempotency, uniqueness, competing claims, expired and fenced attempts, revision and cancel guards on results, effective-result uniqueness, vector validation, gapless event cursors under concurrent appends; outbox claims with expiry and fencing, backoff in database time, dead rows, release, concurrent publishers never claiming the same row; job retry semantics and refusals; staged-asset creation (replay and conflict roll back the new asset; eight concurrent same-key calls create one job and one asset), release conditions and release racing job creation.

**Coordinator** (`internal/modules/coordinator` and the scheduler store): repeated ticks without duplicate work or outbox rows, atomic rollback of a failed scheduling transaction, dependency settlement, restart with due retries, expired lease reclaim, stale and dead dispatch redispatch with the old generation fenced, exhausted budgets failing with `redispatch_exhausted`, lagging outbox reporting, two concurrent coordinators, supersede at queue, claim, redispatch and in the worker, restart resuming from the database.

**Embedding worker** (`internal/modules/embedding`, real runtime, handler, mock embedder and input adapter against PostgreSQL with in-memory deliveries): success with the deterministic vector; duplicate delivery, both sequential and while another attempt owns the lease; a stalled attempt whose lease expired, reclaimed and fenced at commit, with the stale generation acknowledged; cancel during the run and at commit; revision invalidated mid-run; superseded at claim; transient failures (retry_wait, acknowledged once) and permanent failures; hash mismatch (no embedding); malformed messages; database unavailable at commit (not acknowledged, recovered by reclaim).

**NATS JetStream** (`internal/infrastructure/natsjs`): provisioning (idempotent, verify-only, stream and consumer drift refused without modification); a queued step's outbox row published and consumed as a valid envelope with `Nats-Msg-Id`; republish after PubAck deduplicated; an unavailable broker (row stays pending with recorded attempt and backoff, then dead after max attempts); poison rows; the worker over JetStream (fixture → coordinator → outbox → worker with the vector stored and the message acknowledged, a duplicate publication acknowledged without a second result, a poison message terminated and not redelivered, shutdown drain finishing the in-flight attempt or recording `worker_shutdown` past the drain deadline).

**HTTP API** (`internal/modules/api` against PostgreSQL): no 202 when the accepting transaction fails before commit (injected trigger) and success on replay after the fault; replay after a lost response; idempotency conflicts; concurrent same-key requests creating one job; authentication and per-principal visibility; cancel and explicit retry; SSE resume across repeated disconnects while events are committed concurrently (no skipped or duplicated event), reset on a cursor ahead, `end` on a terminal job; readiness failing before migration and passing after; `GET /v1/system/health` with real heartbeat writers of all four roles (ready, a failing check, stale, stopped) and `GET /v1/workers` attributing a claimed step to its worker's heartbeat. A unit test checks that `api/openapi.yaml` covers exactly the registered routes.

**Staged uploads and cleanup** (`internal/modules/api`, `internal/modules/cleanup`, `internal/infrastructure/staging`, with a real staging directory): an accepted upload with file, asset and job; replay and conflict without a second file; every rejection (size, format, mismatch, pixels, truncated header, quota) leaving no file or row; failures after the file was finalized (database error before COMMIT removes the file; an unknown COMMIT outcome keeps it, a replay returns the committed job, and cleanup removes an uncommitted orphan after the grace period); concurrent same-key uploads (one job, one file); cleanup of orphans and stale temporary files only after the grace period, release after retention with a later retry refused, referenced and retained inputs kept, foreign entries and symlink targets never touched.

**End to end** (`make test-e2e`): POST → succeeded snapshot with the result available, the SSE stream from `job.accepted` to `end`, replay and result reuse; and a staged PNG upload, submitted after the roles idled past the worker drain deadline, read by the worker from the then read-only staging directory, whose stored vector equals the mock embedding of the uploaded bytes.

**Configuration**: bounds, cross-role rules and the relationship between worker settings and the provisioned JetStream consumer are unit-tested in `internal/core/config`; the outbox retry bounds are tested against the jobs stream's duplicate window. The ingestion section (`config_ingestion_test.go`): defaults (the embedding worker's runtime defaults except `handler_timeout` 6m and `retry_backoff_base` 30s; `visibility_window` 30s, `max_sends` 3), every `BOOELUO_INGESTION_*` variable and its parse errors, every bound reported as `ingestion.*` (never as the embedding `worker.*` section), the required staging root, the shutdown and pool rules (also through `ingestion.postgres.max_conns`), `booru.enabled` required, `ingestion.postgres` from YAML and `BOOELUO_INGESTION_POSTGRES_*` with its provenance and ignored by every other role, the cross-role rule `ingestion.worker.max_input_bytes >= api.uploads.max_bytes` for the api and worker-ingestion, and the committed Compose configurations loading for every role (worker-ingestion with the service API key, the others without it), with the service account and instance identity matching the Moebooru configuration. The metadata section (`config_metadata_test.go`) likewise: defaults (the embedding worker's runtime defaults except `retry_backoff_base` 10s, no input settings; `stale_after` 720h), every `BOOELUO_METADATA_*` variable and its parse errors, every bound reported as `metadata.*`, `stale_after` 1h..8760h, the shutdown and pool rules (also through `metadata.postgres.max_conns`), `metadata.worker.handler_timeout` > `booru.http.request_timeout` + 2 × `metadata.worker.store_timeout` (the role's startup rule), `booru.enabled` required, the unused input settings ignored, `metadata.postgres` resolved only for worker-metadata, no Booru database settings reaching the role, and the committed Compose configurations loading for worker-metadata only with the service API key.

**Acceptance** (`tests/acceptance`): see [Acceptance tests](#acceptance-tests) and [acceptance.md](acceptance.md).

**Storage ingestion** (P1 B3): the handler and its outcome classes against a mock Booru, the persistence of upload operations, post bindings and retention-aware staging release, and the API's plan selection, storage status and reconcile endpoint are tested next to their code (`internal/modules/ingestion`, `internal/infrastructure/postgres`, `internal/modules/api`, `internal/modules/cleanup`); the real-service scenarios (PNG byte-identical, transformed JPEG, duplicates across principals, lost response, crash before commit, PostgreSQL and Moebooru outages, stale lease, cancel during upload, unresolved and reconcile, restart, P0 regression) are the B3 acceptance matrix ([acceptance.md](acceptance.md)).

**Source metadata** (P1 B4): the snapshot digest and states (`internal/core/metadata`), the adapter's tag-type read against the deterministic mock (`internal/infrastructure/moebooru`), the handler and its outcomes (`internal/modules/metadata`), fenced persistence of snapshots and per-revision availability (`internal/infrastructure/postgres`) and the API's `metadata` object, refresh endpoint and per-principal withholding (`internal/modules/api`) are tested next to their code; the real-service scenarios (acquisition after ingestion with all AI workers absent, empty-tag posts, tag/rating/source changes, source-only edits without a change-sequence increment, repeated identical snapshots, several assets on one post, content conflict, duplicate deliveries, stale attempts, PostgreSQL and Moebooru outages, worker restart, authorization isolation, storage staying `stored` when metadata fails) are the B4 acceptance matrix ([acceptance.md](acceptance.md)). Which of them have actually been run is recorded there, not here.

Not covered yet: network partitions between hosts, running against external PostgreSQL and NATS end to end, and multi-host or high-availability operation (out of scope).
