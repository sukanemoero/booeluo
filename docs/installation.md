# Installation

This guide takes you from an empty machine to a running booeluo stack with Compose. It covers the default installation (one local PostgreSQL and one local NATS server, both started for you), external PostgreSQL or NATS servers, and the optional permanent image storage in Moebooru. Reference material lives elsewhere: [operations.md](operations.md) (how the stack runs, backups, upgrades) and [configuration.md](configuration.md) (every setting).

- [What you will get](#what-you-will-get)
- [What you need](#what-you-need)
- [Quick install](#quick-install)
- [Bootstrap choices](#bootstrap-choices)
- [Optional: permanent storage in Moebooru](#optional-permanent-storage-in-moebooru)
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

Every installation needs these:

| What | Version / amount | How to check |
|---|---|---|
| Operating system | Linux. The stack is tested with rootless Podman. | `uname -sm` |
| Container engine | Podman with `podman compose`, or Docker | `podman --version` / `docker --version` |
| Compose provider | Docker Compose **v2.20.2 or later**. `podman compose` hands off to an installed provider, and that provider must be Docker Compose. | `podman compose version` (shows `Executing external compose provider ".../docker-compose"` and a Docker Compose version) / `docker compose version` |
| systemd user session (rootless Podman only) | a normal login session; health checks and container name resolution need it | `echo $XDG_RUNTIME_DIR` prints `/run/user/<uid>` |
| GNU make, bash, git, curl | any current version; `deploy/bootstrap.sh` needs bash 4 or later | `make --version`, `bash --version`, `git --version`, `curl --version` |
| Memory | The containers' memory limits add up to about 2.2 GiB for the default stack. Plan on 4 GB of RAM. | `free -h` |
| Disk | about 1.5 GB of base images (the Go build image and PostgreSQL), plus your data | `df -h` |
| Free loopback ports | `8080` (API), `5432` (PostgreSQL), `4222` (NATS) | `ss -ltn` |

You do not need Go or openssl. The images are built inside containers, and the secrets are generated from `/dev/urandom`.

### Optional

Only some installations need these:

| What | When you need it | What to prepare |
|---|---|---|
| jq | to read the JSON answers in the checks below | `jq --version`; without it, read the raw output |
| Your own image tag | recommended for every install. The role images are built as `localhost/booeluo/processing-<role>:<tag>`; the default tag `0.1.0-p0` has not changed since P0, so a later version would overwrite the images you need to roll back. | a tag such as `0.2.0-p1` for `BOOELUO_IMAGE_TAG` |
| Custom secrets directory | to keep passwords and API tokens outside the checkout (default `deploy/secrets/`: git-ignored, private to your user, existing files never overwritten) | an absolute path for `BOOELUO_SECRETS_DIR`, exported in your shell before every `make` command. Not in `deploy/.env`: make does not read that file. |
| Docker instead of Podman | Docker is your engine | `CONTAINER_ENGINE=docker` on every `make` command, or exported once in your shell |
| External PostgreSQL | you already run PostgreSQL with pgvector | host and port; an existing database (default name `booeluo_processing`; provisioning does not create it); the pgvector extension available on the server; an administrator login that can create roles and the `vector` extension and grant on the database (a superuser is simplest) and its password; for TLS, the sslmode and CA certificate |
| External NATS | you already run NATS with JetStream | the URL (`nats://host:4222`, or `tls://host:4222` for TLS); JetStream enabled; a user (default `processing`) and its password; for TLS, the CA certificate |
| Second local PostgreSQL server | Moebooru should get its own PostgreSQL server (`POSTGRES_INSTANCES=2`) | free loopback port `5433`; 1 GiB more memory |
| Permanent storage in Moebooru | uploads must be kept permanently (otherwise they live only in a bounded scratch area) | an x86_64 host (the Moebooru image is built for `linux/amd64`); memory limits of about 3.7 GiB in total with Moebooru and both storage workers, so plan on 8 GB of RAM; about 2.5 GB more disk to build Moebooru (Ruby base image and the result). Moebooru publishes no port unless you ask it to. |

## Quick install

One sequence from an empty checkout to a running stack. Run every command from the repository root. Steps marked **(optional)** can be skipped; the default is one local PostgreSQL and one local NATS server, started for you.

### 1. Get the code

```bash
git clone https://github.com/sukanemoero/booeluo.git
cd booeluo
```

Clones the repository; `main` is the stable branch.

### 2. Choose the engine and secrets directory (optional)

Skip this unless you use Docker or want the secrets outside `deploy/secrets/`.

```bash
export CONTAINER_ENGINE=docker                     # Docker instead of Podman
export BOOELUO_SECRETS_DIR=/srv/booeluo/secrets    # absolute path; export it in every shell you run make from
```

Sets both for every later `make` command in this shell. With `BOOELUO_SECRETS_DIR`, read `deploy/secrets/` in the steps below as that directory.

### 3. Set Compose options (optional)

Skip this unless you want your own image tag (recommended) or other ports.

```bash
cp deploy/.env.example deploy/.env
vim deploy/.env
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
cp deploy/config/booeluo.local.example.yaml deploy/config/booeluo.local.yaml
vim deploy/config/booeluo.local.yaml
echo 'BOOELUO_CONFIG_FILE=./config/booeluo.local.yaml' >> deploy/.env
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

Writes random passwords and the two API tokens (`api_admin_token`, `api_client_token`) to `deploy/secrets/`, never overwriting an existing file.

### 7. Plan and run the bootstrap

```bash
make bootstrap-plan
make bootstrap
```

The plan prints what would happen (counts, local servers, role provisioning) and changes nothing; continue only if it shows no `REFUSED` line. The bootstrap starts the local PostgreSQL and NATS, waits until they are healthy, creates the database roles on a new database and ends with `bootstrap complete. Next: make compose-up`.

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

```bash
curl -s http://127.0.0.1:8080/health/ready
# {"status":"ready"}

ADMIN=$(cat deploy/secrets/api_admin_token)
curl -s http://127.0.0.1:8080/v1/system/health -H "Authorization: Bearer $ADMIN" | jq .status
# "ok"
```

Checks that the API is ready and every component is healthy.

```bash
TOKEN=$(cat deploy/secrets/api_client_token)
JOB=$(curl -s -X POST http://127.0.0.1:8080/v1/jobs \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: install-check-1' \
  -d '{"source_key":"images/gradient-4x4.ppm"}' | jq -r .id)
curl -s http://127.0.0.1:8080/v1/jobs/$JOB -H "Authorization: Bearer $TOKEN" | jq .state
```

Submits a first job on the test image `migrate` registers (`images/gradient-4x4.ppm`); after a few seconds the state is `"succeeded"`.

```bash
curl -s -X POST http://127.0.0.1:8080/v1/uploads \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: image/x-portable-pixmap' \
  -H 'Idempotency-Key: install-check-2' \
  --data-binary @testdata/fixtures/images/gradient-4x4.ppm | jq
```

Uploads an image; the body is the raw image, not a multipart form. More requests: [README](../README.md) and [api/openapi.yaml](../api/openapi.yaml).

### 11. Enable permanent storage in Moebooru (optional)

Skip this unless uploads must be kept permanently (needs an x86_64 host; details in [Optional: permanent storage in Moebooru](#optional-permanent-storage-in-moebooru)).

```bash
make booru-plan            # shows the image, the database server, the admin role and the secret files; changes nothing
make booru-secrets-init    # Moebooru passwords and the service API key (add-only)
make booru-image           # builds localhost/booeluo/moebooru:fc5b4e28-b2 (takes a while)
make booru-provision       # creates the database moebooru and its two roles, once
make booru-up              # prepares the database and the accounts, then starts moebooru
make ingestion-up          # starts worker-ingestion: stores uploads in Moebooru
make metadata-up           # starts worker-metadata: reads their metadata back
```

Builds and starts Moebooru and the two storage workers on top of the running stack.

### 12. Stop and start

```bash
make compose-down   # stops and removes the containers; all data volumes are kept
make compose-up     # starts again; migrate reruns safely
```

Stops and restarts the stack without losing data. With rootless Podman, enable the restart service once so containers come back after a reboot: `systemctl --user enable podman-restart.service` ([Rootless Podman](operations.md#rootless-podman)).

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

Without this part, uploads live only in a bounded scratch area. With it, Moebooru (a self-hosted image board) stores each original permanently: `worker-ingestion` uploads and verifies it, and `worker-metadata` reads its tags and other source metadata back. The commands are in [step 11](#11-enable-permanent-storage-in-moebooru-optional), run after the default stack is up. Details:

- `booru-plan` and `booru-provision` pick the database server from the recorded bootstrap: the shared `postgres` with `POSTGRES_INSTANCES=1`, or `postgres-booru` with `POSTGRES_INSTANCES=2`. Either way Moebooru gets its own database, `moebooru`, and its own roles, never the Processing database. For an external server, see [docs/booru.md](booru.md#quick-start-local).
- Moebooru publishes no port. To open it in a local browser, start it with a loopback port: `make booru-up BOOELUO_MOEBOORU_HOST_PORT=3000`, then open `http://127.0.0.1:3000`. The administrator account is `booeluo_admin`, with the password in `deploy/secrets/moebooru_admin_password`. Moebooru does not protect the original files, so keep it off public networks ([Exposure](booru.md#exposure)).
- Store an upload by choosing the storage plan:

  ```bash
  curl -s -X POST 'http://127.0.0.1:8080/v1/uploads?plan=p1-storage-v2' \
    -H "Authorization: Bearer $TOKEN" -H 'Content-Type: image/png' \
    -H 'Idempotency-Key: store-1' --data-binary @my-image.png | jq
  ```

  `GET /v1/jobs/<id>` then shows the Moebooru post (`storage`) and the metadata state (`metadata`).
- `make ingestion-down`, `make metadata-down` and `make booru-down` stop these parts again. Their data stays.

How storage, retries and reconciliation work: [Storage ingestion](operations.md#storage-ingestion), [Source metadata](operations.md#source-metadata) and [docs/booru.md](booru.md).

## Upgrades and backups

- **Upgrading an existing P0 installation:** follow [Upgrading from P0](operations.md#upgrading-from-p0) step by step. Do not run the [Quick install](#quick-install) over it.
- **Backups:** `make backup` and `make restore`; see [Backup and restore](operations.md#backup-and-restore). Back up before every upgrade or topology change.

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| `address already in use` / `port is already allocated` | Another service holds 8080, 5432, 4222 or 5433. Find it with `ss -ltnp`, or choose other ports in `deploy/.env` (`BOOELUO_API_HOST_PORT`, `BOOELUO_POSTGRES_HOST_PORT`, `BOOELUO_NATS_HOST_PORT`, `BOOELUO_BOORU_POSTGRES_HOST_PORT`). |
| `unknown command "compose"`, or errors about `depends_on` / `required` | No supported compose provider. Install Docker Compose v2.20.2 or later. `podman compose version` must show it as the external provider. |
| `make compose-up` hangs and then times out (rootless Podman) | Health checks are not running, because there is no systemd user session. Log in normally, not through `su` or `sudo -u`, and check that `XDG_RUNTIME_DIR` is `/run/user/<uid>` ([Rootless Podman](operations.md#rootless-podman)). |
| `bootstrap: refused; nothing was changed` | Run `make bootstrap-plan` with the same arguments and read the `REFUSED` lines. Common cases: counts that differ from the recorded ones (use the recorded counts, or follow [the topology change steps](#what-the-bootstrap-records-and-changing-it-later)), an external host still named `postgres`/`nats` (set `BOOELUO_POSTGRES_HOST` / `BOOELUO_NATS_URL`), two servers on the same port. |
| `processing-db-preflight: the Processing database roles are not provisioned` | The roles were never created on this database (an older volume or an external server). Run `make processing-db-provision`. For a P0 installation, follow [Upgrading from P0](operations.md#upgrading-from-p0) instead. |
| `migrate` fails on a new database | `make compose-up` ran without `make bootstrap`. Run `make bootstrap`, or `make processing-db-provision` while `postgres` is running, then `make compose-up` again. |
| `/health/ready` is `not_ready`, or `/v1/system/health` is not `ok` | The response names the failing checks (`postgres`, `schema`, `nats`, `jetstream`, ...). Look at the logs: `podman compose -f deploy/compose.yaml logs --tail 50 <service>`. The meaning of every check is in [Health and metrics](operations.md#health-and-metrics). A storage-only stack without `worker-embedding` is reported as `failing`. That is expected; see [System health view](operations.md#system-health-view). |
| `ingestion: .../moebooru_service_api_key is missing` | Run `make booru-secrets-init`, then `make booru-up` before `make ingestion-up`. |

## Uninstall

Stopping is always safe and keeps every volume:

```bash
make metadata-down ingestion-down booru-down   # only if you installed Moebooru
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

- [README](../README.md): what booeluo does, more API examples.
- [operations.md](operations.md): services, health and metrics, recovery, backup and restore, upgrades, known limits.
- [configuration.md](configuration.md): every setting, secrets, TLS, external services.
- [booru.md](booru.md): the Moebooru deployment in detail.
- [security.md](security.md): security model and accepted risks.
- [architecture.md](architecture.md): how jobs flow through the system.
