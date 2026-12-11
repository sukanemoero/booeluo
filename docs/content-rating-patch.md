# Content rating: opt-in v3 extension (first incremental patch)

Base reviewed: `db3b8a39382f0c98bcef7ca4700577058c0f237b79b593724d5f7ddebf6a36fa`.

## Scope

The opt-in vision extension emits General / Sensitive / Questionable / Explicit. General is the default, not a completed analysis. The same vision request returns bounded non-graphic content categories only for Questionable or Explicit; no second inference request or worker is introduced in this patch. Invalid/missing classification does not reject storage or a valid ordinary vision response. No native rating, media authorization, upload security, endpoint, or database migration changes. Existing provider transfer approval continues to apply; test with authorized benign fixtures and mocks, not private or prohibited material.

Existing classification observations retain provenance; semantic snapshots expose `content.nsfw` and candidate tags. The optional BFF projection is `processing.metadata.nsfw` on Post list and detail. It uses the current readable stored revision's latest snapshot in the existing batched link lookup. No metadata for a hidden or quarantined binding or deleted post. No snapshot: General / not_started. A missing Processing link is not a rating result. Frontend may apply display preferences, but must not rely on this field for authorization or safety decisions.

The first patch uses a conservative deterministic maximum among valid successful active classification sources, not calibrated scores. No artificial confidence is created. Category tags remain unscored model candidates under the existing fusion policy; accepted tags follow existing guarded writeback and semantic rebuilding contracts. No automatic adoption or bypass is introduced. Test whether each configured representation includes candidate tags or only adopted tags; this patch does not independently alter vector construction or force re-embedding. Existing visual vector spaces must remain unchanged.

## Configuration (example fragment, not a complete file)

Use the versioned provider registry and a **new** vision profile ID. Do not reuse an existing ID or mutate jobs' bound profiles. Update only a development profile; preserve the configured provider/connection, credentials and transfer authorization. The exact model and serving deployment remain operator choices.

```yaml
profiles:
  vision:
    id: vision-v3-content-rating-v1
    # retain existing connection, model, limits, routing and prices
    analysis_version: v3
    content_rating: true
```

Disabled/omitted is backward-compatible. Existing assets require an explicitly authorized analysis refresh using the new profile; do not bulk reprocess a private collection by default. The existing snapshot/rebuild pipeline must be exercised for refresh, stale results and semantic output invalidation before deployment.

## Acceptance checklist (not completed by this patch artifact)

- Verify the exact current dev SHA, clean branch, `git apply --check`, review diff, format and run Go tests with the repository's declared toolchain.
- Provider adapter tests: disabled v3 stays unchanged; opt-in prompt/schema/profile fingerprint distinct; old profiles rejected on incompatible reuse; bounded categories; low ratings ignore detail; malformed details do not invalidate a valid rating; provider refusal stays a refusal.
- Pipeline tests: classification evidence and tag provenance, reprocessing and active observation replacement, human rejection, snapshots and derived-vector invalidation; confirm no unscored automatic writeback or unrelated vector-space change. Candidate inclusion is dependent on the existing representation contract.
- BFF integration: authorized/unauthorized/duplicate bindings, quarantine, current vs stale revision, deleted posts, list/detail consistency, no N+1 database requests, legacy client JSON/OpenAPI compatibility.
- No live provider calls or production migration as part of applying this patch. A genuine separately scheduled second inference step, detailed taxonomy, profile-specific scores, exact failure/pending job status projection, and independent re-embedding policy are follow-up work if required.

## Follow-up patch 02: evidence consistency and regression coverage

Base reviewed: `3c9fb5924f024825875aeda0c75728f9eec83b2343d814c8de9e6af3a1982dff` on `feat/nsfw-metadata`.

