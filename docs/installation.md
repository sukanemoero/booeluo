# Installation

Install and configure booeluo with Podman or Docker. This guide covers the API, permanent image storage and optional AI processing. For an existing installation, read [Upgrades and backups](#upgrades-and-backups) first.

## 1. Requirements

- Linux x86_64, approximately 8 GB of RAM or more, and sufficient disk space for images and containers.
- Podman or Docker with Docker Compose v2.20.2 or later as the Compose provider.
- Git, GNU Make, Bash 4+, curl and vi.

PostgreSQL, NATS JetStream and Moebooru are provided by the container stack. A separate database installation, Go, Python and frontend build tools are not required for this guide.

## 2. Download

```bash
git clone -b dev https://github.com/sukanemoero/booeluo.git
cd booeluo
```

Podman is the default. If using Docker, run the following in every new terminal before using Make:

```bash
export CONTAINER_ENGINE=docker
```

<a id="3-create-local-configuration-files"></a>
<a id="step-2-choose-your-settings"></a>

Create local configuration files:

```bash
cp -n deploy/.env.example deploy/.env
cp -n deploy/config/booeluo.compose.yaml deploy/config/booeluo.local.yaml
```

Run the remaining commands from the repository root. Preserve existing local configuration. With rootless Podman, use a normal logged-in systemd user session rather than mixing rootless and sudo commands.

## 3. Configuration

Change only the settings relevant to your installation. The examples below are excerpts to merge into the existing files, except for the complete provider file.

| File | Purpose |
|---|---|
| `deploy/.env` | Deployment switches, published ports and configuration paths |
| `deploy/config/booeluo.local.yaml` | Application and service connections |
| `deploy/config/providers.yaml` | AI connections, models and budgets |
| `deploy/compose.override.yaml` | Optional custom container mounts |
| `deploy/secrets/` | Passwords, API tokens and provider keys |

### Environment variables

```bash
vi deploy/.env
```

```dotenv
BOOELUO_CONFIG_FILE=./config/booeluo.local.yaml

# Published ports (loopback only)
BOOELUO_API_HOST_PORT=8080
BOOELUO_POSTGRES_HOST_PORT=5432
BOOELUO_NATS_HOST_PORT=4222

# For a separate bundled Moebooru PostgreSQL server
#BOOELUO_BOORU_POSTGRES_HOST_PORT=5433

# AI: set to false to skip provider configuration
BOOELUO_AI_ENABLED=true
BOOELUO_AI_CONFIG_FILE=./config/providers.yaml
BOOELUO_AI_SECRETS_DIR=./secrets/ai
```

Relative Compose paths are resolved against `deploy/`. See [the environment template](../deploy/.env.example) for additional options. The invoking environment can override supported values in this file.

### Secrets

```bash
make secrets-init
make booru-secrets-init
```

These commands create missing credentials under `deploy/secrets/` and preserve existing files. For external services, supply the actual credentials before initialization. Do not commit secrets or put their values in YAML or `.env`.

### PostgreSQL

Skip this section when using the bundled PostgreSQL server.

```bash
vi deploy/config/booeluo.local.yaml
```

```yaml
postgres:
  host: postgres.example.com
  port: 5432
  database: booeluo_processing
  user: booeluo_app
  schema: public

  # disable | allow | prefer | require | verify-ca | verify-full
  # Prefer verify-full for external connections.
  sslmode: verify-full
```

```bash
vi deploy/secrets/postgres_password
vi deploy/secrets/postgres_migrator_password
vi deploy/secrets/postgres_app_password
```

The external server must support pgvector. The administrator, migration and runtime roles have separate passwords; the containers mount their own role's password at `/run/secrets/postgres_password`. Complete [database provisioning](operations.md#processing-database-roles) before starting the application. If using `make processing-db-provision`, set its connection and administrator variables explicitly as documented there; it does not read the application YAML. For a private CA, see [TLS](#tls-optional).

### NATS JetStream

Skip this section when using the bundled NATS server.

```bash
vi deploy/config/booeluo.local.yaml
```

```yaml
nats:
  url: tls://nats.example.com:4222
  user: processing
```

```bash
vi deploy/secrets/nats_password
```

The external server must have JetStream enabled.

### Moebooru

Skip this section when using the bundled Moebooru and its bundled database. To connect Moebooru to an external PostgreSQL server, create a local copy of its configuration:

```bash
cp -n deploy/moebooru/booeluo.booru.compose.yaml \
  deploy/config/moebooru.local.yaml

vi deploy/config/moebooru.local.yaml
```

```yaml
booru:
  postgres:
    host: postgres.example.com
    port: 5432
    database: moebooru
    user: moebooru_app
    sslmode: verify-full
```

```bash
vi deploy/secrets/moebooru_app_password
vi deploy/secrets/moebooru_owner_password
vi deploy/.env
```

```dotenv
BOOELUO_BOORU_CONFIG_FILE=./config/moebooru.local.yaml
```

Select external database provisioning and provide that server's administrator credentials (replace the example values with your own). Keep the same settings for the relevant Make commands:

```bash
export BOOELUO_BOORU_POSTGRES_HOST=postgres.example.com
export BOORU_DB_SERVER=external
export BOORU_DB_ADMIN_USER=postgres
export BOORU_DB_ADMIN_SECRET=moebooru_db_admin_password
vi deploy/secrets/moebooru_db_admin_password
```

Processing and Moebooru use separate databases and roles, even on a shared PostgreSQL server. For existing collections, custom roles, external Booru connections and TLS, follow [Moebooru deployment](booru.md). Do not change an existing Booru instance ID.

### AI providers

Skip this section if `BOOELUO_AI_ENABLED=false`.

```bash
vi deploy/config/providers.yaml
```

The following is one complete OpenAI-compatible provider configuration. Replace the example endpoint, model aliases, embedding dimensions and estimated prices with the values supported by your service. The example assumes the endpoint serves all five profiles; remove unsupported optional profiles and their unused capability declarations. Vision is required by the AI worker; image analysis also requires compatible image and text embeddings.

```yaml
version: 2

budget:
  accounts:
    default:
      # Cumulative spending cap in USD, not a monthly allowance.
      cap_usd: "5.00"

connections:
  primary:
    # openai_compatible | openrouter
    dialect: openai_compatible

    # openai | groq | litellm | ollama | vllm | custom | openrouter
    target: litellm
    base_url: https://ai.example.com/v1

    auth: api_key
    api_key_file: primary_api_key
    budget_account: default

    # reported: OpenRouter only
    # estimated: use the configured model prices
    # free: no provider charges
    billing: estimated

    # Declare only the request types the endpoint supports.
    capabilities:
      - vision
      - embedding.text
      - embedding.image
      - rerank.text

profiles:
  vision:
    id: vision-v1
    connection: primary
    model: vision-model

    # USD per million tokens; replace these example estimates.
    prices:
      prompt_per_m: "1.00"
      completion_per_m: "3.00"
      snapshot: operator-estimate

  embedding:
    id: embedding-v1
    connection: primary
    model: embedding-model
    space: multimodal-1536-v1
    dimensions: 1536
    prices:
      prompt_per_m: "0.20"
      image_per_m: "0.50"
      snapshot: operator-estimate

  rerank:
    id: rerank-v1
    connection: primary
    model: rerank-model
    prices:
      request_usd: "0.001"
      snapshot: operator-estimate

  regions:
    id: regions-v1
    connection: primary
    model: vision-model
    prices:
      prompt_per_m: "1.00"
      completion_per_m: "3.00"
      snapshot: operator-estimate

  compare:
    id: compare-v1
    connection: primary
    model: vision-model
    prices:
      prompt_per_m: "1.00"
      completion_per_m: "3.00"
      snapshot: operator-estimate
```

#### Authentication

```bash
vi deploy/secrets/ai/primary_api_key
chmod 644 deploy/config/providers.yaml deploy/secrets/ai/primary_api_key
```

Put the API key on one line in the file named by `api_key_file`. The container must be able to read the file; keep the parent `deploy/secrets/` directory private (mode 0700). Do not store the key in the provider YAML.

#### Multiple providers

To use another endpoint for reranking, add a connection under the existing `connections` map:

```yaml
  secondary:
    dialect: openai_compatible
    target: custom
    base_url: https://rerank.example.com/v1
    auth: api_key
    api_key_file: secondary_api_key
    budget_account: default
    billing: estimated
    capabilities:
      - rerank.text
```

Replace the existing `profiles.rerank` block:

```yaml
  rerank:
    id: rerank-secondary-v1
    connection: secondary
    model: rerank-model
    prices:
      request_usd: "0.001"
      snapshot: operator-estimate
```

```bash
vi deploy/secrets/ai/secondary_api_key
chmod 644 deploy/secrets/ai/secondary_api_key
```

Both connections use the same cumulative budget. Use a different account under `budget.accounts` if separate caps are needed.

#### Notes

- Change the profile ID when changing a model, connection identity or inference parameters. Use a new vector space for an incompatible embedding definition. Do not reuse old profile IDs for changed definitions.
- Image and text search must use the same compatible embedding space. A text-only embedding model is not a replacement for an image embedding model.
- A declared capability does not guarantee that an endpoint implements the required request format. Non-loopback provider endpoints require HTTPS; container loopback is not the host.
- Estimated costs are not a guarantee of the provider's final bill. Keep provider-side spending controls as well. Budget history is stored in PostgreSQL and survives restarts and key rotation.
- OpenRouter requires its own routing settings. See [provider examples](configuration.md#provider-examples) for other configurations and [AI reference](configuration.md#ai-providers) for every supported field.

### Upload settings (optional)

Change the default processing plan or upload limits only if needed:

```bash
vi deploy/config/booeluo.local.yaml
```

```yaml
api:
  uploads:
    # Permanent storage and source metadata
    default_plan: p1-storage-v2

    # 16 MiB per image
    max_bytes: 16777216
    max_pixels: 16777216
    allowed_formats: [png, jpeg, ppm]
```

Adjust existing keys without duplicating YAML sections. When increasing limits, also review the security gate, scanner and worker limits in [Configuration](configuration.md).

### TLS (optional)

Skip custom TLS configuration for the default private, single-host API deployment. External provider connections still require certificate verification.

To use your own API certificate, add the host directory to `deploy/.env`:

```dotenv
BOOELUO_TLS_DIR=/path/to/tls
```

```bash
vi deploy/compose.override.yaml
```

```yaml
services:
  api:
    volumes:
      - "${BOOELUO_TLS_DIR}:/run/tls:ro"
```

Then merge the corresponding settings into `deploy/config/booeluo.local.yaml`:

```yaml
api:
  tls:
    cert_file: /run/tls/api.crt
    key_file: /run/tls/api.key
```

For an external PostgreSQL or NATS server using a private CA, configure the relevant connection:

```yaml
postgres:
  sslmode: verify-full
  sslrootcert: /run/tls/postgres-ca.crt

  # Mutual TLS
  # sslcert: /run/tls/postgres-client.crt
  # sslkey: /run/tls/postgres-client.key

nats:
  url: tls://nats.example.com:4222
  tls:
    ca_file: /run/tls/nats-ca.crt

    # Mutual TLS
    # cert_file: /run/tls/nats-client.crt
    # key_file: /run/tls/nats-client.key
```

These paths require the corresponding read-only mounts in **every** role using the connection, not just the API. Follow [TLS in Compose](operations.md#tls-in-compose) for migration, provisioning, workers and external Moebooru. Do not disable verification to fix a certificate error.

For a provider's private CA, add the following to its connection in `providers.yaml` and place the referenced files in `deploy/secrets/ai/`:

```yaml
    tls:
      ca_file: provider-ca.crt

      # Mutual TLS
      # cert_file: provider-client.crt
      # key_file: provider-client.key
```

Keep private keys in protected host directories and make them readable only as required by their container users. See [TLS configuration](configuration.md#tls).

<a id="5-initialize-and-start-services"></a>
<a id="quick-install"></a>

## 4. Installation

### Bootstrap choices

```bash
# POSTGRES_INSTANCES
# 0 = External PostgreSQL
# 1 = Shared PostgreSQL server, separate databases
# 2 = Separate PostgreSQL servers
#
# NATS_INSTANCES
# 0 = External NATS JetStream
# 1 = Bundled NATS JetStream

make bootstrap-plan POSTGRES_INSTANCES=1 NATS_INSTANCES=1
```

Choose the counts for your deployment. Continue only if the plan has no `REFUSED` line:

```bash
make bootstrap POSTGRES_INSTANCES=1 NATS_INSTANCES=1
```

Use the same counts in both commands. The topology is recorded in `deploy/.bootstrap-state`. Do not delete it to change the server layout.

External PostgreSQL requires explicit [Processing database provisioning](operations.md#processing-database-roles) before `make compose-up`, and the corresponding [Moebooru database provisioning](booru.md#database-provisioning-and-privileges) before starting Moebooru.

### AI configuration check

If AI is enabled:

```bash
make ai-check
```

Continue when the result includes `"ok": true`. This checks the provider file, not endpoint connectivity or the validity of the API key, and does not send a provider request.

### Start services

Run these commands in order, stopping if any command fails:

```bash
make compose-up
```

```bash
make booru-image
make booru-provision
make booru-up
```

```bash
make ingestion-up
make metadata-up
```

The first start downloads and builds images, applies database migrations, starts the required services and prepares the malware scanner. With AI enabled, `make compose-up` also starts the semantic workers. Check [Operations](operations.md) if a command fails.

## 5. Getting started

### Service status

```bash
curl -fsS http://127.0.0.1:8080/health/ready
```

Expected response:

```json
{"status":"ready"}
```

Use the configured host port and HTTPS with certificate verification if API TLS is enabled.

### Upload

Place a PNG named `image.png` in the current directory, or replace the path with your own image.

```bash
TOKEN=$(cat deploy/secrets/api_client_token)

curl -fsS -X POST \
  'http://127.0.0.1:8080/v1/uploads?plan=p1-storage-v2' \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: image/png' \
  -H 'Idempotency-Key: upload-001' \
  --data-binary @image.png
```

### AI analysis

For a configured and available analysis plan, with an image you approve for transfer to the selected providers:

```bash
curl -fsS -X POST \
  'http://127.0.0.1:8080/v1/uploads?plan=p2-semantic-v3&external_transfer=approve' \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: image/png' \
  -H 'Idempotency-Key: upload-002' \
  --data-binary @image.png
```

`p2-semantic-v3` requires vision, embedding, regions and comparison; use `p2-semantic-v2` for vision and embedding without the region and comparison branches. `external_transfer=approve` explicitly authorizes sending the image to the configured providers, including self-hosted endpoints. Use a new idempotency key for a new request, or reuse the original key for a retry of that same request.

### Job status

Replace `JOB_ID` with the ID returned by the upload:

```bash
curl -fsS "http://127.0.0.1:8080/v1/jobs/JOB_ID" \
  -H "Authorization: Bearer $TOKEN"
```

Wait for the job to succeed. The first successful storage upload completes the basic installation. Other API operations and processing plans are described in [OpenAPI](../api/openapi.yaml).

## 6. Operations

### Start

```bash
make compose-up
make booru-up
make ingestion-up
make metadata-up
```

### Stop

```bash
make metadata-down
make ingestion-down
make booru-down
make compose-down
```

### Apply a setting change

```bash
vi deploy/config/providers.yaml
make ai-check
make ai-up
```

Use `make ai-up` after changing a provider key as well. For other settings, follow [Operations](operations.md#apply-a-local-setting-change).

### AI usage

```bash
# Budget status
make ai-status

# Unresolved reservations
make ai-unresolved
```

To enable AI on an existing installation or disable it cleanly, see [AI services](operations.md#ai-services).

### Upgrades and backups

Before upgrading, back up the databases, original images, local configuration and secrets. Provider configuration and provider key files need a separate protected backup. See [Backup and restore](operations.md#backup-and-restore). Do not use `down -v`, volume removal or secret regeneration to troubleshoot a failed start.

## 7. Documentation

| Document | Purpose |
|---|---|
| [Configuration](configuration.md) | Complete settings, defaults and supported values |
| [Moebooru](booru.md) | Image storage and advanced database deployment |
| [Operations](operations.md) | Service management, troubleshooting, backups and upgrades |
| [Security](security.md) | Credentials, privacy and safe deployment |
| [OpenAPI](../api/openapi.yaml) | API reference |
| [Acceptance](acceptance.md) | Verified deployment paths and remaining limitations |

The current AI configuration and native budget ledger have been verified with mock providers and disposable infrastructure. The full AI-enabled Compose stack and real-provider behavior for this configuration path still require live acceptance. See [Acceptance](acceptance.md#ai-provider-configuration-2026-12-08).
