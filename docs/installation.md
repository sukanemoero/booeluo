# Installation

Start here if you have never installed booeluo. This guide describes the current `dev` branch, not a promise that every configuration is production-ready. The existing Compose installation remains the supported starting point; the new version-2 root configuration CLI is a read-only preview.

**Choose your goal first.**

| Goal | Follow |
|---|---|
| Check that the backend works without AI credentials | Steps 1–10; skip the steps explicitly marked optional |
| Keep actual images in a private collection | Steps 1–11, then [upload your first image](#optional-permanent-storage-in-moebooru) |
| Use the new React Web UI | Complete the permanent-storage path first, then [local Web UI setup](ui-development.md#local-web-ui-step-by-step) |
| Use real AI providers | Complete and verify storage first; read [AI and deployment limits](#ai-and-deployment-limits) |
| Upgrade a working installation or use an external server | Read [Upgrades and backups](#upgrades-and-backups) or [Bootstrap choices](#bootstrap-choices) before making changes |

The recommended first installation uses one Linux computer, one bundled PostgreSQL server, one bundled NATS server, and the default secret directory and ports. Moebooru uses a separate database on the same server. Do not install PostgreSQL or NATS separately for this route.

Run commands in Bash from the repository root, one block at a time. Do not proceed after a failed command or a `REFUSED` message. The examples use default paths and ports; substitute your actual values if you intentionally change them. Never delete volumes, state files, or secrets to fix a startup problem. Each section explains what success looks like. The detailed references are [operations.md](operations.md) and [configuration.md](configuration.md).

- [What you will get](#what-you-will-get)
- [What you need](#what-you-need)
- [Quick install](#quick-install)
- [Bootstrap choices](#bootstrap-choices)
- [Optional: permanent storage in Moebooru](#optional-permanent-storage-in-moebooru)
- [AI and deployment limits](#ai-and-deployment-limits)
- [Upgrades and backups](#upgrades-and-backups)
- [Troubleshooting](#troubleshooting)
- [Uninstall](#uninstall)
- [Where to go next](#where-to-go-next)

## What you will get

A set of containers on one host, managed by Podman (or Docker) Compose. Clients talk to the HTTP API on `127.0.0.1:8080`. The API records jobs in PostgreSQL; the coordinator, outbox and embedding worker process them, using NATS JetStream for notifications. A one-shot `migrate` container prepares the database and the broker at every start. If you opt in, Moebooru keeps the uploaded originals permanently, with two extra workers that store the images and read their metadata back.

```mermaid
flowchart LR
  client([client]) -->|HTTP 127.0.0.1:8080| api
  subgraph corestack["Default stack"]
    api --> pg[(PostgreSQL)]
    coordinator --> pg
    outbox --> pg
    outbox --> nats[(NATS JetStream)]
    nats --> wemb[worker-embedding]
    wemb --> pg
    migrate([migrate, one-shot]) -.-> pg
    migrate -.-> nats
  end
  subgraph storage["Optional: permanent storage"]
    wing[worker-ingestion] --> booru[(Moebooru)]
    wmeta[worker-metadata] --> booru
  end
  nats --> wing
  nats --> wmeta
```

Every port is published on `127.0.0.1` only. Nothing is reachable from other hosts unless you add that yourself.

## What you need

### Required

- Linux with 4 GB of RAM
- Podman or Docker, with Docker Compose v2.20.2 or later
- GNU make, Bash 4 or later, Git, curl and jq (used by the copy-and-paste checks)
- Free local ports 8080, 5432 and 4222

### Optional

- Node.js 24, pnpm 10 and mkcert only for the optional local Web UI setup (see [ui-development.md](ui-development.md#local-web-ui-step-by-step))
- An existing PostgreSQL with pgvector, or NATS with JetStream, if you do not want the bundled servers (step 5)
- For permanent storage in Moebooru: an x86_64 host and 8 GB of RAM (step 11)

Before cloning, check your tools:

```bash
git --version
make --version
bash --version
curl --version
jq --version
podman --version
podman compose version
podman info
```

If you use Docker, replace the last three commands with `docker --version`, `docker compose version` and `docker info`. You need a working engine and Docker Compose v2.20.2 or newer as the provider. If commands are missing, install the tools through your Linux distribution or the official [Podman](https://podman.io/docs/installation), [Docker Engine](https://docs.docker.com/engine/install/) and [Compose](https://docs.docker.com/compose/install/) instructions. No host Go toolchain is required for this Compose path. For Podman, use a normal logged-in systemd user session; do not mix rootless and sudo installations.

Check local ports with `ss -ltn`. If 8080, 5432 or 4222 is already in use, follow step 3 before starting the stack. For the full storage path, also reserve port 3000 for the optional local Moebooru page.

## Quick install

For a fresh default installation, follow steps 1, 6, 7, 9 and 10, plus step 2 if you use Docker. Steps 3–5 and 8 are only for non-default configurations; do not copy their external-server placeholders into a normal local installation. Step 11 adds permanent storage (recommended for an actual image library). Step 12 explains how to stop and restart safely.

### 1. Get the code

```bash
git clone --branch dev --single-branch https://github.com/sukanemoero/booeluo.git
cd booeluo
git branch --show-current
git rev-parse --short HEAD
```

The branch should be `dev`. Keep this terminal in the repository root. `main` is the stable branch and may not contain the functionality described here. If you already have an installation, do not clone over it or start a second stack using the same Compose project name; back up and follow the upgrade instructions instead.

### 2. Choose the engine and secrets directory (optional)

Podman is the default. Docker users must run this in the same terminal before **every later make command** (repeat the export in new terminals):

```bash
export CONTAINER_ENGINE=docker
```

Only if you intentionally want a different secret location:

```bash
export BOOELUO_SECRETS_DIR=/srv/booeluo/secrets
```

The latter is an example absolute path; ensure the location is private, writable and consistently exported in every shell. When it is set, replace every occurrence of `deploy/secrets/` in the following examples with that directory. Do not move or regenerate an existing installation's secrets.

### 3. Set Compose options (optional)

Skip this entirely for a first installation using the default ports. If you need other ports or your own image tag, copy the template only if you do not already have a local file. Never overwrite an existing local configuration.

```bash
test -e deploy/.env || cp deploy/.env.example deploy/.env
${EDITOR:-nano} deploy/.env
```

Uncomment and set the lines you need; Compose reads this git-ignored file automatically:

```bash
BOOELUO_IMAGE_TAG=0.2.0-p1
#BOOELUO_API_HOST_PORT=8080
#BOOELUO_POSTGRES_HOST_PORT=5432
#BOOELUO_NATS_HOST_PORT=4222
#BOOELUO_BOORU_POSTGRES_HOST_PORT=5433   # second PostgreSQL server only
```

`deploy/.env` holds no secrets and does **not** hold `POSTGRES_INSTANCES`, `NATS_INSTANCES` or `BOOELUO_SECRETS_DIR`. All variables: [configuration.md](configuration.md#local-compose-files).

### 4. Change application settings (optional)

Skip this unless you need settings other than the defaults (log level, TLS files, worker tuning).

```bash
test -e deploy/config/booeluo.local.yaml || cp deploy/config/booeluo.compose.yaml deploy/config/booeluo.local.yaml
${EDITOR:-nano} deploy/config/booeluo.local.yaml
# In deploy/.env, add or update exactly one line:
# BOOELUO_CONFIG_FILE=./config/booeluo.local.yaml
${EDITOR:-nano} deploy/.env
```

Edit the keys you need, for example `log.level`, or for TLS `postgres.sslmode` and `postgres.sslrootcert` and `nats.tls.ca_file`; the last line mounts this file into every role instead of the default. Every key: [configuration.md](configuration.md).

### 5. Point at external servers (optional)

Skip this unless you use an existing PostgreSQL or NATS server (details in [Bootstrap choices](#bootstrap-choices)).

```bash
vim deploy/.env
```

Add the connection settings of the external servers (only the ones you use):

```bash
BOOELUO_POSTGRES_HOST=db.example.internal
BOOELUO_POSTGRES_PORT=5432
BOOELUO_POSTGRES_DATABASE=booeluo_processing
BOOELUO_POSTGRES_SSLMODE=verify-full          # TLS; the default is disable
BOOELUO_POSTGRES_ADMIN_USER=postgres          # only if the administrator is not booeluo_processing
BOOELUO_NATS_URL=tls://nats.example.internal:4222
BOOELUO_NATS_USER=processing
```

Then write the passwords into their secret files, one line each:

```bash
mkdir -p deploy/secrets && chmod 700 deploy/secrets
vim deploy/secrets/postgres_password   # the PostgreSQL administrator's password (used only for provisioning)
vim deploy/secrets/nats_password       # the NATS user's password
chmod 644 deploy/secrets/postgres_password deploy/secrets/nats_password
```

Writes the passwords before step 6, which would otherwise create random ones that do not match. For TLS, mount the CA as described in [External PostgreSQL or NATS](#external-postgresql-or-nats).

### 6. Create the secrets

```bash
make secrets-init
```

Writes random passwords and the two API tokens (`api_admin_token`, `api_client_token`) to `deploy/secrets/`, never overwriting an existing file. The directory is private to the installer. The client token is for normal use; the admin token has higher permissions. Neither is the Moebooru password or an AI provider key. Keep the files private and out of Git, logs, screenshots and support requests.

### 7. Plan and run the bootstrap

```bash
make bootstrap-plan
```

The plan prints what would happen (counts, local servers, role provisioning) and changes nothing; continue only if it shows no `REFUSED` line. Check that it lists one bundled PostgreSQL server and one bundled NATS server for the default route. Then execute:

```bash
make bootstrap
```
 The bootstrap starts the local PostgreSQL and NATS, waits until they are healthy, creates the database roles on a new database and ends with `bootstrap complete. Next: make compose-up`.

Not the default topology? Pass the same counts to both commands ([Bootstrap choices](#bootstrap-choices)):

```bash
make bootstrap-plan POSTGRES_INSTANCES=0 NATS_INSTANCES=0   # external PostgreSQL and NATS (step 5)
make bootstrap POSTGRES_INSTANCES=0 NATS_INSTANCES=0
make bootstrap-plan POSTGRES_INSTANCES=2                    # second local PostgreSQL server for Moebooru
make bootstrap POSTGRES_INSTANCES=2
```

### 8. Provision the external database (optional)

Skip this unless you use an external PostgreSQL (`POSTGRES_INSTANCES=0`).

```bash
make processing-db-provision
make processing-db-check
```

Logs in as the administrator, creates the migration and runtime roles with new passwords (`postgres_migrator_password`, `postgres_app_password`), installs pgvector, grants the privileges, then verifies the result. A DBA can do this instead ([External PostgreSQL or NATS](#external-postgresql-or-nats)).

### 9. Start the stack

```bash
make compose-up
```

Builds the images on the first run (a few minutes), runs `migrate`, starts `api`, `coordinator`, `outbox` and `worker-embedding`, and returns once all are healthy (or fails if one is not).

### 10. Check that it works

First check the API. Port 8080 is an HTTP API at this stage, not automatically a browser application.

```bash
curl -fsS http://127.0.0.1:8080/health/ready
```

Expected: a JSON readiness response with status `ready`.

```bash
ADMIN=$(cat deploy/secrets/api_admin_token)
curl -fsS http://127.0.0.1:8080/v1/system/health \
  -H "Authorization: Bearer $ADMIN" | jq .status
```

Expected: `"ok"` for the default stack. If readiness or health fails, go to [Troubleshooting](#troubleshooting) before submitting jobs.

Now submit a job using the bundled synthetic image. No external AI call or provider key is needed.

```bash
TOKEN=$(cat deploy/secrets/api_client_token)
JOB=$(curl -fsS -X POST http://127.0.0.1:8080/v1/jobs \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: install-check-1' \
  -d '{"source_key":"images/gradient-4x4.ppm"}' | jq -er .id)
printf 'Job ID: %s\n' "$JOB"
```

Continue only if you have a nonempty Job ID. Query it:

```bash
curl -fsS "http://127.0.0.1:8080/v1/jobs/$JOB" \
  -H "Authorization: Bearer $TOKEN" | jq .state
```

Repeat the query until `"succeeded"`. If it fails, run the same command with `jq` instead of `jq .state` to inspect the job and its steps. The default plan uses mock embeddings; this verifies job execution, not meaningful AI search.

Optional: try a staged upload of the same fixture:

```bash
curl -fsS -X POST 'http://127.0.0.1:8080/v1/uploads?plan=p0-embedding-v1' \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: image/x-portable-pixmap' \
  -H 'Idempotency-Key: install-check-2' \
  --data-binary @testdata/fixtures/images/gradient-4x4.ppm | jq
```

The upload body is the raw image, not multipart form data. This is temporary staging, **not permanent image storage**. If a response is lost, repeat the same request with the same idempotency key; use a new key only for a new request. See [api/openapi.yaml](../api/openapi.yaml).

The basic backend is now ready. Continue with step 11 for a real image collection.

### 11. Enable permanent storage in Moebooru (optional)

For an actual collection, complete this step. It needs a linux/amd64 host, more disk space, and the already healthy Processing stack. The full reference is [booru.md](booru.md).

Run these commands individually:

```bash
make booru-plan
make booru-secrets-init
make booru-image
make booru-provision
```

The plan is read-only; secrets are add-only. The image build can take a while. Provisioning creates Moebooru's own database and database roles; it does not merge the two databases.

```bash
export BOOELUO_MOEBOORU_HOST_PORT=3000
make booru-up
make booru-check
make ingestion-up
make metadata-up
```

The first export publishes the native Moebooru interface on host loopback only; repeat it in later terminals if you want that interface. Omit it if you only want private backend access. `booru-up` runs native migrations and the account task. `ingestion-up` starts ClamAV and the storage worker; `metadata-up` starts the source-metadata worker. Wait for each command to succeed. ClamAV requires current signatures and a ready scanner; never disable the upload gate just to continue.

To use the native image library, open <http://127.0.0.1:3000> in a browser on the same computer. The default username is `booeluo_admin`. Its initial password is in:

```bash
cat deploy/secrets/moebooru_admin_password
```

Paste that password only into the local login page. The backend service account and API token are separate credentials. Account registration is disabled. Moebooru's original-file paths do not enforce complete access control, so keep the native service off LAN/public networks.

Do not use the native upload form as a substitute for the booeluo upload path; it bypasses Processing's validation and security gate. Follow [Upload your first image](#optional-permanent-storage-in-moebooru) to verify permanent storage.

### 12. Stop and start

For the basic backend only:

```bash
make compose-down
```

If you installed Moebooru, stop the optional workers and Booru first:

```bash
# Run make semantic-down first only if you started semantic workers.
make metadata-down
make ingestion-down
make booru-down
make compose-down
```

Data volumes, local configuration and passwords remain. For the full restart sequence, see [Daily operations](operations.md#daily-operations-step-by-step). Do not repeat provisioning or recreate secrets on each restart. Rootless Podman users may enable `podman-restart.service` in their user session; see [Rootless Podman](operations.md#rootless-podman).

## Bootstrap choices

`make bootstrap` decides **how many local servers** run. The counts say nothing about databases, schemas or high availability.

| Setting | Local servers | Processing uses | Moebooru database (optional) |
|---|---|---|---|
| `POSTGRES_INSTANCES=1` (default) | `postgres` | the local `postgres` | database `moebooru` on the same server |
| `POSTGRES_INSTANCES=2` | `postgres` and `postgres-booru` | the local `postgres` | database `moebooru` on `postgres-booru` (separate server, separate administrator) |
| `POSTGRES_INSTANCES=0` | none | your external server (required) | an external server |
| `NATS_INSTANCES=1` (default) | `nats` | the local `nats` | — |
| `NATS_INSTANCES=0` | none | your external NATS with JetStream (required) | — |

Pass the counts on the `make` command line (or export them), with the same values for the plan and the apply, as shown in [step 7](#7-plan-and-run-the-bootstrap). `make bootstrap` never reads them from `deploy/.env`.

### External PostgreSQL or NATS

The install steps for external servers are [step 5](#5-point-at-external-servers-optional) (connection settings and passwords), [step 7](#7-plan-and-run-the-bootstrap) (count `0`) and [step 8](#8-provision-the-external-database-optional) (database roles). Things to know:

- The bootstrap starts only the remaining local servers and never contacts external ones.
- `deploy/secrets/postgres_password` holds the PostgreSQL **administrator** password, which only the provisioning step uses; the roles log in with the migration and runtime roles it creates.
- Instead of `make processing-db-provision`, a DBA can apply the equivalent of [deploy/postgres/provision.sql](../deploy/postgres/provision.sql) (details in [Processing database roles](operations.md#processing-database-roles)).

TLS: the roles need the CA and any client certificates inside their containers. Mount them with a TLS directory in `deploy/compose.override.yaml` (copy [deploy/compose.override.example.yaml](../deploy/compose.override.example.yaml)). The Makefile includes that file in every command. The alternative is the overlay `deploy/compose.tls.yaml`; both are described in [TLS in Compose](operations.md#tls-in-compose), and the settings themselves in [configuration.md](configuration.md#tls). `make processing-db-provision` passes only the sslmode to its container, not a CA file. If the server requires verification against a private CA, run [deploy/postgres/provision.sh](../deploy/postgres/provision.sh) from a host with `psql` and the standard `PGSSLROOTCERT`, or ask your DBA.

### What the bootstrap records, and changing it later

- The bootstrap writes `deploy/.bootstrap-state` (git-ignored): the Compose project, the counts, the profiles, the secrets directory and the volume names. `make compose-up` and `make compose-down` use the recorded profiles from then on, and `compose-up` first checks that your environment still matches them.
- Running `make bootstrap` again with the same counts changes nothing: secrets are kept, running servers and volumes are left alone.
- A **different** count is refused, and nothing changes. The same happens with a missing volume, ports that collide, or hosts that contradict the counts. The plan lists every reason under `REFUSED`.
- To change the topology on purpose, stop the stack first (`make compose-down`), make a backup, then run `make bootstrap BOOTSTRAP_TRANSITION=1 POSTGRES_INSTANCES=...`. This only records the new topology and starts new servers. It never moves or deletes data.

Every rule is listed in [Bootstrap](operations.md#bootstrap).

## Optional: permanent storage in Moebooru

After step 11, prepare a small, non-sensitive PNG that you have permission to use. For the example, place it outside the repository at `$HOME/my-image.png`. Use a different path if needed. The default input limit is 16 MiB and 16,777,216 pixels.

```bash
ls -lh "$HOME/my-image.png"
TOKEN=$(cat deploy/secrets/api_client_token)
STORE_JOB=$(curl -fsS -X POST \
  'http://127.0.0.1:8080/v1/uploads?plan=p1-storage-v2' \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: image/png' \
  -H 'Idempotency-Key: first-storage-upload-1' \
  --data-binary @"$HOME/my-image.png" | jq -er .id)
printf 'Storage Job ID: %s\n' "$STORE_JOB"
```

This plan stores and verifies the original, then reads native metadata. It does not send the image to an external AI provider. If the upload returns an error, inspect it before retrying. Once the ID exists, poll the same job:

```bash
curl -fsS "http://127.0.0.1:8080/v1/jobs/$STORE_JOB" \
  -H "Authorization: Bearer $TOKEN" | jq '{state,storage,metadata}'
```

Success means the job succeeds, storage is verified (including a verified duplicate where applicable), and metadata is available. Open the native Moebooru page and confirm the post. If you get a failed or unresolved job, see [Storage ingestion](operations.md#storage-ingestion) and [Source metadata](operations.md#source-metadata); do not blindly resubmit with a different key.

**You now have a minimal private library.** For the React interface, continue to [Local Web UI step by step](ui-development.md#local-web-ui-step-by-step). The default Compose stack does not yet enable its browser sessions, static build, or Booru BFF.

## AI and deployment limits

| Upload plan | Use it for |
|---|---|
| `p0-embedding-v1` | Temporary or fixture-based mock embedding |
| `p1-storage-v1` | Permanent verified storage |
| `p1-storage-v2` | Storage and native metadata, no external AI (recommended for the first upload) |
| `p2-semantic-v1` / `p2-semantic-v2` | Semantic analysis with additional workers and provider configuration |
| `p2-semantic-v3` | Semantic analysis with region and comparison branches |

The real AI, retrieval, graph, regions, comparison and UI code exists; some live tests passed. The default Compose deployment is not a complete real-provider installer. `make semantic-up` is a worker-start target, not a provider provisioning command. The current scratch images lack Python for the older campaign ledger; the native budget-ledger migration 0025 is a schema checkpoint, not a replacement of the execution path. Do not enter a paid key, start real-provider jobs or relax image transfer approval until a compatible provider/ledger configuration has been validated in an isolated environment. See [configuration.md](configuration.md#ai-provider-and-writeback-status) and [the live acceptance reports](acceptance.md#semantic-booru-acceptance).

AI tag writeback is currently off by default and production sends are refused. The new automatic OR-writeback feature is not on this dev baseline; the merged branch contains a CI checkpoint only. Do not bypass the guard or production flag.

The version-2 root configuration CLI is a read-only preview; the existing Compose bootstrap and configuration files remain the installation path. Full human-account integration and personal favorites management are deferred.

## Upgrades and backups

- **Upgrading an existing P0 installation:** follow [Upgrading from P0](operations.md#upgrading-from-p0) step by step. Do not run the [Quick install](#quick-install) over it.
- **Backups:** follow [Backup and restore](operations.md#backup-and-restore), including the separate secrets bundle and a verification/restore drill. Back up before every upgrade or topology change. Do not pull a new version or run migrations over important data until you have a verified backup.

## Troubleshooting

Use the same container engine, project, configuration and profiles as the installation. From the repository root:

```bash
ENGINE=${CONTAINER_ENGINE:-podman}
"$ENGINE" compose -f deploy/compose.yaml ps -a
"$ENGINE" compose -f deploy/compose.yaml logs --tail 100 api migrate
```

If you created `deploy/compose.override.yaml`, include `-f deploy/compose.override.yaml` in direct Compose commands. For Moebooru and storage-worker logs, also include `-f deploy/compose.booru.yaml`:

```bash
"$ENGINE" compose -f deploy/compose.yaml -f deploy/compose.booru.yaml \
  logs --tail 100 moebooru worker-ingestion worker-metadata clamav
```

The one-shot `migrate` and `moebooru-setup` containers should exit successfully; they are not expected to remain running. Redact credentials, keys, private image paths and personal data before sharing logs. Check the first failure instead of trying unrelated fixes.

| Symptom | Cause and fix |
|---|---|
| `address already in use` / `port is already allocated` | Another service holds 8080, 5432, 4222 or 5433. Find it with `ss -ltnp`, or choose other ports in `deploy/.env` (`BOOELUO_API_HOST_PORT`, `BOOELUO_POSTGRES_HOST_PORT`, `BOOELUO_NATS_HOST_PORT`, `BOOELUO_BOORU_POSTGRES_HOST_PORT`). |
| `unknown command "compose"`, or errors about `depends_on` / `required` | No supported compose provider. Install Docker Compose v2.20.2 or later. `podman compose version` must show it as the external provider. |
| `make compose-up` hangs and then times out (rootless Podman) | Health checks are not running, because there is no systemd user session. Log in normally, not through `su` or `sudo -u`, and check that `XDG_RUNTIME_DIR` is `/run/user/<uid>` ([Rootless Podman](operations.md#rootless-podman)). |
| `bootstrap: refused; nothing was changed` | Run `make bootstrap-plan` with the same arguments and read the `REFUSED` lines. Common cases: counts that differ from the recorded ones (use the recorded counts, or follow [the topology change steps](#what-the-bootstrap-records-and-changing-it-later)), an external host still named `postgres`/`nats` (set `BOOELUO_POSTGRES_HOST` / `BOOELUO_NATS_URL`), two servers on the same port. |
| `processing-db-preflight: the Processing database roles are not provisioned` | The roles were never created on this database (an older volume or an external server). Run `make processing-db-provision`. For a P0 installation, follow [Upgrading from P0](operations.md#upgrading-from-p0) instead. |
| `migrate` fails on a new database | `make compose-up` ran without `make bootstrap`. Run `make bootstrap`, or `make processing-db-provision` while `postgres` is running, then `make compose-up` again. |
| `/health/ready` is `not_ready`, or `/v1/system/health` is not `ok` | The response names the failing checks (`postgres`, `schema`, `nats`, `jetstream`, ...). Look at the logs: `podman compose -f deploy/compose.yaml logs --tail 50 <service>`. The meaning of every check is in [Health and metrics](operations.md#health-and-metrics). A storage-only stack without `worker-embedding` is reported as `failing`. That is expected; see [System health view](operations.md#system-health-view). |
| `ingestion: .../moebooru_service_api_key is missing` | Run `make booru-secrets-init`, then `make booru-up` before `make ingestion-up`. Do not regenerate an existing service key. |
| 401 / 403 from API | Use the correct client/admin token; for browser sessions, check Origin, CSRF, HTTPS and role. A Moebooru password is not a booeluo token. |
| Upload stuck or rejected | Inspect the job and ingestion/ClamAV logs; check image type, size, scanner readiness/signature age and metadata worker. Do not bypass the security gate. |
| UI opens but login/library does not work | Check the [UI setup and troubleshooting](ui-development.md#local-web-ui-step-by-step), TLS, Session/BFF and the mounted service credential. |
| Provider analysis or writeback does not run | Check [AI and deployment limits](#ai-and-deployment-limits); these are not enabled by the basic install. |

## Uninstall

Stopping is always safe and keeps every volume:

```bash
make metadata-down   # only if you installed Moebooru
make ingestion-down
make booru-down
make compose-down
```

**Deleting the data cannot be undone.** Make a backup first if you might need it. This removes the containers **and the volumes** (databases, broker store, staging area, Moebooru originals) of the default project `booeluo`. Use the profiles from `deploy/.bootstrap-state` (the `profiles=` line):

```bash
COMPOSE_PROFILES="$(sed -n 's/^profiles=//p' deploy/.bootstrap-state),booru,ingestion,metadata" \
  podman compose -f deploy/compose.yaml -f deploy/compose.booru.yaml down -v
rm deploy/.bootstrap-state
podman volume ls --filter label=com.docker.compose.project=booeluo   # should list nothing
```

Delete the state file only together with the volumes it describes; otherwise the next bootstrap adopts or refuses the volumes that are left. Remove `deploy/secrets/` (or your `BOOELUO_SECRETS_DIR`) last: those passwords are the only way into a database you still keep. Images can be removed with `podman rmi` (`localhost/booeluo/processing-*`, `localhost/booeluo/moebooru:*`).

## Where to go next

- [README](../README.md): project overview and documentation index.
- [ui-development.md](ui-development.md#local-web-ui-step-by-step): optional local Web UI setup and login.
- [operations.md](operations.md): services, health and metrics, recovery, backup and restore, upgrades, known limits.
- [configuration.md](configuration.md): every setting, secrets, TLS, external services.
- [booru.md](booru.md): the Moebooru deployment in detail.
- [security.md](security.md): security model and accepted risks.
- [architecture.md](architecture.md): how jobs flow through the system.