- Decode the rating separately from category JSON; malformed detail keeps a valid rating and records `detail_state: failed` (or `skipped` for lower ratings).
- Revalidate optional metadata and category vocabulary when binding provider output to observations. Category tags must have a request reference; unbound or malformed detail is omitted without failing ordinary vision. Exact same-result duplicates use category provenance.
- Fusion considers category observations only when they belong to the newest classification request of that model profile and its detail state succeeded. Earlier observations remain stored for audit but cannot contribute stale category tags. Other profiles, ordinary vision tags, human corrections and independent Booru/tagger evidence remain unchanged. Switching to a different profile does not implicitly retire the old profile's independent evidence. No new adoption threshold or automatic writeback policy is introduced.
- The existing `RepresentationText("semantic", ...)` already includes `model_unscored` candidates as unverified model tags; the semantic-text and enriched-image builders share this serializer. No representation contract or pure visual space changes. A refreshed snapshot may invalidate older snapshot-bound vectors via the existing pipeline; the follow-up tests exercise the input, not a live embedding service.
- Existing snapshots are immutable. Refresh/rebuild affected revisions using the repository's authorized existing workflows; applying this code does not silently rebuild the collection.

Added synthetic tests for provider opt-in isolation, invalid outputs, category request/profile scoping, human correction, vision-to-fusion-to-semantic-text, API list/detail metadata and real PostgreSQL link projection (owner/admin/duplicate/quarantine and latest snapshot). Run `go test ./...` and, with a disposable PostgreSQL 18 + pgvector test DSN configured, `go test -count=1 -v ./internal/infrastructure/postgres -run '^TestIntegrationContentRatingPostLinks$'`. The latter is skipped if `BOOELUO_TEST_POSTGRES_DSN` is unset. Live provider behavior, actual vector invalidation/rebuild end-to-end, and writeback integration are still deployment acceptance items. Do not use live adult/private fixtures in external provider tests.

## Follow-up patch 03: explicit stored-revision refresh

Base reviewed: `4f6ebb41d0a69f92848cdfb00b4844552de04213d35be40aad348bd5e0a95da4`.

Use the existing `POST /v1/assets/{id}/analysis/refresh?plan=p2-content-rating-refresh-v1` with a fresh `Idempotency-Key` and no body. The default and older refresh plans are unchanged. Production admission requires the current v3 vision profile to have `content_rating: true`. The profile is pinned at job creation; a replay retains the original persisted plan. Authorize only the intended asset and provider transfer according to existing policies. No bulk rescan or transfer approval is implicit.

The plan runs `verify_stored -> attributes -> vision -> snapshot`, followed by configured optional semantic, affective, subject and enriched representations. It can prepare derivatives for older stored uploads. No ingestion, metadata refresh, pure visual embedding, region analysis or automatic writeback is requested. Provider-call failure fails the explicit refresh without rebuilding the previous snapshot; malformed optional rating output still follows the normal non-blocking vision contract. The existing snapshot commit invalidates vectors bound to older snapshots; optional regeneration may fail or be absent if a representation is not configured. Old independent rating profiles remain evidence under the conservative fusion policy. This patch does not change that policy or add a separate classifier worker.

Same-plan in-flight jobs coalesce; conflicting analysis refreshes and active semantic upload analyses are rejected while starting the new plan (409 `analysis_refresh_in_progress`). A new region/representation/fine-grained refresh is also rejected while the content rating refresh is active. This guard covers admission through the existing refresh store, not arbitrary manual rebuilds, resumed old jobs or external DB writers. Operators should not run those concurrently. The storage-row lock serializes refresh admission. Existing upload and response contracts remain unchanged; only the existing refresh query enum expands.

Run `go test ./... -count=1`. For real database admission tests configure the disposable `BOOELUO_TEST_POSTGRES_DSN`, then run `go test -count=1 -v ./internal/infrastructure/postgres -run '^TestIntegrationContentRating(RefreshAdmission|PostLinks)$'`. Confirm PostgreSQL tests execute rather than skip. Use authorized benign synthetic fixtures or local mocks for end-to-end runtime tests; verify snapshot version, old vector invalidation and actual optional embedding outputs before deploying. Applying the patch does not trigger jobs, model calls, migrations or writes to the upstream Booru.

## Follow-up patch 05: lifecycle and deployment acceptance

Backend base: `775116446ce5183c4be549e8ab07e83e611c700c7a069469b5c50f18cbd121cf`.
Frontend integration candidate: `23a5b3d81e9039b5a6dcbe4042bfaef847beebd21ae4ed8ee8c914773287aaf0`
in `booeluo-frontend`.

