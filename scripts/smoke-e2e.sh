#!/usr/bin/env bash
# Read-only checks against a running platform.
# usage: smoke-e2e.sh [public-origin] [pki-dir] [core-url] [backend-url]
set -euo pipefail

ORIGIN="${1:-http://127.0.0.1:8080}"
PKI="${2:-${XDG_DATA_HOME:-$HOME/.local/share}/booeluo/pki}"
CORE="${3:-https://127.0.0.1:18444}"
BACKEND="${4:-https://127.0.0.1:18445}"
CURL=(curl -sS --max-time 10 --noproxy '*' --cacert "$PKI/ca.crt")
MTLS=("${CURL[@]}" --cert "$PKI/frontend/frontend-client.crt" --key "$PKI/frontend/frontend-client.key")
failed=0

check() { # description, command...
  local what="$1"; shift
  if "$@" >/dev/null 2>&1; then echo "[PASS] $what"; else echo "[FAIL] $what" >&2; failed=1; fi
}
status_is() { # expected, curl command...
  local want="$1"; shift
  [[ "$("$@" -o /dev/null -w '%{http_code}')" == "$want" ]]
}
refused() { # the TLS handshake itself must fail; a closed port (7) is not a refusal
  local code=0
  "$@" -o /dev/null || code=$?
  [[ "$code" == 35 || "$code" == 56 ]]
}
no_private_key() {
  local body
  body="$("${CURL[@]}" "$ORIGIN/ca.crt")" && [[ "$body" != *'PRIVATE KEY'* ]]
}
all_ready() {
  "${CURL[@]}" -f "$ORIGIN/v1/frontend/readiness" |
    jq -e '[.security, .core, .backend | select(.configured)] | length > 0 and all(.state == "online")'
}
login_page() {
  # The BFF redirects to Keycloak, which must accept our redirect_uri and show its form.
  local target
  target="$("${CURL[@]}" -o /dev/null -w '%{redirect_url}' "$ORIGIN/auth/login")"
  [[ "$target" == https://*/protocol/openid-connect/auth* ]] && status_is 200 "${CURL[@]}" "$target"
}

check "ingress serves the Frontend" status_is 200 "${CURL[@]}" "$ORIGIN/"
check "Frontend reaches its peers" all_ready
check "login leads to the Keycloak form" login_page
check "Core refuses a client without certificate" refused "${CURL[@]}" "$CORE/core/v1/readiness"
check "Backend refuses a client without certificate" refused "${CURL[@]}" "$BACKEND/v1/capabilities"
check "Core is ready over mTLS" status_is 200 "${MTLS[@]}" "$CORE/core/v1/readiness"
check "Backend answers over mTLS" status_is 200 "${MTLS[@]}" "$BACKEND/v1/capabilities"
check "/ca.crt exposes no private key" no_private_key
exit "$failed"
