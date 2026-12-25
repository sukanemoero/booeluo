# Operations

| Command | Effect |
| --- | --- |
| `make up` | Stage keys, start everything, restart what changed, unseal OpenBao |
| `make down` | Stop everything; volumes, secrets and certificates stay |
| `make status`, `make doctor` | State of all units; permissions, audit and configuration |
| `make security-status`, `security-unseal`, `security-logs` | Passed on to `booeluo-security` |
| `journalctl --user -u booeluo-core-app` | Logs of one unit |

## After a reboot

tmpfs is empty and nothing starts by itself. Provide the GPG home and passphrase file again, then:

```bash
make up
```

*Verify:* `make status` ends with `"ready": true`.

## Where files live

```text
~/.local/share/booeluo/            survives a reboot
├── secrets/                       every durable secret (0700, files 0600)
├── pki/ca/root.key                CA key
├── pki/                           certificates, reissued when needed
├── security/openbao/unseal/       encrypted unseal shares, written by booeluo-security
├── security/openbao/raft/         OpenBao data
├── core/media/  backend/          media and derived files
└── clamav/db/                     virus signatures
$XDG_RUNTIME_DIR/booeluo/          tmpfs: copies for the containers, rebuilt by `make up`
```

PostgreSQL, NATS and the cf_dns certificates are in Podman volumes (`podman volume ls`).

## Recover a lost file

A missing secret is generated only while the data it protects does not exist yet. Otherwise the command stops.

| Lost | Effect | Recovery |
| --- | --- | --- |
| `$XDG_RUNTIME_DIR/booeluo` | containers cannot start | `make up` |
| `secrets/jetstream.key` | NATS data is unreadable | Restore it. Without a backup the queued jobs are lost. |
| `secrets/pg-*.password` | Backend cannot log in | Restore it, or write a new value and run `make provision && make up`. |
| `secrets/core_session_key` | Core sessions end | Restore it, or write 128 new hex digits: users sign in again. |
| `secrets/frontend-oidc-client-secret` | login fails | Restore it, or copy the value from the Keycloak client `frontend-gateway`. |
| `secrets/keycloak-*.password` | see `make doctor` | Restore them. The truststore password may be any new value. |
| `security/openbao/unseal/` | OpenBao stays sealed | Restore it. Without shares or the GPG key, OpenBao data is lost. |
| `pki/ca/root.key` | no new certificates | Restore it. A new CA is refused while OpenBao data exists; see Rotate. |
| volume `booeluo-caddy-data` | certificates are requested again | None, but Let's Encrypt limits repeated requests. |

Write a new value with `(umask 077; openssl rand -hex 32 > file)`.

## Backup

```bash
make backup BACKUP_DEST=/srv/backup/booeluo
```

This dumps all managed databases, including Keycloak's. It leaves out every key on purpose. Back these up separately and
encrypted: `secrets/`, `pki/`, `security/openbao/`, the GPG key. Copy `security/openbao/raft` only after `make down`.

## Rotate

- **Database passwords** (`auth_mode: scram`): write new values into `secrets/pg-<instance>.password` and
  `secrets/pg-<instance>-migrator.password`, then `make provision && make up`. The file is the source of truth; PostgreSQL stores only a verifier.
- **Certificates**, including database logins with `auth_mode: cert`: `make up` renews them.
- **CA** (`ca_days`, 5 years by default; `make doctor` warns 90 days ahead): `bin/booeluo-ctl pki-init --force` creates a new
  one, but OpenBao then rejects its operator until `booeluo-security` registers the new certificate. Plan this as
  maintenance and test it on a copy.
- **Cloudflare tokens**: edit `.env`, then `make up`.
- **`jetstream.key`**: cannot be rotated over existing data.

## Change the public address

Keycloak imports the realm once, on its first start. When `ingress.public_origin`, `oidc_proxy` or the Frontend port
changes later, also update *Valid redirect URIs*, *Web origins* and *Valid post logout redirect URIs* of the client
`frontend-gateway` in the Keycloak administration console. Then run `make render && make install-quadlets && make up`.

## Scan uploads

```bash
make clamav-update     # at least every 48 hours
```

Set `services.core.direct_ingestion: true` and run `make install`. `make clamav-check` reports the signature age.

## Switch modules off

Change `booeluo.yaml`, then run `make render && make install-quadlets && make up`. Units that are no longer configured are
stopped. Before you turn off delegated Security, run `make down` with the old configuration.

## Upgrade

1. Run `make backup` and read the release notes.
2. Update this repository and `booeluo-security` to the same release.
3. Run `make install`. It pulls, migrates and restarts only what changed.

*Verify:* `make doctor` reports `"ok": true` and `./scripts/smoke-e2e.sh` passes.

Releases of this repository that are not marked as pre-release carry GitHub's *Latest* badge. The lockfile always pins
digests, never `latest`. Maintainers refresh it with `make sync-digests`; the four service repositories can also trigger
`update-images-lock.yml`, which opens a pull request and never merges it.
