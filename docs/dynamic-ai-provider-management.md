# Dynamic AI provider management — implementation record

Scope: backend feature branch `feat/dynamic-ai-provider-management`; reviewed dev baseline `c29fd1d3fb28`, starting feature head `3bc41cfd3f75` (installation documentation only). No change to frontend, dev, or main.

This is an incremental implementation record, not a feature-availability announcement.

## A0: contract review and initial decisions

- Keep the existing immutable `jobs.Profile` and `provider_profiles` identities. A logical resource revision must point to its physical execution identity; do not change the profile fingerprint encoding or existing IDs.
- Keep native `budget_accounts` and the existing reservation/settlement path. No second cost ledger.
- Resolve one binding slot at a time against an exact release. The slot differs from the physical provider capability (e.g. semantic/affective/subject are separate embedding bindings, regions maps to detection). Use the existing `SemanticBindings.Requires` and `PlanWithBindings` for integration; never call `OrDefault` for missing registry bindings.
- Explicit selection and canonical default are exact revisions, not aliases to latest. Auto-first is opt-in per binding, ordered by priority, registration time, stable ID, revision, after static compatibility and current policy filtering. A broken explicit/default selection does not fall through. Start with fixed-primary strategies; no execution fallback until its separate policy and settlement contract is complete.
- Preserve vector-space membership checks: query role and scope must match the selected space. Resolver output is metadata, not permission to send or proof of remote readiness.
- Preserve the explicit AI kill switch and legacy YAML operation until the registry runtime can actually serve pinned profiles. The intended empty-registry upload default is storage + metadata (`p1-storage-v2`); this is a recommended decision, not a change to current defaults.
- Existing `aiwire.Open` constructs role-bound adapters and reads credentials during startup. It cannot execute arbitrary historical profile IDs today. Do not turn on registry admission/publication until the runtime and claim routing are wired and verified.
- The current Connection validation assumes deployment-controlled input. It is insufficient alone for a dynamic admin endpoint. Require deployment-approved canonical destinations, dial-time IP validation, no unsafe proxy/header/path override, and current transfer/budget checks. No management route that can initiate network requests is added in this increment.
- Secret backend gate remains open: evaluate protected dedicated file volume with opaque generated references, writer/read-only role mounts, revocation and crash recovery. Existing deployment shares an application DB role; DB persistence alone is not credential isolation. Do not implement credential writes until this boundary is verified.
- PostgreSQL must publish releases transactionally; future workers resolve exact execution IDs with bounded DB reconciliation, not broker-only refresh. Numeric pool limits, shared admission, async tests, old-job import, role routing and migration compatibility remain open integration gates.

## Initial implementation

`internal/core/airegistry` contains a pure deterministic selection contract and focused unit-test cases. It takes a capability-scoped complete release projection from trusted server code and does not load credentials, allocate clients, perform network I/O, create jobs, or enable registry mode. A partial page is refused rather than treated as a complete candidate set.

Migration 0037 adds logical Connection/Model/Profile/Strategy identities and immutable registered version links, with foreign keys to existing budget accounts, physical profiles and vector-space members. The exact execution identity read path uses the physical profile ID, never a mutable default. A PostgreSQL integration test covers unmapped identities, invalid references, binding mismatches, revision immutability and old/new identity coexistence. No active pointer, drafts, endpoint configuration, credentials or API writes are created. Adapter/physical profile compatibility must be checked by the future validated write service; SQL identity constraints alone are not sufficient. The migration has not been applied or live-tested in this environment.

Migration 0038 and the candidate release repository add bounded, atomic, sealed snapshots with exact profile membership, fixed-primary strategies and canonical default bindings. Foreign keys refuse cross-release references; sealing prevents subsequent member edits or inserts. This is candidate persistence only, not active configuration publication or full draft CRUD. No active pointer is installed. Unit and integration test cases cover invalid references, duplicate logical identities, atomic failure and sealed history. PostgreSQL tests remain unexecuted here.

The internal identity repository now provides transactional compare-and-set registration for all four resource kinds. Expected revision zero creates a logical identity; concurrent edits of an existing parent serialize and only the writer with the matching latest revision succeeds. Physical profile mappings check the stored fingerprint, model/connection identity, capability and document membership before inserting. These are internal registered-identity writes, not draft CRUD or HTTP management endpoints. Full capability-specific validation still belongs in the adapter-aware service. Integration cases exercise failed-create rollback, stale/concurrent edits, incompatible references and historical identity continuity. No production registry writes are wired.

