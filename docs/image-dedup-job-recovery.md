# Image deduplication, relationships, and job recovery

Implementation branch: `feat/image-dedup-job-recovery`. Frontend branch has the same name and is based on the existing `feat/frontend-ux-and-queue-management` feature work. No test execution or production deployment is claimed in this handoff.

## Module boundaries

- Upload admission retains the original UTF-8 basename as metadata; it is neither a storage path nor an identity key. The existing staged-byte security gate remains mandatory.
- Ingestion and PostgreSQL reserve an exact owner/instance/SHA-256/size identity, revalidate the canonical stored original and commit a historical receipt without a second active asset or an AI pipeline. Unknown or changed upstream results are not a successful exact reuse. Existing noncanonical/legacy/foreign bindings are not forcibly merged.
- Local fingerprints run inside the isolated image decoder/attributes worker. Versioned comparison evidence identifies candidates for pixel, format, compression, resolution, coarse crop and visual relationships. Existing active visual graph generations are also read when both embedding evidence references still match current visible assets. No relationship triggers deletion or deduplication.
- The coordinator continues to execute immutable, dependency-scoped job plans. Repair requests retain source Job and Step IDs; reprocess targets an allowlisted capability, current revision and generation. Result state is derived from persisted evidence, not from a successful execution alone. Existing provider transfer approval and budget checks still apply. Vector providers may reuse an unchanged valid input/result.
- The same API binary embeds the pinned Swagger UI and authoritative OpenAPI 3.1 contract. No new service, CDN, public credentials or default interactive access.

## Deployment order

Back up the processing database and Booru separately. Use a disposable copy for the first migration. Stop older workers before migrating; do not mix versions during the identity-claim or receipt-lifecycle changes. Apply migrations 0033 (reprocess lineage), 0034 (exact upload claims and receipts), 0035 (filename), 0036 (local relationship evidence) through the existing migration runner. Rebuild the API, coordinator, worker roles and matching frontend. Do not run destructive legacy deduplication or attempt to restore originals from embeddings. Swagger stays disabled unless explicitly enabled (see [swagger.md](swagger.md)).

## API changes

- `POST /v1/uploads?filename=...`: optional basename, durable accepted job as before.
- `GET /v1/uploads` and job storage snapshot: exact_reused, resolved_asset_id and resolved_asset_revision when applicable.
- `GET /v1/jobs?asset_id=...&revision=...`: owner-scoped history, existing cursor.
- `GET /v1/assets/{id}/processing`: latest stage attempts, effective result status, server-provided action eligibility.
- `GET /v1/assets/{id}/relationships?limit=30&after=...`: candidate evidence for the current revision, owner authorization, bounded cursor.
- `POST /v1/assets/{id}/reprocess`: capability, expected_asset_revision, expected_generation, Idempotency-Key.
- `POST /v1/jobs/{id}/steps/{step_id}/retry`: empty body, Idempotency-Key; explicit repair lineage.
- `GET /docs/`, `GET /openapi.yaml`: admin-only when enabled; embedded static assets.

## Final acceptance checklist (not executed)

- Verify migration compatibility with a disposable populated database; build all affected roles and frontend.
- Same filename/different bytes, same bytes/different names, same bytes concurrent, interrupted upstream send, failed and canceled claims, receipt replay, missing/deleted canonical, cross-owner uploads, and safe staging cleanup.
- PNG/JPEG variants, EXIF-only changes, different resolution and compression, crops, visually unrelated images, changed/rejected revisions, graph-generation rollover and owner scope.
- For each recovery target, verify prerequisite/affected stages, existing effective result visibility, repair source identity/profile, invalidation, cancellation, idempotent admission and external transfer policy. Verify optional-failure and successful prior output cases separately.
- Exercise viewer/asset detail, history pagination, stage actions and ambiguous response replay; verify duplicate display is not a warning.
- Verify disabled Swagger routes return 404, enabled routes require administrator, docs use same-origin assets and OpenAPI 3.1, read-only default, interactive mode CSRF and no cross-origin leakage.

## Known boundaries

An upstream Moebooru normalization or storage collision can prevent separate preservation of distinct input bytes. The ingestion adapter deliberately records unresolved evidence and retains staging rather than inventing successful independent storage. Explicitly verify upstream behavior on a safe copy; preserving every distinct transformed original requires an agreed authoritative storage strategy. Legacy uploads and transformed originals are not automatically reclassified or merged. Local fingerprint thresholds and coarse crop candidates are provisional; no claim of calibrated edit, translation, watermark or upscale classification. Relationship calculation follows plans with the attributes stage, or explicit local relationship reprocess; legacy storage-only uploads require explicit reprocess. Result status is unknown where there is no sufficient current evidence. No historical backfill, production upgrade, or test pass is asserted.
