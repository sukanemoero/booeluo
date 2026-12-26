# Operations

`make help` lists the daily commands, `make help-all` also the single steps.

## After a reboot

Everything starts by itself. Switch that off with `platform.autostart: false`. With your own GPG key on tmpfs, supply home
and passphrase file again and run `make up`.

*Verify:* `make status` says `READY`. If not: `journalctl --user -u booeluo-autostart`.

## Where files live

```text
~/.local/share/booeluo/            survives a reboot
├── secrets/                       every durable secret (0700, files 0600)
├── gpg/                           GPG key that encrypts the unseal shares
├── backups/                       from `make backup` and before every version change
├── pki/ca/root.key                CA key
├── pki/                           certificates, reissued when needed
├── security/source/               managed checkout of booeluo-security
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
| `gpg/` | OpenBao stays sealed | See [The GPG key](#the-gpg-key). |
| `security/openbao/unseal/` | OpenBao stays sealed | Restore it. Without shares or the GPG key, OpenBao data is lost. |
| `pki/ca/root.key` | no new certificates | Restore it. A new CA is refused while OpenBao data exists; see Rotate. |
| volume `booeluo-caddy-data` | certificates are requested again | None, but Let's Encrypt limits repeated requests. |

Write a new value with `(umask 077; openssl rand -hex 32 > file)`.

## The GPG key

`gpg/` holds the key ring `home/`, its `fingerprint`, and the two files to back up: `backup.asc`, an export of the key, and
`passphrase`, which opens it. Keep them in different places, for example `backup.asc` offline and `passphrase` in a password
manager. If the folder is lost, create it again with mode 0700, put both files back with mode 0600 and run `make sync`.

## Backup and restore

```bash
make backup                       # or BACKUP_DEST=/srv/backup/booeluo
make restore FROM=<archive>       # asks first, and saves the current content before
```

The archive holds all managed databases, including Keycloak's users, but no keys and no uploaded media. Back these up
separately and encrypted: `secrets/`, `pki/`, `gpg/`, `security/openbao/`, `core/media/`. Copy `security/openbao/raft` only
after `make down`. On a new host, put these folders back, run `make install`, then `make restore`.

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

Edit `ingress.public_origin` and run `make sync`. It updates the Keycloak clients through `bootstrap-admin`. If you deleted
that account, it prints the fields to change by hand.

## Scan uploads

```bash
make clamav-update     # at least every 48 hours
```

Set `services.core.direct_ingestion: true` and run `make sync`. `make clamav-check` reports the signature age.

## Upgrade

```bash
make pull              # optional: resolve and pull images without touching running services
make plan              # read-only requested vs deployed image summary
make sync DRY=1        # preview changes without modifying state
make upgrade           # git pull --ff-only, then make sync
```

`make sync` resolves every configured image according to `imagePullPolicy`, verifies OCI provenance labels and
cross-role commit consistency, fetches `booeluo-security` at the matching commit, backs up databases when any deployed
image changes, runs migrations, restarts changed units, and atomically writes `deployment-state.json`. Migrations are
never automatically rolled back; go back by pinning previous image digests and running `make restore`.

## Change the PostgreSQL version

A new major version cannot read the old files. Run `make backup` and `make down`, remove the volume
(`podman volume rm booeluo-pg-<instance>`), change `version`, then `make install` and `make restore FROM=<archive>`.

Releases of this repository that are not marked as pre-release carry GitHub's *Latest* badge. The lockfile always pins
digests, never `latest`. Maintainers refresh it with `make sync-digests`; the four service repositories can also trigger
`update-images-lock.yml`, which opens a pull request and never merges it.

Every successful push to `dev` of a service repository publishes `:dev` and `:sha-<commit>` images. Its pull request changes
only `images.lock.dev.json` on `dev`; a run older than the pinned one is refused. The service repositories start the workflow
themselves only if they have the secret `BOOELUO_DISPATCH_TOKEN` (a token that may run Actions in this repository). Without
it, use `make sync-digests CHANNEL=dev`, or:

```bash
gh workflow run update-images-lock.yml --repo sukanemoero/booeluo --ref dev \
  -f source_repository=sukanemoero/booeluo-core -f source_run_id=<run ID>
```
