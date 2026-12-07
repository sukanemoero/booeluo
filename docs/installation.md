# Installation

Install a personal image library, open it in your browser, and start uploading images. You do not need to run developer tests or create an AI account to use the basic library.

> This guide is for a new installation on one Linux computer. The browser setup uses the current API and UI with an explicit local HTTPS configuration. It has not yet passed a complete fresh-machine installation run. If you already have a library, read [upgrade and backup instructions](#upgrades-and-backups) first.

## What you will get

The recommended setup includes permanent image storage, a browser interface, upload verification, automatic background processing and native metadata. PostgreSQL, NATS and Moebooru run in containers on the same computer. AI is off; real AI deployment is not yet a completed installation option.

| Setting | Recommended choice | Do I need to change it? |
|---|---|---|
| Container engine | Podman (or Docker) | Only for Docker |
| PostgreSQL | One bundled server, separate databases | No |
| NATS | Bundled | No |
| Permanent image storage | Bundled Moebooru | No |
| Browser address | https://127.0.0.1:8080 | Only if the port is occupied |
| User credentials | Generated automatically | No |
| AI provider | Disabled | Leave off for now |
| Image storage location | Persistent container volumes | No |

The steps below cover the normal browser-based installation. If you prefer to manage the server entirely through the API, see [headless installation](#headless-installation). For external servers or a different database layout, read [Bootstrap choices](#bootstrap-choices) before initializing.

## What you need

- An x86_64 Linux computer, around 8 GB of RAM or more, and free disk space for containers and your image collection.
- Podman or Docker with Docker Compose v2.20.2 or later as the Compose provider. Install using the [Podman](https://podman.io/docs/installation), [Docker](https://docs.docker.com/engine/install/) and [Compose](https://docs.docker.com/compose/install/) instructions for your Linux distribution.
- Git, GNU Make, Bash 4+, curl and a text editor.
- Node.js 24, pnpm 10 and [mkcert](https://github.com/FiloSottile/mkcert#installation) for building the browser interface and creating local trusted HTTPS certificates.

You do not need Go, a separate database installation, Python or a provider key for this installation. Use your regular Linux account; do not mix rootless Podman and sudo. Podman needs a normal logged-in systemd user session.

## Quick install

### Step 1: Download booeluo

Open a terminal:

```bash
git clone --branch dev https://github.com/sukanemoero/booeluo.git
cd booeluo
```

Run every following command from this directory. Use the same terminal and container engine throughout. If you already cloned the project, enter that directory instead of cloning again.

Podman is the default. **Only if using Docker**, run:

```bash
export CONTAINER_ENGINE=docker
```

Repeat that export when opening a new terminal later.

### Step 2: Choose your settings

Copy the ready-made local library configuration. There is no need to manually construct a YAML file.

```bash
(
  set -eu
  for file in deploy/.env deploy/config/booeluo.local.yaml deploy/compose.override.yaml; do
    if [ -e "$file" ]; then
      echo "STOP: $file already exists. Keep it and review the settings before proceeding."
      exit 1
    fi
  done
  cp deploy/library.env.example deploy/.env
  cp deploy/config/booeluo.library.example.yaml deploy/config/booeluo.local.yaml
  cp deploy/compose.library.example.yaml deploy/compose.override.yaml
)
```

**For a normal installation you can keep all three files unchanged.** These are local, Git-ignored files.

If you want to change something, use this map:

| I want to change... | Open this file | Setting |
|---|---|---|
| Browser port | `deploy/.env` | `BOOELUO_API_HOST_PORT` |
| PostgreSQL or NATS host port | `deploy/.env` | `BOOELUO_POSTGRES_HOST_PORT` or `BOOELUO_NATS_HOST_PORT` |
| Local HTTPS certificate location | `deploy/.env` | `BOOELUO_UI_TLS_DIR` |
| Admin access through Web UI | `deploy/config/booeluo.local.yaml` | `api.session.allow_admin` (false by default) |
| AI connection and models | [AI settings](#ai-and-deployment-limits) | Not ready for normal deployment |

For example, to change the browser port to 8090:

```bash
nano deploy/.env
```

Change the existing line to:

```dotenv
BOOELUO_API_HOST_PORT=8090
```

Save with Ctrl+O, Enter, then exit with Ctrl+X in nano. Open https://127.0.0.1:8090 instead of port 8080 throughout the rest of the guide. Leave all other lines unchanged. The internal container port stays 8080.

See [Configuration](configuration.md#where-to-change-settings) for more settings. Do not change the shared internal hostname `postgres` to `localhost` when using the bundled database.

### Step 3: Prepare the browser interface

Use Node.js and pnpm to build the interface:

```bash
make web-install && make web-build
```

Then create a trusted local HTTPS certificate on the computer where you will open the browser:

```bash
mkcert -install
mkdir -p "$HOME/.local/share/booeluo-private/ui-tls"
chmod 700 "$HOME/.local/share/booeluo-private"
chmod 755 "$HOME/.local/share/booeluo-private/ui-tls"
```

If the two certificate files do not already exist, create them once:

```bash
(
  set -eu
  tls_dir="$HOME/.local/share/booeluo-private/ui-tls"
  if [ -e "$tls_dir/tls.crt" ] || [ -e "$tls_dir/tls.key" ]; then
    if [ -s "$tls_dir/tls.crt" ] && [ -s "$tls_dir/tls.key" ]; then
      echo "Using existing certificate and key."
    else
      echo "STOP: incomplete TLS credentials. Restore the missing file or create a new pair deliberately."
      exit 1
    fi
  else
    mkcert -cert-file "$tls_dir/tls.crt" -key-file "$tls_dir/tls.key" 127.0.0.1 localhost
  fi
  chmod 644 "$tls_dir/tls.crt" "$tls_dir/tls.key"
)
```

The private parent directory protects the files on the host; the API container needs read access through its read-only mount. If you changed `BOOELUO_UI_TLS_DIR`, use that same path here. Do not share the certificate private key or mkcert's CA private key.

HTTPS is required for the secure browser session in this configuration. If the browser does not trust the certificate, complete the local trust setup rather than bypassing the warning. See [Web UI help](ui-development.md#local-web-ui-step-by-step) for details.

### Step 4: Initialize and start the library

Create the local credentials:

```bash
make secrets-init && make booru-secrets-init
```

These commands create missing secret files, never reset existing passwords.

Review the installation plan:

```bash
make bootstrap-plan
```

It should show one bundled PostgreSQL server, one bundled NATS server, and no `REFUSED` messages. If it reports an existing installation, missing credentials, or a conflicting topology, stop and read the message; do not delete volumes.

Initialize the data services, then start the backend:

```bash
make bootstrap && make compose-up
```

Install permanent storage and start the image-processing services:

```bash
make booru-image && make booru-provision && make booru-up
```

```bash
make ingestion-up && make metadata-up
```

The first installation downloads and builds container images. ClamAV also needs current scanner signatures. These commands wait for their services to become ready. If one fails, stop and consult [Troubleshooting](#troubleshooting). The native Moebooru HTTP interface is private to the container network by default; the booeluo UI is the normal user interface.

### Step 5: Sign in

Open **<https://127.0.0.1:8080>** in the browser on this computer.

Get your login token in your own terminal:

```bash
cat deploy/secrets/api_client_token
```

Paste the token into the booeluo login form. It acts as a password; do not send it to anyone else.

You should see the Library and Upload pages. The library is empty until you add an image. An administrator token also exists in `deploy/secrets/api_admin_token`, but administrator browser sessions are disabled in the default configuration. Use the client token for everyday access.

If the page does not load, you can confirm the server is ready:

```bash
curl --cacert "$(mkcert -CAROOT)/rootCA.pem" -fsS https://127.0.0.1:8080/health/ready
```

A ready response confirms the server has started. This is an optional startup check, not a test suite.

### Step 6: Add your first image

1. Open **Upload**.
2. Set **Processing plan** to **Store + source metadata, no AI (p1-storage-v2)** before adding files.
3. Leave the external AI transfer checkbox unchecked.
4. Add a small PNG or JPEG from your own collection. The default size limit is 16 MiB per image.
5. Wait until the upload and background storage/metadata work have completed, then open Library and find the image.

The UI currently defaults to the full-analysis plan, even when AI has not been configured. Select the storage-only plan as described above; the setting is remembered by the browser. No external model is needed. Do not keep retrying with a new upload if the original is still processing.

**Installation is finished when you can sign in and see your stored image.** Normal users do not need to run Go tests, mock-provider jobs, integration tests, or acceptance suites.

## AI and deployment limits

You do not need to set up AI before using the library. The existing implementation has AI adapters and semantic processing, but the standard container deployment does not yet include the working provider budget-ledger runtime and all required mounts. Filling in an API key is not enough to enable it safely.

| AI setting | Location |
|---|---|
| Enable a provider connection | `providers.config_file` in `deploy/config/booeluo.local.yaml`; keep empty for now |
| Connection, models, routing and cost estimates | [providers.example.yaml](../deploy/config/providers.example.yaml) (reference, not an enabled configuration) |
| API key | A separate secret file, never a YAML value |
| Runtime, budget guard and approved profiles | [AI configuration reference](configuration.md#ai-provider-and-writeback-status) |

The full analysis plans require extra services and valid provider configuration. Automatic AI tag writeback is disabled. Do not disable safety gates or enable sending by changing the production flag.

## Daily use

Use the same directory and engine. To start an existing library:

```bash
# Docker users: export CONTAINER_ENGINE=docker
make compose-up
make booru-up
make ingestion-up
make metadata-up
```

Open the same browser URL and sign in again if needed. You do not need to repeat the first-time database provisioning, UI build or certificate generation on each startup.

To stop the library without deleting your images:

```bash
make metadata-down
make ingestion-down
make booru-down
make compose-down
```

See [Daily operations](operations.md#daily-operations-step-by-step) for restarts, backup and maintenance.

## Headless installation

If you explicitly do not want the React browser interface, use the default Compose configuration instead of Step 2's library templates. Node.js, pnpm and mkcert are not needed. On a fresh checkout with no local override, run:

```bash
make secrets-init && make booru-secrets-init
make bootstrap-plan
```

If the plan is accepted:

```bash
make bootstrap && make compose-up
make booru-image && make booru-provision && make booru-up
make ingestion-up && make metadata-up
```

The API uses HTTP on 127.0.0.1:8080 in this setup. Use [Booru storage instructions](booru.md#storage-ingestion) and [the API contract](../api/openapi.yaml) to submit uploads; see [the upload example](#optional-permanent-storage-in-moebooru) below. This route is for people who prefer an API client, not the recommended beginner route.

To open the native Moebooru interface on your local computer, explicitly opt in:

```bash
export BOOELUO_MOEBOORU_HOST_PORT=3000
make booru-up
```

Open <http://127.0.0.1:3000> with username `booeluo_admin` and the initial password in `deploy/secrets/moebooru_admin_password`. This is a different login from booeluo. Keep the setting consistent in later Booru commands. Do not expose this port to other hosts; native original-image paths are not fully access-controlled. Use booeluo for uploads so they pass the security gate.

<a id="11-enable-permanent-storage-in-moebooru-optional"></a>

## Optional: permanent storage in Moebooru

Permanent storage is already part of the normal installation. This section preserves the API upload example for headless operators who do not use the Web UI. Choose a PNG you are permitted to upload and place it at `$HOME/my-image.png`:

```bash
TOKEN=$(cat deploy/secrets/api_client_token)
curl -fsS -X POST 'http://127.0.0.1:8080/v1/uploads?plan=p1-storage-v2' \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: image/png' \
  -H 'Idempotency-Key: first-library-image-1' \
  --data-binary @"$HOME/my-image.png"
```

The response includes a job ID. Follow its state with `GET /v1/jobs/{id}`. Use HTTPS and certificate verification instead if you enabled the browser configuration. Keep the same idempotency key for a retry of the same upload; use a new key for a different image.

## Bootstrap choices

These options are for installations that differ from the recommended local configuration. Decide before creating any database volumes.

| Local server count | Meaning |
|---|---|
| `POSTGRES_INSTANCES=1` | Default: one local server, separate Processing and Moebooru databases |
| `POSTGRES_INSTANCES=2` | Two local servers, one for each database |
| `POSTGRES_INSTANCES=0` | Use an existing external PostgreSQL server |
| `NATS_INSTANCES=1` | Default: local NATS |
| `NATS_INSTANCES=0` | Use an existing external NATS server |

For two local PostgreSQL servers, for example:

```bash
make bootstrap-plan POSTGRES_INSTANCES=2
```

If accepted:

```bash
make bootstrap POSTGRES_INSTANCES=2
```

Continue with the other startup commands. These counts are Makefile inputs, not values in `deploy/.env`. Bootstrap records them in `deploy/.bootstrap-state`.

### External PostgreSQL or NATS

External servers require connection settings, credentials, TLS trust and explicit database provisioning. Follow [External services](configuration.md#external-services-and-compose-profiles), [Processing database roles](operations.md#processing-database-roles), and [Booru provisioning](booru.md#database-provisioning-and-privileges) before running bootstrap. Do not copy a placeholder external host or an invented password into a default installation.

Use the intended counts for both the plan and bootstrap. The bootstrap does not provision external database roles. With the administrator credentials configured, an operator can use `make processing-db-provision` followed by `make processing-db-check`, or have the DBA provision them as documented. External Moebooru database selection is a separate setting; see the Booru guide.

### What the bootstrap records, and changing it later

The recorded state identifies the project, server counts, profiles, secret directory and volume names. Keep this file. Subsequent startup uses the recorded topology. A different count or incompatible host is rejected rather than silently moving data. Follow [Bootstrap](operations.md#bootstrap) for deliberate transitions; a topology change is not a data migration.

## Upgrades and backups

Back up an existing library before changing configuration or software versions. Use the [backup and restore procedure](operations.md#backup-and-restore) to protect both databases, image volumes and the separate secret bundle. If upgrading a legacy P0 installation, follow [the migration procedure](operations.md#upgrading-from-p0). Never use the fresh-install sequence to overwrite existing local configuration or credentials.

## Troubleshooting

Start with the first command that failed. If you use the default library configuration, check the running containers with:

```bash
ENGINE=${CONTAINER_ENGINE:-podman}
"$ENGINE" compose -f deploy/compose.yaml -f deploy/compose.override.yaml \
  -f deploy/compose.booru.yaml ps -a
```

For a headless install without an override, omit `-f deploy/compose.override.yaml`. If you publish native Moebooru, include its publish overlay for operations using that setting.

| Problem | What to do |
|---|---|
| A port is already in use | Change the corresponding host port in `deploy/.env` before initialization. |
| Bootstrap says REFUSED | Read the reason and keep the existing data/state files. |
| Container startup fails | Inspect the failing service's logs, not unrelated settings. |
| Browser shows a certificate warning | Check mkcert's trust store, certificate hostname and the configured HTTPS mount. Do not bypass validation. |
| Login fails | Use the client API token, not the native Moebooru password. Check that the UI configuration is selected. |
| Image stays in processing | Confirm ingestion, metadata and ClamAV are running; select the storage-and-metadata plan. |
| AI is unavailable | This is expected in the basic library setup. See [AI and deployment limits](#ai-and-deployment-limits). |

For more detail, see [Operations](operations.md#health-and-metrics) and [Web UI help](ui-development.md#local-web-ui-step-by-step). Remove secrets and personal data from any logs before sharing them.

## Uninstall

To stop and keep your data, use the commands in [Daily use](#daily-use). Removing volumes permanently deletes stored data. If you deliberately want to remove the library, first verify your backups and follow the volume-removal instructions in [Operations](operations.md#recovery). Do not use a volume prune or delete the secret directory as a troubleshooting step.
