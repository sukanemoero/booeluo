# Getting Started

Use these commands after completing [Installation](installation.md). They exercise the running library without requiring the web UI or developer test suite. For deployment and recovery use [Operations](operations.md); for the complete API contract see [OpenAPI](../api/openapi.yaml).

## Authentication and service status

Run from the repository root in the same shell environment used to install the stack. The examples require Bash, curl 7.76+, jq and file. Set the actual API port and use HTTPS with certificate verification if configured.

```bash
BASE_URL=http://127.0.0.1:8080
SECRETS_DIR="${BOOELUO_SECRETS_DIR:-deploy/secrets}"
TOKEN=$(cat "$SECRETS_DIR/api_client_token")
ADMIN_TOKEN=$(cat "$SECRETS_DIR/api_admin_token")
```

Do not print or share the tokens. Use the client token for ordinary requests and the administrator token only for administrative operations.

```bash
curl --fail-with-body -sS "$BASE_URL/v1/system/health" \
  -H "Authorization: Bearer $ADMIN_TOKEN" |
  jq '{status, roles: [.roles[] | {role, status, ready_instances}]}'
```

Confirm ready instances of the roles required by the [installation verification](installation.md#5-verify-installation). If any are missing, complete the installation before continuing.

## AI status

```bash
AI_STATUS=$(curl --fail-with-body -sS "$BASE_URL/v1/system/ai" \
  -H "Authorization: Bearer $TOKEN") && printf '%s\n' "$AI_STATUS" | jq
```

For the recommended dev setup, AI must be enabled in `deploy/.env` and the v6 provider example configured. Check `enabled`, `default_plan` (expected `p2-semantic-v6`), `capabilities[].ready`, `capabilities[].blocked_code` and the v6 entry in `plans[].available`. A plan can be unavailable if a required capability or budget is missing; a ready capability does not prove endpoint credentials or model quality. Check `search.text_query` before text search. Use a storage-only plan if AI is disabled.

## Upload

Choose a PNG or JPEG you own or may store. The MIME type is detected from the file, not its name. Pick one plan:

| Plan | Purpose |
|---|---|
| `p1-storage-v1` | Permanent storage |
| `p1-storage-v2` | Permanent storage and source metadata |
| `p2-semantic-v2` | Storage and semantic analysis with vision and image embeddings |
| `p2-semantic-v3` | Semantic analysis with additional region and comparison branches |
| `p2-semantic-v4` | v3 plus semantic and affective snapshot vectors |
| `p2-semantic-v5` | v4 plus subject, region and enriched vectors; requires vision v3 and all five derived bindings |
| `p2-semantic-v6` | v5 plus independent content rating; requires a separate rating profile and ordinary vision with inline rating disabled |

```bash
IMAGE=/path/to/image.jpg
REQUEST_ID=$(cat /proc/sys/kernel/random/uuid)
```

Choose exactly one plan block below. For storage without AI:

```bash
PLAN=p1-storage-v2
QUERY="plan=$PLAN"
```

Alternatively, for full AI acceptance, verify that `p2-semantic-v6` is available in `GET /v1/system/ai` and that all required workers are ready. Use a lower explicitly available plan for a partial/legacy provider setup. Approve transfer only for an authorized non-private, non-adult fixture that may be sent to the configured providers (including self-hosted endpoints); calls may incur charges. Do not execute both plan blocks. Disable writeback for the test:

```bash
PLAN=p2-semantic-v6
QUERY="plan=$PLAN&external_transfer=approve&writeback=false"
```

To opt out of tag writeback for this upload while keeping AI analysis, append
`&writeback=false` to `QUERY` before submitting. The decision is bound to the
request identity; use a new key for a genuinely different request.

Submit once:

```bash
UPLOAD_RC=0
UPLOAD=$(curl --fail-with-body -sS -X POST \
  "$BASE_URL/v1/uploads?$QUERY" \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: $(file -b --mime-type "$IMAGE")" \
  -H "Idempotency-Key: $REQUEST_ID" \
  --data-binary "@$IMAGE") || UPLOAD_RC=$?
printf '%s\n' "$UPLOAD" | jq
[ "$UPLOAD_RC" -eq 0 ]
```

A successful new upload returns HTTP 202 and a job summary, not a completed analysis. On failure inspect `UPLOAD` for the JSON error; HTTP 415 means the declared/detected format is not accepted. Do not continue with a failed response.

If the response was lost, look up the upload receipt before retrying:

```bash
curl --fail-with-body -sS "$BASE_URL/v1/uploads?idempotency_key=$REQUEST_ID" \
  -H "Authorization: Bearer $TOKEN" | jq
```

Reuse the same key and identical request for a retry. Use a new key only for a new request. Changing the plan or bytes with the same key is a conflict.

## Processing

Read the identifiers from a successful upload response:

```bash
JOB_ID=$(printf '%s\n' "$UPLOAD" | jq -er '.id')
ASSET_ID=$(printf '%s\n' "$UPLOAD" | jq -er '.asset.id')
```

If using an upload receipt instead, its fields are `job_id` and `asset_id` inside `receipts[]`. To find recent jobs (your own with a client token, all with an admin token):

```bash
curl --fail-with-body -sS "$BASE_URL/v1/jobs?limit=10" \
  -H "Authorization: Bearer $TOKEN" |
  jq '.items[] | {id, state, plan_version, asset}'
```

### Current progress

```bash
curl --fail-with-body -sS "$BASE_URL/v1/jobs/$JOB_ID" \
  -H "Authorization: Bearer $TOKEN" |
  jq '{state, progress, partial, missing_evidence,
    storage, metadata,
    steps: [.steps[] | {
      name, state, attempt, max_attempts, depends_on,
      blocked, due_at, error
    }]}'
```

The step names and dependencies depend on the selected plan. `progress.known` can grow when regions or comparisons expand into child steps; it is not a fixed completion percentage.

| State | Meaning |
|---|---|
| `pending` | Waiting for scheduling or a dependency |
| `queued` | Dispatched for execution (may still be in the outbox) |
| `running` | A worker holds the attempt |
| `retry_wait` | Waiting until the next retry is due |
| `cancel_requested` | Cancellation requested |
| `succeeded` | Completed successfully |
| `failed` | Processing failed |
| `canceled` / `superseded` | Canceled / replaced work |

### Live events

```bash
curl --fail-with-body -NsS "$BASE_URL/v1/jobs/$JOB_ID/events" \
  -H "Authorization: Bearer $TOKEN"
```

This server-sent event stream replays committed events and follows new events. Stop viewing with Ctrl+C; this does not cancel the job. Reconnect with `Last-Event-ID` to resume from the last received sequence. The stream is bounded by the server's configured lifetime.

If all steps remain pending with zero attempts, inspect system health, coordinator and outbox. Check `blocked`, `error` and `due_at` for an individual blocked or failed step. Do not re-upload an already accepted job. See [Recovery](operations.md#recovery).

## Results

After processing, inspect the job's `storage`, `metadata`, `result` and `partial` fields. A storage-only job has no embedding result; a semantic job may finish with missing optional evidence.

```bash
curl --fail-with-body -sS "$BASE_URL/v1/assets/$ASSET_ID" \
  -H "Authorization: Bearer $TOKEN" | jq
```

For an analyzed asset, inspect the semantic snapshot:

```bash
curl --fail-with-body -sS "$BASE_URL/v1/assets/$ASSET_ID/snapshot" \
  -H "Authorization: Bearer $TOKEN" | jq
```

If region and comparison branches ran:

```bash
curl --fail-with-body -sS "$BASE_URL/v1/assets/$ASSET_ID/regions" \
  -H "Authorization: Bearer $TOKEN" | jq

curl --fail-with-body -sS "$BASE_URL/v1/assets/$ASSET_ID/comparisons" \
  -H "Authorization: Bearer $TOKEN" | jq
```

A region box is a proposal, not a verified detection. Comparison judgments are evidence, not identity merges. A new collection can have no comparison candidates. Automatic tag writeback is asynchronous. A completed analysis does not by itself prove that tags have been added to Moebooru.

## Tag writeback

Inspect the durable writeback switch, verified capability and request ledger
with the administrator token:

```bash
curl --fail-with-body -sS "$BASE_URL/v1/writeback/status" \
  -H "Authorization: Bearer $ADMIN_TOKEN" | jq
curl --fail-with-body -sS "$BASE_URL/v1/writeback/proposals?asset_id=$ASSET_ID" \
  -H "Authorization: Bearer $ADMIN_TOKEN" | jq
```

See [Automatic tag writeback](writeback.md) for verification against the actual
Booru tags, global disable, per-upload opt-out and existing-asset rebuild.

## Search

Search requires indexed images in a compatible vector space. Refresh the status and read the configured IDs, instead of hardcoding model names:

```bash
AI_STATUS=$(curl --fail-with-body -sS "$BASE_URL/v1/system/ai" \
  -H "Authorization: Bearer $TOKEN")
SPACE=$(printf '%s\n' "$AI_STATUS" | jq -er '.search.space_id | select(length > 0)')
PROFILE=$(printf '%s\n' "$AI_STATUS" | jq -er '.search.query_profile_id | select(length > 0)')
```

If either ID is missing, check the provider configuration and [AI status](#ai-status). The catalog at `GET /v1/search/spaces` lists registered spaces and member profiles.

### Text search

```bash
curl --fail-with-body -sS -X POST "$BASE_URL/v1/search/text" \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d "$(jq -n --arg space "$SPACE" --arg profile "$PROFILE" \
    --arg query "anime character with long blue hair" \
    '{space_id: $space, query_profile_id: $profile, text: $query, top_k: 10}')" | jq
```

The query is embedded by the configured provider and may incur a charge. The response includes a candidate set.

### Adaptive text search

The full provider template configures six independent spaces. Discover the actual registered IDs with `GET /v1/search/spaces` and inspect `make ai-check`; the adaptive mode uses the configured served roles, so no IDs need to be guessed. After processing approved fixtures with the v5 plan, try a bounded text search without reranking:

```bash
curl --fail-with-body -sS -X POST "$BASE_URL/v1/search/text" \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"text":"black hair, red eyes","top_k":10,"adaptive":{"intent":"appearance","strategy":"weighted_score","roles":["visual","semantic","subject"],"subject":{"kind":"character","features":[{"dimension":"appearance","tag":"black_hair"},{"dimension":"appearance","tag":"red_eyes"}]}}}' | jq
```

Use `intent: comprehensive` without explicit roles to include all configured vector roles, and inspect `assessment`, `coverage`, `upper_bound`, components and unavailable roles. The 0..1 adaptive score is not a probability. Necessary subject features must have evidence on the same subject; an absent result may reflect missing evidence. Unscored model tags are not verified identities. The full request deadline includes sequential provider calls; see the installation timeout guidance. Do not combine adaptive options with legacy `space_id`, `query_profile_id`, `scopes` or `targets`. Rerank is optional and requires active approval for each adaptive candidate material; no private data should be sent to the free model.

### Image search

Use an already indexed and visible asset as the query:

```bash
curl --fail-with-body -sS -X POST "$BASE_URL/v1/search/image" \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d "$(jq -n --arg space "$SPACE" --arg asset "$ASSET_ID" \
    '{space_id: $space, asset_id: $asset, top_k: 10}')" | jq
```

This reuses the stored vector and excludes the origin asset. It does not upload another image or call the embedding provider again. Upload another image with a compatible analysis plan if the collection has no other indexed candidates.

For hybrid retrieval (`POST /v1/search/hybrid`), optional text reranking and candidate sets, use [OpenAPI](../api/openapi.yaml). Reranking is a separate provider capability and can incur costs.

## AI budget

```bash
make ai-status
make ai-unresolved
```

Check the remaining cumulative budget and unresolved reservations. See [AI services](operations.md#ai-services) for provider changes and budget recovery.

## Next steps

Use [Operations](operations.md) for daily service management, [UI development](ui-development.md) for the optional browser interface and [Testing](testing.md) for developer tests. The examples here describe supported API operations; see [Acceptance](acceptance.md) for which deployment combinations have actually been tested.
