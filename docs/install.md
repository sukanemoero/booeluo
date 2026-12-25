# Installation Guide (Zero `git clone` Deployment)

## Prerequisites
- Non-root Linux user with Rootless Podman (`>= 4.9.3`; tested against `6.2.1` contract patterns), `systemd --user`, cgroup v2, and `/etc/subuid` + `/etc/subgid` configured.
- `python3` (>= 3.10, **zero external pip dependencies**), `openssl` (3.x or 4.x), `jq`, `gpg` (for unattended OpenBao Shamir encryption), and optionally `gh` (for `make sync-digests`).
- Check your host with `./scripts/host-bootstrap-check.sh`.

## Step-by-Step Setup
1. **Configure**: Copy `booeluo.yaml.example` -> `booeluo.yaml` (`chmod 600`). Choose topology:
   - Default: **3 isolated managed PostgreSQL instances** (`identity` PG17.12, `core` PG18, `processing` PG18+pgvector `0.8.7`) + 1 managed NATS JetStream `2.15.3`.
   - Shared PG18+pgvector: see `templates/examples/booeluo.shared-pg.yaml.example`.
   - External DB/NATS: see `templates/examples/booeluo.external-infra.yaml.example` (external instances are never started, stopped, provisioned, or deleted).
2. **Verify Image Locks**:
   - `images.lock.json` (`stable`, `v0.1.0`) is pre-populated with all 14 verified `v0.1.0` GHCR digests and 8 upstream infra pins.
   - To populate `images.lock.dev.json` (`v0.1.0-dev.1`), run `make sync-digests CHANNEL=dev` (uses `gh run download`).
   - Confirm GHCR packages are Public (or run `podman login ghcr.io` beforehand).
3. **Bootstrap PKI**: Run `make pki-init`. This creates an offline Root CA (`<data_dir>/pki/ca/root.key`, mode `0600`) that is **never mounted into any container**. Leaf certs include:
   - Backend workload cert: `CN=core-backend-execution` + `URI:spiffe://<trust_domain>/workload/backend`
   - Keycloak JDBC client key: unencrypted PKCS#8 DER (`db-client.der`)
   - All 8 NATS client identities verified against RFC2253 subject DNs
4. **Render & Audit**: Run `make render`. Every generated `.container`, `nats-server.conf`, and `pg_hba.conf` is audited automatically against Rootless Podman security invariants.
5. **Enable Optional Direct Upload Scanning**:
   - Before setting `services.core.direct_ingestion: true`, populate fresh ClamAV signatures (`<= 48h`): `./scripts/update-clamav-db.sh`.
   - Verify freshness with `make clamav-check`.
6. **Provision, Bootstrap OpenBao, Migrate, Start**:
   - Run `make install-quadlets && make pull && make provision`.
   - Configure `services.security.gpg_recipient` (or `services.security.lifecycle_command` pointing to a standalone `booeluo-security` checkout) and run `make openbao-init`. Plaintext Shamir shares are **never** written to disk.
   - Run `make migrate` explicitly (daily `make up` never runs migrations).
   - Run `make up && ./scripts/smoke-e2e.sh`.

## Known Upstream Contract Notes
- **Admin Scope Drift**: Upstream `booeluo-backend` uses `admin_scopes: [backend.jobs.admin]` while `booeluo-frontend` requests `backend.admin`. `make validate` emits a warning until both match your Keycloak `realm.json`.
- **OpenBao KVv2 Mount**: Configurable via `services.security.openbao_kv_mount` (`secret` by default, matching `booeluo.integrated.example.yaml`; set `kv` if your vault mounts KVv2 at `/v1/kv`).
- **Keycloak Realm Import**: Mount your reviewed `realm.json` into `<runtime_dir>/security-keycloak/import/` before first start if customizing beyond the image's default realm.

## Rendered Config Notes
- **Non-Nested Mounts**: Each Backend NATS role receives `configs/backend/booeluo-<role>.yaml` (pointing at `/run/nats-role/client.{crt,key}`), and `make migrate` uses `configs/backend/migrate.yaml` with `migrator_user` and `/run/db-migrator/client.{crt,key}`.
- **Managed PG18 Local Peer Socket**: `postgresql.conf` sets `unix_socket_directories = '/var/run/postgresql'` (container-internal `Tmpfs`, never bind-mounted to host) so `podman exec -u postgres` works for `make provision` and `make backup`, while `pg_hba.conf` still rejects all `hostnossl` TCP connections and requires `verify-full` client certs.
- **NATS Startup Wrapper**: `configs/nats-<name>/start-nats.sh` reads `/run/secrets/nats/jetstream.key` at launch so the AES key never appears in systemd unit files or `Exec=` literals.
