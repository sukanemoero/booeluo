# Automatic tag writeback

## Behavior

The ordinary workflow is automatic, additive-only tag writeback. A newly
accepted eligible semantic upload inherits the durable administrator switch
(default enabled unless a legacy explicit mode seeds disabled). The worker
adds the union of current Booru tags and eligible accepted AI tags. It does
not replace the tag set, remove human tags, change ratings/sources, or guess
artist or unconfirmed identity tags. Known removed AI-origin tags are
suppressed. Guard v2 must be verified even when `production: true`.

The snapshot commit records an asynchronous writeback request. Processing
success is not proof of a successful write. The existing worker-metadata
loop processes durable requests. No additional service or broker is needed.
Old jobs and approvals are not automatically replayed. A duplicate upload
does not authorize mutation of another post. A settings change invalidates
previous unsent authorization; re-enabling does not replay those requests.
An in-flight external mutation cannot be recalled; reconciliation remains
necessary if the outcome is uncertain.

The new migration is `0027_automatic_writeback.sql`; keep the existing
0025 and 0026 budget migrations unchanged. Existing audit and suppression
records are retained. The bundled image is `fc5b4e28-b2-wb2` and includes the
additive-only guard. A stock or incompatible Booru blocks sending.

## Upgrade an existing deployment

**This is an integration candidate, not a completed production acceptance.**
Use a disposable installation first. Quiesce uploads and processing, back up
both databases and the Booru media using [Operations](operations.md), and
review the replacement-file diff. Keep the recorded bootstrap state, existing
volumes, `.env`, provider configuration, tokens and local overrides. Do not
run a reset, a destructive cleanup, or a fresh bootstrap on existing data.

From the backend repository root, retain the same engine, project, topology,
secrets directory, and AI settings used during installation. Confirm that
`BOOELUO_CONFIG_FILE` selects the intended local YAML and that an exported
`BOOELUO_MOEBOORU_IMAGE_TAG` does not pin the old unguarded image. Check
`make booru-plan`; for the bundled image use `fc5b4e28-b2-wb2`.

If you want to postpone writes until acceptance, seed the selected YAML with
this top-level section before the first upgraded startup:

```yaml
writeback:
  enabled: false
```

Remove a conflicting legacy `writeback.mode` value when selecting an explicit
`enabled`. `enabled` is an initial seed only: later changes are durable API
operations, not YAML edits. Do not change `production` or enable an unguarded
send option to bypass a guard failure.

Stop the current deployment without deleting volumes:

```bash
make metadata-down && make ingestion-down && make booru-down && make compose-down
```

After applying the replacement files, rebuild the pinned Booru image and
verify the database target and image tag. These commands preserve secrets:

```bash
make booru-secrets-init && make booru-image && make booru-plan
```

If AI is enabled, validate the existing provider configuration with
`make ai-check`. Then start the complete stack:

```bash
make compose-up && make booru-up && make ingestion-up && make metadata-up
```

