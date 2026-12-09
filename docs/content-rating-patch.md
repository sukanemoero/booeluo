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
