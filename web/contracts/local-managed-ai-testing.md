# Local managed AI UI testing

Status: implementation candidate for local testing, not release acceptance. The UI
branch was based on dev `c29fd1d3fb28` and the backend contract on
`090e7147d4cd` (see managed-ai.openapi.yaml). No automatic remote merge,
production deployment, provider request, credential creation or migration is
performed by these instructions unless the operator explicitly runs the
deployment/test actions below.

## 1. Get an isolated local integration worktree

The UI and backend feature branches remain separate on GitHub. Fetch them,
review their current heads, and optionally combine them ONLY in a disposable
local test branch. Use a clean worktree and do not push this integration ref.

```bash
git fetch origin
git log -1 --oneline origin/feat/dynamic-ai-provider-management-ui
git log -1 --oneline origin/feat/dynamic-ai-provider-management
git worktree add --detach ../booeluo-managed-test origin/feat/dynamic-ai-provider-management
cd ../booeluo-managed-test
git switch -c test/dynamic-ai-local
git merge --no-ff --no-edit origin/feat/dynamic-ai-provider-management-ui
```

If the backend head differs from the pinned contract, review its changes first.
Resolve merge conflicts deliberately or stop; do not overwrite the backend
OpenAPI with the frontend snapshot. If the named local test branch/worktree
already exists, choose another unused name/path. Nothing should be pushed.

Alternatively build the UI on its own worktree and use it with the pinned
backend in a separate disposable stack (same-origin proxy or authorized built
UI mount). This requires no merge even locally.

## 2. Frontend checks without a provider or running backend

Requirements follow docs/ui-development.md: Node.js 24, pnpm 10; use the
committed lockfile, do not update dependency versions as part of this test.

```bash
make web-install
make web-test
make web-build
cd web
pnpm exec playwright install chromium
pnpm exec playwright test e2e/managed-ai.spec.ts
cd ..
```

The focused Playwright file intercepts every /v1 request, including sessions,
and does not use real credentials, provider calls or a database. The existing
full Playwright suite requires its own seeded disposable API stack and the
documented fixture/token files; see docs/ui-development.md. Run
`make web-e2e` only after that setup. A passing mocked browser test is not
backend or live-provider acceptance.

## 3. Disposable backend and Podman

Use a separate Compose project, PostgreSQL/Booru database, NATS namespace,
secrets directory and image/staging volumes. Never point this candidate at an
existing personal collection or production credentials. Check existing
deployment settings and backup/restore first. Keep SELinux enforcing; follow
docs/installation.md and docs/operations.md for normal rootless Podman and
bind-mount preparation. Do not run the whole Makefile with sudo or use
down -v to fix configuration issues.

On a fresh test stack, complete the existing installation/bootstrap/storage
steps in the backend's docs/installation.md. With an already initialized
**disposable** storage stack, keep its established deployment settings and
merge the following keys into deploy/.env (do not overwrite the file):

```dotenv
BOOELUO_AI_ENABLED=true
BOOELUO_AI_MODE=managed
BOOELUO_API_UPLOADS_DEFAULT_PLAN=p1-storage-v2
```

Follow the pinned backend's docs/dynamic-ai-provider-management.md, section
"Managed-mode test deployment". In the application YAML, configure the
deployment-owned `providers.managed.destinations` and
`providers.managed.budget_accounts` using the commented examples in
deploy/config/booeluo.compose.yaml. Start with no approved destinations unless
a specific test provider has been reviewed. A connection draft can be saved
only when its exact endpoint is allowed. Do not create fake budget accounts
in the UI; the backend must provision them. No providers.yaml is required in
managed mode.

Only if the chosen isolated test endpoint requires an API key:

```bash
export CONTAINER_ENGINE=podman
make ai-managed-key-init
```

Set `BOOELUO_AI_MASTER_KEY_FILE=/run/secrets/ai-managed/master.key` in
deploy/.env as documented by the backend. Keep a protected backup of the
generated key separately from the encrypted database. Never print it or copy
it into an ordinary config file.

With the disposable stack's configuration/secret paths verified:

```bash
export CONTAINER_ENGINE=podman
make ai-check
make ai-up
```

The backend's ai-up applies additive migrations and recreates roles; do not run
this on an unreviewed existing real library. For a fresh installation use its
documented bootstrap/compose-up instead. The backend remains a candidate and
needs build, migration, and role readiness verification.

To open the built UI, follow docs/ui-development.md sections 2–3: trusted
local HTTPS certificate, `api.session.enabled: true`,
`api.session.secure_cookie: true`, `api.session.allow_admin: true` only on
the authorized isolated admin test deployment, `api.ui.dir: /opt/booeluo-ui`
and the read-only library overlay mounting web/dist. Preserve existing
Booru and TLS settings. Open the configured HTTPS API origin and sign in with
the disposable admin token. Do not put that token in browser storage or URL.