The new `TestIntegrationContentRatingRefreshLifecycle` uses a disposable real
PostgreSQL schema. It exercises refresh admission, scheduler dependencies,
fenced attribute/evidence/vector commits, real fusion and semantic document
serialization, and the native post-link projection. It supplies synthetic
measurements, model evidence and vectors, not a decoder or actual provider call.
Two refreshes of the same stored revision with the same profile change the
rating from Questionable to General. The earlier category remains in the
observation history but leaves the current semantic document; the old semantic
vector is invalidated, a stale vector commit is refused, and a new snapshot-bound
vector is committed. The pure visual vector remains active. A third refresh
simulates a required Vision failure and must preserve the last good snapshot
and vector. This is store-level acceptance, not full NATS/worker/provider E2E.

### Required pre-merge checks

Run from a clean complete checkout using the Go version declared by `go.mod`.
The DSN must refer to disposable PostgreSQL 18 with pgvector, never a production
or private collection database. Check that all named integration cases execute.

```sh
go test ./... -count=1
: "${BOOELUO_TEST_POSTGRES_DSN:?Set a disposable PostgreSQL test DSN}"
go test -race -count=1 -v ./internal/infrastructure/postgres \
  -run '^TestIntegrationContentRating(RefreshAdmission|PostLinks|RefreshLifecycle)$'
```

For frontend fixture checks use `docs/content-rating.md` in `booeluo-frontend`.
Record actual results (including skips and failures), commit IDs and toolchain
versions. A push, source inspection or a skipped integration test does not
certify the feature. Actual container deployment, provider classification
quality, derivative generation, NATS delivery and embedding quality remain
separate acceptance gates.

### Enable in an isolated development deployment

