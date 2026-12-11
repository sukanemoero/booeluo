# Processing execution observation

The job state machine, immutable plan, lease/fencing, budget admission and
external mutation recovery remain unchanged. This additive API reports observed
work rather than synthesizing percentages or upstream routing explanations.

## Read and diagnose a job

Use the actual API port and a principal that owns the job (or an administrator).
Never copy credentials into a diagnostic report.

```bash
curl --fail-with-body -sS "$BASE_URL/v1/jobs/$JOB_ID" \
  -H "Authorization: Bearer $TOKEN" | jq '{id,state,outcome,partial,progress,
  diagnostics_status,steps:[.steps[]|{id,name,state,profile_id,attempt,
    blocked,execution,error}]}'
curl --fail-with-body -sS "$BASE_URL/v1/jobs/$JOB_ID/failures?limit=200" \
  -H "Authorization: Bearer $TOKEN" | jq
curl --fail-with-body -sSN "$BASE_URL/v1/jobs/$JOB_ID/events" \
  -H "Authorization: Bearer $TOKEN"
```

`progress.completed` counts terminal steps, including failures. `known` can
increase during fan-out; `state_counts` and `active_step_ids` show parallel
work. `outcome=partial` means a durable succeeded job has missing optional
evidence, not that storage failed. `dimensions.ai_capabilities` includes actual
extended steps and aggregates repeated children; the existing base keys are
retained. Empty/not-selected branches remain explicit in `branches`, not
fabricated children. `failures` remains the paginated attempt-failure history.

`steps[].execution` is the last observed checkpoint of the exact current
attempt. `phase_observed_at` and `first_checkpoint_at` are checkpoint timestamps,
not guaranteed phase-start or claim time. `phase_event_seq` is the corresponding durable
SSE cursor. A phase is active only when the lifecycle state permits it; on a
terminal step it is historical. A missing phase means unknown, including older
jobs. `progress` inside execution is only a measured local embedding-batch
preparation/validation count, not committed vectors or provider completion.

The shared worker records handler entry and result-commit checkpoints. The
provider pipeline additionally observes profile/transfer checks, input
preparation for Vision, Regions, Compare and Embedding, budget reservation,
request recording, encoding, HTTP send/wait, reading, response validation,
settlement and handler finalization. Other handlers currently have coarse
entry/commit checkpoints; domain-specific storage events already exist.
No model-internal percentage, estimated remaining time, or unobserved subphase
is claimed. `provider_http_exchange` includes network send/wait; it does not
prove inference has started. A failure retains the last reached phase.

Provider diagnostics reuse the `provider_requests` audit table. The latest
record for the exact attempt has the configured model, connection, requested
routing, HTTP status, observed call duration, failure code, settlement status
and timestamps when known. `provider_request_count` counts recorded requests
for that attempt. A dispatched audit record does not prove that a call left
the host. `no_endpoint` with HTTP 404 does not prove that ZDR, image modality
or a particular parameter was the deciding constraint. The exact selected
upstream is not inferred from the allowlist. `error.message` uses the same
safe-message filter as the existing failure-history API. Raw upstream payloads,
prompts, URLs, secret paths, lease tokens and credentials remain excluded.

## Runtime and clients

A checkpoint appends a `step.phase_changed` event to the existing PostgreSQL
job event log after checking the lease and cancellation in the normal lock
order. The event is bounded and contains only typed phase/count fields and
step identity and known worker role label. It does not update the job state or trigger scheduling. The
optional reporter is scoped to a worker attempt, has a 250 ms per-checkpoint bound, at most 64 checkpoints and a 2 s cumulative
I/O allowance per reporter context. Observation errors never become business
failures; synchronous checkpoint overhead can still consume handler time.
The REST reader matches attempt and generation (and internally fencing token)
so a concurrent retry cannot attach old diagnostics to a new attempt.
`diagnostics_status=unavailable` leaves the ordinary job snapshot readable.

Clients should refresh the job snapshot after new phase events or reconcile
by step ID, attempt, dispatch generation and event sequence; keep `Last-Event-ID`
resume semantics. Old clients can ignore the additive fields/event type. No new
service, queue, migration or provider configuration is required. This change
does not implement selective reanalysis of partially successful jobs.

## Acceptance

Run the focused Go tests, then the repository regression suite. The integration
test requires `BOOELUO_TEST_POSTGRES_DSN` pointing at a disposable pgvector
instance and must not be counted as passed if skipped. Check a live authorized
non-private fixture, with a successful provider request and a deliberately
incompatible routing profile using a NEW immutable ID. Verify safe HTTP
metadata, phase updates, partial result handling, no stale-lease checkpoints,
SSE reconnect, and no credential/asset-content disclosure. Do not relax ZDR or
transfer approval merely to get a green test. Monitor event volume and query
latency before broad deployment; current checkpoint history follows the existing
job event retention policy. Separate frontend integration and live acceptance
are still required.