For a compatible local loopback **HTTP development API** instead, the Vite
same-origin proxy can be used (see docs/ui-development.md; never changeOrigin
or disable TLS verification). Set BOOELUO_API to the actual test API origin:

```bash
cd web
BOOELUO_API=http://127.0.0.1:55760 pnpm dev
```

The default port above is an example, not the port of every deployment.
Browser entry is http://127.0.0.1:5173; for an HTTPS API use the built same-origin
UI and a trusted certificate rather than an insecure proxy.

## 4. Manual acceptance checklist

1. Sign in as a client, attempt /system/ai, verify admin data/mutations are
   inaccessible. Sign in with the isolated admin session. Open System > AI.
2. Start with an empty managed registry. Overview, Runtime, Usage and Tests
   reflect real backend responses. Storage + metadata is available if its
   prerequisites are healthy. Legacy/disabled API controls show a reason.
3. Configure a deployment-approved connection and budget account. Save a
   draft, check revisions/dependencies; set credential if necessary. Verify
   secret input clears, metadata reports generation, and no secret is in URL
   or client state/storage. Never include real keys in screenshots.
4. Run offline Validate first. Only after explicit authorization, Probe or
   Discover. Discovery lists models; it is not capability/inference evidence.
5. Register a model using exact connection revision; enter model ID and real
   upstream revision. Add an appropriate profile (one binding at a time).
   For embedding use an explicitly new vector space when execution identity
   changes. Use only reviewed prices/upstreams. Add an optional fixed-primary
   strategy. Revisions are immutable; dependency deletion is advisory until
   server rechecks it.
6. Tests: validate exact draft; if independently authorized, use synthetic
   inference for the supported binding. For model inference choose its exact
   reviewed profile. External and paid consent are separate; backend caps
   the paid estimate at USD 0.10 and actual cost may differ. No collection
   image is used. Check status, stale evidence, latency, cost and settlement.
   Cancel a queued/running test; do not assume cancellation recalls requests.
7. Defaults & bindings: include exact profiles/strategies, assign priorities
   and explicit defaults/auto-first; save the canonical candidate. Review
   the diff; validate the candidate. On an isolated enabled stack with
   required role observations, confirm Activate; inspect new active revision.
   Static validation and role observation do not prove inference.
8. Change a definition, create a new candidate/release; verify old pins remain
   on accepted jobs. Rollback only to a previously published revision (history
   lacks a publication flag, so the operator must verify it). Confirm CAS.
   A rollback creates another immutable release; it never removes history.
9. Verify upload storage-only and actual plan availability with AI disabled
   or empty registry; use only authorized safe fixtures for AI uploads.
   Search text/image/hybrid and adaptive on a configured space. Check displayed
   query/space provenance, rerank, existing jobs' immutable step profile IDs,
   and no model request from merely reopening saved results.
10. In two admin sessions, exercise revision conflicts, stale evidence,
    unavailable dependencies and lost responses. Verify no automatic
    overwrite/retry, disabled controls send no mutation, and unknown paid test
    outcomes are reconciled using the original idempotency key or history.
    Verify desktop/mobile and dark/light theme.

## 5. Known limitations / verification boundary

- OpenAPI does not expose historical publication eligibility, per-client
  cache entries, job configuration release revision, exact preflight
  inference price, or arbitrary provider endpoint/budget policy writes.
  Backend decisions remain authoritative; the UI does not fabricate these.
- Catalog search filters the current cursor page or opens an exact ID.
  Server-side full-text registry search is not part of the contract.
- Resolver preview asks for the exact adapter contract; it does not invent
  a contract or locally resolve selection. Adaptive search uses backend
  defaults, local tag/basic subject conditions and optional text rerank;
  advanced calibrated weights and relationship editors are not included.
- The UI handles unresolved test intents in memory and retains the original
  key for explicit same-intent replay. After browser reload/sign-out, inspect
  durable test history before creating a new paid request.
- Legacy YAML auto-import, execution fallback, and per-client eviction are
  not implemented by the backend. Do not cut over existing pending legacy
  jobs without preserving execution definitions or draining them.
- This implementation was committed through the GitHub API. The editing
  environment cannot clone GitHub or install the locked frontend toolchain;
  full typecheck, lint, Vitest, Vite build, browser tests and Podman/live
  acceptance are not yet evidenced. Run the commands above; a failure is a
  test result to report, not a reason to bypass a safety gate.

### Isolated verification performed

The exact committed `contract.ts`, `config-model.ts` and `test-model.ts`
were copied into an isolated TypeScript 5.8.3 / Node 22 environment; their
Git SHA-256 blob hashes were checked against GitHub. With only the two
external type-only imports stubbed as `unknown`, strict compilation and
14 Node assertion checks passed (revision/reference checks, candidate
membership, role requirements, consent and synthetic test request rules).
This is not repository typecheck, Vitest, browser, or live API evidence.
The full locked toolchain and local integration gates above remain required.
