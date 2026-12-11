# AI reliability patch series (backend)

Base: `dev`, reviewed GitHub head `74c16bca5c8c3df6fe53119301c4ae0f938e7f3046f13621630f2dcd820e8cad`.
Scope: additive diagnostics, a local generation limit, measured error duration,
no-evidence reasons, and deterministic regression tests. This is a first
implementation slice, not proof of real-provider quality or production readiness.

## Independent content rating

See `docs/content-rating-patch.md` for the existing migration 0032, provider
registry, consumer, upload v6 and explicit rating refresh v2 contracts.
Use an explicitly authorized, configured `profiles.content_rating` profile.
Do not implicitly alter the plan selected by clients or the configured upload
default. Check `GET /v1/system/ai` for v6 availability and inspect the actual
Job's plan and `content_rating` step. Existing v5 uploads are unchanged.

The request summary for a successful independent classification now reports
`analysis_state`, `detail_state`, `detail_reason` and category count.
`categories_missing`, `categories_null`, `categories_wrong_type`,
`categories_empty`, `categories_too_many`, `categories_unknown_enum`,
`categories_duplicate` and `detail_unavailable` distinguish detail failures.
`complete` and `not_applicable` describe successful high/low detail outcomes.
Invalid grades still fail the provider output contract. Refusals, timeouts and
transport failures remain separately classified; do not treat them as empty
categories. No raw model content, images or unknown labels are added to logs.

The decoder retains the fixed broad vocabulary and strict acceptance rule.
No new model, prompt, schema, forced label, automatic retry or alternative
endpoint is selected by this patch. Existing inline results remain compatible;
the new request-summary diagnostic is for the independent adapter.
Categories are read-only evidence, not native Booru tags. A valid newer
rating with failed details replaces the active grade and leaves no active
categories from that request. Prior evidence remains historical. A failed
required provider call still prevents the refresh snapshot from replacing the
previous snapshot. Do not rewrite existing snapshots or perform bulk refresh.

## Provider token cap and accounting

Optional new Vision profile setting `completion_cap` is a local ceiling.
It does not change the upstream capability record or replace the existing
context-headroom calculation. With `max_tokens: auto` the effective bound
is the minimum of the existing constraints and this configured cap. Explicit
`max_tokens` above the cap is invalid. Omitted/zero cap preserves behavior.
The HTTP request, budget estimate, dry run and immutable profile parameters
use the same effective max token count. A different effective count requires
a new immutable profile ID and a reviewed deployment transition.

Example fragment only (not a full provider file; limits must be independently
reviewed against the approved model/routes):

```yaml
profiles:
  vision:
    # Use a new ID if the effective request contract changes.
    max_tokens: auto
    # Existing reviewed provider_max_tokens and provider_context_tokens remain.
    completion_cap: 8192
```

8192 is a candidate for paired benchmark, NOT a new global default or accuracy
claim. A smaller endpoint/context limit still takes precedence. The existing
explicit auto requires reviewed `provider_max_tokens`. Do not increase limits
or retry on a refusal; preserve all transfer and budget guards.

The HTTP 200 unreadable/oversized body paths now preserve measured duration
in `CallInfo`, without changing the failure class or unknown billing outcome.
No settlement is released, retried, or changed by this correction.

## Representation diagnostics

Existing `representation_no_evidence` code and step state are preserved.
Its safe error message now records observed reasons:

- `no_valid_understanding`: no valid model understanding in this snapshot.
- `no_retained_impressions`: valid understanding has no retained impressions.
- `impressions_not_eligible`: existing impressions failed eligibility checks.
- `no_retrieval_text`: no bounded eligible text was produced.
- `no_matching_subject_source`, `no_retained_subjects`,
  `no_eligible_subject_facets`: subject input checks.
- `no_job_region_artifacts`: no artifacts for this job/revision.
- `unknown_no_evidence`: unavailable or unrecognized diagnostic.

These are observations, not guesses about upstream failure, repair or the
image itself. Correlate with the relevant job/profile/request/repair counters
before attributing cause. The patch does not change serialization, eligibility,
vector identity, retry semantics, DB step states or emit empty vectors.

## Verification and deployment gate

Run from a clean checkout with the Go version declared in `go.mod`.

```bash
go test -count=1 ./internal/core/contentrating ./internal/core/jobs \
  ./internal/infrastructure/providers ./internal/modules/contentrating \
  ./internal/modules/semantic ./internal/modules/embedding ./internal/modules/api
go test -count=1 ./...
go vet ./...
```

Use disposable local integration dependencies only. Inspect the existing
PostgreSQL/NATS test prerequisites and run the integration suites separately;
skipped tests do not prove the feature works. Do not set production DSNs or
provider secrets for unit tests. Run `make ai-check` using an approved local
configuration only; it does not establish live provider availability. Follow
existing deployment procedures and drain/retain pinned old profile work before
changing IDs. Never print credentials, use force pushes, run bulk reprocessing,
or modify native Booru metadata for this acceptance.

After the code gate, use explicitly approved non-private non-adult fixtures or
synthetic response mocks. Record request class, pinned profile, revision,
reason, category count, usage, duration and result separately. Check v6 upload
and v2 refresh, optional vision failure, failed details, stale evidence,
human suppression, refusal, timeout and no-evidence without provider calls.
Compare actual bounded token, cost and retained evidence results against the
baseline; there is no verified improvement in model accuracy yet.

## Deferred work

- Real runtime/DB/NATS and provider acceptance, actual deployed profiles.
- Prompt/schema changes, provider-policy compliance tests using mocks, and
  any contract version change only after evidence and compatibility review.
- Rich representation outcome projection across worker/API, attribution to
  actual upstream/repair evidence, exact-reference contract improvements.
- Profile coexistence/drain automation, deadline propagation, unknown
  settlement reconciliation, retry/capacity policy and comparison fan-out
  optimization with quality/recall baseline. Current patch does not claim
  these are fixed. Do not alter them without measurements and compatibility
  assessment.
