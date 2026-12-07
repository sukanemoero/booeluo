# ADR 0002: Version-2 root configuration, phased delivery (W1 slice only)

Status: accepted (partially implemented), 2026-12-07.

## Context

The config/deployment refactor requested in
`.booeluo-task/OPENCODE_PROMPT.md` and `.booeluo-task/PLAN.md` (work
packages W0-W6) is a multi-week scope: a unified version-2 root
`booeluo.yaml`, a Go deployment CLI (`cmd/booeluoctl`) with Compose
rendering and secret materialization, a multi-provider AI registry wired
into every role, a native PostgreSQL budget ledger, legacy
adoption/migration, and a full isolated acceptance suite
(`make verify-config-deployment`) covering roughly 60 mandatory cases
(`.booeluo-task/ACCEPTANCE.md`) spanning real Postgres/NATS/container
infrastructure.

A single implementation session cannot genuinely build and test that
entire surface; doing so superficially (stub services, mocked gates, a
`verify-config-deployment` that does not actually run the mandatory
suites) would violate the task's explicit "never lower a guard for green
CI" and "truthful incomplete report" requirements.

## Decision

Deliver work package **W1 only** in this session: the pure, infrastructure-free
part of the version-2 configuration contract
(`.booeluo-task/contracts/CONFIGURATION.md`).

New packages:

- `internal/core/dotenv`: the reviewed `go-envfile` seed, ported into this
  module (same grammar and tests).
- `internal/core/rootconfig`: `RootConfig` (`version`, `deployment.*`,
  `server.*`, `ai.*`, `monitoring.*`) with `Load -> Normalize -> Validate`,
  typed CLI/env/dotenv/YAML/default precedence with provenance
  (`FieldSources`/`Effective`), and `ResolveProviderSecret` (exactly one of
  `api_key_env`/`api_key_file`, redacted, no automatic probing).

This package deliberately does **not** merge into `internal/core/config`
yet. The real root `booeluo.yaml` is one YAML document that also carries
every existing per-role section (`postgres`, `api`, `booru`, `providers`,
...), several of which already use the same top-level key names as the new
sections (notably `booru.enabled`, already a field of the existing
`config.BooruConfig`). A whole-document strict decode (reject unknown
top-level keys) therefore requires extending `config.Config` itself with
`Version`/`Deployment`/`Server`/`AI`/`Monitoring`, not a second competing
parser. `rootconfig.decodeTop` only owns strict decoding **within** the
`deployment`/`server`/`ai`/`monitoring` sections; it reads `booru.enabled`
permissively for convenience and otherwise ignores sibling sections, which
remain exclusively owned and strictly validated by `package config`.

## Consequences

- Covers, with real table-driven tests
  (`internal/core/rootconfig/load_test.go`): CFG01 (minimal YAML to safe
  defaults), CFG02 (repeated `Load` is deterministic), CFG03 (CLI > env >
  dotenv > YAML > default, including "empty required value errors"),
  CFG04 (dotenv grammar, via the ported seed's own tests plus a wiring
  check), CFG05 (duplicate key / malformed / multi-document / unknown-field
  / oversized-file bounded failure), CFG06 (relative-path anchoring to the
  configuration file's directory), CFG08 (legacy
  `providers.config_file` vs. authoritative `ai.*` conflict, exposed as
  `RootConfig.ConflictsWithLegacyProviders` for the migration command to
  call), and the structural half of SEC01/SEC02 (exactly one explicit
  secret source, redacted `secrets.Secret`, no canary leakage in errors).
- **Not implemented in this session** (truthfully NOT RUN, not stubbed):
  `cmd/booeluoctl` and all Compose/secret-materialization rendering (W4);
  the AI provider registry wired into `aiwire`/workers/API (W2); the native
  PostgreSQL budget ledger (W3); legacy adoption/migration commands and
  non-destructive reconciliation (W5); `make verify-config-deployment` and
  the full acceptance matrix, including every case that needs a real
  container engine, PostgreSQL, NATS, or the frontend build (W6). None of
  `.booeluo-task/scripts/verify-and-record.sh` or `publish-branch.sh` were
  run, and nothing was pushed, because the mandatory gate they require does
  not exist yet; running them now would either fail honestly or require
  fabricating a pass, both of which the task's own git workflow forbids
  doing silently.
- Follow-up work, in PLAN.md order: fold `rootconfig`'s typed sections
  directly into `config.Config` (removing the "ignores sibling sections"
  caveat above) before building the renderer that consumes both; then W2
  (registry), W3 (ledger), W4 (CLI/Compose/images), W5 (adoption/docs), W6
  (consolidated acceptance and publication).
