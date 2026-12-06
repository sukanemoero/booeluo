#!/usr/bin/env bash
# TLS and authentication failure paths of the Processing roles (P1 B5,
# prompt section 12; docs/security.md "Transport and TLS").
#
# Runs the real role binaries (migrate and outbox, built from this tree) on
# the host against disposable PostgreSQL and NATS containers with TLS and
# password authentication, and checks for each case that a role refuses to
# start or become ready with a clear error, never falls back to plaintext,
# and never prints a password:
#
#   control             PG verify-full + NATS tls:// with the right CA and
#                       passwords: migrate -provision-nats exit 0, outbox ready,
#                       its PostgreSQL sessions use TLS (pg_stat_ssl) and its
#                       NATS connection is TLS (connz tls_version)
#   pg-wrong-password   password authentication failed (28P01)
#   pg-untrusted-ca     verify-full with a CA that did not sign the server
#                       certificate: x509 unknown authority
#   pg-wrong-host       verify-full against host name "localhost" with a
#                       certificate for 127.0.0.1 only: host name mismatch
#   pg-tls-to-plain     verify-full against a server without TLS: refused, no
#                       plaintext session on that server
#   pg-disable-with-ca  sslmode=disable while a CA is configured: configuration
#                       rejected at load (TLS material never silently ignored)
#   pg-plain-to-tls     sslmode=disable (no TLS material) against a server that
#                       only accepts TLS (hostnossl reject): refused by the
#                       server (server-side enforcement; "disable" is plaintext)
#   nats-wrong-password Authorization Violation
#   nats-untrusted-ca   tls:// with a CA that did not sign the server: x509
#   nats-tls-to-plain   tls:// against a server without TLS: refused
#   nats-tls-on-plain-url  tls.* settings with a nats:// URL: configuration
#                       rejected at load (never silently ignored)
#
# Booru authentication (invalid API key) and Booru TLS (untrusted
# certificate) need a Moebooru and are covered by
# TestAccStorageBooruAuthAndTLSFailure (tests/acceptance/storage.sh).
#
#   TLSAUTH_PREFIX=booeluo-tlsauth tests/topology/tlsauth.sh run [case...]
#   tests/topology/tlsauth.sh down
#
# Environment:
#   TLSAUTH_PREFIX     container name prefix (default booeluo-tlsauth); must
#                      match ^booeluo-(acc-)?[a-z0-9][a-z0-9-]{0,30}$
#   TLSAUTH_PORT_BASE  first loopback port (default 56600): +0 PG (TLS only),
#                      +1 PG (no TLS), +2 NATS (TLS), +3 NATS (no TLS),
#                      +4 outbox health listener
#   TLSAUTH_STATE_DIR  disposable certificates, keys, passwords, binaries and
#                      logs (default ${TMPDIR:-/tmp}/booeluo-tlsauth); removed
#                      by `down` unless TLSAUTH_KEEP_STATE=1
#   TLSAUTH_TIMEOUT    seconds a failing role may take to exit (default 90)
#   CONTAINER_ENGINE   podman (default) or docker
#   TLSAUTH_KEEP=1     `run` leaves the containers (remove with `down`)
#
# Exit status 0 when every selected case passed. Nothing outside the four
# containers named <prefix>-{pg-tls,pg-plain,nats-tls,nats-plain} and the
# state directory is created; deploy/secrets is never read.
set -uo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
ENGINE=${CONTAINER_ENGINE:-podman}
PREFIX=${TLSAUTH_PREFIX:-booeluo-tlsauth}
[[ "$PREFIX" =~ ^booeluo-(acc-)?[a-z0-9][a-z0-9-]{0,30}$ && "$PREFIX" != booeluo ]] ||
  { echo "tlsauth.sh: TLSAUTH_PREFIX='$PREFIX' must match ^booeluo-(acc-)?<name>" >&2; exit 2; }
