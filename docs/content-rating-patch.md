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
