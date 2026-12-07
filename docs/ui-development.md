# UI development against the API

The API is also the backend for the browser UI. The UI is a single-page
application that talks only to `/v1/*` on the API. The contract is
[`api/openapi.yaml`](../api/openapi.yaml), version `0.2.0-s7a` or later.

## Local Web UI step by step

**Scope and status:** the UI, browser sessions, authorized media and Booru BFF are implemented. The default Compose configuration does not automatically enable or mount them. The following is a source-checked local HTTPS example, not a fresh-install live-acceptance result. First complete the [installation guide](installation.md#quick-install), including the permanent-storage check. If the UI setup fails, keep using the working API and native Moebooru. This is for a fresh default single-host installation, with the browser on that host; do not use it as a public deployment recipe.

### 1. Build the UI

Install Node.js 24 and pnpm 10, the toolchain used by the current validation workflow, using [Node.js](https://nodejs.org/) and [pnpm](https://pnpm.io/installation). From the repository root:

```bash
node --version
pnpm --version
make web-install
make web-build
test -f web/dist/index.html && echo "UI build ready"
```

The locked dependencies and build must succeed. Do not update dependencies just to bypass a lockfile error. Neither Node.js nor a provider key is needed by the basic backend.

### 2. Create trusted local HTTPS credentials

The container listens on `0.0.0.0:8080` even though the host port is loopback-only. Configuration rejects an insecure browser cookie on that non-loopback listener unless TLS is enabled. Keep Secure cookies enabled. Install [mkcert](https://github.com/FiloSottile/mkcert#installation) on the computer where the browser runs, then create a local trusted certificate. Keep the key outside the repository and outside the database secret bundle.

```bash
mkcert -install
export BOOELUO_UI_TLS_DIR="$HOME/.local/share/booeluo/ui-tls"
mkdir -p "$BOOELUO_UI_TLS_DIR"
chmod 700 "$BOOELUO_UI_TLS_DIR"
mkcert -cert-file "$BOOELUO_UI_TLS_DIR/tls.crt" \
  -key-file "$BOOELUO_UI_TLS_DIR/tls.key" 127.0.0.1 localhost
chmod 644 "$BOOELUO_UI_TLS_DIR/tls.crt" "$BOOELUO_UI_TLS_DIR/tls.key"
chmod 755 "$BOOELUO_UI_TLS_DIR"
```

Use a private parent directory readable only by your account (for example, create a private parent with mode 700). The inner certificate directory/files need to be readable by the container user; the mount is read-only. Do not share the leaf private key or mkcert's local CA private key, and never commit either. If the browser does not trust the certificate, fix its trust store rather than clicking through warnings. If SELinux prevents a bind mount, follow the engine's local volume-labeling guidance for those specific directories; do not disable SELinux globally.

### 3. Enable the UI in local configuration

The following commands are only for a fresh default installation with no existing local override files. They refuse to overwrite existing files. If you already use any of them, merge the equivalent settings manually using [configuration.md](configuration.md#local-compose-files).

```bash
(
  set -eu
  for f in deploy/.env deploy/config/booeluo.local.yaml deploy/compose.override.yaml; do
    if [ -e "$f" ]; then
      echo "STOP: $f already exists. Merge settings manually."
      exit 1
    fi
  done
  test -f web/dist/index.html
  test -s deploy/secrets/moebooru_service_api_key
  test -s "$BOOELUO_UI_TLS_DIR/tls.crt"
  test -s "$BOOELUO_UI_TLS_DIR/tls.key"
  cp deploy/config/booeluo.compose.yaml deploy/config/booeluo.local.yaml
  sed -i '/^api:$/a\  session:\n    enabled: true\n    secure_cookie: true\n    allow_admin: false\n  booru:\n    enabled: true\n    edits: "off"\n  ui:\n    dir: /opt/booeluo-ui' deploy/config/booeluo.local.yaml
  printf '%s\n' 'BOOELUO_CONFIG_FILE=./config/booeluo.local.yaml' > deploy/.env
  printf 'BOOELUO_UI_TLS_DIR=%s\n' "$BOOELUO_UI_TLS_DIR" >> deploy/.env
  cat > deploy/compose.override.yaml <<'YAML'
services:
  api:
    secrets:
      - moebooru_service_api_key
    volumes:
      - ../web/dist:/opt/booeluo-ui:ro
      - ${BOOELUO_UI_TLS_DIR:?set the local UI certificate directory}:/run/booeluo-ui-tls:ro
    environment:
      BOOELUO_API_TLS_CERT_FILE: /run/booeluo-ui-tls/tls.crt
      BOOELUO_API_TLS_KEY_FILE: /run/booeluo-ui-tls/tls.key
YAML
)
```

If you use a path containing spaces or Compose-special characters, use a properly quoted value in `deploy/.env` and verify the rendered mount. The three local files are Git-ignored. The YAML enables only the browser session and read-only Booru operations; the API gets its existing service key, not the native administrator password. The built UI and leaf certificate/key are mounted read-only. Do not change the API port publication to a public address.

### 4. Restart and check the API

```bash
make bootstrap-plan
```

Continue only if the plan accepts the existing topology. Then:

```bash
make compose-up
curl --cacert "$(mkcert -CAROOT)/rootCA.pem" -fsS \
  https://127.0.0.1:8080/health/ready
```

Expected: readiness status `ready`. The API now uses HTTPS; use that URL (and normal certificate validation) for subsequent CLI calls. For example:

```bash
TOKEN=$(cat deploy/secrets/api_client_token)
curl --cacert "$(mkcert -CAROOT)/rootCA.pem" -fsS \
  https://127.0.0.1:8080/v1/booru/posts?limit=1 \
  -H "Authorization: Bearer $TOKEN" | jq
```

The Booru list should respond successfully. If not, check whether Moebooru is running and whether the API service secret is mounted.

### 5. Log in and try the library

Open <https://127.0.0.1:8080> in the local browser. Obtain the client token privately:

```bash
cat deploy/secrets/api_client_token
```

Paste its content into the booeluo login form (not the Moebooru username/password). Open Library and confirm the stored post. On Upload, choose **Store + source metadata, no AI (p1-storage-v2)** before adding the first test file. The UI's default full-analysis plan is not appropriate for a storage-only stack. Leave external AI transfer unchecked.

Admin browser sessions are off by design. If you need admin UI access, change `api.session.allow_admin` to `true` in the local YAML only, and recreate the API using the same Compose files:

```bash
ENGINE=${CONTAINER_ENGINE:-podman}
"$ENGINE" compose -f deploy/compose.yaml -f deploy/compose.override.yaml \
  up -d --no-deps --force-recreate --wait api
```

Use the admin token only in the trusted local HTTPS session. Restarting the API logs out existing sessions. Keep native post edits and writeback disabled.

### 6. Troubleshooting and later changes

| Symptom | Check |
|---|---|
| API fails after enabling UI | Inspect API/migrate logs and the local override; check TLS key readability, `api.ui.dir` and the Booru key. |
| Browser certificate warning | Verify mkcert trust and that the URL uses 127.0.0.1. Do not disable verification. |
| Login is unavailable or 404 | Confirm `api.session.enabled`, correct HTTPS origin and that the new YAML is actually mounted. |
| Library unavailable | Confirm `api.booru.enabled`, `moebooru_service_api_key` mount, Moebooru service and authorization. |
| Admin login denied | Admin browser sessions are intentionally disabled unless explicitly enabled. |
| Upload never completes | Choose p1-storage-v2 and confirm ClamAV, ingestion and metadata workers are healthy. |
| Advanced analysis unavailable | See [AI and deployment limits](installation.md#ai-and-deployment-limits); configuring the UI does not configure a provider. |

If you need to undo this optional setup, stop the API/stack using [daily operations](operations.md#daily-operations-step-by-step), move only the three local files created in step 3 to a private backup directory (do not delete preexisting custom settings), then restart with the original configuration and URL. Do not remove image/database volumes or generated passwords. Rebuild the UI with `make web-build` after source changes. Use the actual API configuration and read-only mounts; the browser should not hold service credentials.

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
- Structure: `src/core` (API client, errors, session, query keys, job event stream, shell, components) and one folder per area under `src/features` (Library, Upload, Explore, Processing, System). Each exports a `FeatureModule` (`src/core/routing/module.ts`) and is registered in `src/app/modules.ts`; core never imports a feature.
- E2E runs against a running API. It reads `BOOELUO_E2E_CLIENT_TOKEN_FILE`, `BOOELUO_E2E_ADMIN_TOKEN_FILE` and `BOOELUO_E2E_PICTURES` (a directory of local JPEG fixtures; variants are made with Python Pillow) at run time. `PW_CHROMIUM_PATH` selects a system Chromium-based browser when Playwright has none; `SHOTS_DIR` enables the screenshot capture spec.
- Part-2 E2E (Explore, Processing, System) also reads `BOOELUO_E2E_PROVIDER_MOCK` (default `http://127.0.0.1:55750`; its `/healthz` request counts prove that navigation repeats no model request) and `BOOELUO_E2E_C1_DIR` (the mock stack's directory; the provider-outage test stops and restarts the provider mock there and is skipped without it). `SHOTS2_DIR` enables the part-2 screenshot spec. The specs expect a seeded mock stack, for example `C1_REGION_MODE=always env/c1-stack.sh up --mock && env/c1-seed-mock.sh 4 seed-2`.
