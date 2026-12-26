# Booeluo

Runs the Booeluo platform (Security, Core, Backend, Frontend) on one host with rootless Podman, Quadlet and
`systemd --user`. Every image is pinned by digest; every internal connection uses TLS or mTLS.

## Quick start

```bash
make install
```

This creates `booeluo.yaml` if there is none, downloads `booeluo-security`, creates all keys, starts everything and prints
the address, the administrator account and what to back up. It stops before the first change if something is in the way.

On the branch `dev` the same command installs the newest development images, see
[Install](docs/install.md#development-version).

## Daily use

| Command | Effect |
| --- | --- |
| `make sync` | Apply an edited `booeluo.yaml` and the locked versions. `DRY=1` only shows the changes. |
| `make upgrade` | Get the newest version, then sync. The databases are saved first. |
| `make up` / `make down` | Start or stop everything; data stays. |
| `make status` / `make doctor` | What is running; what is wrong and how to fix it. |
| `make logs S=core` | Log of one service. |
| `make backup` / `make restore FROM=...` | Save or replace the databases. |
| `make uninstall` | Remove the services, keep the data. `PURGE=1` deletes the data too, after asking. |

## Documentation

- [Install](docs/install.md): prerequisites, first installation, HTTPS and Cloudflare options, common errors
- [Architecture](docs/architecture.md): modules, networks, certificates, limits
- [Operations](docs/operations.md): reboot, lost files, backup, rotation, upgrades

`make check` runs everything CI runs. It needs only Python 3.12, OpenSSL and Git.