A read-only repeatable-read candidate projection now loads exact profile/strategy references, physical contracts, vector member roles/scopes, priority and stable registration time. The read is bounded and fails closed rather than returning an incomplete view. All projected candidates start policy-denied; the preview test explicitly supplies a synthetic trusted policy decision. This is not a live readiness or active configuration API.

The dynamic endpoint policy module now validates a deployment-owned exact base URL allowlist without network I/O. Public and explicitly listed private address modes are separate; known metadata and special-use addresses are refused, all DNS answers are checked and dialing uses only validated numeric IPs. Unauthenticated plain HTTP is limited to explicitly approved literal loopback. The policy is not yet wired into the provider transport or send-time revocation gate; network-level egress restrictions are still required. Its standalone standard-library tests, race detector and vet passed on the local Go 1.23.2 compiler (mocked DNS and dial; no real provider call). This does not establish full SSRF, TLS or runtime acceptance.

Migration 0039 adds credential-free offline draft definitions, immutable version history, exact typed dependency links, compare-and-set heads and transactional audit records. The typed draft repository supports create, replace, historical/current read, bounded listing and removal of unused drafts. Removal is a tombstone (history and audit retained; IDs never reused), not physical execution deletion. Drafts cannot activate or send requests. Deployment endpoint validation belongs to the management service; draft repository methods are internal and not an authorization boundary. Adapter-specific materialization and credentials remain separate. Tests are deferred to the final validation batch by owner request.

The opt-in admin draft API now exposes GET/POST collections and GET/PATCH/DELETE items for connections, models, profiles and strategies, using the existing authenticated route and cookie CSRF policy. PATCH replaces the definition with compare-and-set; DELETE requires expected_revision. Save validates the deployment-owned exact destination allowlist without DNS/provider requests. OpenAPI documents the typed drafts and intentionally does not advertise activation, credentials, provider tests or runtime readiness. Enable via api.ai_management.enabled and deployment-owned destinations (public HTTPS or explicit approved private IPs; empty policy denies connections). The global AI kill switch and legacy runtime are unchanged. Handler test cases cover authorization, duplicate keys, unknown credential fields and disabled routes. No tests were executed in this increment.

D1 decision: use a deployment-supplied random 32-byte master key in a protected file, AES-256-GCM ciphertext in dedicated PostgreSQL credential rows, exact connection-draft revision and generation as associated data. Migration 0040 adds key identity, CAS generations, revocation and immutable sanitized audit. Rotation replaces the previous secret only within the same immutable connection definition; changed destination/account definitions require a different revision and separately configured credentials. Unrevoked credentials block draft removal. Only ciphertext is persisted; the DB application role is still shared and is not independent role isolation. Do not provide the key file to roles that do not resolve credentials; protect master-key and ciphertext backups separately. Master-key replacement/re-encryption is not implemented, and mismatch fails closed. Credential reader is an internal port; no live dispatch is wired. Unit/integration cases were added, not run.

Admin-only credential GET (metadata), PUT (write-only) and DELETE (revoke) are now wired when api.ai_management.credential_key_file is supplied. Set rechecks the exact immutable destination, TLS and auth mode; revoke remains possible even when the destination is no longer permitted. The API does not expose the decryption port. No provider requests occur. Corrected the OpenAPI schema insertion (reconstructed from pre-management baseline to remove accidentally duplicated schemas). Tests are included but deferred.

Managed provider transport now binds an exact approved base URL and fixed adapter paths, uses dial-time DNS validation and bounded HTTP transport, refuses redirects/proxies/overrides, and requires a current dispatch callback before every request. Probe-only clients reject inference POSTs. The fixed GET models probe returns bounded sanitized candidate IDs or an explicit failure/inconclusive code, never auto-registers or calls inference. The generic role-local pool supports lazy single initialization, bounded waiters/entries (including closing), ref-safe LRU/TTL, failure cooldown and drain-on-close. These components are not yet wired to live job execution; the caller must supply the kill switch, current credential-generation, transfer and budget gates. Unit tests were added, deferred.

Profile drafts now support typed bounded routing and price snapshots. Static profile validation constructs the actual existing capability adapter on a non-sending managed plan client. OpenRouter routing requires a deployment-approved upstream list and deny data collection; no unrestricted fallback is enabled. Declared model capabilities are not remote evidence. Prices remain metadata until the native budget/transfer and reviewed price gates are integrated. No inference is enabled. Tests are deferred.

