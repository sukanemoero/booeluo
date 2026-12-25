#!/usr/bin/env bash
# Live read-only smoke verification for a running Booeluo platform instance.
set -euo pipefail

PUBLIC_ORIGIN="${1:-https://127.0.0.1:8443}"
CA_CERT="${2:-${XDG_DATA_HOME:-$HOME/.local/share}/booeluo/pki/ca.crt}"
CORE_URL="${3:-https://127.0.0.1:18444}"
BACKEND_URL="${4:-https://127.0.0.1:18445}"
WORKLOAD_CERT="${5:-${XDG_DATA_HOME:-$HOME/.local/share}/booeluo/pki/frontend/frontend-client.crt}"
WORKLOAD_KEY="${6:-${XDG_DATA_HOME:-$HOME/.local/share}/booeluo/pki/frontend/frontend-client.key}"

echo "==> 1. Main Caddy /healthz"
curl -fsS --cacert "$CA_CERT" "$PUBLIC_ORIGIN/healthz" >/dev/null && echo "[PASS] ingress /healthz"

echo "==> 2. Frontend readiness (security, core, backend)"
curl -fsS --cacert "$CA_CERT" "$PUBLIC_ORIGIN/v1/frontend/readiness" | jq .

echo "==> 3. Negative mTLS fail-closed check (missing client cert MUST fail TLS handshake)"
if curl -sS --max-time 5 --cacert "$CA_CERT" "$BACKEND_URL/v1/capabilities" >/dev/null 2>&1; then
  echo "[FAIL] Backend accepted request without client cert!" >&2
  exit 1
else
  echo "[PASS] Backend rejected missing client cert"
fi

if curl -sS --max-time 5 --cacert "$CA_CERT" "$CORE_URL/core/v1/readiness" >/dev/null 2>&1; then
  echo "[FAIL] Core accepted request without client cert!" >&2
  exit 1
else
  echo "[PASS] Core rejected missing client cert"
fi

echo "==> 4. Authenticated mTLS readiness checks"
curl -fsS --cacert "$CA_CERT" --cert "$WORKLOAD_CERT" --key "$WORKLOAD_KEY" "$CORE_URL/core/v1/readiness" | jq .
curl -fsS --cacert "$CA_CERT" --cert "$WORKLOAD_CERT" --key "$WORKLOAD_KEY" "$BACKEND_URL/v1/capabilities" | jq .

echo "==> 5. Public /ca.crt serves certificate ONLY (no private key)"
ca_body="$(curl -fsS --cacert "$CA_CERT" "$PUBLIC_ORIGIN/ca.crt" || true)"
if [[ -n "$ca_body" ]] && echo "$ca_body" | grep -q "PRIVATE KEY"; then
  echo "[FAIL] /ca.crt leaked a private key!" >&2
  exit 1
fi
echo "[PASS] /ca.crt check clean"
