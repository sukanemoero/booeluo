# Embedded API documentation

The API serves the same embedded OpenAPI 3.1 specification used by the repository.
Swagger UI is vendored at a fixed upstream revision and runs within the existing
API binary. No CDN, validator service, extra port, or Node runtime is needed.

Opt in to the following settings in the API configuration:

```yaml
api:
  session:
    enabled: true
  docs:
    enabled: true
    try_it_out: false
```

Restart the API using the normal deployment workflow. Sign in as an administrator
via the existing same-origin browser UI/session, then open `/docs/` on the API
origin. Direct access without an administrator session is refused. The spec at
`/openapi.yaml` can also be retrieved with the administrator's existing Bearer
authentication. Do not put tokens into URLs or share authenticated request snippets.
Both documentation routes and all assets are disabled by default, and the SPA
cannot serve them when disabled. Use root-origin reverse proxy routing for
`/docs/` and `/openapi.yaml`; non-root proxy prefixes are not supported by this
configuration.

For isolated development only, explicitly set `try_it_out: true`. Real requests
use the existing API auth, CSRF, authorization, and validation. The documentation
client is not an access-control mechanism. The same-origin session supplies the
CSRF header; bearer authentication keeps its existing precedence. SSE is better
tested with a streaming CLI client. Revoke the session when finished.

The exact distribution is recorded in internal/modules/api/swagger/UPSTREAM.md.
Browser/CSP, offline, proxy and OpenAPI 3.1 semantic validation are acceptance
checks; do not enable on a public production service before those checks.

For interactive browser access the existing session configuration must explicitly allow admin sessions (`api.session.enabled: true`, `api.session.allow_admin: true`). Use the API's own same-origin session, not an exposed development gateway or a public bearer token.
