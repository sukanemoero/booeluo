# Installation

This guide takes you from an empty machine to a running booeluo stack with Compose. It covers the default installation (one local PostgreSQL and one local NATS server, both started for you), external PostgreSQL or NATS servers, and the optional permanent image storage in Moebooru. Reference material lives elsewhere: [operations.md](operations.md) (how the stack runs, backups, upgrades) and [configuration.md](configuration.md) (every setting).

- [What you will get](#what-you-will-get)
- [Before you start](#before-you-start)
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

## Before you start

### Requirements

| What | Version / amount | How to check |
|---|---|---|
| Operating system | Linux. The stack is tested with rootless Podman. The Moebooru image is built for `linux/amd64`, so an x86_64 host is needed for the optional storage. | `uname -sm` |
| Container engine | Podman with `podman compose`, or Docker | `podman --version` / `docker --version` |
| Compose provider | Docker Compose **v2.20.2 or later**. `podman compose` hands off to an installed provider, and that provider must be Docker Compose. | `podman compose version` (the line `Executing external compose provider ".../docker-compose"` and a Docker Compose version) / `docker compose version` |
| Rootless Podman only | a normal logged-in systemd user session, which health checks and container name resolution need | `echo $XDG_RUNTIME_DIR` prints `/run/user/<uid>` |
| GNU make, bash, git | any current version (`deploy/bootstrap.sh` needs bash 4 or later) | `make --version`, `bash --version`, `git --version` |
| curl, jq | for the checks below (jq is optional) | `curl --version`, `jq --version` |
| Memory | The containers' memory limits add up to about 2.2 GiB for the default stack and about 3.7 GiB with Moebooru and both storage workers. A second PostgreSQL server adds 1 GiB. Plan on 4 GB of RAM, or 8 GB with Moebooru. | `free -h` |
| Disk | Approximate sizes: about 1.5 GB of base images for the default stack (the Go build image and PostgreSQL), plus about 2.5 GB to build Moebooru (Ruby base image and the result), plus your data. | `df -h` |
| Free loopback ports | `8080` (API), `5432` (PostgreSQL), `4222` (NATS); `5433` only with a second PostgreSQL server. Moebooru publishes no port unless you ask it to. | `ss -ltn` |

You do not need Go or openssl. The images are built inside containers, and the secrets are generated from `/dev/urandom`.

To use Docker instead of Podman, add `CONTAINER_ENGINE=docker` to every `make` command, or run `export CONTAINER_ENGINE=docker` once in your shell.

### Decide before you install

1. **Where the secrets live.** By default the passwords and API tokens go into `deploy/secrets/` in the checkout. That directory is git-ignored, private to your user, and existing files are never overwritten. To keep them elsewhere, export an absolute path in your shell before every `make` command, for example `export BOOELUO_SECRETS_DIR=/srv/booeluo/secrets`. Do not set it in `deploy/.env`: make does not read that file.
2. **The image tag.** The role images are built locally as `localhost/booeluo/processing-<role>:<tag>`. The default tag is `0.1.0-p0`, and it has not changed since P0. Pick your own tag, such as `0.2.0-p1`, so that a later version never overwrites the images you would need to roll back.
3. **Local or external servers.** Use the default (one local PostgreSQL and one local NATS server) unless you already run these services. See [Bootstrap choices](#bootstrap-choices).

   ```mermaid
   flowchart TD
     start([Start]) --> pgq{Existing PostgreSQL<br/>with pgvector to use?}
     pgq -->|yes| pg0[POSTGRES_INSTANCES=0]
     pgq -->|no| sep{Moebooru on its own<br/>PostgreSQL server?}
     sep -->|no, or no Moebooru| pg1[POSTGRES_INSTANCES=1 default]
     sep -->|yes| pg2[POSTGRES_INSTANCES=2]
     pg0 --> nq{Existing NATS with<br/>JetStream to use?}
     pg1 --> nq
     pg2 --> nq
     nq -->|yes| n0[NATS_INSTANCES=0]
     nq -->|no| n1[NATS_INSTANCES=1 default]
     n0 --> mb{Permanent storage<br/>in Moebooru?}
     n1 --> mb
     mb -->|yes| booru[Quick install, then the Moebooru section]
     mb -->|no| done([Quick install only])
   ```

4. **For an external server, gather these details first:**
   - **PostgreSQL:** host and port; an existing database (the default name is `booeluo_processing`; provisioning does not create it); the pgvector extension available on the server; an administrator login that can create roles and the `vector` extension and grant on the database (a superuser is simplest) and its password; and, for TLS, the sslmode and CA certificate.
   - **NATS:** the URL (`nats://host:4222`, or `tls://host:4222` for TLS); JetStream enabled; a user (the default is `processing`) and its password; and, for TLS, the CA certificate.
5. **Moebooru, yes or no.** Without it, booeluo processes images but keeps uploads only in a bounded scratch area. To keep originals permanently, plan for the extra memory and disk above.

## Quick install

The default installation: one local PostgreSQL and one local NATS server, started for you. Run every command from the repository root.

### 1. Get the code

```bash
git clone https://github.com/sukanemoero/booeluo.git
cd booeluo
```

`main` is the stable branch.

### 2. Set Compose options (optional)

Compose settings go into `deploy/.env`. The file is git-ignored, and Compose reads it automatically. Start from the template:

```bash
cp deploy/.env.example deploy/.env
```

Uncomment and set what you need. Everything has a default:

| Variable | Default | Meaning |
|---|---|---|
| `BOOELUO_IMAGE_TAG` | `0.1.0-p0` | tag of the locally built role images; set your own (see above) |
| `BOOELUO_API_HOST_PORT` | `8080` | API port on `127.0.0.1` |
| `BOOELUO_POSTGRES_HOST_PORT` | `5432` | local PostgreSQL port on `127.0.0.1` |
| `BOOELUO_NATS_HOST_PORT` | `4222` | local NATS port on `127.0.0.1` |
| `BOOELUO_BOORU_POSTGRES_HOST_PORT` | `5433` | port of the second PostgreSQL server (`POSTGRES_INSTANCES=2` only) |
| `BOOELUO_CONFIG_FILE` | `./config/booeluo.compose.yaml` | application configuration mounted into the roles; to change settings, copy `deploy/config/booeluo.local.example.yaml` to `deploy/config/booeluo.local.yaml` and point this variable at it |
| `BOOELUO_TLS_DIR` | unset | host directory with TLS files, for the TLS overlay ([TLS in Compose](operations.md#tls-in-compose)) |
| `BOOELUO_POSTGRES_HOST`, `BOOELUO_NATS_URL`, ... | from the configuration file | connection to external servers ([Bootstrap choices](#bootstrap-choices)) |

`deploy/.env` holds no secrets, and it does **not** hold `POSTGRES_INSTANCES`, `NATS_INSTANCES` or `BOOELUO_SECRETS_DIR`. Pass those on the `make` command line or export them in your shell. The full list of Compose variables is in [configuration.md](configuration.md#local-compose-files).

### 3. Create the secrets

```bash
make secrets-init
```

This writes random database and broker passwords and the two API tokens (`api_admin_token`, `api_client_token`) to `deploy/secrets/`. It never overwrites an existing file. The later steps also create any secret that is missing, so running this step again is always safe.

### 4. Plan and run the bootstrap

```bash
make bootstrap-plan
```

This prints what the bootstrap would do and changes nothing. Check that:

- `counts` shows `POSTGRES_INSTANCES=1` and `NATS_INSTANCES=1` (source `default`);
- `local servers` lists `postgres` on `127.0.0.1:5432` and `nats` on `127.0.0.1:4222`, each with its volume shown as `absent` (it is created by the apply);
- `role provisioning` says `automatic`;
- there is no `REFUSED` line.

Then apply it:

```bash
make bootstrap
```

The bootstrap starts PostgreSQL and NATS, waits until both are healthy, creates the database roles on the new database, and records the result in `deploy/.bootstrap-state`. It ends with `bootstrap complete. Next: make compose-up`.

### 5. Start the stack

```bash
make compose-up
```

The first run builds the images, which takes a few minutes. Then the command runs `migrate` and starts `api`, `coordinator`, `outbox` and `worker-embedding`. It returns once every service reports healthy, and fails if one does not.

### 6. Check that it works

```bash
curl -s http://127.0.0.1:8080/health/ready
# {"status":"ready"}

ADMIN=$(cat deploy/secrets/api_admin_token)
curl -s http://127.0.0.1:8080/v1/system/health -H "Authorization: Bearer $ADMIN" | jq .status
# "ok"
```

Submit a first job. `migrate` registers a small test image, `images/gradient-4x4.ppm`:

```bash
TOKEN=$(cat deploy/secrets/api_client_token)
JOB=$(curl -s -X POST http://127.0.0.1:8080/v1/jobs \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: install-check-1' \
  -d '{"source_key":"images/gradient-4x4.ppm"}' | jq -r .id)
curl -s http://127.0.0.1:8080/v1/jobs/$JOB -H "Authorization: Bearer $TOKEN" | jq .state
```

After a few seconds the state is `"succeeded"`. Then try an upload. The body is the raw image, not a multipart form:

```bash
curl -s -X POST http://127.0.0.1:8080/v1/uploads \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: image/x-portable-pixmap' \
  -H 'Idempotency-Key: install-check-2' \
  --data-binary @testdata/fixtures/images/gradient-4x4.ppm | jq
```

The [README](../README.md) shows more requests, and [api/openapi.yaml](../api/openapi.yaml) describes the whole API.

### 7. Stop and start

```bash
make compose-down   # stops and removes the containers; all data volumes are kept
make compose-up     # starts again; migrate reruns safely
```

With rootless Podman, containers do not come back after a reboot unless you enable the restart service once: `systemctl --user enable podman-restart.service` ([Rootless Podman](operations.md#rootless-podman)).

## Bootstrap choices

`make bootstrap` decides **how many local servers** run. The counts say nothing about databases, schemas or high availability.

| Setting | Local servers | Processing uses | Moebooru database (optional) |
|---|---|---|---|
| `POSTGRES_INSTANCES=1` (default) | `postgres` | the local `postgres` | database `moebooru` on the same server |
| `POSTGRES_INSTANCES=2` | `postgres` and `postgres-booru` | the local `postgres` | database `moebooru` on `postgres-booru` (separate server, separate administrator) |
| `POSTGRES_INSTANCES=0` | none | your external server (required) | an external server |
| `NATS_INSTANCES=1` (default) | `nats` | the local `nats` | — |
| `NATS_INSTANCES=0` | none | your external NATS with JetStream (required) | — |

Pass the counts on the command line, and use the same values for the plan and the apply:

```bash
make bootstrap-plan POSTGRES_INSTANCES=2
make bootstrap POSTGRES_INSTANCES=2
```

### External PostgreSQL or NATS

1. Point the roles at the external servers. Put these in `deploy/.env` or export them in your shell:

   ```bash
   BOOELUO_POSTGRES_HOST=db.example.internal
   BOOELUO_POSTGRES_PORT=5432
   BOOELUO_POSTGRES_DATABASE=booeluo_processing
   BOOELUO_POSTGRES_SSLMODE=verify-full          # TLS; the default is disable
   BOOELUO_NATS_URL=tls://nats.example.internal:4222
   BOOELUO_NATS_USER=processing
   ```

2. Put the passwords into the secret files **before** `make compose-up`; otherwise it creates random ones that will not match. Write `nats_password` for NATS, and `postgres_password` for the PostgreSQL **administrator**, which only the provisioning step uses (set `BOOELUO_POSTGRES_ADMIN_USER` if its name is not `booeluo_processing`).
3. Run the plan and the bootstrap with the external count. The bootstrap starts only the remaining local servers and never contacts external ones:

   ```bash
   make bootstrap-plan POSTGRES_INSTANCES=0 NATS_INSTANCES=0
   make bootstrap POSTGRES_INSTANCES=0 NATS_INSTANCES=0
   ```

4. With external PostgreSQL, create the booeluo database roles once. This logs in as the administrator, creates the migration and runtime roles with their own new passwords (`postgres_migrator_password`, `postgres_app_password`), installs pgvector, grants the privileges and verifies the result:

   ```bash
   make processing-db-provision
   make processing-db-check
   ```

   Alternatively, a DBA applies the equivalent of [deploy/postgres/provision.sql](../deploy/postgres/provision.sql) (details in [Processing database roles](operations.md#processing-database-roles)).
5. `make compose-up`, then check the result as in [step 6](#6-check-that-it-works).

TLS: the roles need the CA and any client certificates inside their containers. Mount them with a TLS directory in `deploy/compose.override.yaml` (copy [deploy/compose.override.example.yaml](../deploy/compose.override.example.yaml)). The Makefile includes that file in every command. The alternative is the overlay `deploy/compose.tls.yaml`; both are described in [TLS in Compose](operations.md#tls-in-compose), and the settings themselves in [configuration.md](configuration.md#tls). `make processing-db-provision` passes only the sslmode to its container, not a CA file. If the server requires verification against a private CA, run [deploy/postgres/provision.sh](../deploy/postgres/provision.sh) from a host with `psql` and the standard `PGSSLROOTCERT`, or ask your DBA.

### What the bootstrap records, and changing it later

- The bootstrap writes `deploy/.bootstrap-state` (git-ignored): the Compose project, the counts, the profiles, the secrets directory and the volume names. `make compose-up` and `make compose-down` use the recorded profiles from then on, and `compose-up` first checks that your environment still matches them.
- Running `make bootstrap` again with the same counts changes nothing: secrets are kept, running servers and volumes are left alone.
- A **different** count is refused, and nothing changes. The same happens with a missing volume, ports that collide, or hosts that contradict the counts. The plan lists every reason under `REFUSED`.
- To change the topology on purpose, stop the stack first (`make compose-down`), make a backup, then run `make bootstrap BOOTSTRAP_TRANSITION=1 POSTGRES_INSTANCES=...`. This only records the new topology and starts new servers. It never moves or deletes data.

Every rule is listed in [Bootstrap](operations.md#bootstrap).

## Optional: permanent storage in Moebooru

Without this part, uploads live only in a bounded scratch area. With it, Moebooru (a self-hosted image board) stores each original permanently: `worker-ingestion` uploads and verifies it, and `worker-metadata` reads its tags and other source metadata back. Install the default stack first, then:

```bash
make booru-plan            # shows the image, the database server, the admin role and the secret files; changes nothing
make booru-secrets-init    # Moebooru passwords and the service API key (add-only)
make booru-image           # builds localhost/booeluo/moebooru:fc5b4e28-b2 (takes a while)
make booru-provision       # creates the database moebooru and its two roles, once
make booru-up              # prepares the database and the accounts, then starts moebooru
make ingestion-up          # starts worker-ingestion: stores uploads in Moebooru
make metadata-up           # starts worker-metadata: reads their metadata back
```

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

- **Upgrading an existing P0 installation:** follow [Upgrading from P0](operations.md#upgrading-from-p0) step by step. Do not run the quick install over it.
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
