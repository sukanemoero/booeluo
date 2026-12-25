# Operations Guide

## Routine Start / Stop / Status
- `make up`: starts managed units in dependency order and attempts OpenBao auto-unseal from GPG-encrypted shares (never runs migrations).
- `make down`: stops managed units in reverse order; preserves volumes, PKI, unseal shares, and **never** stops external DB/NATS instances.
- `make status` / `make doctor`: reports systemd unit states, PKI hygiene, ClamAV freshness, and config drift warnings.

## Certificate Rotation
- NATS JetStream supports zero-downtime certificate reload via `./scripts/reload-nats-tls.sh <container-name>` (`SIGHUP`).
- `make pki-init` refuses to overwrite an existing Root CA unless `--force` is passed explicitly.

## Backups & Recovery
- `make backup BACKUP_DEST=/path/to/backups` dumps every **managed** PostgreSQL instance via `pg_dumpall`, bundling `booeluo.yaml` and the active lockfile with mode `0600`.
- External databases must be backed up using their external operator tooling.
- OpenBao Raft state lives in `<platform>-security-openbao-state.volume`; encrypted Shamir shares live separately under `<unseal_dir>/shares.json.gpg`. Never back up plaintext keys.

## Automated Digest Updates (Cross-Repo CD)
Once `sukanemoero/booeluo` is created on GitHub (releasing the 301 redirect):
1. Create a Fine-grained PAT scoped **only** to `sukanemoero/booeluo` with `Actions: Read and write`.
2. Store it as `BOOELUO_DISPATCH_TOKEN` in each of the 4 child repos.
3. Subsequent releases on `main`/`master` or `v*` tags dispatch `.github/workflows/update-images-lock.yml`, which downloads `digests.json`, verifies repo/commit/SHA-256 invariants, routes stable vs pre-release lockfiles, runs `make test`, and opens a PR for review.
