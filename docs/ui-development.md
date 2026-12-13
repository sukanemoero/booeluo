# UI development against the API

The API is also the backend for the browser UI. The UI is a single-page
application that talks only to `/v1/*` on the API. The contract is
[`api/openapi.yaml`](../api/openapi.yaml), version `0.2.0-s7a` or later.

## Local Web UI step by step

The [installation guide](installation.md) deploys the API and image library without frontend build tools or browser configuration. Complete the service verification in that guide before adding the interface. For API-based uploads and processing checks, see [Getting Started](started.md). Add the interface only if you want it. The following is a local HTTPS configuration for the same computer as the browser. A complete fresh-machine Compose/UI acceptance run is still outstanding.

### 1. Build the interface

Install Node.js 24, pnpm 10 and [mkcert](https://github.com/FiloSottile/mkcert#installation). From the repository root:

```bash
make web-install && make web-build
```

Confirm `web/dist/index.html` exists.

### 2. Prepare a trusted certificate

Create a private host directory and a local certificate. Keep existing certificate/key pairs; generate a new pair only if both files are absent.

```bash
mkcert -install
mkdir -p "$HOME/.local/share/booeluo-private/ui-tls"
chmod 700 "$HOME/.local/share/booeluo-private"
chmod 755 "$HOME/.local/share/booeluo-private/ui-tls"
(
  set -eu
  tls_dir="$HOME/.local/share/booeluo-private/ui-tls"
  if [ -e "$tls_dir/tls.crt" ] || [ -e "$tls_dir/tls.key" ]; then
    if [ ! -s "$tls_dir/tls.crt" ] || [ ! -s "$tls_dir/tls.key" ]; then
      echo "STOP: incomplete certificate/key pair."
      exit 1
    fi
  else
    mkcert -cert-file "$tls_dir/tls.crt" -key-file "$tls_dir/tls.key" 127.0.0.1 localhost
  fi
  chmod 644 "$tls_dir/tls.crt" "$tls_dir/tls.key"
)
```

The private parent directory protects the leaf key on the host. The container needs to read the mounted files. Keep certificate verification enabled and never share the mkcert CA private key.

### 3. Configure the API and mounts

Back up your existing local configuration. Review the [library YAML template](../deploy/config/booeluo.library.example.yaml), [host settings template](../deploy/library.env.example) and [library Compose overlay](../deploy/compose.library.example.yaml). These are optional browser templates, not replacements for an existing database or provider configuration.

Edit `deploy/.env` with `vi` and set the certificate directory (use your actual absolute path):

```dotenv
BOOELUO_UI_TLS_DIR=${HOME}/.local/share/booeluo-private/ui-tls
```

Merge the following into the existing `api` section of `deploy/config/booeluo.local.yaml`:

```yaml
api:
  tls:
    cert_file: /run/booeluo-ui-tls/tls.crt
    key_file: /run/booeluo-ui-tls/tls.key
  session:
    enabled: true
    secure_cookie: true
    allow_admin: false
  booru:
    enabled: true
    edits: "off"
  ui:
    dir: /opt/booeluo-ui
```

Add the library overlay if there is no existing local override:

```bash
cp -n deploy/compose.library.example.yaml deploy/compose.override.yaml
```

Otherwise use `vi deploy/compose.override.yaml` and merge the API's UI, TLS and Booru service-key mounts from the template. Do not overwrite or duplicate existing mounts. The API uses the existing service account key, not the Moebooru administrator password. Ensure the storage services are running and the UI certificate is trusted. Recreate the API with the matching Compose files, as described in [Operations](operations.md#apply-a-local-setting-change).

```bash
curl --cacert "$(mkcert -CAROOT)/rootCA.pem" -fsS https://127.0.0.1:8080/health/ready
```

Use the configured host port if changed. For a browser on another host or a different deployment topology, configure an appropriate trusted certificate and exposure policy rather than using this loopback recipe.

### Sign in

Open <https://127.0.0.1:8080> and sign in using `deploy/secrets/api_client_token`. For administrator access, explicitly enable `api.session.allow_admin` and use the admin token. Keep secure cookies enabled. API restarts discard in-memory sessions.

On Upload, the plan list comes from the server (`GET /v1/system/ai`). Without AI the initial selection is **Store + source metadata, no AI (p1-storage-v2)**, and the AI plans are listed as unavailable with the server's reason. The browser remembers the last selected plan; if that plan can no longer run, the page switches to the server's default and says so. External AI transfer approval is never pre-checked: leave it unchecked for local-only storage.

Administrators can open **System > AI** to see whether AI is enabled, each capability's profile, model, connection and blocked reason, the budget accounts, and which plans can run. A disabled AI is shown as a setting, not as a fault; provider configuration problems and budget problems are labelled separately.

### Troubleshooting

| Symptom | Check |
|---|---|
| No login page | Confirm the built UI is mounted at `api.ui.dir` and the API is using the library YAML. |
| TLS error | Verify the mounted certificate/key and the browser's local trust configuration. |
| Login rejected | Use the correct API token and HTTPS origin. |
| Library cannot load | Confirm Booru is running, the service key is mounted and `api.booru.enabled` is true. |
| Upload is waiting | Verify ingestion, metadata and ClamAV, and use the storage-only plan. |
| Upload is held or shows "plan unavailable" | The selected plan cannot run on this server; the row shows the reason. Pick an available plan, or see System > AI. |

The following sections are for UI developers and advanced operators.

## How the browser authenticates

- **Browser session.** `POST /v1/session {"token": "<principal token>"}` exchanges a configured principal token once for a session cookie.
  - The raw token is not stored in the browser session or returned by the login response. The UI must not retain it after login.
  - The cookie is `HttpOnly`, `SameSite=Strict` and `Path=/`. It is named `__Host-booeluo_session` when Secure, or `booeluo_session` on a loopback development listener.
  - Its value is a random session ID. The server keeps only its SHA-256.
  - Sessions live in the api process memory. A restart logs everyone out, and replicas do not share sessions.
- **CSRF.** The login response and `GET /v1/session` return `csrf_token`.
  - Every unsafe request (`POST`, `PATCH`, `DELETE`) authenticated by the cookie must send it as `X-CSRF-Token`.
  - Its `Origin` must be the API's own host or an origin in `api.cors.allowed_origins`.
  - Otherwise the answer is `403 csrf_failed` or `403 origin_not_allowed`.
- **Role.** `GET /v1/session` returns `principal`, `role` (`client`/`admin`), `auth` (`session`/`bearer`), `expires_at` and the enabled `features` the UI uses to hide unavailable screens.
- **Administrators.** Administrator sessions exist only with `api.session.allow_admin: true`.
  - They are shorter: `api.session.admin_ttl`, 1h by default.
  - The admin token is typed once into the login form and never stored in the browser.
- **Bearer tokens** (`Authorization: Bearer`) keep working for CLI and API clients. A request with an `Authorization` header never uses the cookie and needs no CSRF token.
- **Throttling.** Failed logins are throttled per client address: after `api.session.max_login_failures` failures within a minute, the answer is `429` with `Retry-After`.
- **Logout** is `DELETE /v1/session` with the CSRF header.

## Dev server: same-origin proxy (preferred)

Run the UI dev server with a proxy for `/v1` to the API. The browser then
sees one origin, so cookies, CSRF and the media URLs work exactly as in
production, and no CORS is needed.

Vite example (`vite.config.ts`):

```ts
export default defineConfig({
  server: {
    host: '127.0.0.1',
    port: 5173,
    proxy: {
      // Keep the Host header of the dev server (no changeOrigin): the API
      // compares the browser's Origin with the request Host.
      '/v1': { target: 'http://127.0.0.1:55760' },
    },
  },
})
```

Rules for the proxy:

- Do **not** set `changeOrigin: true`. If the proxy rewrites `Host` to the API address, the API sees `Origin: http://127.0.0.1:5173` with `Host: 127.0.0.1:55760` and refuses unsafe requests (`origin_not_allowed`). The alternative is to list the dev origin in `api.cors.allowed_origins`.
- Server-sent events (`/v1/jobs/{id}/events`, `/v1/streams/...`) need a proxy that does not buffer. Vite's proxy streams by default.
- On a plain-HTTP loopback listener the cookie is not Secure. Use `127.0.0.1` consistently, because `localhost` and `127.0.0.1` are different cookie hosts.

## Dev server without proxy (CORS)

Set `api.cors.allowed_origins: ["http://127.0.0.1:5173"]`. The c1 mock stack does this with `C1_CORS_ORIGINS=http://127.0.0.1:5173`.

- The UI must call the API with `credentials: 'include'`.
- Only exactly listed origins get `Access-Control-Allow-Origin` and `Access-Control-Allow-Credentials`. Preflights from other origins are `403`.
- `SameSite=Strict` cookies are still sent, because 127.0.0.1 on two ports is the same site.

## Serving a built UI from the API

`api.ui.dir: /abs/path/to/dist` (off by default) serves the build from the API's own origin.

- Every `GET`/`HEAD` outside `/v1`, `/health/` and `/metrics` is a UI path.
- Paths without an extension fall back to `index.html` for client-side routes. A missing file with an extension is `404`.
- Dot files, directories and paths escaping the directory (`..` or symlinks leaving it; `os.Root`) are refused.
- `assets/*` files are cached as immutable. Everything else is revalidated.
- UI responses carry a strict CSP: `default-src 'self'` with no inline scripts and no framing; `img-src` allows `blob:` and `data:` for local previews. Build the UI without inline scripts or styles.
- API responses carry `default-src 'none'`.

## Media

`<img src>` can use the media routes directly. The session cookie authorizes them, which is why the proxy setup matters.

- Post media: `/v1/booru/posts/{id}/media/{original|sample|preview}`.
- Asset media: `/v1/assets/{id}/media/{original|sample|preview}`.
- Region crops: `/v1/regions/{id}/crop`.

Response rules:

- Responses are `Cache-Control: private, no-cache` with a strong `ETag`. The browser revalidates, and authorization is checked again on every request.
- Only sniffed image types (`jpeg`, `png`, `gif`, `webp`) are served.
- A quarantined asset is `409 asset_quarantined` for everyone. A deleted post or missing derivative is `404 media_unavailable`.

## Local mock stack

The previous acceptance run used `env/c1-stack.sh` and `env/c1-seed-mock.sh` in its external sandbox, not in this repository. These are historical test instructions, not a fresh-clone installation route. For a normal installation use the guide above.

- The API listens on `http://127.0.0.1:55760`.
- Sessions are enabled with `allow_admin`. The cookie is not Secure on loopback.
- The Booru BFF is enabled with edits off. `C1_BOORU_EDITS=unguarded` enables edits on the disposable Booru only.

## The web UI (`web/`)

React + TypeScript + Vite with pnpm; see `web/package.json`.

- `make web-install`, `make web-build` (output `web/dist`, usable as `api.ui.dir`), `make web-test` (typecheck, ESLint, Vitest), `make web-e2e` (Playwright).
- `pnpm dev` in `web/` serves on `http://127.0.0.1:5173` with the `/v1` proxy above (`BOOELUO_API` overrides the target).
- `pnpm gen:api` regenerates `src/core/api/schema.d.ts` from `api/openapi.yaml`; feature code imports the aliases in `src/core/api/types.ts`.
- Plan selection: `src/core/ai` reads `GET /v1/system/ai` (any signed-in principal). The Upload page offers only plans the server reports as available and defaults to the server's `default_plan`; while the status is loading or unavailable (for example an older server) only storage plans are selectable. Waiting queue items whose plan became unavailable are held, not sent. `src/core/jobs/failureHelp.ts` gives budget, provider-configuration and transfer-approval failures their own wording.
- Structure: `src/core` (API client, errors, session, query keys, job event stream, shell, components) and one folder per area under `src/features` (Library, Upload, Explore, Processing, System). Each exports a `FeatureModule` (`src/core/routing/module.ts`) and is registered in `src/app/modules.ts`; core never imports a feature.
- E2E runs against a running API. It reads `BOOELUO_E2E_CLIENT_TOKEN_FILE`, `BOOELUO_E2E_ADMIN_TOKEN_FILE` and `BOOELUO_E2E_PICTURES` (a directory of local JPEG fixtures; variants are made with Python Pillow) at run time. `PW_CHROMIUM_PATH` selects a system Chromium-based browser when Playwright has none; `SHOTS_DIR` enables the screenshot capture spec.
- Part-2 E2E (Explore, Processing, System) also reads `BOOELUO_E2E_PROVIDER_MOCK` (default `http://127.0.0.1:55750`; its `/healthz` request counts prove that navigation repeats no model request) and `BOOELUO_E2E_C1_DIR` (the mock stack's directory; the provider-outage test stops and restarts the provider mock there and is skipped without it). `SHOTS2_DIR` enables the part-2 screenshot spec. The upload specs select `p2-semantic-v3` explicitly and therefore need AI enabled on that stack. The specs expect a seeded mock stack, for example `C1_REGION_MODE=always env/c1-stack.sh up --mock && env/c1-seed-mock.sh 4 seed-2`.

## Standalone frontend

The separate `booeluo-frontend` repository uses its own loopback bearer gateway. See [Installation](installation.md#standalone-frontend-optional) for the API Booru BFF and secret mount. The embedded web UI and independent frontend are distinct. The backend switch and per-upload opt-out are authoritative; the standalone frontend needs a separate integration change before it can expose these controls.

## SELinux for local UI mounts

The library override example uses dedicated read-only host binds with shared SELinux labels. If an existing local override mounts `web/dist` or TLS files, merge the labeling settings from the example into only those dedicated paths; do not replace the override or relabel a home/system directory. The separate frontend bearer gateway still requires only its BFF setup and service credential.

## Managed AI configuration (feature-branch candidate)

System > AI now contains the managed control-plane workspace alongside the existing overview. See [the isolated local testing guide](../web/contracts/local-managed-ai-testing.md) for branch integration, frontend checks, Podman setup and the acceptance checklist. The frontend uses a [pinned backend contract snapshot](../web/contracts/README.md); this does not advertise backend capability on a legacy deployment.
