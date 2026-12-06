# Acceptance status

This page records what the first milestone of booeluo processing (the "P0" milestone: the fixture-backed embedding pipeline plus staged mock uploads, as a single-host Compose stack) has actually been verified to do, how, and where. It is a record of test runs, not a production-readiness claim. Nothing here covers real Booru integration, real AI models, a graph UI, Kubernetes, multiple replicas or high availability; all of that is outside this milestone.

- [Environments](#environments)
- [Progress](#progress)
- [Core checklist](#core-checklist)
- [Full checklist](#full-checklist)
- [Fault-injection matrix](#fault-injection-matrix)
- [Commands and results](#commands-and-results)
- [Known limits](#known-limits)
- [Still to verify](#still-to-verify)

## Environments

Two environments are distinguished throughout:

- **Isolated** — where the verification so far ran: rootless Podman 6.2.1 with all state in a private temporary directory, no systemd user session, therefore no container DNS (`aardvark-dns`) and no health check timers. Containers ran with host networking on loopback ports (the acceptance runner's isolated mode, [tests/acceptance/compose.isolated.yaml](../tests/acceptance/compose.isolated.yaml)); health checks were run by the scripts with the same commands Compose would run. Images: PostgreSQL 18 with pgvector 0.8.7 and NATS 2.15.3, pinned by digest; Go 1.27.4.
- **Normal** — the owner's environment: `podman compose` (or Docker Compose) with service-name DNS and engine-run health checks, i.e. `make compose-up` and `make acceptance`. **Not yet run.**

## Progress

Implementation status versus what has been exercised. "Integration" means tests against a real PostgreSQL 18/pgvector and NATS JetStream (always `-race`, three consecutive runs per merged branch on fresh services); "in-process e2e" is `make test-e2e`; "process" means the real binaries run as separate processes (`make test-acceptance`); "container" means the role images run by Podman.

| Area | Implementation | Automated tests | Verified acceptance (where) | Not yet verified / remaining |
|---|---|---|---|---|
| Bootstrap, configuration, lifecycle | done | unit (config bounds, cross-role rules, secrets never logged, TLS settings, lifecycle shutdown deadline) | containers read-only, cap-drop ALL, no-new-privileges, non-root (isolated); graceful SIGTERM exits 0 for every role as processes and as containers (isolated); real TLS: PostgreSQL `verify-full` accepted with the right CA and rejected with a wrong CA or host name, NATS `tls://` accepted/rejected likewise, TLS settings with `nats://` rejected at load (isolated) | normal environment |
| Persistence: schema, migrations 0001–0004, claim/lease/fencing | done | unit + integration (clean and repeated migration, checksum and gap refusal, concurrent migrators, lock timeout, 0003 upgrade, competing claims, expired and fenced attempts, revision and cancel guards, one effective embedding, gapless event cursors) | migrate one-shot in containers and as a process, re-run idempotently after restart (isolated) | normal environment; migration of a long-lived database across future versions |
| Messaging + outbox | done | unit + integration (provisioning and drift refusal, publish/PubAck/mark, republish deduplicated, broker unavailable, poison rows, dead rows) | process faults: outbox killed after PubAck (republished after claim TTL, deduplicated), NATS container stopped and restarted (isolated) | normal environment; broker data loss / retention expiry injected on a real broker |
| Coordinator | done | unit + integration (idempotent ticks, atomic rollback, dependencies, due retries after restart, expired lease reclaim, stale and dead dispatch redispatch, concurrent coordinators, supersede) | process faults: killed inside the scheduling transaction; restarted with expired leases and due retries (isolated) | normal environment |
| Worker runtime + mock embedding | done | unit (outcome mapping, lost lease, drain deadline, no work after shutdown) + integration (duplicates, stalled and fenced attempts, cancel, revision invalidation, transient/permanent failures, hash mismatch, DB unavailable at commit, drain over JetStream) + in-process e2e | process faults: killed after claim, killed after commit before ACK, PostgreSQL stopped during commit, SIGTERM with an attempt in flight; container run with concurrency 4 and 6 jobs giving one effective embedding (isolated). A real bug (drain deadline timer started at startup, so work submitted after a long idle was canceled) was found by a container run and fixed with a regression test (commit f5478bd) | normal environment |
| HTTP API + SSE | done | unit + integration (accept only after commit, idempotency and conflicts, concurrent same key, auth and visibility, cancel/retry, SSE resume under concurrent commits, reset/end, readiness) + in-process e2e | containers: fixture job 202 → succeeded, SSE replay and resume, idempotency 200/409/422, auth 401/403, reads and submissions while NATS is down; Compose stack e2e before and after a restart; process faults: api killed before commit and after commit (isolated) | normal environment |
| Staged uploads + cleanup | done | unit + integration (limits, every rejection leaving nothing, failed commit, unknown commit outcome, concurrent same key, cleanup policy, ENOSPC/EDQUOT simulated in the store) + in-process e2e | containers: upload 202 → succeeded with 200/409/415/422/411/400/401 checks and exactly one staged file whose SHA-256 matched the database; Compose stack e2e (PNG upload, vector, replay, conflict); process: quota exhausted → 507 with nothing left behind (isolated) | real full file system (ENOSPC from the kernel); normal environment |
| Reliability and acceptance tooling (this branch) | done | health checker contract and aggregator (`internal/core/health`: required/optional, timeouts, caching, concurrency, transition logging), adapter checkers (unit and real-service integration tests), loopback health listeners and `-healthcheck`; acceptance runners and 13 process-level fault scenarios | all 13 fault scenarios pass as processes against Podman-run PostgreSQL/NATS, also with race-instrumented binaries; Compose stack runner in isolated mode: build, phased start, health checks, e2e, graceful stop with exit 0, restart + migrate again, e2e again, teardown (isolated) | `make acceptance` (normal mode: engine health checks, `up --wait`, service DNS) |
| Configurable PostgreSQL schema (`postgres.schema`) | done | unit (name validation, quoted `search_path`, `migrate` flags and exit codes, health code mapping) + integration (two schemas in one database migrated independently with `-create-schema`, no data visible across them, embeddings from a non-public schema, a missing schema failing `migrate` with exit status 1 and never falling back to `public`, `schema_missing` / `schema_not_ready` from Verify, readiness and the health check) | all 13 fault scenarios pass as processes with `BOOELUO_POSTGRES_SCHEMA=booeluo_acc` (every role in the custom schema, nothing in `public`) (isolated) | Compose stack with a custom schema (only `make compose-config`); a database role without `CREATE` on the database |
| Documentation | done | `make check` validates the Compose files | — | owner review |

Every merged branch passed gofmt, `go vet`, build, unit and race tests, the integration suite with `-race -count=3` on fresh PostgreSQL 18/pgvector 0.8.7 and NATS 2.15.3 (isolated Podman), separate end-to-end runs, and an independent code review with its findings fixed. All five role images (api, coordinator, outbox, worker-embedding, migrate) build.

## Core checklist

| Item | Status | Evidence |
|---|---|---|
| Four application images build independently (api, coordinator, outbox, embedding worker) | verified (isolated) | `stack.sh` builds all five images (plus migrate) with Compose; earlier per-role `podman build` runs |
| Compose starts the four roles, JetStream and PostgreSQL/pgvector; one replica per role; persistent stores; bounded resources; one-shot migrations succeed | verified only in isolated mode | `make acceptance-isolated` run: phased start, migrate exit 0, every role healthy via `/app -healthcheck`; named project volumes; memory limits in `deploy/compose.yaml`. `up --wait` with engine health checks and service DNS not run |
| A known fixture is registered with a stable asset/revision and verified hash | verified | `TestIntegrationRegisterFixture`; migrate logs in every stack and process run (same asset ID on re-run, `created:false`) |
| API returns 202 only after durable commit, with a stable job ID and status endpoint | verified | `TestIntegrationAcceptOnlyAfterCommit`, `TestAccAPICrashBeforeCommit`, stack e2e |
| Coordinator schedules the embedding step with a transactional outbox record; outbox records publication after PubAck | verified | `TestIntegrationSchedulerQueueDueIdempotent`, `TestIntegrationOutboxEndToEnd`, `TestAccCoordinatorCrashDuringScheduling`, `TestAccOutboxCrashAfterPubAck` |
| Worker claims, runs the deterministic mock embedding, validates, commits result/state/events, then ACKs | verified | `TestIntegrationWorkerEndToEnd`, `TestAccWorkerCrashAfterCommitBeforeAck` (ACK only after commit), stack e2e |
| One effective embedding per fixture revision and profile; deterministic vectors; state and API distinguish success and result availability | verified | `TestIntegrationOneEffectiveEmbedding`, `TestGoldenVector`; stack e2e and every fault scenario compare the stored vector with the mock embedding of the bytes; snapshots check `result.available` |
| Snapshot and SSE show durable changes; reconnect replay skips nothing; no fake progress or ETA | verified | `TestIntegrationSSEResumeUnderConcurrentCommits`, `TestAccSSEReconnectDuringCommits`, stack e2e resume-from-the-middle comparison |
| Invalid configuration, missing migration, malformed input, unauthorized access and incompatible profile/vector are rejected | verified | config unit tests, `TestIntegrationReadiness`, `TestIntegrationMalformedMessage`, `TestIntegrationAuthAndVisibility`, `TestVerifyProfile`, `TestIntegrationVectorValidation`; stack e2e checks 401 |

## Full checklist

| Item | Status | Evidence |
|---|---|---|
| Bounded staged mock upload completes end to end; no promise of permanent storage | verified | `TestE2EStagedUploadOverHTTP`, stack e2e upload, `TestAccProcessesHappyPath`, `TestAccGracefulShutdownUnderLoad` |
| Same key + content returns the existing job; conflicting content rejected; concurrent requests create one job | verified | `TestIntegrationIdempotency`, `TestIntegrationConcurrentSameKey`, `TestIntegrationUploadConcurrentSameKey`; stack e2e replay 200 / conflict 409 |
| No 202 on failed file finalization or DB commit; orphan cleanup keeps referenced data | verified | `TestIntegrationUploadFailedCommit`, `TestUploadStorageFailures`, `TestIntegrationStagingCleanup`, `TestAccStagingAndInputFaults` |
| Retry and cancel are authorized, race-safe, bounded and keep the immutable plan | verified | `TestIntegrationCancelRetry`, `TestIntegrationJobRetry`, `TestIntegrationCancelWinsAtCommit`, `TestIntegrationStepIdentityImmutable` |
| Liveness/readiness reflect each role; job status readable during a broker outage | verified (isolated) | health checkers per role (`internal/core/health` aggregator; live = main-loop progress, ready = no required check failing, cached 1s) behind loopback listeners and `-healthcheck`; checker codes tested against real PostgreSQL and NATS (`TestIntegrationHealthChecks` in both adapters); `TestAccNATSOutage` (outbox and worker not ready, coordinator and api ready, all still live, status readable); `TestAccPostgresOutageDuringCommit` (every role not ready, all still live); container check with NATS stopped: outbox and worker unhealthy, coordinator and api healthy, all healthy again after restart |
| Worker status, structured logs and metrics expose failures and lag without secrets or private images | verified, limited | JSON logs with role/job/step/attempt IDs; `/metrics` durable-state gauges (outbox lag, queued age, lease owners) and `/v1/workers`; `TestSecretsNeverLeak`, `TestMetricsExposition`. No metrics endpoint on coordinator/outbox/worker and no monitoring stack (see known limits) |
| SIGTERM stops new claims, drains or safely abandons in-flight work within the deadline, exits cleanly | verified | `TestRunDoesNotStartWorkAfterShutdown`, `TestRunDrainDeadlineCancelsInFlight`, `TestIntegrationWorkerDrainOnShutdown`, `TestAccGracefulShutdownUnderLoad` (a free worker slot claims nothing published after the drain began; exit 0 for every role, worker in about 6s with an attempt held in its commit); containers stop with exit 0 (isolated) |
| Repeated setup and restart preserve durable state; operational documentation covers configuration, limits, test data, setup and recovery | verified (isolated) | `stack.sh run` checks earlier jobs after restart + migrate again; `TestAccGracefulShutdownUnderLoad`; [operations.md](operations.md), [configuration.md](configuration.md), [testing.md](testing.md) |

## Fault-injection matrix

"Process" scenarios are in [tests/acceptance/faults_test.go](../tests/acceptance/faults_test.go) and ran in the isolated environment (role binaries as processes, PostgreSQL and NATS in Podman containers). "Integration" tests run the real modules against real PostgreSQL/NATS inside one test process.

| Fault | Expected invariant | Evidence | Status |
|---|---|---|---|
| API crashes before acceptance commit | No false 202; replay recovers or safely creates work | process `TestAccAPICrashBeforeCommit` (api killed with its transaction open: no response, no row, replay → 202 once); integration `TestIntegrationAcceptOnlyAfterCommit` | verified (isolated) |
| API crashes after acceptance commit, before response | Replay returns the same job | process `TestAccAPICrashAfterCommit` (response dropped, api killed, replay → 200 same job); integration `TestIntegrationIdempotency` | verified (isolated) |
| Coordinator crashes during scheduling transaction | Step/outbox roll back together or both durable; no lost/duplicate step | process `TestAccCoordinatorCrashDuringScheduling`; integration `TestIntegrationSchedulerAtomicRollback` | verified (isolated) |
| Coordinator restarts with due retries | Recovers from persisted state only | process `TestAccCoordinatorRestartRecoversDueWork`; integration `TestIntegrationSchedulerRestartDueRetries`, `TestIntegrationTickRestart` | verified (isolated) |
| NATS unavailable before publish | Outbox stays pending with bounded backoff; accepted job retained | process `TestAccNATSOutage` (container stopped and started); integration `TestIntegrationOutboxNATSUnavailable` | verified (isolated) |
| Publisher crashes after PubAck, before DB mark | Repeated publish tolerated; stable message ID; one effective result | process `TestAccOutboxCrashAfterPubAck` (republish observed: the restarted publisher reports one publish acknowledged as a broker duplicate; stream sequence stays 1); integration `TestIntegrationOutboxRepublishAfterPubAckDeduplicated` | verified (isolated) |
| Worker crashes after claim, before result | Bounded recovery via lease/reclaim | process `TestAccWorkerCrashAfterClaim` (attempt 2 succeeds); integration `TestIntegrationSchedulerReclaimExpired`, `TestIntegrationExpiredLease` | verified (isolated) |
| Worker crashes after result commit, before ACK | Redelivery observes the committed outcome; no duplicate | process `TestAccWorkerCrashAfterCommitBeforeAck` (ACK lost, redelivered after AckWait, acknowledged without a new attempt); integration `TestIntegrationSucceedsAndDuplicateIsIdempotent` | verified (isolated) |
| Worker stalls, lease expires, old worker resumes | New attempt fences the old one | integration `TestIntegrationLostLeaseAndStaleGeneration`, `TestIntegrationFencedAfterReclaim`; unit `TestLostLeaseCancelsHandler`, `TestUnconfirmedLeaseCancelsHandler` | verified by integration tests; no process-level stall (SIGSTOP) scenario |
| Duplicate message while another attempt owns the lease | No concurrent unauthorized execution; recovery possible | integration `TestIntegrationConcurrentDuplicate`, `TestIntegrationCompetingClaims`; unit `TestClaimOutcomeMapping` | verified by integration tests |
| Obsolete dispatch generation | Stale delivery cannot claim; acknowledged only with durable evidence | integration `TestIntegrationLostLeaseAndStaleGeneration`, `TestIntegrationSchedulerStaleRedispatch` | verified by integration tests |
| Broker MaxDeliver or retention removes uncompleted work | Coordinator detects stale DB work, retries within limits or fails terminally | integration `TestIntegrationSchedulerStaleRedispatch`, `TestIntegrationSchedulerDeadOutboxRow` (lost dispatch redispatched; budget exhausted → `redispatch_exhausted`) | verified by integration tests; actual MaxDeliver exhaustion or stream loss on a real broker not injected (needs ten AckWait periods or deleting live stream data) |
| Invalid message schema or role | Bounded handling, no infinite poison loop | integration `TestIntegrationMalformedMessage`, `TestIntegrationWorkerTerminatesPoison`, `TestIntegrationOutboxPoisonRejected`; unit `TestTerminatesInvalidMessages`, `TestDecodeDispatchRejects` | verified by integration tests |
| Temporary handler failure | Durable retry_wait + due time; no double retry loop | integration `TestIntegrationTransientAndPermanentFailures`; process `TestAccStagingAndInputFaults` (missing input retried, failed after 3 attempts) | verified (isolated) |
| Permanent handler failure | Durable terminal error with safe reason; no retry | integration `TestIntegrationTransientAndPermanentFailures`, `TestIntegrationHashMismatch`; process `TestAccStagingAndInputFaults` (changed fixture → `input_content_mismatch`, attempt 1) | verified (isolated) |
| Cancel races with worker result | Documented atomic winner; no revival | integration `TestIntegrationCancelWinsAtCommit`, `TestIntegrationCancelDuringRun`, `TestIntegrationResultRejectedOnCancel` | verified by integration tests |
| Asset revision/generation changes during execution | Old worker cannot commit an active result | integration `TestIntegrationRevisionInvalidatedMidRun`, `TestIntegrationResultRejectedOnInvalidatedRevision`, `TestIntegrationSupersededAtClaim` | verified by integration tests |
| Provider profile changes | Plan keeps its profile or is blocked; no silent reinterpretation | integration `TestIntegrationProfiles` (profiles immutable), `TestIntegrationStepIdentityImmutable` (bound profile immutable); unit `TestVerifyProfile` (worker refuses a different registered profile), `TestHandleErrors` (`profile_mismatch` permanent) | verified by unit and integration tests |
| DB unavailable at result commit | No ACK or false success; recoverable | process `TestAccPostgresOutageDuringCommit` (container stopped during the commit); integration `TestIntegrationDatabaseUnavailableAtCommit` | verified (isolated) |
| SSE disconnect/reconnect during commits | No skipped events; explicit resync on an invalid cursor | process `TestAccSSEReconnectDuringCommits`; integration `TestIntegrationSSEResumeUnderConcurrentCommits`, `TestIntegrationSSEResetAndEnd`; stack e2e | verified (isolated). Events are not pruned yet, so a cursor never expires by retention; the reset path is tested with a cursor ahead of the log |
| Staging disk full / file unavailable / invalid hash | No false acceptance or embedding; bounded error; nothing destroyed | process `TestAccStagingAndInputFaults` (quota → 507 with no job/asset/file; missing and changed input); unit `TestFaults` (ENOSPC/EDQUOT on write and sync), `TestUploadStorageFailures`; integration `TestIntegrationUploadRejectionsLeaveNothing`, `TestIntegrationHashMismatch` | verified (isolated); a real kernel ENOSPC on a size-limited file system was not run (needs a root-mounted small tmpfs) |
| Graceful shutdown and forced termination | No new claims during drain; recovery without losing committed state | process `TestAccGracefulShutdownUnderLoad` plus the SIGKILL scenarios above; unit `TestRunDoesNotStartWorkAfterShutdown`; integration `TestIntegrationWorkerDrainOnShutdown`, `TestIntegrationWorkerDrainDeadline`; containers stopped with exit 0 in the isolated stack | verified (isolated) |

## Commands and results

Latest runs (isolated environment, branch `test/processing-p0-reliability`, final code):

| Command | Result |
|---|---|
| `gofmt -l .`, `go vet ./...`, `go build ./...` | clean |
| `go test ./...`, `go test -race ./...` | 25 packages ok |
| `BOOELUO_TEST_E2E= go test -race -count=3 ./...` with `BOOELUO_TEST_POSTGRES_DSN` and `BOOELUO_TEST_NATS_*` on fresh PostgreSQL/NATS containers | 25 packages ok (includes `TestIntegrationHealthChecks` of the PostgreSQL and NATS adapters) |
| `make test-e2e` (same services, afterwards, not concurrently) | ok |
| `BOOELUO_ACC_PROJECT=booeluo-acc-b08 BOOELUO_ACC_ENGINE=<isolated podman> make test-acceptance` | 13/13 scenarios pass (about 140s; the lost-ACK scenario waits for the 60s AckWait) |
| the same with `BOOELUO_ACC_RACE=1` (race-instrumented role binaries; a `WARNING: DATA RACE` in any role log fails the test) | 13/13 pass. One earlier attempt failed from the eighth scenario on because the host's temporary file system was nearly full and JetStream refused to create the 256 MiB streams (`insufficient storage resources available`); after freeing space the full run passed |
| `DOCKER_HOST=<isolated podman socket> BOOELUO_ACC_COMPOSE=docker-compose BOOELUO_ACC_PROJECT=booeluo-acc-b08stack make acceptance-isolated` | all five images built, phased start, every role healthy via `/app -healthcheck`, e2e pass, graceful stop with exit 0 for every role, restart + migrate again, e2e pass (earlier jobs present), teardown of the project's containers, network and volumes |
| container health checks on that stack, by hand | NATS stopped: outbox and worker `{"status":"not_ready","failing":["nats","jetstream"]}`, api and coordinator ready; NATS started: all ready. PostgreSQL stopped: every role not ready (`postgres`, `schema`, and `profile` for the worker); started: all ready. No role exited; transitions logged once each (`health check changed` / `recovered`) |
| `make compose-config`, `make check` | ok (no profile, `bundled`, TLS overlay, acceptance overlays) |

Branch `feat/config-postgres-schema` (configurable schema), same isolated environment, final code (after the review follow-ups): `gofmt -l .` empty; `go vet ./...` and `go build ./...` clean; `go test ./...` and `go test -race ./...` 25 packages ok; `BOOELUO_TEST_E2E= go test -race -count=3` over `cmd/migrate` and the integration packages on fresh PostgreSQL/NATS containers ok (no test schema and no table left in `public` afterwards); `make test-e2e` on a separate NATS container ok; `make test-acceptance` 13/13 with the default schema and 13/13 with `BOOELUO_POSTGRES_SCHEMA=booeluo_acc` (the harness asserts the tables are in that schema and `public` has none); `make compose-config` ok (including a run with `BOOELUO_POSTGRES_SCHEMA` and `BOOELUO_MIGRATE_CREATE_SCHEMA=true`). The same set also passed in the independent verification before the follow-ups, and the independent review found nothing important. Not run: the Compose stack (`make acceptance`, `acceptance-isolated`) with a custom schema, and a database role without `CREATE` on the database or on `public`.

## Known limits

- One replica per role on one host. Concurrent coordinators and outbox publishers are safe by design and tested, but multi-host operation and high availability are not claimed.
- Only the mock embedder exists. Vectors are deterministic hashes of the input bytes with no semantic meaning.
- Monitoring is limited to structured JSON logs on stdout for every role and the api's admin-only `/metrics` (Prometheus text format). A Prometheus-based monitoring setup (scraping, dashboards, alerting) is planned but not implemented; the coordinator, outbox and worker expose only liveness/readiness, not metrics.
- Job events and results have no automatic retention; the SSE resync path is exercised only with an invalid (ahead) cursor.
- The staging volume has no size limit of its own; `api.uploads.quota_bytes` must stay below the free space of its file system. A real full file system was not tested, only simulated ENOSPC/EDQUOT.
- The fault scenarios use short timings (10s lease, 3s drain, 10s claim TTL) to finish quickly; the Compose configuration uses longer ones, so recovery there takes correspondingly longer (for example 30s leases, 2m outbox claim TTL).
- Health checks need an engine that runs them (Docker, or Podman with a systemd user session).
- Health is per process only: there is no aggregated view across roles (a heartbeat table and an admin endpoint are planned for a later branch). The coordinator, outbox and worker readiness listeners are disabled unless `health.listen_address` is set (Compose sets it). Compose does not restart an unhealthy container; only process exits trigger `restart: unless-stopped`.
- The fault scenarios need enough free disk for JetStream to reserve its two 256 MiB streams.

## Still to verify

In the owner's normal environment (systemd user session, `podman compose` with aardvark-dns and health check timers, or Docker):

```bash
make check
BOOELUO_ACC_PROJECT=booeluo-acc-owner make acceptance          # add CONTAINER_ENGINE=docker for Docker
BOOELUO_ACC_PROJECT=booeluo-acc-faults make test-acceptance
make secrets-init && make compose-up && podman compose -f deploy/compose.yaml ps   # all roles "healthy"
make compose-down
```

`make acceptance` exercises what the isolated runs could not: `up --wait` gated on engine-run health checks, `depends_on` conditions with real health states, and service-name DNS on the Compose network. Also still open: running against external PostgreSQL and NATS through the Compose profiles end to end (only validated with `make compose-config`), a real full file system for staging, broker-side MaxDeliver/stream loss on a real broker, and a process-level stalled-worker (SIGSTOP) scenario.
