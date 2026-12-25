# Architecture & Security Boundaries

## Responsibilities
- **`booeluo` (this repo)**: Cross-service configuration rendering, `@sha256` digest lockfiles, managed PostgreSQL & NATS JetStream provisioning, internal PKI bootstrap, Main Caddy single HTTPS ingress, and explicit lifecycle coordination.
- **Child repos (`security`, `core`, `backend`, `frontend`)**: Own business logic, database migrations, container images, and CI-before-CD GHCR publishing.

## Network & mTLS Topology
- All containers attach to an internal bridge network (`booeluo-internal`, `Internal=true`) and use `PodmanArgs=--network-alias=<alias>` (compatible with both Podman 4.9.3 and 6.2.1).
- Core upload workers (`clamd`, `scan`, `decode`) run strictly with `Network=none`.
- Only Main Caddy listens for browser HTTPS traffic (`127.0.0.1:8443` by default), proxying SPA + BFF over an owner-private bind-mounted Unix socket (`runtime/frontend/socket`, avoiding Podman tmpfs socket issues).
- All peer calls use TLS/mTLS (`verify-full` for PostgreSQL, `verify_and_map` + `cipher: aes` + strict ACL for NATS JetStream preventing `CVE-2026-33222`, and SPIFFE SAN checks for Backend -> Core / OpenBao).

## Rootless Podman Hardening Baseline
Every generated Quadlet enforces: non-root `User=` with `UserNS=keep-id`, `ReadOnly=true`, `DropCapability=ALL`, `NoNewPrivileges=true`, `--ulimit=core=0:0`, explicit PID/memory/CPU limits, `Pull=never`, zero `podman.sock`/`docker.sock`, zero `AutoUpdate=registry`, and zero `root.key` or unseal shares mounted inside containers.

## Future Expansion Hooks (Not Enabled by Default)
- **Mesh (Kuma / Envoy)**: Switch `platform.transport_mode: explicit_proxy` and set `explicit_proxy_url` once cross-user rootless Envoy acceptance passes.
- **SPIFFE Workload API**: Optional `spiffe-helper` digest is pinned in `images.lock.json` (`infrastructure.spiffe-helper`).
- **ACME Ingress**: Set `ingress.tls_mode: acme` and `ingress.tls_email` when exposing a publicly routable domain.
