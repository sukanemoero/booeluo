# Booeluo

Runs the Booeluo platform (Security, Core, Backend, Frontend) on one host with rootless Podman, Quadlet and
`systemd --user`. Every image is pinned by digest; every internal connection uses TLS or mTLS.

## Quick start

```bash
make install
```

This creates `booeluo.yaml` if there is none, downloads `booeluo-security`, creates all keys, starts everything and prints
the address, the administrator account and what to back up. It stops before the first change if something is in the way.

On any checkout you can install the newest development images directly from GHCR with:

```bash
make install CHANNEL=dev
```

See [Install](docs/install.md#development-version). `CHANNEL` only selects defaults when creating a new `booeluo.yaml`; it never overrides an existing configuration.

## Daily use

| Command | Effect |
| --- | --- |
| `make pull` | Resolve and pull configured images according to `imagePullPolicy` (`Always` / `IfNotPresent` / `Never`), verifying OCI provenance labels and version consistency. |
| `make plan` | Read-only summary of requested vs deployed images, units, and pull policies. |
| `make sync` | Resolve images, render Quadlets pinned to immutable digests/IDs, backup on change, migrate, and restart. `DRY=1` only shows changes. |
| `make upgrade` | Get the newest version of this repository, then sync. The databases are saved first. |
| `make up` / `make down` | Start or stop using the already-deployed pinned images; no registry pull, data stays. |
| `make restart` | Restart using the already-deployed pinned images. |
| `make status` / `make doctor` | What is running and deployed (including image drift); what is wrong and how to fix it. |
| `make logs S=core` | Log of one service. |
| `make backup` / `make restore FROM=...` | Save or replace the databases. |
| `make uninstall` | Remove the services, keep the data. `PURGE=1` deletes the data too, after asking. |

## Documentation

- [Install](docs/install.md): prerequisites, first installation, HTTPS and Cloudflare options, common errors
- [Architecture](docs/architecture.md): modules, networks, certificates, limits
- [Operations](docs/operations.md): reboot, lost files, backup, rotation, upgrades

`make check` runs everything CI runs. It needs only Python 3.12, OpenSSL and Git.