PB=${TLSAUTH_PORT_BASE:-56600}
PG_TLS_PORT=$PB PG_PLAIN_PORT=$((PB + 1)) NATS_TLS_PORT=$((PB + 2)) NATS_PLAIN_PORT=$((PB + 3)) HEALTH="127.0.0.1:$((PB + 4))"
STATE=${TLSAUTH_STATE_DIR:-${TMPDIR:-/tmp}/booeluo-tlsauth}
TIMEOUT=${TLSAUTH_TIMEOUT:-90}
PG_IMAGE=docker.io/pgvector/pgvector:0.8.7-pg18-bookworm@sha256:38681dc6eaf55308e2a4c6de392d131652dcfac70e1263e35cd9b5ea3fe39782
NATS_IMAGE=docker.io/library/nats:2.15.3-alpine3.22@sha256:558394a23dd3c36f2d3a64b51865fd09908010e80a542cea5e75c2af543ed62a
C_PG_TLS="$PREFIX-pg-tls" C_PG_PLAIN="$PREFIX-pg-plain" C_NATS_TLS="$PREFIX-nats-tls" C_NATS_PLAIN="$PREFIX-nats-plain"
ALL_CASES="control pg-wrong-password pg-untrusted-ca pg-wrong-host pg-tls-to-plain pg-disable-with-ca pg-plain-to-tls nats-wrong-password nats-untrusted-ca nats-tls-to-plain nats-tls-on-plain-url"

# Only what a case sets is used.
while read -r v; do unset "$v"; done < <(compgen -e | grep -E '^BOOELUO_' || true)

log() { echo "tlsauth.sh: $*" >&2; }
PASSES=() FAILS=()
pass() { echo "  PASS $*"; PASSES+=("$*"); }
fail() { echo "  FAIL $*"; FAILS+=("$*"); }

rand() { od -An -N24 -tx1 /dev/urandom | tr -d ' \n'; }