Migration 0041 adds a durable, isolated test queue and exact dependency/credential-generation snapshots. Idempotency, global/per-principal queue limits, rate caps and claim limits are enforced across API replicas using PostgreSQL. Claims have bounded leases; an interrupted probe becomes inconclusive instead of being automatically repeated. Cancellation fences future dispatch and completion; it cannot recall an already sent request. Read status marks tests stale if any pinned draft head or credential generation changes. Terminal metadata is retained for 30 days; no paid test outcomes are handled or pruned here. Tests were added but not run.

Next: wire the test runner and management routes, adapter validation, active release compare-and-set and rollback (activation gated until dynamic runtime is ready); then authorized management API, secret/destination policy, test service, startup/runtime and caller integration. Never expose partial implementation as live capability.

## Validation limits

The editing environment cannot clone the repository (GitHub DNS unavailable); GitHub's authenticated repository API is used for commits. The available Go compiler is 1.23.2; the repository declares 1.27.4. Full repository compilation, race tests, migration/upgrade, Docker/Podman, PostgreSQL/NATS and provider tests have not been run here. No live provider calls or production data changes were made. The pure resolver's 19 cases were executed in an isolated Go 1.23.2 package, including race detection and go vet; local copies matched the fetched files' lengths and FNV-1a checksums. All passed. This is not full repository or declared-toolchain evidence. PostgreSQL integration tests and migrations 0037–0038 remain unverified. No phase acceptance gate is marked passed.

The opt-in management test runner now claims the durable queue and serves the eight admin test/discovery operations. It supports offline validation and explicit metadata probes only. Model presence is not inference verification. Probe dispatch checks the deployment kill switch, pinned credential generation and current claim; canceled or expired claims cannot authorize new sends. The runner is bounded and does not start production jobs or use production assets. Inference tests remain unavailable pending guarded budget integration. Validation deferred.

Managed profiles now have a credential-free offline compiler using the existing typed adapter binding implementation. The physical execution ID hashes all three exact draft definitions and revisions plus preprocessing, and the immutable profile fingerprint records revision provenance. Representation and rerank settings retain their exact managed identity. This compiler does not activate any configuration or grant permission to dispatch. Persistence and worker integration remain pending. Tests deferred.

Migration 0042 adds immutable execution-to-draft pins and managed vector-space ownership. Candidate materialization now registers all exact compiled dependencies, physical profiles, spaces and members in the same transaction as sealing the release. It checks the original immutable draft payload and refuses removed references, conflicting identity rows or reuse of legacy/other managed spaces. The conservative first-version space policy requires a new space for each changed embedding execution identity; equal dimensions alone do not establish compatibility. Runtime loading reads exact historical definitions by physical ID, not current heads. Candidate materialization does not activate a release. Validation deferred.

Migration 0043 adds a canonical candidate pointer. The admin bindings and defaults APIs now use one compare-and-set snapshot; a defaults-only edit retains exact profile and strategy pins. A full bindings edit compiles and atomically materializes a bounded sealed candidate with no provider requests. History, validation and resolve preview read exact sealed revisions; validation checks current deployment policy and regenerated physical fingerprints, and returns runtime_verified=false. All managed materializations use the existing conditional-v2 analysis contract. No active pointer or worker dispatch is changed by these routes. Validation deferred.

The managed runtime now supports lazy pooled exact-version acquisition, fingerprint and vector membership verification, connection sharing by immutable revision and credential generation, and operation-scoped authorization callbacks. Managed POST dispatch requires a single-use permit issued by the existing native budget gate after durable reservation and request recording. The transport rechecks the global kill switch, destination policy, current credential generation and operation authorization. Free billing requires deployment approval; a paid permit requires a strictly positive reservation. No worker, query or upload role selects this runtime yet. Production activation remains disabled until the caller authorization checks and all role routes are connected. Tests deferred.

Worker dispatch now has a reusable ManagedStep handler which selects exact managed execution IDs, acquires and releases a runtime lease, and delegates to existing capability handlers rather than duplicating result/commit logic. Every existing provider-backed asset step supplies its actual transfer input set to the budget guard; managed HTTP dispatch rechecks the set, including both assets for pair comparison, and denies missing or inherited unrelated approval. Existing legacy handlers retain their prior behavior. The managed dispatcher still requires role-specific handler factories and startup wiring before activation can be offered. Tests were added but deferred.

