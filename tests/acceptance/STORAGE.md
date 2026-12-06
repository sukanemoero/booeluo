# Storage fault-matrix and topology acceptance (P1 B5 preparation)

Repeatable, automated acceptance for the P1 storage plans (`p1-storage-v1`,
and `p1-storage-v2` = storage then source metadata, B4): the storage fault
matrix and staging-retention review (prompt sections 10 and 11) as
process-level Go tests, the deployment topology matrix (section 12) as a
Compose runner, and the TLS/authentication failure paths (section 12) as a
process-level runner plus Go scenarios. They replace the ad-hoc B3 QA scripts
(scripted curl/psql plus a containerised Go fault proxy).

- [What runs where](#what-runs-where)
- [How to run](#how-to-run)
- [Scenario map](#scenario-map)
- [Topology matrix](#topology-matrix)
- [TLS and authentication failure paths](#tls-and-authentication-failure-paths)
- [Results of the preparation run](#results-of-the-preparation-run)
- [Results of the metadata/TLS run (B5-QA2)](#results-of-the-metadatatls-run-b5-qa2)
- [Makefile targets and doc changes (applied)](#makefile-targets-and-doc-changes-applied)
- [Limits and open points](#limits-and-open-points)

## What runs where

| Part | Files | Gate / runner |
|---|---|---|
| Storage harness | `storage_harness_test.go` | `BOOELUO_TEST_STORAGE_ACCEPTANCE=1` **and** `BOOELUO_TEST_ACCEPTANCE=1` (both set by `storage.sh`); otherwise every `TestAccStorage*` skips, also under `make test-acceptance` (`-run ^TestAcc`) |
| Storage scenarios | `storage_faults_test.go` | same |
| Metadata and Booru auth/TLS scenarios | `storage_metadata_test.go` | same |
| Runner | `storage.sh` | `BOOELUO_ACC_PROJECT=booeluo-acc-<name>` (same refusal rule as `faults.sh`/`stack.sh`) |
| Topology matrix | `tests/topology/topology.sh`, `compose.external.yaml`, `compose.external-booru.yaml` | `TOPO_PREFIX=booeluo-[acc-]<name>` (the default project `booeluo` is refused) |
| PostgreSQL/NATS TLS and authentication failures | `tests/topology/tlsauth.sh` | `TLSAUTH_PREFIX=booeluo-[acc-]<name>` (default `booeluo-tlsauth`) |

The storage harness extends the P0 harness (`harness_test.go`) without
changing it: the same disposable PostgreSQL/NATS containers, one database per
scenario, the IMAGEGRAPH_* streams reset per scenario, the role binaries as
real processes, fault gates (advisory-lock triggers) and the TCP proxy. It
adds:

- **worker-ingestion** and **worker-metadata** built next to the P0 binaries
  (or taken from `BOOELUO_ACC_BIN_DIR`); worker-metadata runs only in
  scenarios that set `storageOptions.metadata` (plans `p1-storage-v2` and
  `p1-metadata-refresh-v1`); the storage-only scenarios keep `p1-storage-v1`
  (`mustUpload` asserts the plan);
- a **real Moebooru** (the pinned image built by `make booru-image`), started
  by `storage.sh` as Compose project `<project>` on its own `postgres-booru`
  server (`deploy/compose.booru.yaml`, profiles `bundled-postgres-booru,booru`,
  provisioned with `moebooru-provision`), published on a loopback port;
- the **Booru fault proxy** (`booruProxy`), an in-test HTTP proxy the ingestion
  worker uses as `booru.endpoint`. Moebooru's `url_base`/`server_host` point at
  the proxy address, so the absolute `file_url`s it reports have the
  endpoint's origin (the adapter refuses other origins) and original
  read-backs also pass through the proxy. Per request class (upload
  `POST /post/create*`, lookup `GET /post.json`, original `GET /data/*`,
  metadata read `GET /post.json?...&include_tags=1` of worker-metadata) it can
  pass, drop the response after forwarding, hold the response (deliver or drop
  later), hold the request before forwarding, refuse, answer 503, answer
  "not found" (`[]` / 404), or rewrite the `md5` of every post in a 200 answer
  (a post whose content was replaced, seen at the HTTP boundary; Moebooru is
  untouched). A refused upstream connection (Moebooru stopped) is answered
  502. It never logs query strings (they carry the API key). For the Booru TLS
  scenario a **TLS front** (in-test certificates) serves the same proxy over
  HTTPS and counts refused handshakes and plaintext requests;
- a **direct Booru client** (the Moebooru adapter pointed at the loopback port,
  bypassing the proxy) for evidence: posts per MD5, status, served bytes;
- **real small filesystem** for staging: `storageOptions.stagingTmpfs` mounts a
  size-limited tmpfs on the staging root inside an unprivileged user+mount
  namespace (`unshare --user --map-root-user --mount`), and runs the api and
  worker-ingestion in it (`nsenter`). No root, nothing mounted on the host;
- a **switchable TCP forwarder** for one role's PostgreSQL connection (refuse /
  black-hole), and helpers for a second ingestion worker instance, SIGSTOP/SIGCONT
  and SIGKILL.

The Moebooru instance is shared by all scenarios of one runner invocation and
never reset; every scenario uploads images derived from a per-run random seed,
so the MD5 evidence of one scenario never collides with another's.

## How to run

`make test-storage-acceptance` (with `BOOELUO_ACC_PROJECT=booeluo-acc-<name>`, optional `RUN=<regexp>`)
wraps `storage.sh run`; see also [docs/testing.md](../../docs/testing.md#storage-acceptance-p1).

```sh
make booru-image BOOELUO_MOEBOORU_IMAGE_TAG=<tag>           # once (cache ok)
BOOELUO_ACC_PROJECT=booeluo-acc-storage BOOELUO_ACC_MOEBOORU_IMAGE_TAG=<tag> \
  tests/acceptance/storage.sh run                            # all TestAccStorage*, then removes everything
# or step by step (several test invocations against one Moebooru):
tests/acceptance/storage.sh up
tests/acceptance/storage.sh test '^TestAccStorageCancelRace$'
tests/acceptance/storage.sh down                              # containers, compose project, volumes, secrets
```

Ports (loopback, all overridable): `BOOELUO_ACC_PG_PORT` 55460,
`BOOELUO_ACC_NATS_PORT` 54250, `BOOELUO_ACC_BOORU_PORT` 18310,
`BOOELUO_ACC_BOORU_PG_PORT` 55461, `BOOELUO_ACC_BOORU_PROXY_PORT` 18311 (opened
by each scenario in turn). Secrets are random test values under
`BOOELUO_ACC_STATE_DIR` (default `${TMPDIR:-/tmp}/booeluo-acc/<project>-storage`);
`deploy/secrets/` is never read. Do not run `storage.sh`, `faults.sh`,
`make test-integration` or `make test-e2e` against the same broker at the same
time: all of them reset the IMAGEGRAPH_* streams (each runner starts its own
NATS container).

Timings in the scenario configuration are short so recovery paths complete in
seconds: lease 10s (renew 2s), `booru.http.upload_timeout` 6s,
`request_timeout` 5s, `ingestion.visibility_window` 2s (a re-send is allowed
8s after the recorded send), retry backoff 1s..3s, `max_sends` 3, cleanup
interval 1s and retention 1m (the configured minimum), coordinator
`stale_dispatch_after` 30s. worker-metadata: lease 10s, handler timeout 30s,
retry backoff 500ms..2s (`metadata.worker.retry_backoff_*`; the shipped
30s..5m would stretch the step's 6 attempts over minutes).

## Scenario map

Section 10 rows, the extra broker rows and section 11, with the test that
covers each. "Real" = real process/container termination or a real broker /
filesystem condition; "proxy" = controllable failure injection at the Booru
HTTP boundary.

| Scenario (required behaviour) | Test | Fault injection | Main assertions |
|---|---|---|---|
| API crashes before acceptance (no false acceptance, no committed job referencing lost input) | `TestAccStorageAPICrashBeforeAcceptance` | real: api SIGKILL while its acceptance transaction is held at a gate on `jobs` INSERT | client gets no response; no job, staged_upload asset, storage row or outbox row; replay with the same key → 202 once → stored |
| API crashes after acceptance (replay returns the existing job) | `TestAccStorageAPICrashAfterAcceptance` | real: response dropped by a TCP proxy, api SIGKILL after commit | replay → 200 with the committed job id; one job; stored |
| Duplicate submission (no duplicate effective local binding) | `TestAccStorageDuplicateSubmission` | — | replay → 200 same job; same bytes + new key → new revision bound to the same post (not `created`); one `booru_posts` row; one storage row per revision; one Moebooru post; owner view hides the duplicate's post |
| Conflicting idempotency key (explicit rejection) | `TestAccStorageConflictingIdempotencyKey` | — | same key + other bytes → 409 `idempotency_conflict`; same key + other plan → 409; nothing left (files of rejected uploads discarded); another principal's key space is separate |
| Concurrent uploads (ownership, identity, persistence) | `TestAccStorageConcurrentUploads` | 10 concurrent uploads by two principals, two ingestion workers, one image uploaded by both at once | every job stored; `jobs.principal` and `assets.owner_principal` correct; other principal gets 404; one post for the shared image; no post recorded twice |
| NATS unavailable (durable jobs preserved) | `TestAccStorageNATSUnavailable` | real: NATS container stopped | 202 during the outage; outbox row pending with attempts and error; staging retained; stored after restart without restarting a role |
| Duplicate JetStream delivery (safe claim, fencing, ack) | `TestAccStorageDuplicateJetStreamDelivery` | real: worker ACK black-holed after its commit, worker SIGKILL, broker redelivery after AckWait | redelivery acknowledged without a new attempt; step attempt 1; one upload forwarded, `send_count` 1; one `step.succeeded` |
| MaxDeliver exhaustion (broker side) | `TestAccStorageMaxDeliverExhaustion` | real: the worker's PostgreSQL connections refused → every delivery NAKed until `MaxDeliver` (10) | consumer delivered ≥ 10, nothing pending; dispatch generation still 1; after recovery the coordinator redispatches (generation ≥ 2) and the job is stored with one upload |
| Stream loss / retention loss (re-provision + redispatch) | `TestAccStorageStreamLossRecovery` (`purged`, `deleted`) | real: jobs stream purged / deleted on the broker after publish; `migrate -provision-nats` re-provisions | stored after redispatch (generation ≥ 2) |
| Stalled worker (recovery) | `TestAccStorageStalledWorkerRecovery` | real: SIGSTOP of the uploading worker (response held at the proxy after Moebooru created the post), second worker instance | later fenced attempt reconciles by lookup (provenance `reconciled`, no re-send); after SIGCONT and delivery of the held 200 the stale attempt changes nothing; one post |
| Moebooru unavailable before upload (bounded retry, retained staging) | `TestAccStorageBooruUnavailableBeforeUpload` (`503`, `container-stopped`) | proxy 503; real: Moebooru container stopped (proxy answers 502 for refused connections) | attempts bounded by 8; never stored during the outage; staging retained (retention 30m here: a never-sent failed input is otherwise discarded after the retention); stored after recovery (client retry when the attempts were spent) |
| Moebooru accepts but the response is lost (evidence-based reconciliation or unresolved) | `TestAccStorageAcceptedButResponseLost` (`lookup-reconciles`, `unresolved-then-reconcile`) | proxy: response dropped after forwarding (once; always for a transformed JPEG) | PNG: reconciled by lookup, one send; JPEG: re-sends bounded by `max_sends`, unresolved (`upload_unresolved`), staging retained, client retry 409, reconcile without acknowledgement 400, admin reconcile → stored, exactly one post |
| Worker crashes during external upload (no blind duplicate upload) | `TestAccStorageWorkerCrashDuringUpload` (`after-remote-processing`, `before-remote`) | real: worker SIGKILL with the response held (Moebooru processed it) / with the request held (never reached Moebooru) | after: found by lookup, one upload forwarded; before: re-send only ≥ upload_timeout + visibility_window after the recorded send, `send_count` 2, one post |
| Worker crashes after remote success (recover confirmed result) | `TestAccStorageWorkerCrashAfterRemoteSuccess` | real: worker SIGKILL inside the result commit (gate on the step update) | the confirmed post was recorded before the crash; next attempt verifies and commits; one upload, provenance `created` |
| PostgreSQL fails during result commit (no lost accepted image) | `TestAccStoragePostgresFailureDuringCommit` | real: PostgreSQL container stopped while the original read-back is held, restarted 10s later | stored after recovery; one upload |
| Lease expires during external op (stale local commits rejected) | `TestAccStorageLeaseExpiryDuringExternalOp` | real: the uploading worker's PostgreSQL connections black-holed (renewals fail), second worker | binding carries the new attempt's fencing token; the stale worker's later observation/commit leave storage and `last_fencing_token` unchanged; one post |
| Cancel races with external upload (truthful; not external rollback) | `TestAccStorageCancelRace` (`response-delivered`, `response-lost`) | proxy hold + client cancel, then deliver / drop | delivered: binding recorded (stored); lost: job canceled, storage uncertain/unresolved, staging retained, the post still exists upstream, reconcile → 409 `job_canceled`; no Booru writes besides uploads |
| Transformed JPEG (separate hashes, retention honoured) | `TestAccStorageTransformedJPEGRetention` | JPEG with COM + EXIF segments (stripped by Moebooru) | transformed, upload ≠ stored SHA-256, `booru_md5` of the served bytes; PNG beside it released after retention, the JPEG's submitted original retained (`release_transformed` false) |
| Missing or corrupted staged input (safe failure, no false stored) | `TestAccStorageMissingOrCorruptedStagedInput` | staged file overwritten / deleted while the worker is stopped | corrupted: permanent `input_content_mismatch`; missing: `input_unavailable`/`input_not_found`; nothing sent to Moebooru; no post |
| Staging quota exhausted (reject new input without evicting accepted) | `TestAccStorageStagingQuotaExhausted` | `api.uploads.quota_bytes` (application quota) | 507 `staging_quota_exceeded`, no job/file/temp left; accepted inputs stored and kept until their verified release; still 507 while they are held; accepted after the releases |
| Staging filesystem exhausted | `TestAccStorageStagingFilesystemFull` | real: 192 KiB tmpfs staging (user+mount namespace) with a much larger quota | 507 `insufficient_storage`; no job, no partial file; accepted inputs intact and stored |
| Missing remote post or original (no unverified deletion inference) | `TestAccStorageMissingRemotePostOrOriginal` (`original-404`, `post-missing`) | proxy: original 404 / post lookup `[]` | never stored without evidence; post still active and serving the image; staging retained; no delete/edit request; reconcile/retry completes it |
| Metadata acquisition fails (storage intact) | `TestAccStorageMetadataFailureKeepsStorage` (`booru-unavailable`) | proxy: every metadata read answered 503 (transient) through all 6 attempts | job `failed` only in its metadata step (attempt 6, `metadata_booru_unavailable`); storage `stored`, row unchanged, post and original intact; metadata `failed` with that code, no version; staging kept right after the failure; after recovery `POST /v1/jobs/{id}/metadata/refresh` → refresh job succeeded, metadata `available` v1 (snapshot MD5 = stored MD5); staging released after retention (verified storage) although the job failed; no Booru write |
| Metadata reports different content (content conflict) | `TestAccStorageMetadataFailureKeepsStorage` (`content-conflict`) | proxy: `md5` rewritten in the 200 metadata answer (no change inside Moebooru) | metadata step fails permanently at attempt 1 (`metadata_content_conflict`); metadata `content_conflict` with `conflict_booru_md5` = the reported MD5; no snapshot version recorded; storage `stored` and unchanged; staging kept; outcome of a later refresh (proxy passing again) is logged, not asserted (content replacement is deferred in B4) |
| p1-storage-v2 happy path (stored, then metadata) | `TestAccStorageV2HappyPath` | — | stored byte-identical (`created`); `storage.stored` before `metadata.acquired`; both steps attempt 1; owner view `available` v1, snapshot MD5/size/dimensions/status of the post; one metadata read; an idempotent refresh → `metadata.unchanged`, still v1, one version row; a `p1-storage-v1` job beside it has no metadata step/object and causes no metadata read |
| Booru API key invalid | `TestAccStorageBooruAuthAndTLSFailure` (`invalid-api-key`) | real: worker-ingestion / worker-metadata started with a wrong `BOOELUO_BOORU_AUTH_API_KEY_FILE` | roles ready (the Booru check is optional) and log the `booru` check `degraded` / `booru_unauthorized`; ingestion fails permanently at attempt 1 (`booru_unauthorized`, storage `failed`, no post, staging kept); with ingestion fixed, metadata fails permanently at attempt 1 (`metadata_booru_unauthorized`), storage stored and unchanged; with the right key a refresh makes it `available`; neither key appears in any role log, job snapshot or event payload |
| Booru TLS with an untrusted certificate | `TestAccStorageBooruAuthAndTLSFailure` (`untrusted-tls`) | real TLS: HTTPS front with a certificate from CA A, roles configured with `booru.tls.ca_file` = CA B (`BOOELUO_BOORU_ENDPOINT`/`BOOELUO_BOORU_TLS_CA_FILE`) | control: a client trusting CA A probes successfully through the front; roles ready with `booru` `degraded` / `booru_unavailable` and the log names `x509: certificate signed by unknown authority`; ingestion retried (transient) and failed after 8 attempts (`booru_unavailable`), storage `failed`, no post, staging kept; no request passed the front (all handshakes refused), no plaintext request on the TLS port; no key in logs/snapshots/events |
| Two principals upload identical bytes (no ownership/information leak) | `TestAccStorageTwoPrincipalsIdenticalBytes` | — | one post; the second principal's snapshot hides `post_id`/`provenance`; admin sees the binding; cross-principal GET/cancel 404; list and SSE events do not leak the post |
| Container and service restart (durable state, originals preserved) | `TestAccStorageRestartPersistence` | real: roles SIGTERM (exit 0), PostgreSQL, NATS and Moebooru containers stopped/started | storage rows unchanged, originals byte-identical, the accepted-but-unprocessed job stored after the restart, new uploads stored |
| Staging cleanup races: active readers, job creation, retry, reconciliation, verification (section 11) | `TestAccStorageCleanupRaces` | upload response held and original read-back held for > retention, failed job awaiting retry, same bytes under a new key, unresolved awaiting reconcile (concurrency 3, `max_sends` 1) | for 75s (> 1m retention) no protected input released or removed; the failed never-sent input kept for the retention, then discarded (`staging: discarded`, file removed, retry `422 input_invalidated`, no post); after reconcile/delivery all stored; PNG inputs released only after verified storage; the transformed JPEG kept; `storage.reconcile_requested` recorded |
| Happy path and release (baseline) | `TestAccStorageHappyPathAndRelease` | — | stored byte-identical (`created`), one send; file kept until retention, then released and removed |

Fencing vs. external side effects: the tests distinguish what the database
fencing guarantees (a stale attempt cannot change the binding: compared
before/after, `fencing_token`, `last_fencing_token`) from what it cannot
(the HTTP upload itself). "No blind duplicate" is asserted with the proxy's
forwarded-upload counts, `send_count`, the minimum re-send gap, and Moebooru's
post count per MD5. No test claims exactly-once external execution.

## Topology matrix

`tests/topology/topology.sh` runs each selected `POSTGRES_INSTANCES` x
`NATS_INSTANCES` combination in its own Compose project: render, external
PostgreSQL/NATS containers on a dedicated network for count 0 (Processing
roles provisioned there with `make processing-db-provision`), `make bootstrap`,
`make compose-up` (engine health, `up --wait`, service DNS), `/app
-healthcheck` in every role, "no bundled fallback" (only the selected bundled
servers exist; the external servers really carry the sessions/connections; a
plan that still names bundled services is refused), a P0 fixture job, bootstrap
repetition (state, secret checksums and server containers unchanged),
topology-change refusal without `BOOTSTRAP_TRANSITION`, `make bootstrap-check`,
an optional storage smoke (`TOPO_STORAGE_CASES`, default `2:1 0:0`; for PG=0 a
separately deployed Moebooru in its own project, and the Processing project
must not contain a moebooru container) followed, in the same cases, by a
metadata smoke (`make metadata-up`: worker-metadata healthy; a
`p1-storage-v2` upload ends `succeeded` with storage `stored`, metadata
`available` version 1 and snapshot `booru_md5` = storage `booru_md5`; for
PG=0 worker-metadata reads the separately deployed Moebooru), and teardown
with `down -v` (profile `metadata` included).

```sh
TOPO_PREFIX=booeluo-topo TOPO_IMAGE_TAG=<tag> TOPO_MOEBOORU_IMAGE_TAG=<tag> \
  TOPO_CASES="0:0 0:1 1:0 1:1 2:0 2:1" tests/topology/topology.sh run
```

## TLS and authentication failure paths

`tests/topology/tlsauth.sh` runs the real `migrate` (`-provision-nats`) and
`outbox` binaries on the host against four disposable containers: a
PostgreSQL that accepts only TLS (`hostssl` scram, `hostnossl reject`,
`log_connections`), a PostgreSQL without TLS, a NATS with TLS and password
authentication, and a NATS without TLS. Certificates (two CAs, a server
certificate for `127.0.0.1` only), keys and passwords are generated per run
in `TLSAUTH_STATE_DIR` with `openssl` and removed with the containers
(`down`, also on exit). Overrides are the documented `BOOELUO_POSTGRES_*` /
`BOOELUO_NATS_*` variables.

```sh
TLSAUTH_PREFIX=booeluo-tlsauth TLSAUTH_PORT_BASE=56600 tests/topology/tlsauth.sh run   # all cases
tests/topology/tlsauth.sh run pg-untrusted-ca nats-wrong-password                      # some
```

| Case | Fault | Expected and checked |
|---|---|---|
| `control` | PG `verify-full` + right CA, NATS `tls://` + right CA, right passwords | migrate exit 0; outbox ready; every outbox PostgreSQL session `ssl = t` (TLS 1.3, `pg_stat_ssl`); its NATS connection has a `tls_version` (`connz`) |
| `pg-wrong-password` | wrong PostgreSQL password | both refuse (exit 1, never ready): `password authentication failed ... (SQLSTATE 28P01)` |
| `pg-untrusted-ca` | `sslrootcert` = a CA that did not sign the server | `x509: certificate signed by unknown authority` |
| `pg-wrong-host` | `verify-full` to host `localhost`, certificate for `127.0.0.1` | `certificate is not valid for any names, but wanted to match localhost` |
| `pg-tls-to-plain` | `verify-full` against the server without TLS | `server refused TLS connection`; no new login and no session on that server (no plaintext fallback) |
| `pg-disable-with-ca` | `sslmode=disable` while a CA is configured | configuration rejected at load (`postgres TLS material is configured but postgres.sslmode is disable`) |
| `pg-plain-to-tls` | `sslmode=disable`, no TLS material, against the TLS-only server | refused by the server (`pg_hba.conf rejects connection ... no encryption`, SQLSTATE 28000) |
| `nats-wrong-password` | wrong NATS password | `nats: Authorization Violation` |
| `nats-untrusted-ca` | `nats.tls.ca_file` = the other CA | `tls: failed to verify certificate: x509: certificate signed by unknown authority` |
| `nats-tls-to-plain` | `tls://` URL against the NATS without TLS | `secure connection not available ... does not offer it` (no plaintext fallback) |
| `nats-tls-on-plain-url` | `tls.*` set with a `nats://` URL | configuration rejected at load (`nats.url does not use the tls:// scheme`) |

Every failing case requires: non-zero exit (not a timeout), `/health/ready`
never 200, the error line matching the expected text, and none of the four
passwords (right or wrong) in the role's output. Booru authentication and
TLS need a Moebooru and are Go scenarios (`TestAccStorageBooruAuthAndTLSFailure`,
scenario map above).

Not exercised (unsupported or out of scope, stated honestly):

- **mTLS** (client certificates for PostgreSQL/NATS): implemented, not run
  here (docs/security.md lists it as untested against real servers).
- **`sslmode=allow/prefer`**: these fall back to plaintext by libpq
  definition (documented in docs/security.md); not a failure path.
  `require` without a CA does not verify the server and is not covered.
- **API listener TLS** (`api.tls`) and the Compose TLS overlay
  (`deploy/compose.tls.yaml`, roles in containers with `/run/tls`): not run;
  the runner exercises the same configuration keys with host processes.
- **Booru TLS with the right CA end to end**: only the probe is checked
  through the TLS front (control). A full upload over HTTPS would need
  Moebooru's `url_base` to be the HTTPS origin (the adapter refuses file URLs
  of another origin); the acceptance Moebooru reports the plain proxy origin.
- **Readiness body**: degraded Booru checks are visible only in the role
  log (`health check changed ... "status":"degraded","code":...`);
  `/health/ready` answers `{"status":"ready"}` without check details, so the
  scenarios assert the log line.

## Results of the preparation run

Environment: rootless Podman 6.2.1 (normal networking, engine health
checks) on Linux, Go toolchain of go.mod, base `dev` 486b723 (B1–B3, no B4),
Moebooru image `localhost/booeluo/moebooru:b5qa-486b723` built with
`make booru-image` from this tree, PostgreSQL 18/pgvector 0.8.7 and NATS
2.15.3 pinned by digest. Logs: `/tmp/claude/booeluo-b5qa/logs/`.

**Storage matrix** — final full run from a clean state, `storage.sh run` with
race-instrumented binaries (`BOOELUO_ACC_RACE=1`), log `full-run.log`:
`ok ... 821.751s` — **26 tests PASS** (all subtests pass), **1 SKIP**
(`TestAccStorageMetadataFailureKeepsStorage`, still a TODO(B4) placeholder
at that base; it is implemented now, see the B5-QA2 run below), no data race
reported by any role, infrastructure removed by the runner afterwards.

Every scenario had also passed individually before (logs `happy`, `batch1b`,
`batch2`, `batch3`, `batch3b`, `batch4`, `batch5`); failures seen during
development were test bugs and were fixed in the tests (fixture asset counted,
polling another principal's job as the owner, pointer comparison of rows,
PostgreSQL not yet ready after `podman start`, `nsenter` needing
`--preserve-credentials`, wrong expectations listed under "Observations").

Observed outcomes worth recording:

- Staging filesystem full (192 KiB tmpfs): 6 uploads accepted, the 7th
  answered 507 `insufficient_storage`; no job, no partial file.
- MaxDeliver: the consumer delivered the dispatch 10 times, then nothing was
  pending while the message stayed in the work-queue stream; dispatch
  generation 2 stored it after the worker regained PostgreSQL.
- Moebooru container stopped: the proxy's 502 answers count as possibly
  sent, so the job ended `upload_unresolved` (not merely failed) after its 8
  attempts; client retry is refused with 409 `reconcile_required`, the admin
  reconcile stored it with one post. A 503 answer behaves the same way.
- Missing original (404) and missing post (`[]`) both end at once as
  `upload_unresolved` with reasons "the Booru reported the post or original
  missing during read original" and "the identified post does not exist";
  the post stayed active upstream and nothing was deleted.
- A lost response for a transformed JPEG ended unresolved after 2 of 3
  allowed sends with reason "attempts exhausted …" (see observations).

**Topology matrix** — `tests/topology/topology.sh run`, Podman 6.2.1 with
Docker Compose 5.8.1 provider (normal Compose networking), all six cases PASS:
0:0 (14 checks incl. external PostgreSQL + NATS + separately deployed Moebooru
and storage smoke), 0:1 (13), 1:0 (12), 1:1 (9; first attempt failed on a
runner bug in detecting make's exit status, fixed, re-run passed), 2:0 (12),
2:1 (13 incl. storage smoke on postgres-booru). Logs `topo-p<pg>n<n>.log`.


## Results of the metadata/TLS run (B5-QA2)

Environment: rootless Podman on Linux, base `65748e2` (B1–B4, backup
tooling, the B5 preparation), Moebooru image built with `make booru-image`
from this tree (`localhost/booeluo/moebooru:b5qa2-65748e2`), Processing
images tagged `b5qa2-65748e2` for the topology run. Logs under
`/tmp/claude/booeluo-b5qa2/logs/`. The full storage matrix was **not** re-run
here (the Lead runs it on the final HEAD).

- **Storage scenarios** (`run-final.log`, `storage.sh test` with
  race-instrumented binaries): `TestAccStorageHappyPathAndRelease` PASS
  (67.9s), `TestAccStorageV2HappyPath` PASS (8.5s),
  `TestAccStorageMetadataFailureKeepsStorage` PASS (74.2s:
  `booru-unavailable` 66.9s, `content-conflict` 0.8s),
  `TestAccStorageBooruAuthAndTLSFailure` PASS (27.7s: `invalid-api-key`,
  `untrusted-tls` with 28 refused handshakes and no plaintext request); no
  data race. Earlier development runs: `run1-v2happy.log`, `run2-meta.log`,
  `run3-auth.log` (the first auth/TLS run failed on a test bug — the
  readiness body has no check details — fixed by asserting the role log).
- Observed: after the metadata failure the refresh recorded version 1; after
  the content conflict a refresh with the proxy passing again succeeded and
  the revision became `available` version 1 (logged only).
- **Topology** (`topo-run1.log`, `topo-p2n1.log`, `topo-p0n0.log`): `2:1`
  PASS (11 checks), `0:0` PASS (15 checks), both including the new metadata
  smoke (`v2 job ... "metadata":{"state":"available","version":1,...}`);
  teardown complete for both.
- **TLS/auth** (`tlsauth-run3.log`, per-role logs `tlsauth-run3/`): 11/11
  PASS. The first full run had a runner bug (random generator under
  `pipefail`), the second showed that `sslmode=disable` with a CA is refused
  at load — split into `pg-disable-with-ca` and `pg-plain-to-tls` (without
  TLS material).

## Makefile targets and doc changes (applied)

Applied: the Makefile has `test-storage-acceptance`, `acceptance-topology`
and `acceptance-tlsauth` (the latter added with the TLS/auth runner), and
docs/testing.md, docs/acceptance.md and `tests/acceptance/doc.go` describe
them. The diff originally proposed for `Makefile` is kept for reference:

```diff
@@ .PHONY
-.PHONY: all check ... test-acceptance acceptance acceptance-isolated ...
+.PHONY: all check ... test-acceptance test-storage-acceptance acceptance acceptance-isolated acceptance-topology ...
@@ after test-acceptance
+# test-storage-acceptance: storage fault matrix (tests/acceptance/STORAGE.md):
+# role binaries incl. worker-ingestion as processes against a dedicated
+# PostgreSQL/NATS pair and a disposable Moebooru (image from booru-image,
+# tag BOOELUO_ACC_MOEBOORU_IMAGE_TAG, default the booru.mk tag), all removed
+# afterwards. RUN=<regexp> selects scenarios. Never share its broker.
+test-storage-acceptance:
+	@test -n "$$BOOELUO_ACC_PROJECT" || { echo "BOOELUO_ACC_PROJECT=booeluo-acc-<name> is required"; exit 1; }
+	BOOELUO_ACC_ENGINE="$${BOOELUO_ACC_ENGINE:-$(CONTAINER_ENGINE)}" \
+	BOOELUO_ACC_MOEBOORU_IMAGE_TAG="$${BOOELUO_ACC_MOEBOORU_IMAGE_TAG:-$(MOEBOORU_IMAGE_TAG)}" \
+	  tests/acceptance/storage.sh run '$(or $(RUN),^TestAccStorage)'
+
+# acceptance-topology: POSTGRES_INSTANCES x NATS_INSTANCES matrix in
+# disposable Compose projects (tests/topology/topology.sh); TOPO_PREFIX
+# (booeluo-[acc-]<name>) is required, TOPO_CASES selects cases.
+acceptance-topology:
+	@test -n "$$TOPO_PREFIX" || { echo "TOPO_PREFIX=booeluo-topo-<name> is required"; exit 1; }
+	CONTAINER_ENGINE=$(CONTAINER_ENGINE) TOPO_MOEBOORU_IMAGE_TAG="$${TOPO_MOEBOORU_IMAGE_TAG:-$(MOEBOORU_IMAGE_TAG)}" \
+	  tests/topology/topology.sh run
+
+# acceptance-tlsauth: PostgreSQL/NATS TLS and authentication failure paths
+# (tests/topology/tlsauth.sh): migrate and outbox against disposable TLS
+# servers with disposable certificates; CASES=<names> selects cases.
+acceptance-tlsauth:
+	@test -n "$$TLSAUTH_PREFIX" || { echo "TLSAUTH_PREFIX=booeluo-tlsauth-<name> is required"; exit 1; }
+	CONTAINER_ENGINE=$(CONTAINER_ENGINE) tests/topology/tlsauth.sh run $(CASES)
```

`MOEBOORU_IMAGE_TAG` is defined in `deploy/moebooru/booru.mk`, included later;
recipe variables are expanded at run time, so the order is fine.

The doc changes listed here at the time (testing.md acceptance table and
gate, acceptance.md P1 matrices, doc.go) are done; the release status of
every scenario is kept in
[docs/acceptance.md](../../docs/acceptance.md#p1-storage-fault-matrix).

## Limits and open points

- **B4 metadata**: covered by `storage_metadata_test.go` (v2 happy path,
  metadata failure, content conflict via the proxy, refresh). The refresh
  cooldown (`api.metadata_refresh_min_interval`, B5) applies to non-admins;
  the scenario configuration disables it (`metadata_refresh_min_interval: 0s`),
  so the cooldown itself is covered by unit and integration tests only
  (`TestRefreshMetadataCooldown`, `TestIntegrationMetadataRefreshCooldown`). Not covered:
  a real content replacement inside Moebooru (deferred in B4), metadata of
  posts shared by several principals beyond the existing storage scenario,
  stale state (`api.metadata_stale_after`), and worker-metadata crash/lease
  faults (the storage-side crash scenarios run without it).
- **Simulated vs real**: Booru-side faults are injected at the HTTP proxy
  (drop/hold/503/404); process, PostgreSQL, NATS and Moebooru terminations are
  real (`SIGKILL`, `SIGSTOP`, `podman stop`); the application quota test uses
  `api.uploads.quota_bytes`, the filesystem test a real tmpfs.
- **Moebooru stopped** is seen by the worker through the proxy as 502 (an
  ambiguous answer), not as a refused TCP connection; a direct
  "connection refused" path is not exercised here.
- **Shared Moebooru**: one instance per runner invocation; post counts are
  asserted per MD5, never globally.
- **Normal Compose networking** is covered by the topology runner only; the
  storage matrix runs the roles as host processes against loopback ports.
- **Docker** not run (Podman only). TLS/custom CA/authentication-failure
  paths: see [TLS and authentication failure paths](#tls-and-authentication-failure-paths)
  for what is and is not exercised.
- **Durations**: the full storage run takes about 15 minutes (retention is at
  least 1m; AckWait 60s; stale_dispatch_after 30s).

### Observations for the owners (not fixed here)

1. **Reconcile waits can spend the step's attempts.** *Fixed after this
   run (c8ec02c): the reconcile wait now carries a minimum retry delay
   (`Failure.RetryAfter`) that the worker runtime honours, so each send costs
   at most three attempts; see docs/booru.md, Retries and reconciliation.*
   A
   `booru_reconcile_wait` attempt logs `retry_after` (~7s here) but the next
   attempt came after the ordinary retry backoff (1–3s in this suite): in the
   lost-response JPEG case all 8 attempts were spent with 2 of 3 sends
   (`attempts_exhausted` → unresolved, reason "attempts exhausted …"). With the
   shipped defaults (backoff base 30s vs. 5m upload timeout + 30s window) the
   same can happen; it is fail-safe (unresolved, staging kept, reconcile
   works) but means `max_sends` is often not the effective bound. Either
   honour `retry_after` as the step's due time or document the
   backoff/attempts sizing rule.
2. **5xx on upload is treated as possibly sent** (now documented in
   docs/configuration.md and docs/booru.md), so a Booru outage behind a
   reverse proxy (502/503) ends unresolved and needs an admin reconcile rather
   than a client retry. Fail-safe, but operators should expect it
   (docs/operations.md).
3. `last_fencing_token` of the upload operation is the token of the last
   *send*; a later attempt that only reconciles by lookup does not update it
   (`TestAccStorageLeaseExpiryDuringExternalOp` asserts that). The binding's
   own `fencing_token` is the committing attempt's.
4. **Degraded readiness is not visible over HTTP.** A role whose optional
   Booru check is degraded (rejected key, untrusted certificate) answers
   `/health/ready` 200 `{"status":"ready"}` without details; only its log
   says `degraded` / `booru_unauthorized`. Operators need log-based alerting
   or a detail field in the readiness body.
