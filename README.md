# Booeluo

Runs the Booeluo platform (Security, Core, Backend, Frontend) on one host with rootless Podman, Quadlet and
`systemd --user`. Every image is pinned by digest; every internal connection uses TLS or mTLS.

## Quick start

```bash
git clone https://github.com/sukanemoero/booeluo-security.git ../booeluo-security
cp booeluo.yaml.example booeluo.yaml && chmod 600 booeluo.yaml
make preflight     # names whatever is still missing, for example the GPG key
make install       # pull, render, install, provision, migrate, start, check
make status
```

## Daily use

| Command | Effect |
| --- | --- |
| `make up` / `make down` | Start or stop everything. `down` keeps all data, `up` never migrates. |
| `make status` / `make doctor` | Show the state, check the setup. |
| `make backup` | Dump the managed databases. |

## Documentation

- [Install](docs/install.md): prerequisites, first installation, HTTPS and Cloudflare options, common errors
- [Architecture](docs/architecture.md): modules, networks, certificates, limits
- [Operations](docs/operations.md): reboot, lost files, backup, rotation, upgrades

`make check` runs everything CI runs. It needs only Python 3.12, OpenSSL and Git.
