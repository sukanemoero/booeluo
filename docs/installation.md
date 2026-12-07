# Installation

Install a personal image library on one Linux computer, open it in your browser and store your first image. The guide is ordered the way the work is done: first you create and review the configuration, then you start the services.

AI is optional and off by default. A library without AI stores, verifies and browses images and needs no account anywhere. You can enable AI later without reinstalling ([AI providers](#ai-providers)).

> This guide is for a new installation. If you already have a library, read [Upgrades and backups](#upgrades-and-backups) first and never overwrite existing local files with the templates. The browser setup has not yet passed a complete installation run on a fresh machine, and the AI configuration described here was verified with mock providers only, not against a paid provider ([acceptance.md](acceptance.md#ai-provider-configuration-2026-12-08)).

Each step is marked **Required** or **Optional**. Optional steps can be skipped on a first installation.

| Section | What you do |
|---|---|
| [1. Requirements](#1-requirements) | Check the computer and install the tools |
| [2. Download the repository](#2-download-the-repository) | Get the source |
| [3. Create local configuration files](#3-create-local-configuration-files) | Copy the ready-made templates |
| [4. Configuration](#4-configuration) | Review each category; change only what you need |
| [5. Initialize and start services](#5-initialize-and-start-services) | Create credentials, databases and containers |
| [6. Sign in and start using the library](#6-sign-in-and-start-using-the-library) | Readiness check and first upload |
| [7. Daily startup, shutdown, and maintenance](#7-daily-startup-shutdown-and-maintenance) | Start, stop, change settings, back up |
| [8. Troubleshooting](#8-troubleshooting) | Common problems |

## 1. Requirements

**Required.**

- An x86_64 Linux computer with about 8 GB of RAM or more and free disk space for the container images and your image collection.
- Podman or Docker, with Docker Compose v2.20.2 or later as the Compose provider. Install them with the instructions for your distribution: [Podman](https://podman.io/docs/installation), [Docker](https://docs.docker.com/engine/install/), [Compose](https://docs.docker.com/compose/install/).
- Git, GNU Make, Bash 4 or later, curl and a text editor.
- For the browser interface: Node.js 24, pnpm 10 and [mkcert](https://github.com/FiloSottile/mkcert#installation). They build the interface and create a locally trusted HTTPS certificate. A [headless installation](#headless-installation) does not need them.

You do not need Go, Python, a separately installed database or an AI provider account. Use your regular Linux account; do not mix rootless Podman with `sudo`. Podman needs a normal logged-in systemd user session.

**Optional, only for AI:** an account and API key at an AI provider (the reviewed template uses [OpenRouter](https://openrouter.ai/)), or your own OpenAI-compatible endpoint. AI calls can cost money; the budget limit in the provider file caps what booeluo will spend ([Budget limits](#budget-limits)).

## 2. Download the repository

**Required.**

```bash
git clone --branch dev https://github.com/sukanemoero/booeluo.git
cd booeluo
```

Run every later command from this directory, in the same terminal and with the same container engine. If you already cloned the project, enter that directory instead of cloning again.

Podman is the default. **Only if you use Docker**, run this in every new terminal before any `make` command:

```bash
export CONTAINER_ENGINE=docker
```

## 3. Create local configuration files

<a id="step-2-choose-your-settings"></a>

**Required.** Copy the three ready-made templates of the personal library. The block refuses to overwrite files that already exist.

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

Expected result: no output, and three new files. All three are local and git-ignored, and none contains a password.

| File | Holds | Created from |
|---|---|---|
| `deploy/.env` | Host-side choices: published ports, which application file to mount, the certificate directory, the AI switch | `deploy/library.env.example` |
| `deploy/config/booeluo.local.yaml` | Application settings of every service: login policy, upload limits, service connections | `deploy/config/booeluo.library.example.yaml` |
| `deploy/compose.override.yaml` | Extra container mounts: the built browser interface, the certificate, the Moebooru service key for the API | `deploy/compose.library.example.yaml` |

Two more local files exist only when you enable AI ([AI providers](#ai-providers)): `deploy/config/providers.yaml` (the provider file) and key files under `deploy/secrets/ai/`. Passwords and tokens are separate files under `deploy/secrets/`, generated in [section 5](#5-initialize-and-start-services).

**For a normal installation you can keep all three files unchanged** and continue with [section 5](#5-initialize-and-start-services). Section 4 explains every category in case you want to change something first.

## 4. Configuration

Each subsection says which file to edit, what can be set, the default, when you would change it, a complete example and what to do after a change. The full reference of every key is [configuration.md](configuration.md).

Two rules apply everywhere:

- **Change settings before the first start where you can.** After the first start, apply a change as described in [Apply a setting change](#apply-a-setting-change).
- **Never put a password, token or API key into these files.** Secrets are separate files.

### Environment variables

**Optional.** File: `deploy/.env`. Compose reads it automatically, and the Makefile reads the three AI variables from it. A variable exported in your shell overrides the same variable in the file.

| Variable | Default in the library template | Change it when |
|---|---|---|
| `BOOELUO_CONFIG_FILE` | `./config/booeluo.local.yaml` | you keep the application file elsewhere (relative paths are relative to `deploy/`) |
| `BOOELUO_API_HOST_PORT` | `8080` | port 8080 is already in use on this computer |
| `BOOELUO_POSTGRES_HOST_PORT` | `5432` | port 5432 is in use |
| `BOOELUO_NATS_HOST_PORT` | `4222` | port 4222 is in use |
| `BOOELUO_UI_TLS_DIR` | `${HOME}/.local/share/booeluo-private/ui-tls` | you store the browser certificate elsewhere |
| `BOOELUO_AI_ENABLED` | not set (`false`) | you enable AI; only `true` or `false` is accepted |
| `BOOELUO_AI_CONFIG_FILE` | not set (`./config/providers.yaml`) | the provider file has another name or place |
| `BOOELUO_AI_SECRETS_DIR` | not set (`./secrets/ai`) | provider key files live in another directory |

All ports are published on `127.0.0.1` only. Other Compose-level variables are listed in [deploy/.env.example](../deploy/.env.example) and in [configuration.md](configuration.md#local-compose-files).

Example: use port 8090 for the browser. Open the file (`nano deploy/.env`) and change the existing line to:

```dotenv
BOOELUO_API_HOST_PORT=8090
```

Then open `https://127.0.0.1:8090` wherever this guide says port 8080. The port inside the container stays 8080.

After a change: before the first start nothing else is needed. Later, run `make compose-up` again; Compose recreates the containers whose settings changed.

Not in this file: `POSTGRES_INSTANCES`, `NATS_INSTANCES` and `BOOELUO_SECRETS_DIR`. They are given on the `make` command line or exported in the shell ([Bootstrap choices](#bootstrap-choices)).

### PostgreSQL

**Optional.** The default is one bundled PostgreSQL server in a container with two separate databases (one for booeluo's processing data, one for Moebooru). Its passwords are generated for you. Nothing needs to be changed.

| What | Where | Default |
|---|---|---|
| Number of local servers | `make bootstrap POSTGRES_INSTANCES=<n>` | `1` (`2` = one server per database, `0` = an external server) |
| Published host port | `BOOELUO_POSTGRES_HOST_PORT` in `deploy/.env` | `5432` |
| Connection of the services | `postgres:` section of `deploy/config/booeluo.local.yaml` | host `postgres`, database `booeluo_processing`, user `booeluo_app` |
| Passwords | files in `deploy/secrets/` | generated by `make secrets-init` |

Change it when you want a second local server or already run PostgreSQL elsewhere. Do not change the host name `postgres` to `localhost` for the bundled server: the services reach it over the container network.

Example: two local servers. Decide this before the first `make bootstrap`:

```bash
make bootstrap-plan POSTGRES_INSTANCES=2
make bootstrap POSTGRES_INSTANCES=2
```

The counts are recorded in `deploy/.bootstrap-state` and reused by later commands. A later change of the count is refused unless you make it deliberately; it never moves data ([operations.md](operations.md#bootstrap)).

An external PostgreSQL server needs connection settings, credentials, TLS trust and explicitly provisioned database roles. Follow [External PostgreSQL or NATS](#external-postgresql-or-nats) before bootstrapping.

### NATS

**Optional.** NATS JetStream delivers background work between the services. The default is one bundled server in a container; its password is generated. Nothing needs to be changed.

| What | Where | Default |
|---|---|---|
| Local server | `make bootstrap NATS_INSTANCES=<n>` | `1` (`0` = an external server) |
| Published host port | `BOOELUO_NATS_HOST_PORT` in `deploy/.env` | `4222` |
| Connection of the services | `nats:` section of `deploy/config/booeluo.local.yaml` | `nats://nats:4222`, user `processing` |

Example: use an external server. Start without the bundled one and point the services at yours (the password goes into `deploy/secrets/nats_password`):

```bash
make bootstrap-plan NATS_INSTANCES=0
BOOELUO_NATS_URL=tls://nats.internal:4222 make bootstrap NATS_INSTANCES=0
```

See [External PostgreSQL or NATS](#external-postgresql-or-nats) for the remaining steps. NATS holds no durable job state: PostgreSQL does, and the streams are re-created by the one-shot `migrate` step.

### TLS

<a id="step-3-prepare-the-browser-interface"></a>

**Required for the browser interface, optional otherwise.** The library template serves the API and the interface over HTTPS, because the browser session cookie is a secure cookie. You create a certificate that your own browser trusts with mkcert.

| What | Where | Default |
|---|---|---|
| Certificate directory on the host | `BOOELUO_UI_TLS_DIR` in `deploy/.env` | `$HOME/.local/share/booeluo-private/ui-tls` |
| Certificate and key used by the API | `api.tls.cert_file`, `api.tls.key_file` in `deploy/config/booeluo.local.yaml` | `/run/booeluo-ui-tls/tls.crt`, `/run/booeluo-ui-tls/tls.key` (the mounted directory) |

Create the directory and the certificate once, on the computer where you will open the browser:

```bash
mkcert -install
mkdir -p "$HOME/.local/share/booeluo-private/ui-tls"
chmod 700 "$HOME/.local/share/booeluo-private"
chmod 755 "$HOME/.local/share/booeluo-private/ui-tls"
```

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

Expected result: `tls.crt` and `tls.key` in that directory. The private parent directory protects them on the host; the API container reads them through a read-only mount and needs mode 0644. If you changed `BOOELUO_UI_TLS_DIR`, use that path in both blocks. Do not share the certificate key or mkcert's CA key.

Change it when you use another certificate (keep the file names `tls.crt` and `tls.key`, or change the two `api.tls` paths). After replacing a certificate, recreate the API ([Apply a setting change](#apply-a-setting-change)).

TLS towards an external PostgreSQL or NATS server, and TLS for AI provider connections, are separate settings: see [configuration.md](configuration.md#tls). The bundled servers talk to the services without TLS inside the private container network.

### Moebooru

**Optional.** Moebooru is the bundled image board that permanently stores your original images. It runs in containers and uses its own database. Its accounts and keys are generated. Nothing needs to be changed.

| What | Where | Default |
|---|---|---|
| Connection of the services | `booru:` section of `deploy/config/booeluo.local.yaml` | `http://moebooru:3000`, account `booeluo_service`, instance id `local-moebooru` |
| Browsing through booeluo | `api.booru.enabled`, `api.booru.edits` in the same file | enabled, edits `off` |
| Native Moebooru web interface | `BOOELUO_MOEBOORU_HOST_PORT`, exported in the shell | not published |
| Credentials | files in `deploy/secrets/` | generated by `make booru-secrets-init` |

Never change `booru.instance_id` after images were stored: stored post identities are scoped by it.

Example: open the native Moebooru interface on this computer. Export the port in every terminal in which you run a `booru-*` command, then start Moebooru:

```bash
export BOOELUO_MOEBOORU_HOST_PORT=3000
make booru-up
```

Open <http://127.0.0.1:3000> and sign in as `booeluo_admin` with the password in `deploy/secrets/moebooru_admin_password`. This login is separate from booeluo's. Do not expose the port to other hosts: Moebooru serves original images without access control. Upload through booeluo so every image passes the security checks. Details: [booru.md](booru.md).

### AI providers

**Optional. Default: disabled, nothing to do.** With AI disabled, nothing AI-related is mounted, started or required, the upload page offers the storage plans, and image-to-image search over stored data keeps working where vectors exist. This is the complete "AI disabled" configuration:

```dotenv
# deploy/.env: leave the line out, or set it explicitly
BOOELUO_AI_ENABLED=false
```

With AI enabled, booeluo sends a reduced copy of an image to the configured model provider to describe it, embed it for similarity and text search, find regions and compare related images. Three safeguards stay in force when AI is on:

- an image is sent only when its owner approved external transfer for it (the checkbox on the upload page, or the approval API);
- every call is reserved against a spending cap before it is sent ([Budget limits](#budget-limits));
- automatic tag writeback to Moebooru stays disabled.

AI needs three things: a **provider file** that says which endpoints and models to use, a **key file** per endpoint that needs a key, and the **switch** in `deploy/.env`.

| What | File | Default |
|---|---|---|
| Switch | `BOOELUO_AI_ENABLED` in `deploy/.env` | `false` |
| Provider file | `deploy/config/providers.yaml` (other path: `BOOELUO_AI_CONFIG_FILE`) | does not exist; copy a template |
| Key files | `deploy/secrets/ai/<name>` (other directory: `BOOELUO_AI_SECRETS_DIR`) | directory created by `make secrets-init`, no key file |

Three templates are provided. Each is a complete, valid provider file.

| Template | What it configures |
|---|---|
| [providers.example.yaml](../deploy/config/providers.example.yaml) | OpenRouter for every capability, with the reviewed models. The recommended start. |
| [providers.mixed.example.yaml](../deploy/config/providers.mixed.example.yaml) | OpenRouter for vision, embedding, regions and compare; a second OpenAI-compatible endpoint for the text reranker; both draw from one budget. |
| [providers.selfhosted.example.yaml](../deploy/config/providers.selfhosted.example.yaml) | One local Ollama endpoint without a key for vision, regions and compare. Read the limits below before using it. |

#### Complete example: enable AI with OpenRouter

Do this after the library works without AI ([section 6](#6-sign-in-and-start-using-the-library)), or as part of a first installation before `make compose-up` in [section 5](#5-initialize-and-start-services).

1. Create the provider file from the template. The template works unchanged; edit only the budget cap if you want another limit.

   ```bash
   cp deploy/config/providers.example.yaml deploy/config/providers.yaml
   ```

2. Create the credentials directory and the Moebooru service key if they do not exist yet. Both commands only add missing files.

   ```bash
   make secrets-init && make booru-secrets-init
   ```

3. Put your OpenRouter API key into the key file. Open the file in an editor, paste the key as a single line, save, and make it readable for the containers:

   ```bash
   nano deploy/secrets/ai/openrouter_api_key
   chmod 644 deploy/secrets/ai/openrouter_api_key
   ```

   The file name must equal `api_key_file` of the connection in the provider file (`openrouter_api_key` in the template). The directory `deploy/secrets` is private to your user (mode 0700), which protects the file on the host.

4. Turn the switch on in `deploy/.env`:

   ```dotenv
   BOOELUO_AI_ENABLED=true
   ```

5. Validate the provider file. This reads no key, contacts no provider and needs no database:

   ```bash
   make ai-check
   ```

   Expected result: a JSON summary that begins with `"ok": true` and lists the connection `openrouter`, five profiles, the vector space `p2-visual-gemini2-1536-v1` and the budget account `default` with `cap_usd` `5.00`. On an error, every problem is listed with the path of the setting, for example `connections.openrouter.billing: is required; ...`; fix the file and run the command again.

6. Start or update the services:

   ```bash
   make compose-up
   make booru-up
   make ingestion-up
   make metadata-up
   ```

   `make compose-up` first checks that the provider file, the key directory and the Moebooru service key exist, then registers the profiles, the vector space and the budget account in the database, and starts two more services, `worker-attributes` and `worker-vision`. The three other commands start the storage chain, which the AI plans use to store the image before analysing it; skip them if those services already run.

7. Check the result:

   ```bash
   make ai-status
   ```

   Expected result: the account `default` with `"cap_usd": "5.000000000"`, `"settled_usd": "0.000000000"` and an empty `unknown_reservations` list. In the browser, the upload page now offers the analysis plans as available.

Restart or extra initialization: none beyond the commands above. After a later change to the provider file or a key file, run `make ai-check` and then `make ai-up` ([Apply a setting change](#apply-a-setting-change)).

#### Mixed-provider example

Use [providers.mixed.example.yaml](../deploy/config/providers.mixed.example.yaml) when one capability should use another endpoint. The template keeps OpenRouter for four capabilities and sends text reranking to a second endpoint:

```bash
cp deploy/config/providers.mixed.example.yaml deploy/config/providers.yaml
nano deploy/config/providers.yaml          # set connections.reranker.base_url, profiles.rerank.model and its prices
nano deploy/secrets/ai/openrouter_api_key  # one line: the OpenRouter key
nano deploy/secrets/ai/reranker_api_key    # one line: the key of the second endpoint
chmod 644 deploy/secrets/ai/openrouter_api_key deploy/secrets/ai/reranker_api_key
make ai-check
```

The second connection in the template is a placeholder (`https://rerank.example.internal/v1`, model `example/text-reranker`): replace it with your endpoint before enabling AI. Both connections name the budget account `default`, so their spending counts against one cap. Then continue with steps 4 to 7 of the OpenRouter example.

Different providers per capability are supported for vision, embedding, rerank, regions and compare. One assignment is not possible: a separate, text-only embedding provider for search queries. Text queries are embedded with the same embedding profile as the images, because vectors of different models cannot be compared ([Model selection](#model-selection)).

#### Self-hosted example

[providers.selfhosted.example.yaml](../deploy/config/providers.selfhosted.example.yaml) describes one local Ollama server without a key and without cost (`auth: none`, `billing: free`) for vision, regions and compare:

```bash
cp deploy/config/providers.selfhosted.example.yaml deploy/config/providers.yaml
make ai-check
```

`make ai-check` accepts the template as written. Two limits apply before it can run in the container deployment of this guide, and both need an edit:

- **The endpoint address.** The template uses `http://127.0.0.1:11434/v1`. Inside a container, `127.0.0.1` is the container itself, not your computer, and plain `http` is accepted for loopback addresses only. A model server on the host is therefore not reachable from the bundled containers as written. Give the server an HTTPS address that the containers can reach and trust its certificate with `tls.ca_file`, or run the services with host networking (not provided by the shipped Compose files). The template works as written for services started directly on the host.

  ```yaml
  connections:
    local:
      dialect: openai_compatible
      target: ollama
      base_url: https://models.example.internal/v1
      tls:
        ca_file: models_ca.pem      # deploy/secrets/ai/models_ca.pem
      auth: none
      budget_account: local
      billing: free
      request_timeout: 5m
  ```

- **The missing embedding profile.** The template binds no embedding model, because an Ollama target declares no image embeddings. Without `profiles.embedding`, `worker-embedding` starts but serves no image embedding (it logs a warning), text search is unavailable, and the analysis upload plans, which need vision and embedding together, are refused as unavailable. To use them, add an embedding connection and profile (for example the `openrouter` connection and the `embedding` profile of [providers.example.yaml](../deploy/config/providers.example.yaml), which makes it a mixed configuration) before enabling AI.

A self-hosted connection still needs a budget account in the file; with `billing: free` nothing is reserved from it. Image transfer approval is required for self-hosted endpoints too.

#### Disable AI again

```bash
make ai-down
```

Set `BOOELUO_AI_ENABLED=false` in `deploy/.env`, then:

```bash
make compose-up
```

The provider file, the key files, stored analysis results, vectors and the budget history stay where they are. Uploads that select an AI plan are then refused with the reason "AI is disabled on this server".

### Model selection

**Optional; only with AI.** File: `deploy/config/providers.yaml`, section `profiles`. A profile binds one capability to a connection and a model. Every block is optional; a capability without a block is "not configured".

| Capability | Used for | Model in the reviewed template |
|---|---|---|
| `vision` | caption, tags and classification of an image | `qwen/qwen4-35b-a3b` |
| `embedding` | image vectors, and the vectors of text search queries | `google/gemini-embedding-2`, 1536 dimensions |
| `rerank` | re-ordering text search results (text only) | `nvidia/nemotron-3.5-rerank-8b:free` |
| `regions` | locating regions such as faces and characters | `qwen/qwen4-35b-a3b` |
| `compare` | comparing two related images | `qwen/qwen4-35b-a3b` |

What the upload plans need:

| Plan | Needs |
|---|---|
| `p1-storage-v1`, `p1-storage-v2` (no AI) | nothing |
| `p2-semantic-v2` (analysis) | `vision` and `embedding` |
| `p2-semantic-v3` (full analysis) | `vision`, `embedding`, `regions` and `compare` |
| Text search | `embedding`; `rerank` is optional |

You change it when you want another model. The rule to remember: **a profile id is permanent**. To change a model, its routing or a request parameter, give the block a new `id`. For another embedding model or another number of dimensions, also choose a new `space`. Images already processed keep the profile and vectors they were created with; new uploads use the new profile. Vectors in different spaces are never compared, so images embedded with the old model are not found by searches in the new space until they are processed again.

Example: switch the reranker to the reviewed paid zero-data-retention alternative. Replace the `rerank` block:

```yaml
  rerank:
    id: or-qwen3-rerank-8b-zdr-v1
    connection: openrouter
    model: qwen/qwen3-reranker-8b
    routing:
      only: [fireworks, primeintellect]
      data_collection: deny
      zdr: true
    prices:
      prompt_per_m: "0.20"
      snapshot: openrouter-2026-12-07
```

After a change: `make ai-check`, then `make ai-up`. All fields, allowed ranges and the reviewed ids are in [configuration.md](configuration.md#profiles).

### API keys and authentication

**Required only with AI.** There are two different kinds of credentials; do not confuse them.

**Your own sign-in tokens** are generated by `make secrets-init`:

| File | Use |
|---|---|
| `deploy/secrets/api_client_token` | everyday sign-in in the browser and for API clients |
| `deploy/secrets/api_admin_token` | administrator API access; administrator browser sessions are off unless `api.session.allow_admin` is `true` |

**Provider API keys** authenticate booeluo at a model provider. Each connection in the provider file states how it authenticates:

| Setting in `connections.<name>` | Meaning |
|---|---|
| `auth: api_key` with `api_key_file: <name>` | the key is the single line in the file `deploy/secrets/ai/<name>`. Recommended. |
| `auth: api_key` with `api_key_env: <VARIABLE>` | the key is read from an environment variable of the service. Advanced; see [configuration.md](configuration.md#authentication-and-secret-references). |
| `auth: none` | no credentials are sent. It must be written explicitly; a missing key is an error, never a silent fallback. |

Setting both `api_key_file` and `api_key_env` is an error, and so is a key source together with `auth: none`.

About paths: a relative `api_key_file` such as `openrouter_api_key` is looked up in the key directory, which is `deploy/secrets/ai/` on your computer and `/run/secrets/ai` inside the containers. An absolute path is a path **inside the container**, not on your computer, so a host path such as `/home/you/key.txt` does not work there. Keep relative names.

Key files must contain exactly one non-empty line and be readable by the container user (`chmod 644`). The key directory is mounted only into the three services that call providers (`api`, `worker-vision`, `worker-embedding`).

Example: replace a key.

```bash
nano deploy/secrets/ai/openrouter_api_key
chmod 644 deploy/secrets/ai/openrouter_api_key
make ai-up
```

Keys are read when a service starts, so the restart (`make ai-up`) is required. Replacing a key does not reset the budget.

### Budget limits

**Optional; only with AI.** File: `deploy/config/providers.yaml`, section `budget.accounts`. A budget account is a spending cap in US dollars that booeluo enforces itself, in its own database. Every connection names one account; several connections may share one.

| Setting | Default | Meaning |
|---|---|---|
| `cap_usd` | none (required) | total amount the account may ever spend, as a quoted decimal such as `"5.00"` |
| `max_attempts` | `10000` | total number of provider calls the account may ever admit |
| `max_logical_attempts` | `5` | calls for one job step across its retries |
| `max_concurrent_paid` | `1` | paid calls in flight at the same time (1 to 64) |
| `opening` | none | declares money already spent before this ledger existed; only needed when migrating from an older setup |

How it behaves:

- Before a call is sent, its estimated cost is reserved. If the reservation would exceed the cap, the call is not sent and the job step is blocked with a budget reason.
- After the call, the reservation is replaced by the real cost that the provider reported (or by the estimate, for a connection with `billing: estimated`). A failed call that never ran costs nothing.
- If the outcome is unknown (for example the connection broke after the request was sent), the reserved amount stays held until you resolve it by hand. Nothing times out into free budget.
- The cap is a total, not a monthly allowance. It does not reset on restart, on a recreated container or when a key is replaced.

Change it when you want to spend more or less. Raising the cap takes effect for the next call. Lowering it below what is already spent or reserved blocks further calls; it never deletes history.

Example: allow 20 dollars and two parallel calls.

```yaml
budget:
  accounts:
    default:
      cap_usd: "20.00"
      max_concurrent_paid: 2
```

After a change: `make ai-check`, then `make ai-up`. Check spending with `make ai-status`, and unresolved calls with `make ai-unresolved` ([operations.md](operations.md#ai-budget)).

This cap limits what booeluo sends. It is not a guarantee about your provider's invoice; also set a limit in your provider account.

### Web UI

**Optional.** File: `deploy/config/booeluo.local.yaml`, section `api`. The library template serves the built interface from the API's own address.

| Setting | Default in the library template | Change it when |
|---|---|---|
| `api.session.enabled` | `true` | never, for the browser interface |
| `api.session.secure_cookie` | `true` | never; it requires HTTPS, which the template provides |
| `api.session.allow_admin` | `false` | you want to open the administrator pages (System) in the browser |
| `api.ui.dir` | `/opt/booeluo-ui` | never; the override mounts `web/dist` there |
| `api.booru.enabled` | `true` | never, for the Library pages |
| Browser port | `BOOELUO_API_HOST_PORT` in `deploy/.env` | port 8080 is in use |

Build the interface once, and again whenever its source changes:

```bash
make web-install && make web-build
```

Expected result: the directory `web/dist` with `index.html`.

Example: allow administrator sign-in in the browser. Change one line in `deploy/config/booeluo.local.yaml`:

```yaml
api:
  session:
    allow_admin: true
```

After a change, recreate the API ([Apply a setting change](#apply-a-setting-change)) and sign in with the token from `deploy/secrets/api_admin_token`. More about the interface: [ui-development.md](ui-development.md#local-web-ui-step-by-step).

### Upload settings

**Optional.** File: `deploy/config/booeluo.local.yaml`, section `api.uploads`.

| Setting | Default in the library template | Meaning |
|---|---|---|
| `default_plan` | `p1-storage-v2` | plan of an upload that names none: store the image, then read its source metadata; no AI |
| `max_bytes` | `16777216` (16 MiB) | largest accepted file |
| `max_pixels` | `16777216` (4096 x 4096) | largest accepted width x height |
| `allowed_formats` | `[png, jpeg, ppm]` | accepted formats; the storage plans accept PNG and JPEG only |
| `quota_bytes` | `1073741824` (1 GiB) | size of the temporary upload area before images are stored permanently |

The upload page preselects `default_plan` while that plan can run; with AI enabled you choose an analysis plan on the page, per upload. To make an analysis plan the default instead, set it here:

```yaml
api:
  uploads:
    default_plan: p2-semantic-v3
```

Do not raise only `max_bytes`: the security scanner, the image decoder and the workers have matching limits that must stay compatible ([configuration.md](configuration.md#cross-section-rules)). After a change, recreate the API.

## 5. Initialize and start services

<a id="quick-install"></a>

Run the steps in order. Each command waits until its services are ready; if one fails, stop and read [Troubleshooting](#8-troubleshooting) instead of continuing.

**Step 5.1 (Required for the browser interface): build the interface and create the certificate.** Run `make web-install && make web-build` ([Web UI](#web-ui)) and the two certificate blocks of [TLS](#tls).

**Step 5.2 (Required): create the local credentials.**

```bash
make secrets-init && make booru-secrets-init
```

Expected result: a line per file, `created ...` the first time and `... exists, keeping it` afterwards. Existing passwords are never replaced.

**Step 5.3 (Optional): prepare AI.** Only if you want AI from the first start: do steps 1 to 5 of [Complete example: enable AI with OpenRouter](#complete-example-enable-ai-with-openrouter) now. Otherwise skip this; you can enable AI later.

**Step 5.4 (Required): review the plan.**

```bash
make bootstrap-plan
```

Expected result: one bundled PostgreSQL server, one bundled NATS server and no `REFUSED` line. If it reports an existing installation, missing credentials or a conflicting topology, stop and read the message; do not delete volumes.

**Step 5.5 (Required): initialize the data services and start the backend.**

```bash
make bootstrap && make compose-up
```

The first run downloads and builds container images, which takes several minutes. `make compose-up` ends when every service reports healthy.

**Step 5.6 (Required): install permanent storage and start the image services.**

```bash
make booru-image && make booru-provision && make booru-up
```

```bash
make ingestion-up && make metadata-up
```

The malware scanner (ClamAV) downloads its signatures on first start. Moebooru's own web interface stays private to the container network; the booeluo interface is the normal way to use the library.

### Headless installation

**Optional alternative.** If you do not want the browser interface, skip section 3 and step 5.1 and use the default Compose configuration. Node.js, pnpm and mkcert are not needed. On a fresh checkout without local override files:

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

The API then serves plain HTTP on `127.0.0.1:8080`. Submit uploads with an API client as described by [the API contract](../api/openapi.yaml) and [booru.md](booru.md#storage-ingestion); an example is in [section 6](#upload-with-the-api-instead-of-the-browser).

### Bootstrap choices

**Optional.** Decide these before any database volume exists.

| Count | Meaning |
|---|---|
| `POSTGRES_INSTANCES=1` | Default: one local server, separate Processing and Moebooru databases |
| `POSTGRES_INSTANCES=2` | Two local servers, one per database |
| `POSTGRES_INSTANCES=0` | An existing external PostgreSQL server |
| `NATS_INSTANCES=1` | Default: local NATS |
| `NATS_INSTANCES=0` | An existing external NATS server |

Pass the same counts to `make bootstrap-plan` and `make bootstrap`. They are Makefile inputs, not values in `deploy/.env`. Bootstrap records them, together with the project, profiles, secret directory and volume names, in `deploy/.bootstrap-state`; keep that file. Later commands reuse the recorded topology, and a different count or incompatible host is rejected rather than silently moving data. A deliberate transition is described in [operations.md](operations.md#bootstrap); it is not a data migration.

### External PostgreSQL or NATS

**Optional.** External servers need connection settings, credentials, TLS trust and explicit database provisioning. Follow [External services](configuration.md#external-services-and-compose-profiles), [Processing database roles](operations.md#processing-database-roles) and [Booru provisioning](booru.md#database-provisioning-and-privileges) before running bootstrap. Bootstrap does not provision roles on an external server: with the administrator credentials configured, run `make processing-db-provision` and then `make processing-db-check`, or have your database administrator provision them as documented. Never copy a placeholder host name or an invented password into a default installation.

## 6. Sign in and start using the library

**Step 6.1 (Required): readiness check.**

```bash
curl --cacert "$(mkcert -CAROOT)/rootCA.pem" -fsS https://127.0.0.1:8080/health/ready
```

Expected result: `{"status":"ready"}` and exit status 0. This is the operational check of the installation; no test suite is involved.

**Step 6.2 (Required): sign in.** Open **<https://127.0.0.1:8080>** in the browser on this computer. Show your sign-in token in your own terminal:

```bash
cat deploy/secrets/api_client_token
```

Paste it into the sign-in form. It acts as a password; do not send it to anyone. You should see the Library and Upload pages. The library is empty until you add an image.

**Step 6.3 (Required): the first upload.**

1. Open **Upload**.
2. Keep the preselected plan **Store + source metadata, no AI (p1-storage-v2)**. Without AI, the analysis plans are listed as unavailable with the reason.
3. Leave the external AI transfer checkbox unchecked.
4. Add a small PNG or JPEG of your own. The default size limit is 16 MiB per image.
5. Wait until the upload and its background work have completed, then open **Library** and find the image.

**The installation is finished when you can sign in and see your stored image.** You do not need to run Go tests, mock-provider jobs, integration tests or acceptance suites.

**Step 6.4 (Optional, only with AI): the first analysed upload.** On the upload page choose an analysis plan that is listed as available, tick the external AI transfer approval for the image, and upload. Without the approval the image is stored but its analysis step stops with the reason that transfer was not approved, and nothing is sent or reserved. Afterwards `make ai-status` shows the amount spent.

<a id="optional-permanent-storage-in-moebooru"></a>

### Upload with the API instead of the browser

**Optional.** For a headless installation, place a PNG you may upload at `$HOME/my-image.png`:

```bash
TOKEN=$(cat deploy/secrets/api_client_token)
curl -fsS -X POST 'http://127.0.0.1:8080/v1/uploads?plan=p1-storage-v2' \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: image/png' \
  -H 'Idempotency-Key: first-library-image-1' \
  --data-binary @"$HOME/my-image.png"
```

Expected result: a JSON answer with a job id. Follow the job with `GET /v1/jobs/{id}`. With the browser configuration, use `https://` and `--cacert "$(mkcert -CAROOT)/rootCA.pem"` instead. Repeat the same `Idempotency-Key` to retry the same upload; use a new key for another image.

Which plans can run right now, and why not, is reported for any signed-in client by:

```bash
curl -fsS -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8080/v1/system/ai
```

## 7. Daily startup, shutdown, and maintenance

Use the same directory and container engine as during installation.

**Start an existing library:**

```bash
# Docker users: export CONTAINER_ENGINE=docker
make compose-up
make booru-up
make ingestion-up
make metadata-up
```

With `BOOELUO_AI_ENABLED=true`, `make compose-up` also starts the two AI workers. You do not repeat bootstrap, database provisioning, the interface build or the certificate creation.

**Stop without deleting anything:**

```bash
make metadata-down
make ingestion-down
make booru-down
make compose-down
```

These commands keep all data volumes and credentials. Never run a volume prune or `down -v` unless you deliberately want to erase the library.

### Apply a setting change

| You changed | Run |
|---|---|
| `deploy/.env` (ports, the AI switch) | `make compose-up` |
| The provider file or a provider key file | `make ai-check`, then `make ai-up` |
| `deploy/config/booeluo.local.yaml`, API settings only | recreate the API (command below) |
| The browser interface source | `make web-build`, then recreate the API |
| Server counts, database credentials | not a simple restart: see [operations.md](operations.md#bootstrap) |

Recreate the API with the standard library override:

```bash
ENGINE=${CONTAINER_ENGINE:-podman}
"$ENGINE" compose -f deploy/compose.yaml -f deploy/compose.override.yaml \
  up -d --no-deps --force-recreate --wait api
```

With AI enabled, add `-f deploy/compose.ai.yaml` after `-f deploy/compose.yaml`, or simply run `make ai-up`.

### Upgrades and backups

Back up an existing library before changing its configuration or software version. The [backup and restore procedure](operations.md#backup-and-restore) protects both databases, the image volumes and a separate bundle of secrets and local configuration. **The provider file and the provider key directory are not part of that bundle**: keep your own copy of `deploy/config/providers.yaml` and of the keys in `deploy/secrets/ai/` (the budget history itself is in the database backup). For a legacy P0 installation follow [the migration procedure](operations.md#upgrading-from-p0). Never use the fresh-install sequence to overwrite existing local configuration or credentials.

### Uninstall

To stop and keep your data, use the stop commands above. Removing volumes permanently deletes stored images and databases. If you deliberately want to remove the library, verify your backups first and follow [operations.md](operations.md#recovery). Do not prune volumes or delete the secret directory as a troubleshooting step.

More operations: [operations.md](operations.md#daily-operations-step-by-step).

## 8. Troubleshooting

Start with the first command that failed. To see the containers of the library configuration:

```bash
ENGINE=${CONTAINER_ENGINE:-podman}
"$ENGINE" compose -f deploy/compose.yaml -f deploy/compose.override.yaml \
  -f deploy/compose.booru.yaml ps -a
```

For a headless installation omit `-f deploy/compose.override.yaml`. With AI enabled add `-f deploy/compose.ai.yaml` and `--profile semantic`.

| Problem | What to do |
|---|---|
| A port is already in use | Change the host port in `deploy/.env` ([Environment variables](#environment-variables)). |
| Bootstrap prints `REFUSED` | Read the reason and keep the existing data and state files. |
| A container fails to start | Read that service's log (`"$ENGINE" logs <container>`), not unrelated settings. |
| The browser shows a certificate warning | Check mkcert's trust store, the certificate host name and `BOOELUO_UI_TLS_DIR`. Do not bypass the warning. |
| Sign-in fails | Use the booeluo client token, not the Moebooru password, and the HTTPS address. |
| An image stays in processing | Check that ingestion, metadata and ClamAV run, and that a storage plan was selected. |
| "AI is disabled on this server" | Expected without AI. To enable it, see [AI providers](#ai-providers). |
| `BOOELUO_AI_ENABLED must be true or false` | The value in `deploy/.env` or your shell is something else; correct it. |
| `ai: the provider file ... does not exist` | Copy a template to `deploy/config/providers.yaml`, or correct `BOOELUO_AI_CONFIG_FILE`. |
| `ai: ... moebooru_service_api_key is missing` | Run `make booru-secrets-init`; the AI workers read stored images through Moebooru. |
| `ai: warning: ... is not readable by the container user` | `chmod 644` the named key file. |
| `make ai-check` lists problems | Each line names a setting of the provider file; see the [error table](configuration.md#error-messages). |
| `make compose-up` stops at `migrate` after an AI change | Read the `migrate` log. A profile id reused with another model needs a new id; a new budget account on a database with earlier paid calls needs an `opening` balance ([configuration.md](configuration.md#error-messages)). |
| A service does not start after enabling AI | Its log names the cause: an unreadable or empty key file, a budget account that `migrate` has not provisioned, or, for `worker-vision`, a missing `profiles.vision`. |
| An analysis step is blocked for budget | `make ai-status`; raise `cap_usd` or resolve unknown reservations ([operations.md](operations.md#ai-budget)). |
| An analysis step says transfer was not approved | Approve external transfer for the image, then retry the job. |

More detail: [operations.md](operations.md#health-and-metrics) and [ui-development.md](ui-development.md#local-web-ui-step-by-step). Remove secrets and personal data from any log before sharing it.
