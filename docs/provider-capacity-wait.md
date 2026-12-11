# Provider capacity waiting

The native PostgreSQL budget ledger remains the final, atomic admission
control for paid calls; JetStream remains the delivery mechanism. No new
service, Valkey instance, provider credentials or monetary reservation is
introduced. A capacity refusal before reservation is a normal scheduling
outcome, not a model failure.

## Contract

Audited paid job requests try their local slot without blocking. If the
native ledger reports `Concurrency`, the worker records a fenced
`step.capacity_deferred` event and releases the lease and message only
after the transaction commits. It must have no provider request audit for
that fencing token. This path is intended for the existing single-call job
handlers; a future multi-call or side-effecting handler needs an explicit
resumable operation contract. Cancellation and supersession still win.

`attempt` counts physical claims within a retry epoch. `capacity_deferrals`
counts refunded claims. `retry_budget_used = attempt - capacity_deferrals`
is checked against `max_attempts` at claim, failure, lease reclaim and
redispatch. Explicit job retry resets both counters, not the fencing token
or any financial/audit history. A real timeout, HTTP failure, lost lease,
or non-capacity budget refusal retains the existing failure policy.

Capacity waiting uses the existing `retry_wait` state, with `error: null`,
`blocked.reason: waiting_for_provider_capacity`, and `blocked.since`.
`due_at` is the earliest eligibility check, not a promise of dispatch.
`step.capacity_deferred` is not a failure record. The first check has a
one-second floor; subsequent normal Coordinator scans look at capacity.

Waiters retain their original age. The Coordinator checks open paid
reservations plus advisory credits for queued/running previously deferred
steps, then locks the budget account and rechecks before dispatching a
waiter. A credit is not a monetary reservation and is not an external-call
permit. Fresh steps and synchronous API calls can still race with waiters;
all real reservations continue to go through the ledger. No strict global
FIFO, per-model RPM/TPM, interactive priority, or admission SLA is claimed.
These are follow-up work, not required for correctness of the global cap.

An unresolved open reservation may keep capacity unavailable. Waiting jobs
remain cancelable; operators inspect `make ai-status` and `make ai-unresolved`
and reconcile real evidence. Expiry of a worker lease or dispatch credit
never implies that a remote request stopped or that money can be released.
Synchronous search/rerank, free calls and legacy CLI ledgers retain their
prior behavior. No automatic timeout is imposed on durable capacity waits.

## Deployment and verification

Migration 0031 is additive to existing history (replaces the attempt bound
with the charged-attempt bound). Stop/drain all older processing roles before
applying it; a mixed-version deployment is unsupported. Rebuild all roles
with `make compose-up`, and recreate any separately started ingestion and
metadata workers. Do not reset the database or budget. Keep the existing
provider profile IDs, and for a contention test set `max_concurrent_paid: 1`.

Submit multiple approved non-private fixtures and observe `GET /v1/jobs/{id}`.
During contention, `retry_budget_used` must remain unchanged across capacity
deferrals, no `budget_concurrency` failures should be recorded for safe
pre-reservation waits, and the next eligible waiter should be dispatched
when an open reservation settles. Real failures must still exhaust the
configured retry budget. Test the limit with multiple worker replicas,
restart and cancellation; use an isolated PostgreSQL for integration tests.

The shipped Compose YAML also enables the authenticated read-only Booru BFF.
Booru deployment itself remains opt-in. Existing custom YAMLs need the
`api.booru.enabled: true` setting if it was absent or explicitly disabled.
Restore the actual service key before startup of an existing/external Booru.
