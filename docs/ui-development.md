# UI development against the API

The API is also the backend for the browser UI. The UI is a single-page
application that talks only to `/v1/*` on the API. The contract is
[`api/openapi.yaml`](../api/openapi.yaml), version `0.2.0-s7a` or later.

## How the browser authenticates

- **Browser session.** `POST /v1/session {"token": "<principal token>"}` exchanges a configured principal token once for a session cookie.
  - The token is never stored or returned by the server, and the UI must not keep it after login.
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

See the run's `env/c1-stack.sh` and `env/c1-seed-mock.sh` (outside the repository) for the local mock stack with seeded data.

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
