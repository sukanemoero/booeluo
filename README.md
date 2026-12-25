# Booeluo Distribution Orchestrator (`sukanemoero/booeluo`)

Zero-`git clone` Rootless Podman + Quadlet distribution repository for the four-service Booeluo platform (`security`, `core`, `backend`, `frontend`), managed/external PostgreSQL (17 / 18 + `pgvector 0.8.7`), NATS JetStream `2.15.3`, ClamAV `1.5.5`, OpenBao `2.7.4`, and Main Caddy `2.11.9`.

## Quick Start (Zero Child-Repo Clones)

```bash
cp booeluo.yaml.example booeluo.yaml
chmod 600 booeluo.yaml
./scripts/host-bootstrap-check.sh

make validate       # validate booeluo.yaml + immutable @sha256 lockfile
make pki-init       # generate offline Root CA + leaf certs (root.key stays out of containers)
make render         # emit configs + Quadlets + run static security baseline audit
make install-quadlets
make pull           # podman pull all @sha256-pinned images from GHCR / Docker Hub
make provision      # explicit managed DB role/pgvector provisioning + NATS start
make openbao-init   # GPG-encrypted Shamir bootstrap (requires gpg_recipient or lifecycle_command)
make migrate        # explicit one-shot migrator containers (never executed by `make up`)
make up             # start managed services in dependency order
./scripts/smoke-e2e.sh
```

See [docs/install.md](docs/install.md), [docs/architecture.md](docs/architecture.md), and [docs/operations.md](docs/operations.md) for details.