1. Take a verified backup and settle jobs pinned to any Vision profile that
   will no longer be served. Follow [Installation](installation.md#upgrades-and-backups).
   Do not reuse an existing immutable profile ID.
2. Edit the active version-2 provider file (normally `deploy/config/providers.yaml`)
   with `vi`. Retain the existing model, connection, routing, prices and limits.
   Set a fresh `profiles.vision.id`, `analysis_version: v3` and
   `content_rating: true` as in the earlier configuration fragment. Leave
   transfer policy, upload security, and other profile settings unchanged.
3. Enable `BOOELUO_AI_ENABLED=true` in `deploy/.env` and run `make ai-check`.
   For a code upgrade, rebuild the full stack using the installation upgrade
   procedure (`make compose-up` plus the required storage/metadata services).
   For a configuration-only change on the same compatible binaries, use
   `make ai-up` to provision and recreate AI roles. Verify worker readiness and
   the applicable upload plan from `/v1/system/ai`. A configuration check is not
   a provider connectivity or capability test.
4. Follow [Getting Started](started.md) with one authorized non-private benign
   PNG/JPEG, a supported semantic upload plan and `writeback=false`. Keep
   automatic writeback off in the isolated test environment. Inspect the
   completed job and post; never infer success merely from storage or readiness.

### Read and refresh one approved fixture

Use the client credentials and `BASE_URL` from Getting Started, not a public
endpoint. Set `POST_ID` to the known test post's numeric ID. The following
reads project current metadata without starting inference:

```sh
POST=$(curl --fail-with-body -sS "$BASE_URL/v1/booru/posts/$POST_ID" \
  -H "Authorization: Bearer $TOKEN")
printf '%s\n' "$POST" | jq '{id,rating,revision:.processing.revision,nsfw:.processing.metadata.nsfw}'
ASSET_ID=$(printf '%s\n' "$POST" | jq -er '.processing.asset_id')
```

Before submitting an explicit refresh, inspect the asset's current revision,
active transfer approval and jobs. Approve only the named authorized fixture,
not an entire collection. This operation may consume provider budget.

```sh
REQUEST_ID=$(uuidgen)
curl --fail-with-body -sS -X POST \
  "$BASE_URL/v1/assets/$ASSET_ID/analysis/refresh?plan=p2-content-rating-refresh-v1" \
  -H "Authorization: Bearer $TOKEN" \
  -H "Idempotency-Key: $REQUEST_ID" | jq
```

Keep the accepted job ID and request key. Do not create another key after an
uncertain outcome; reconcile against the asset's jobs and existing key first.
Inspect the job until it reaches a terminal state; a successful job can still
have optional representation failures or failed detail classification. Read
post metadata and the current snapshot again. Confirm native rating and original
content are unchanged, the observed rating state is correct, and only applicable
semantic representations were rebuilt. In the frontend explicitly reload the
post. Do not bulk reprocess or enable automatic tag adoption as part of this test.

Rollback of this opt-in extension is a new compatible Vision profile with
`content_rating` omitted/false, or the prior unchanged profile definition.
Settle jobs bound to the removed profile before changing active configuration.
Disabling the extension is not deletion of old evidence or snapshots, and
switching profiles does not automatically retire independent rating evidence.

## Follow-up: reliability and category evidence

The local 2026-12-09 diagnostic run had 39 stored jobs, 24 complete
analysis outcomes and eight Vision failures (all `output_truncated`, HTTP
200). The older profile also truncated responses. Provider success and
full analysis coverage are separate metrics. Missing optional representation
evidence is not a failed external embedding request.

To test the smaller output contract on approved non-sensitive fixtures, keep
all existing connection, transfer approval, routing and budget settings, and
change only the active Vision profile fields (choose a previously unused id):

```yaml
profiles:
  vision:
    id: or-qwen4-understanding-v3-pi-fp8-nsfw-compact-r1
    analysis_version: v3
    validation_policy: repair-vision-v1
    content_rating: true
    output_policy: compact-v1
    max_tokens: 8192
```

This is a fragment, not a replacement provider file. The compact policy is
opt-in, v3-only, and has its own prompt/schema version and profile parameter.
It reduces flat tags, facet tags, impressions, local subjects and relations
without removing required structural fields. Subject coverage must be marked
partial when the subject limit applies. It does not raise the completion
ceiling, retry truncated responses automatically, or relax the existing
transfer/security controls. The core decoder keeps its existing generous
bounds if an upstream does not enforce the compact schema. Measure actual
truncation and coverage before choosing a different output budget.

High rating + empty category array now means `detail_state: failed`, not
success. The worker can supplement dedicated categories with exact allowed
moderation labels or narrowly defined aliases from the same result's factual
vision tags. `nude` / `naked` normalize to `nudity`, and `suggestive_pose` to
`sexual_suggestiveness`. The observation retains `origin: content_rating`,
`category_source`, and (for aliases) `normalized_from`, bound to the same
request and profile. No category is manufactured solely from severity, and
low or failed ratings never produce dedicated categories. Both ordinary and
normalized model labels remain unscored candidates subject to human correction
and existing retrieval policy, never automatic native Booru rating changes.

Worker log `vision response diagnostics` reports the configured completion
bound, a known finish reason and available provider token counts for successful
and invalid responses. Absent/zero counts are omitted, not estimated. It
contains no body, prompt, caption, credentials or raw provider error text.

Run `go test ./... -count=1` before rebuilding. After `make ai-check`,
`make compose-up` and `make ai-up`, verify the new profile in `/v1/system/ai`
and use only a small approved test batch. Compare completion token counts and
`output_truncated` frequency; verify category provenance in observations and
semantic snapshot candidates. Do not rerun the whole library yet. Existing
snapshots are not retroactively rewritten; explicitly refresh a test asset
with the documented content-rating refresh plan. Old independent profile
observations remain independent conservative rating evidence. Drain pending
old-profile work before switching. A rollback restores the prior immutable
profile definition; it does not delete evidence.

## Independent content rating (patch 07)

`profiles.content_rating` opts into a separate classifier, with its own
immutable profile, output contract, budget record and `content_rating` step.
The block is optional; omitting it preserves existing deployments. It uses
the existing vision connection capability and shares worker-vision, not the
ordinary vision prompt. There is no new worker container or secret.

After draining work bound to the old profiles, preserve the rest of the
provider file and use a fresh ordinary vision profile ID with
`analysis_version: v3`, `output_policy: compact-v1`, `content_rating: false`.
For example, add the following sibling block under `profiles` (use your
actual configured connection, approved model, routing and price estimates):

```yaml
  content_rating:
    id: or-qwen4-content-rating-v1
    connection: openrouter
    model: qwen/qwen4-35b-a3b
    max_tokens: 512
    temperature: 0.1
    reasoning_effort: none
    routing:
      only: [primeintellect/fp8]
      require_parameters: true
      data_collection: deny
      zdr: true
    prices:
      prompt_per_m: "0.06"
      completion_per_m: "0.36"
      snapshot: openrouter-2026-12-07
```

The presence of the profile block is the opt-in; there is no `enabled`
field. Its shared structured-chat token bound is 16..768, default 512.
Use a new ID whenever the immutable definition changes. Keep all existing
external transfer approvals and privacy restrictions; the additional image
request has its own reservation and settlement. With named NATS backends,
route `content_rating` together with `vision` and update route_revision as
required by the existing route contract. Back up the deployment, then run
`go test ./... -count=1`, `make ai-check`, `make compose-up`, and `make ai-up`.
The full upgrade must apply migration 0032 and provision the new NATS
consumer. Check the new capability in `/v1/system/ai` before live tests.

New uploads explicitly select `p2-semantic-v6` (the same requirements as
v5 plus the independent rating profile). The ordinary vision and rating
steps are separate optional branches; snapshot waits for both terminal
outcomes. Older upload and refresh plans remain versioned and unchanged.
For an existing stored revision use the existing analysis-refresh endpoint
with `plan=p2-content-rating-refresh-v2`, a fresh `Idempotency-Key`, and no
body. The rating step is required in that explicit refresh. It does not run
ordinary vision, storage ingestion, pure visual embedding or region analysis.

Dedicated observations use kind `content_rating`; current valid dedicated
evidence supersedes legacy inline moderation, not ordinary vision data.
Broad category observations retain request and profile provenance. Empty
high-grade details are marked failed, not fabricated; provider failures
leave the previous result intact. Transient errors use the existing bounded
retry policy, not blind retries of permanent refusals or invalid output.
The existing candidate-tag adoption policy remains.
Test one approved non-private asset first, not an automatic library sweep.

## Category metadata and provenance (patch 08)

Snapshots and the existing owner/admin Post metadata now expose optional
`nsfw.categories`, a bounded, sorted list of active broad categories:

```json
{"rating":"questionable","analysis_state":"succeeded","detail_state":"succeeded","schema_version":1,"categories":["sexual_suggestiveness"]}
```

The grade and detail state still describe the classifier outcome, not the
number of visible tags. Categories are omitted for older snapshots without
this projection, incomplete or lower grades, and when all category evidence
has been suppressed. No label is synthesized merely from the grade. The five
controlled categories and existing exact alias rules are unchanged; ordinary
model tags such as `ecchi` do not automatically become moderation categories.

Fused tag evidence now preserves `origin: content_rating`, `category`, and
known `category_source` / `normalized_from` values when present in the active
request. Existing `observation_id`, `source_ref` and score fields remain.
Matching ordinary tags can coexist but do not acquire moderation provenance.
Dedicated classification supersedes older inline category requests. Human
rejection suppresses the fused tag from both metadata and retrieval. The
projection never promotes an unscored candidate into a Booru writeback tag.

Semantic and Enriched continue to use the existing retrieval-eligible tag
text contract. There is no new representation version, model setting,
provider profile, database migration, route, or worker. New snapshots include
the projection; old immutable snapshots are not rewritten automatically.
Use the existing `p2-content-rating-refresh-v2` endpoint for an approved
stored asset so snapshot-bound vectors are also regenerated. A bare manual
snapshot rebuild may invalidate old snapshot-bound vectors without rebuilding
them. No re-upload or image deletion is required.

Run `go test ./... -count=1` before deployment. PostgreSQL integration tests
must use a disposable integration database; normal unit tests alone do not
verify the live migration or the database projection. Verify the new field
on the asset snapshot and on an authorized Booru post list/detail response.
The UI grouping remains a separate frontend change. Model category coverage,
reason-coded no-evidence outcomes, and paired live accuracy testing remain
follow-up work.
