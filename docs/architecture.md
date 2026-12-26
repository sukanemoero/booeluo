# Architecture

One small core renders configuration and starts units. Everything else is a module that can be switched on its own.

```text
browser ─ [cloudflared] ─ Caddy ─ unix socket ─ Frontend ─┬─ Core ──── PostgreSQL (core)
                            │                             ├─ Backend ─ PostgreSQL (processing), NATS
                            └─ [oidc_proxy] ─ Keycloak ───┘     └───── OpenBao
[ ] = optional                 └── booeluo-security owns Keycloak, OpenBao and the identity database ──┘
```

| Module | Switch | Choices |
| --- | --- | --- |
| Ingress | `ingress.mode`, `ingress.tls_mode` | gateway, idle, disabled; http, internal_ca, manual, cf_dns |
| Tunnel | `edge.cloudflared.enabled` | off by default, needs a pinned image |
| Security | `services.security.mode` | delegated, external |
| Certificates | `pki.provider` | openbao_pki, local_bootstrap, external |
| PostgreSQL | `infrastructure.postgres.instances` | managed or external; cert or scram login; separate or shared |
| NATS | `infrastructure.nats.instances` | managed or external |
| Upload scanning | `services.core.direct_ingestion` | ClamAV, scanner and decoder without network |
| Mesh | `mesh.enabled` | Kuma skeleton, see [Limits](#limits) |

## Repositories

- This repository owns the ingress, the shared databases, NATS, certificates and the start order. It has the only Caddy.
- `booeluo-security` owns the units, initialization and unseal of Keycloak and OpenBao. Booeluo prepares certificates and
  configuration for it, then calls its scripts. It never writes into a checkout you configure; with an
  empty `repo_dir` it keeps its own at the locked version.
- The four service repositories publish the images. No source build happens here.

## Networks

- `booeluo-internal` connects the containers and has no route to the Internet.
- `booeluo-egress` exists only when a module needs it: cf_dns, cloudflared, Kuma, external services, a backend overlay.
- Published ports bind to `127.0.0.1`. Only `ingress.bind_host` can change that, and only for Caddy.
- Plain HTTP exists in one place: Caddy's outer listener with `tls_mode: http`. PostgreSQL rejects unencrypted
  connections, NATS maps each client certificate to its own permissions, Core, Backend and OpenBao require client certificates.

## Containers

Every unit runs as a non-root user with a read-only root file system, no capabilities, no new privileges, limits for
memory, processes and CPU, and an image pinned by digest. `make render` audits this and refuses to finish otherwise.
Each service mounts only its own keys; the Backend roles share one workload certificate and database login, but every
role has its own NATS identity, and only the API and the workers see provider keys. Units have no `[Install]` section, because their certificates live
on tmpfs: after a reboot `make up` stages them first.

## Certificates

One bootstrap CA in `data_dir/pki` signs all internal certificates. Its key stays on the host and is never mounted.
Security receives the same CA, so there is no second root.

`pki.provider: openbao_pki` is the target design, not yet the actual one: `booeluo-security` v0.2.0 mounts the OpenBao PKI
engine but configures no issuer and no role, and gives its operator no access to it. Until a release does, the bootstrap
CA keeps signing, and every command prints a warning. `local_bootstrap` is the same without the warning.

`make up` renews a certificate when less than a third of its lifetime is left, and restarts the containers that use it.
With the default 90 days, run it at least every 60 days.

## Image versions

`booeluo.yaml` uses declarative Kubernetes-inspired image configuration (`image` and `imagePullPolicy`: `Always`,
`IfNotPresent`, `Never`) per service, Backend role, Core ingestion/ClamAV, Security component, and infrastructure instance.

- `channel: stable` (default) uses built-in v0.2.0 pinned defaults (an explicit `platform.lock_file` / `--lock-file` is
  optional for backward compatibility).
- `channel: dev` uses GHCR `:dev` defaults for Booeluo services (`imagePullPolicy: Always`) and built-in pinned defaults
  for infrastructure (`imagePullPolicy: IfNotPresent`).
- `booeluo.yaml` can override `image` and `imagePullPolicy` for any service, Backend role, Core ingestion/ClamAV,
  Security component, or infrastructure instance without any lockfile.
- During `install`, `pull`, and `sync`, the centralized resolver resolves every mutable tag to an immutable `@sha256:`
  digest (or local `sha256:` image ID for `imagePullPolicy: Never`), verifies OCI provenance labels
  (`org.opencontainers.image.source`, `org.opencontainers.image.revision`), enforces cross-role commit consistency across
  Backend roles and Core/ingestion, fetches `booeluo-security` at the matching commit, and persists
  `<data_dir>/deployment-state.json` atomically.
- Every rendered Quadlet keeps `Pull=never` so `make up`, `make restart`, and automatic `systemd --user` restarts always
  reuse the deployed immutable image without silently upgrading.
- Upstream CI publishes GHCR images, OCI provenance labels, and `digests.json` artifacts independently—no
  `BOOELUO_DISPATCH_TOKEN`, cross-repository workflow dispatch, or automated lockfile PRs are required.

## Limits

- **Kuma is UNQUALIFIED.** The unit is a candidate for tests with explicit proxies. Do not use it in production.
- One host. No high availability for databases, NATS or OpenBao.
- OCI provenance labels verify build metadata consistency, not cryptographic signatures.