Shared deployment configuration: providers.managed.enabled opts into managed runtime; the same destination policy and optional credential authority are used by API and execution roles. Explicit providers.enabled=false remains the global kill switch. A legacy config_file can remain for historical profiles, but a managed-only installation no longer requires a provider YAML. Migrate validates all managed role routes and provisions operator-declared native budget accounts without loading credentials. The API draft-management policy follows the common managed block in this mode. This commit prepares role wiring; admission and activation are still pending. No tests run.

Managed-mode worker-vision and worker-embedding now host all configured step consumers even with an empty initial registry and no provider file. The existing vision, content rating, detection, pair comparison, whole-image and five representation handlers are constructed from the exact managed execution pin at claim time, with optional legacy YAML fallback. compare_select obtains its local retrieval space from the job's committed vector, not a mutable default. Index is unchanged and both roles schedule pool maintenance. These paths remain opt-in; no activation or new job selection is enabled by this commit. Tests deferred.


## Managed-mode test deployment (implementation candidate; not verified)

The backend feature branch adds the managed registry, versioned publication
and rollback, exact-version worker dispatch and provider pool, upload and
query admission, and isolated fixture inference tests. It has not passed
the full build, migration, integration or live-provider acceptance gates.

For an existing **disposable** complete Processing/Booru deployment:

1. In deploy/.env set BOOELUO_AI_ENABLED=true and BOOELUO_AI_MODE=managed.
   Retain the existing application config and DB/NATS/Booru settings.
   Set BOOELUO_API_UPLOADS_DEFAULT_PLAN=p1-storage-v2 for empty registry.
   Do not copy providers.example.yaml to providers.yaml in managed mode.
2. In the application YAML (BOOELUO_CONFIG_FILE), set the deployment-owned
   providers.managed.destinations allowlist and budget_accounts. The
   commented example in deploy/config/booeluo.compose.yaml shows the shape.
   Deny all destinations by default. Review exact approved upstreams.
3. Optional for unauthenticated allowed providers: no credential key file.
   For authenticated providers, explicitly run make ai-managed-key-init,
   securely back up its key, and set
   BOOELUO_AI_MASTER_KEY_FILE=/run/secrets/ai-managed/master.key in .env.
   This command never replaces an existing key. Losing that key makes
   encrypted credentials unrecoverable. Never include it in ordinary
   configuration exports, logs or an unprotected backup.
4. Run make ai-check && make ai-up. If a master-key path in the standard
   /run/secrets/ai-managed directory is configured, the host preflight now
   checks its regular file, permissions and strict 32-byte base64 format
   before any role recreation. Keyless empty-registry startup is still valid.
   A custom mount/path remains the operator's responsibility; no host check
   proves container UID, SELinux or actual mount access. The first command
   is static/offline; the second
   provisions additive migrations/accounts and recreates the roles.
   For a fresh full deployment, complete the existing bootstrap and
   storage/Booru prerequisites first, then make compose-up.
5. With an admin credential, create Connection, Model, Profile and optional
   Strategy drafts. Set credentials through the write-only credential route.
   Validate, then PATCH bindings/defaults, validate the candidate revision,
   and activate using source_revision plus expected_active_revision.
   GET /v1/ai/configurations/active reports observed role revisions; this
   is not evidence of successful provider inference.
6. Test the local storage path, then run independent tests and explicitly
   selected AI plans. GET /v1/system/ai reports configured capability and
   role/budget availability without sending provider requests.

Inference test requests use POST /v1/ai/profiles/{id}/test with
Idempotency-Key, expected_revision, mode=inference, allow_external=true,
fixture_id=<binding>-standard-v1, and allow_billable=true for paid calls.
For model inference also specify test_profile={id,revision} of an existing
reviewed profile linked to that exact model. Strategy inference tests its
pinned primary. Connection tests use validate or probe, never inference.
Only one outbound inference call is authorized; paid estimates must be
positive and no more than USD 0.10, and still fit the native account budget.
Actual provider charges may differ. Test history reads the native durable
request record and reservation metadata, including unknown settlements.
Never test with private collection images. No live request was run by the
implementation agent.

Rollback publishes a new release referencing earlier immutable contents;
it does not remove new profiles or rewrite accepted jobs. Keep legacy
YAML mode for existing installations until a reviewed cutover. The managed
runtime supports optional legacy YAML for historical jobs when configured
explicitly outside the managed Compose overlay; automatic conversion of
every legacy YAML/profile contract is not implemented. Do not switch an
installation with unfinished legacy AI jobs to managed-only mode without
preserving its legacy execution definitions or draining those jobs first.
An older binary rollback requires draining managed-profile work before
reverting binaries. Back up PostgreSQL and the credential authority key
together. Never delete old profile, space, release or ledger history to
make a rollback appear to work.