# ---------------------------------------------------------------- material
make_certs() {
  local d="$STATE/tls"
  mkdir -p "$d" && chmod 700 "$d"
  for ca in ca untrusted-ca; do
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 \
      -keyout "$d/$ca.key" -out "$d/$ca.crt" -subj "/CN=booeluo tlsauth $ca" 2>/dev/null || return 1
  done
  # Server certificate for 127.0.0.1 only (not "localhost"), signed by ca.
  openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$d/server.key" -out "$d/server.csr" \
    -subj "/CN=127.0.0.1" 2>/dev/null || return 1
  printf 'subjectAltName=IP:127.0.0.1\nextendedKeyUsage=serverAuth\nkeyUsage=digitalSignature\n' >"$d/server.ext"
  openssl x509 -req -in "$d/server.csr" -CA "$d/ca.crt" -CAkey "$d/ca.key" -CAcreateserial -days 1 \
    -extfile "$d/server.ext" -out "$d/server.crt" 2>/dev/null || return 1
  chmod 600 "$d"/*.key
  (umask 077 && rand >"$STATE/pg_password" && rand >"$STATE/nats_password" &&
    rand >"$STATE/pg_wrong_password" && rand >"$STATE/nats_wrong_password")
}

build() {
  mkdir -p "$STATE/bin"
  local r
  for r in migrate outbox; do
    (cd "$ROOT" && go build -o "$STATE/bin/$r" "./cmd/$r") || return 1
  done
}

# ---------------------------------------------------------------- servers
start_servers() {
  local n
  for n in "$C_PG_TLS" "$C_PG_PLAIN" "$C_NATS_TLS" "$C_NATS_PLAIN"; do
    $ENGINE container exists "$n" 2>/dev/null && { log "container $n exists; run: $0 down"; return 1; }
  done
  local pw nw
  pw=$(<"$STATE/pg_password") nw=$(<"$STATE/nats_password")
  printf '%s\n' 'local all all trust' 'hostssl all all all scram-sha-256' 'hostnossl all all all reject' >"$STATE/tls/pg_hba.conf"
  # PostgreSQL with TLS only (key copied and owned by postgres inside).
  $ENGINE run -d --name "$C_PG_TLS" -p "127.0.0.1:$PG_TLS_PORT:5432" -v "$STATE/tls:/tls-in:ro" \
    -e POSTGRES_USER=tlsauth -e POSTGRES_PASSWORD="$pw" -e POSTGRES_DB=tlsauth --entrypoint sh "$PG_IMAGE" -c \
    'mkdir -p /tmp/pgtls && cp /tls-in/server.crt /tls-in/server.key /tls-in/pg_hba.conf /tmp/pgtls/ &&
     chown -R postgres:postgres /tmp/pgtls && chmod 600 /tmp/pgtls/server.key &&
     exec docker-entrypoint.sh postgres -c ssl=on -c ssl_cert_file=/tmp/pgtls/server.crt \
       -c ssl_key_file=/tmp/pgtls/server.key -c hba_file=/tmp/pgtls/pg_hba.conf -c log_connections=on' >/dev/null || return 1
  # PostgreSQL without TLS (ssl off).
  $ENGINE run -d --name "$C_PG_PLAIN" -p "127.0.0.1:$PG_PLAIN_PORT:5432" \
    -e POSTGRES_USER=tlsauth -e POSTGRES_PASSWORD="$pw" -e POSTGRES_DB=tlsauth "$PG_IMAGE" -c log_connections=on >/dev/null || return 1
  # NATS with TLS (server certificate) and password authentication.
  cat >"$STATE/tls/nats.conf" <<EOF
port: 4222
http: 8222
jetstream { store_dir: /data/jetstream }
tls { cert_file: "/tls/server.crt", key_file: "/tls/server.key", timeout: 5 }
authorization { user: tlsauth, password: "$nw" }
EOF
  chmod 600 "$STATE/tls/nats.conf"
  $ENGINE run -d --name "$C_NATS_TLS" -p "127.0.0.1:$NATS_TLS_PORT:4222" -v "$STATE/tls:/tls:ro" \
    "$NATS_IMAGE" -c /tls/nats.conf >/dev/null || return 1
  $ENGINE run -d --name "$C_NATS_PLAIN" -p "127.0.0.1:$NATS_PLAIN_PORT:4222" \
    "$NATS_IMAGE" -js -sd /data/jetstream -m 8222 --user tlsauth --pass "$nw" >/dev/null || return 1
  local i
  for i in $(seq 1 90); do
    $ENGINE exec "$C_PG_TLS" pg_isready -h 127.0.0.1 -U tlsauth >/dev/null 2>&1 &&
      $ENGINE exec "$C_PG_PLAIN" pg_isready -h 127.0.0.1 -U tlsauth >/dev/null 2>&1 &&
      $ENGINE exec "$C_NATS_TLS" wget -q -O /dev/null "http://127.0.0.1:8222/healthz?js-enabled-only=true" 2>/dev/null &&
      $ENGINE exec "$C_NATS_PLAIN" wget -q -O /dev/null "http://127.0.0.1:8222/healthz?js-enabled-only=true" 2>/dev/null && return 0
    sleep 1
  done
  log "servers did not become ready"
  return 1
}

down() {
  $ENGINE rm -f -v "$C_PG_TLS" "$C_PG_PLAIN" "$C_NATS_TLS" "$C_NATS_PLAIN" >/dev/null 2>&1
  [[ ${TLSAUTH_KEEP_STATE:-} == 1 ]] || rm -rf -- "$STATE"
  local left
  left=$($ENGINE ps -a --format '{{.Names}}' | grep -E "^$PREFIX-(pg|nats)-(tls|plain)$" | tr '\n' ' ')
  [[ -z ${left// /} ]] && log "removed (no $PREFIX-* containers left)" || log "LEFT: $left"
}

# ---------------------------------------------------------------- roles
write_config() {
  cat >"$STATE/config.yaml" <<EOF
log:
  level: info
  format: json
shutdown:
  timeout: 20s
health:
  heartbeat_interval: 1s
  stale_after: 3s
postgres:
  host: 127.0.0.1
  port: $PG_TLS_PORT
  database: tlsauth
  user: tlsauth
  sslmode: verify-full
  sslrootcert: $STATE/tls/ca.crt
  max_conns: 4
  password_file: $STATE/pg_password
nats:
  url: tls://127.0.0.1:$NATS_TLS_PORT
  user: tlsauth
  password_file: $STATE/nats_password
  tls:
    ca_file: $STATE/tls/ca.crt
  connect_timeout: 2s
  reconnect_wait: 500ms
  max_reconnects: 5
outbox:
  batch_size: 4
  poll_interval: 200ms
  publish_timeout: 2s
  claim_ttl: 10s
  max_attempts: 100
  backoff_base: 200ms
  backoff_max: 2s
EOF
  # Variant without TLS material (sslmode disable) for pg-plain-to-tls.
  sed -e 's/^  sslmode: verify-full$/  sslmode: disable/' -e '/^  sslrootcert: /d' "$STATE/config.yaml" >"$STATE/config-pg-plain.yaml"
}

# run_role <case> <role> <env...>: runs the role with the case's overrides
# (env assignments) until it exits or TIMEOUT; sets RC, OUT (log path) and
# READY (1 when /health/ready answered 200).
run_role() {
  local c=$1 role=$2; shift 2
  OUT="$STATE/logs/$c.$role.log" READY=0 RC=
  local args=(-config "${CFG:-$STATE/config.yaml}")
  [[ $role == migrate ]] && args+=(-provision-nats)
  env BOOELUO_CONFIG= BOOELUO_HEALTH_LISTEN_ADDRESS="$HEALTH" "$@" "$STATE/bin/$role" "${args[@]}" >"$OUT" 2>&1 &
  local pid=$! i
  for ((i = 0; i < TIMEOUT * 4; i++)); do
    if ! kill -0 "$pid" 2>/dev/null; then wait "$pid"; RC=$?; return 0; fi
    if [[ $role != migrate ]] && curl -fsS -m 1 -o /dev/null "http://$HEALTH/health/ready" 2>/dev/null; then READY=1; fi
    sleep 0.25
  done
  RC=timeout
}

stop_role() { pkill -TERM -f "$STATE/bin/outbox" 2>/dev/null; sleep 1; pkill -KILL -f "$STATE/bin/outbox" 2>/dev/null; true; }

# no_secret <file...>: no password (right or wrong) in the output.
no_secret() {
  local f s
  for s in pg_password nats_password pg_wrong_password nats_wrong_password; do
    for f in "$@"; do
      grep -qF -- "$(<"$STATE/$s")" "$f" && { echo "    $f contains $s"; return 1; }
    done
  done
  return 0
}

# first error line of a role log, for the report.
err_line() { { grep -m1 -E '"level":"ERROR"|error|Error' "$1" || tail -1 "$1"; } | cut -c1-400; }

# expect_refused <case> <regexp> <env...>: migrate and outbox both fail
# (non-zero exit, outbox never ready), the error matches regexp, no secret.
expect_refused() {
  local c=$1 re=$2; shift 2
  local ok=0 role
  for role in migrate outbox; do
    run_role "$c" "$role" "$@"
    echo "    $role: exit $RC ready=$READY: $(err_line "$OUT")"
    [[ $RC != 0 && $RC != timeout && $READY == 0 ]] || { echo "    $role did not refuse (exit $RC, ready $READY)"; ok=1; }
    grep -qE -- "$re" "$OUT" || { echo "    $role error does not match /$re/"; ok=1; }
    no_secret "$OUT" || ok=1
  done
  stop_role
  return $ok
}

pg_sessions() { # <container> -> number of tlsauth client sessions over TCP
  $ENGINE exec "$1" psql -X -At -U tlsauth -d tlsauth -c \
    "select count(*) from pg_stat_activity where usename='tlsauth' and client_addr is not null and pid <> pg_backend_pid()" 2>/dev/null | tail -1
}
authorized_count() { $ENGINE logs "$1" 2>&1 | grep -c 'connection authorized: user=tlsauth' ; }

case_control() {
  local ok=0
  run_role control migrate
  echo "    migrate -provision-nats: exit $RC"
  [[ $RC == 0 ]] || { echo "    $(tail -3 "$OUT")"; ok=1; }
  env BOOELUO_CONFIG= BOOELUO_HEALTH_LISTEN_ADDRESS="$HEALTH" "$STATE/bin/outbox" -config "$STATE/config.yaml" >"$STATE/logs/control.outbox.log" 2>&1 &
  local i ready=0
  for ((i = 0; i < 240; i++)); do
    curl -fsS -m 1 -o /dev/null "http://$HEALTH/health/ready" 2>/dev/null && { ready=1; break; }
    sleep 0.25
  done
  echo "    outbox ready: $ready"
  [[ $ready == 1 ]] || ok=1
  local ssl
  ssl=$($ENGINE exec "$C_PG_TLS" psql -X -At -U tlsauth -d tlsauth -c \
    "select s.ssl, s.version, count(*) from pg_stat_ssl s join pg_stat_activity a using (pid)
      where a.usename='tlsauth' and a.client_addr is not null and a.pid <> pg_backend_pid() group by 1, 2" 2>/dev/null)
  echo "    PostgreSQL client sessions (ssl|version|count): $(tr '\n' ' ' <<<"$ssl")"
  grep -q '^t|TLSv1\.[23]|' <<<"$ssl" && ! grep -q '^f|' <<<"$ssl" || ok=1
  local connz
  connz=$($ENGINE exec "$C_NATS_TLS" wget -q -O - "http://127.0.0.1:8222/connz?auth=true" 2>/dev/null)
  local n tlsn
  n=$(jq '[.connections[] | select(.authorized_user == "tlsauth")] | length' <<<"$connz")
  tlsn=$(jq '[.connections[] | select(.authorized_user == "tlsauth" and (.tls_version // "") != "")] | length' <<<"$connz")
  echo "    NATS connections of tlsauth: $n, with TLS: $tlsn ($(jq -c '[.connections[] | {tls_version, tls_cipher_suite}] | unique' <<<"$connz"))"
  [[ ${n:-0} -ge 1 && $n == "$tlsn" ]] || ok=1
  no_secret "$STATE/logs/control.migrate.log" "$STATE/logs/control.outbox.log" || ok=1
  stop_role
  return $ok
}

case_pg_tls_to_plain() {
  local before after
  before=$(authorized_count "$C_PG_PLAIN")
  expect_refused pg-tls-to-plain 'server refused TLS connection' BOOELUO_POSTGRES_PORT="$PG_PLAIN_PORT" || return 1
  after=$(authorized_count "$C_PG_PLAIN")
  echo "    plaintext server: tlsauth logins before $before, after $after; sessions now $(pg_sessions "$C_PG_PLAIN")"
  [[ $before == "$after" ]]
}

case_pg_plain_to_tls() {
  CFG="$STATE/config-pg-plain.yaml" expect_refused pg-plain-to-tls 'no pg_hba.conf entry.*no encryption|28000' || return 1
  echo "    server log: $($ENGINE logs "$C_PG_TLS" 2>&1 | grep -m1 'no encryption' | cut -c1-200)"
}

run_case() {
  echo "=== case $1"
  case $1 in
  control) case_control ;;
  pg-wrong-password) expect_refused "$1" 'password authentication failed|28P01' BOOELUO_POSTGRES_PASSWORD_FILE="$STATE/pg_wrong_password" ;;
  pg-untrusted-ca) expect_refused "$1" 'x509: certificate signed by unknown authority|failed to verify certificate' \
    BOOELUO_POSTGRES_SSLROOTCERT="$STATE/tls/untrusted-ca.crt" ;;
  pg-wrong-host) expect_refused "$1" 'certificate is valid for 127.0.0.1, not localhost|not valid for any names, but wanted to match localhost' \
    BOOELUO_POSTGRES_HOST=localhost ;;
  pg-disable-with-ca) expect_refused "$1" 'postgres TLS material is configured but postgres.sslmode is disable' BOOELUO_POSTGRES_SSLMODE=disable ;;
  pg-tls-to-plain) case_pg_tls_to_plain ;;
  pg-plain-to-tls) case_pg_plain_to_tls ;;
  nats-wrong-password) expect_refused "$1" '[Aa]uthorization [Vv]iolation' BOOELUO_NATS_PASSWORD_FILE="$STATE/nats_wrong_password" ;;
  nats-untrusted-ca) expect_refused "$1" 'x509: certificate signed by unknown authority|failed to verify certificate' \
    BOOELUO_NATS_TLS_CA_FILE="$STATE/tls/untrusted-ca.crt" ;;
  nats-tls-to-plain) expect_refused "$1" 'secure connection not available' BOOELUO_NATS_URL="tls://127.0.0.1:$NATS_PLAIN_PORT" ;;
  nats-tls-on-plain-url) expect_refused "$1" 'nats.url does not use the tls:// scheme' BOOELUO_NATS_URL="nats://127.0.0.1:$NATS_TLS_PORT" ;;
  *) echo "  unknown case $1"; return 2 ;;
  esac
}

case "${1:-}" in
run)
  shift
  cases=${*:-$ALL_CASES}
  mkdir -p "$STATE/logs" && chmod 700 "$STATE"
  [[ ${TLSAUTH_KEEP:-} == 1 ]] || trap down EXIT
  make_certs || { log "certificate generation failed"; exit 1; }
  build || { log "build failed"; exit 1; }
  write_config
  start_servers || exit 1
  summary=() rc=0
  for c in $cases; do
    if run_case "$c"; then summary+=("PASS $c"); else summary+=("FAIL $c"); rc=1; fi
  done
  echo "=== tlsauth summary"
  printf '%s\n' "${summary[@]}"
  exit $rc
  ;;
down) down ;;
*)
  echo "usage: $0 run [case...] | down" >&2
  exit 2
  ;;
esac