`make compose-up` builds and migrates the Processing database. Existing
Moebooru roles should not be recreated; use the normal provisioning steps
only for a genuinely new installation. Recheck health and all necessary
ready instances using [Installation](installation.md#5-verify-installation).

## Compose and frontend

The AI overlay now mounts the API's Booru service key, which is already
required by the AI preflight. Retain any existing `deploy/compose.override.yaml`
and all of its settings. For AI-off installations that enable the standalone
frontend BFF, merge the API YAML settings and the minimal override exactly as
described in [Installation](installation.md#standalone-frontend-optional).
The independent frontend needs no TLS or static UI mounts for its local bearer
gateway. `api.booru.edits: "off"` keeps manual BFF edits off; this is separate
from the controlled automatic tag writer. If using other Booru-dependent API
features without AI, ensure the service key is mounted as well.

## Controls

Run these examples in a shell using the actual API address and secret paths:

```bash
BASE_URL=http://127.0.0.1:8080
SECRETS_DIR="${BOOELUO_SECRETS_DIR:-deploy/secrets}"
TOKEN=$(cat "$SECRETS_DIR/api_client_token")
ADMIN_TOKEN=$(cat "$SECRETS_DIR/api_admin_token")

curl --fail-with-body -sS "$BASE_URL/v1/writeback/status" \
  -H "Authorization: Bearer $ADMIN_TOKEN" | jq
```

The status includes `enabled`, `revision`, `effective_state`,
`blocked_reason`, `sending_allowed`, `capability` and `requests_by_state`.
Enabled is not equivalent to verified/sending. The first eligible request
may trigger guard verification. Inspect proposal and incident records; do not
force sending if capability verification fails.

Disable new sends (and invalidate previously unsent work):

```bash
curl --fail-with-body -sS -X PATCH "$BASE_URL/v1/writeback/settings" \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H 'Content-Type: application/json' -d '{"enabled":false}' | jq
```

After the acceptance checks pass, enable it by using `{"enabled":true}` in
the same request. The setting survives restarts. The administrator token
must not be exposed to the browser or shared publicly.

For a single upload without tag writeback, use this query in the normal
[upload instructions](started.md#upload):

```bash
QUERY='plan=p2-semantic-v3&external_transfer=approve&writeback=false'
```

Omit `writeback` to inherit the current policy. Explicit `true` also inherits;
it cannot override a global disable. `writeback=false` does not disable
analysis or imply external transfer approval. The per-request opt-out is
immutable for the admitted job; changed intent requires a new idempotency
key. Do not retry an old job as a way to bypass disabled admission.

For an existing active asset, an administrator may explicitly rebuild its
snapshot using the current accepted evidence, without rerunning provider
inference:

```bash
curl --fail-with-body -sS -X POST \
  "$BASE_URL/v1/assets/$ASSET_ID/snapshot/rebuild" \
  -H "Authorization: Bearer $ADMIN_TOKEN" | jq
```

Append `?writeback=false` for a rebuild without writeback. This is a new
explicit operation, not a bulk historical backfill. The normal identity,
asset, snapshot, storage, policy and guard checks still apply.

## Verification

Run source checks in the patched backend checkout with its pinned Go version:

```bash
make fmt-check vet test build compose-config
make web-install && make web-test && make web-build
```

Run `make test-integration` with **disposable** PostgreSQL and NATS configured
as in [Testing](testing.md). For the actual guard tests, provide
`BOOELUO_TEST_WB_MOEBOORU_URL`, `BOOELUO_TEST_WB_MOEBOORU_USER` and
`BOOELUO_TEST_WB_MOEBOORU_API_KEY_FILE` for a disposable, patched Booru.
The native edit concurrency tests also require
`BOOELUO_TEST_WB_MOEBOORU_ADMIN_USER` and
`BOOELUO_TEST_WB_MOEBOORU_ADMIN_PW_FILE`. Never point these tests at the real
collection. They create and mutate posts.

```bash
go test -count=1 -v ./internal/modules/writeback/booruport -run '^TestLive'
```

Verify the following with non-private disposable fixtures and actual API
responses, not just HTTP readiness:

- Fresh migration and 0026-to-0027 upgrade preserve previous data and budgets.
- New eligible semantic work adds accepted tags to the real Booru post;
  original manual tags remain. Inspect the tags through the BFF or native
  authorized Booru interface and the writeback ledger. An empty proposal set
  can be legitimate; use fixtures with eligible evidence to prove a send.
- Opt-out and disabled-at-admission jobs never send, including after restart
  or re-enable. Old jobs and duplicate uploads do not create new authority.
- Identical retry keys replay their original plan and opt-out, while changed
  opt-out conflicts. Provider profile changes preserve existing request identity.
- Guard v2 rejects stale expected sets and refuses removal. Race native edits
  against automatic writes; no manual tag may be lost. Check observed human
  removals are suppressed. Stock/v1 guard, missing keys, wrong asset generation,
  alias/implication conflicts and ambiguous responses must fail closed or
  reconcile, never silently overwrite tags.
- AI-off deployment still starts without a provider file; optional BFF works
  with its explicit secret mount. AI provider status, budgets and upload
  plan gating continue to work. All other processing roles remain healthy.

Use `GET /v1/writeback/proposals?asset_id=...` and
`GET /v1/writeback/incidents` with the administrator token. The loop runs on
the configured interval (default one minute), so inspect actual state rather
than assuming the AI job's completion means the write is finished.

The independent `booeluo-frontend` is not modified by this backend patch.
Its gateway currently does not allow the `writeback` upload parameter or
administrator writeback settings route; use CLI controls until that
repository is updated. Ordinary uploads inherit the backend policy.

## Delivery evidence

The candidate incorporates the earlier automatic-writeback source changes
and ports them to the current dev source. Only locally executable static
checks are recorded in the delivery notes. Compilation with the pinned Go
toolchain, full PostgreSQL migration and integration, real Booru guard
concurrency, Compose and browser acceptance remain required. Do not interpret
this document as successful execution of those tests.

## Deployment compatibility

The deployment compatibility patch does not change writeback policy, guard v2 or migrations. Use the same engine/project as the installation. On SELinux hosts prepare the managed file secrets as described in [Operations](operations.md#selinux). The ordinary Compose bind labels are shared and read-only; the existing local frontend override must still be retained. For interrupted initial provisioning only, see [Bootstrap recovery](operations.md#interrupted-first-bootstrap).