The admin readiness, runtime and client-count observations expose local
configuration/role state without probing providers. The usage page reads
all native accounts with an account-ID cursor. Revision and dependency
endpoints expose bounded historical metadata and advisory deletion
eligibility; mutations recheck dependencies transactionally. The claim
guard rejects an older static worker before it spends an attempt on a
managed execution ID. This is an additional rollout fence, not a verified
mixed-version deployment guarantee.

Remaining implementation limits: legacy YAML import is an explicit candidate-only
operator command (below); preserve legacy definitions or drain legacy work
before switching admission modes. A model inference test requires an explicit reviewed profile
revision, rather than guessing a runnable template. Runtime client
inspection currently reports safe per-instance aggregate counts, not
per-endpoint cache entries. No optional remote idle-eviction endpoint.
No full build or acceptance tests have been run in this implementation
round. The branch is an implementation candidate for a disposable test
stack, not a release-ready build.


## Legacy provider YAML import (implementation candidate)

The prior version-2 provider YAML is still usable in legacy mode. Managed
mode deliberately does not read it on each startup. Normal image/container
rebuilds reuse the PostgreSQL Registry and the existing credential master
key. Do not erase those volumes or regenerate a key.

Upgrade/rebuild the API and both provider execution roles to this same
backend revision (`make ai-up`) before importing or activating profiles.
For an existing migrated Managed AI stack with an empty candidate, retain
the original `deploy/config/providers.yaml` and the key files under
`deploy/secrets/ai/` (or the existing BOOELUO_AI_CONFIG_FILE and
BOOELUO_AI_SECRETS_DIR). A dedicated one-shot API process, not the long-running
API, mounts the old files read-only. Configure the destination allowlist
and master key as documented above, then run:

```sh
make ai-import-preview
# Read plan.review_id, candidate definitions, warnings and account status.
make ai-import AI_IMPORT_REVIEW=review-<value-from-preview>
```

The preview reads the v2 YAML with defaults and derived representations
resolved, checks the actual managed adapter compilation, and reads the
candidate pointer and native budget-account state. It does not read
provider secret values, mutate the Registry, reserve money or call a
provider. The review identifier binds the credential-free plan and budget
specification; changed definitions require a new preview. It is stable
across an unchanged repeat even if the database has already been imported.

Apply reuses the audited create-only draft and credential CAS ports, then
materializes a candidate with expected_revision=0. Identical existing
resources and an identical candidate are reused, while different heads,
a different candidate, deleted IDs, or revoked credentials are not
overwritten. The existing native budget-account limits and balances
are preserved; missing accounts are created through the native ledger
with the same opening-balance protections. Credentials are encrypted using
the configured master key and are never included in the report. Only
single files confined to the legacy secrets directory are imported; env
credentials, custom TLS identities, arbitrary headers/proxies and custom
HTTP paths are not supported. Those configurations fail closed. Resource
writes are individually committed, so a partial failure is resumable by
running the same reviewed plan again; it is not an all-or-nothing import.

The importer maps all configured v2 profile blocks and five derived
representations, groups models by connection and upstream model, retains
routing allowlists, ZDR=true, price snapshots, explicit limits and typed
adapter options (including Vision repair and rating detail contracts),
and uses the managed fixed-primary default bindings. Older Vision
contracts are refused. Managed routing remains stricter (parameter
support required and data collection denied). Rerank top_n is 10 because
there is no legacy YAML value. Deployment policy is not widened by
import; free billing or unavailable prices can still block execution.
Every managed embedding receives a new space and physical execution
identity; old vectors and jobs are never rewritten or claimed compatible.
Older browser editors must be upgraded before editing imported options.
A profile revision cannot silently drop its existing adapter block or its
ZDR requirement; create a new logical profile for an intentional privacy
contract change.
The importer does not auto-activate, auto-test, alter legacy files, switch
the upload default, or import history. Review the candidate in the UI,
validate and explicitly activate. Normal future rebuilds do not need
another import unless the Registry was lost or intentionally recreated.

The importer, typed option projection, budget create-only path and CLI
are implementation candidates pending pinned-toolchain build, PostgreSQL
integration and local Compose acceptance. No live provider call was made.
