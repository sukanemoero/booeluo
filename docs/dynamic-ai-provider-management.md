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

Next: implement transactional draft CRUD, adapter validation, active release compare-and-set and rollback (activation gated until dynamic runtime is ready); then authorized management API, secret/destination policy, test service, startup/runtime and caller integration. Never expose partial implementation as live capability.

## Validation limits

The editing environment cannot clone the repository (GitHub DNS unavailable); GitHub's authenticated repository API is used for commits. The available Go compiler is 1.23.2; the repository declares 1.27.4. Full repository compilation, race tests, migration/upgrade, Docker/Podman, PostgreSQL/NATS and provider tests have not been run here. No live provider calls or production data changes were made. The pure resolver's 19 cases were executed in an isolated Go 1.23.2 package, including race detection and go vet; local copies matched the fetched files' lengths and FNV-1a checksums. All passed. This is not full repository or declared-toolchain evidence. PostgreSQL integration tests and migrations 0037–0038 remain unverified. No phase acceptance gate is marked passed.
