#!/bin/sh
# Processing PostgreSQL privilege provisioning (docs/operations.md#processing-database-roles).
#
#   provision.sh apply   create/enforce the migration and runtime roles, grants,
#                        default privileges and pgvector; verify; test both logins
#   provision.sh check   read-only: verify the privilege model and both logins
#
# Normally run through `make processing-db-provision` / `make processing-db-check`
# (deploy/postgres/processing.mk), which start the one-shot Compose service
# `db-provision` (pinned PostgreSQL image, psql) with the secrets below.
# It also runs on any host with psql (external servers): set the variables.
#
# Safety: one transaction (all or nothing); idempotent; never drops, resets or
# deletes anything; never changes the password of an existing role (rotation
# is manual); objects owned by another role are refused unless that owner is
# adopted explicitly (PROVISION_ADOPT_OWNER). Passwords are never printed or
# passed on a command line.
#
# Inputs (environment; defaults match deploy/compose.yaml):
#   PROVISION_HOST / _PORT / _DATABASE / _SCHEMA     postgres / 5432 / booeluo_processing / public
#   PROVISION_ADMIN_USER                             booeluo_processing (the bootstrap superuser)
#   PROVISION_ADMIN_PASSWORD_FILE                    /run/secrets/postgres_password
#   PROVISION_MIGRATOR_USER / _PASSWORD_FILE         booeluo_migrator / /run/secrets/postgres_migrator_password
#   PROVISION_APP_USER / _PASSWORD_FILE              booeluo_app / /run/secrets/postgres_app_password
#   PROVISION_ADOPT_OWNER                            empty; the role owning an existing installation's
#                                                    objects (e.g. booeluo_processing), apply only
#   PROVISION_WAIT                                   seconds to wait for the server (default 60)
#   PGSSLMODE, PGSSLROOTCERT, ...                    standard libpq variables (TLS)
#
# Exit status: 0 ok, 2 invalid input, 3 refused or model not satisfied (nothing
# changed by a refused apply), 4 a role cannot log in with its secret file, 1 other.
set -eu

MODE="${1:-apply}"
case "$MODE" in apply | check) ;; *) echo "provision: unknown action '$MODE' (apply|check)" >&2; exit 2 ;; esac

HOST="${PROVISION_HOST:-postgres}"
PORT="${PROVISION_PORT:-5432}"
DB="${PROVISION_DATABASE:-booeluo_processing}"
SCHEMA="${PROVISION_SCHEMA:-public}"
ADMIN="${PROVISION_ADMIN_USER:-booeluo_processing}"
ADMIN_PW_FILE="${PROVISION_ADMIN_PASSWORD_FILE:-/run/secrets/postgres_password}"
MIG="${PROVISION_MIGRATOR_USER:-booeluo_migrator}"
MIG_PW_FILE="${PROVISION_MIGRATOR_PASSWORD_FILE:-/run/secrets/postgres_migrator_password}"
APP="${PROVISION_APP_USER:-booeluo_app}"
APP_PW_FILE="${PROVISION_APP_PASSWORD_FILE:-/run/secrets/postgres_app_password}"
ADOPT="${PROVISION_ADOPT_OWNER:-}"
WAIT="${PROVISION_WAIT:-60}"
# Database-wide advisory key of the migration lock ("booeluo1",
# internal/infrastructure/postgres/migrate.go): provisioning never runs
# concurrently with `migrate`.
LOCK_KEY=7093010419533836081
SQL="$(dirname "$0")/provision.sql"

say() { echo "provision: $*"; }
fail() { echo "provision: $1" >&2; exit "${2:-1}"; }

ident() { # name value: lowercase SQL identifier, as postgres.schema/user validation
	printf '%s' "$2" | grep -Eq '^[a-z_][a-z0-9_]{0,62}$' || fail "$1='$2' is not a valid identifier ([a-z_][a-z0-9_]*, at most 63 bytes)" 2
}
ident PROVISION_DATABASE "$DB"
ident PROVISION_SCHEMA "$SCHEMA"
ident PROVISION_ADMIN_USER "$ADMIN"
ident PROVISION_MIGRATOR_USER "$MIG"
ident PROVISION_APP_USER "$APP"
[ -z "$ADOPT" ] || ident PROVISION_ADOPT_OWNER "$ADOPT"
case "$SCHEMA" in pg_* | information_schema) fail "PROVISION_SCHEMA='$SCHEMA' is a system schema" 2 ;; esac
case "$PORT" in '' | *[!0-9]*) fail "PROVISION_PORT='$PORT' is not a port" 2 ;; esac
case "$WAIT" in '' | *[!0-9]*) fail "PROVISION_WAIT='$WAIT' is not a number of seconds" 2 ;; esac
[ "$MIG" != "$APP" ] || fail "the migration and runtime roles must differ ($MIG)" 2
for r in "$MIG" "$APP"; do
	[ "$r" != "$ADMIN" ] || fail "role $r must not be the administrator $ADMIN (that is the legacy superuser mode, docs/operations.md)" 2
	[ "$r" != "$ADOPT" ] || fail "PROVISION_ADOPT_OWNER must be the previous owner, not $r" 2
done
[ "$MODE" = apply ] || [ -z "$ADOPT" ] || fail "PROVISION_ADOPT_OWNER applies to apply only" 2
[ -f "$SQL" ] || fail "missing $SQL"

# read_secret file -> stdout: one line, non-empty, one trailing newline removed
# (as the roles read secrets, internal/core/secrets).
read_secret() {
	[ -f "$1" ] && [ -r "$1" ] || fail "secret file $1 is missing or unreadable" 2
	[ "$(wc -l <"$1")" -le 1 ] || fail "secret file $1 has more than one line" 2
	v="$(tr -d '\r\n' <"$1")"
	[ -n "$v" ] || fail "secret file $1 is empty" 2
	printf '%s' "$v"
}
# psql_quote value -> a single-quoted psql meta-command argument.
psql_quote() { printf "'%s'" "$(printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e "s/'/\\\\'/g")"; }

ADMIN_PW="$(read_secret "$ADMIN_PW_FILE")"
MIG_PW=""; APP_PW=""
if [ "$MODE" = apply ] || [ -e "$MIG_PW_FILE" ]; then MIG_PW="$(read_secret "$MIG_PW_FILE")"; fi
if [ "$MODE" = apply ] || [ -e "$APP_PW_FILE" ]; then APP_PW="$(read_secret "$APP_PW_FILE")"; fi
[ "$MODE" = check ] || { [ "$MIG_PW" != "$ADMIN_PW" ] && [ "$APP_PW" != "$ADMIN_PW" ] && [ "$MIG_PW" != "$APP_PW" ]; } ||
	fail "the administrator, migration and runtime passwords must all differ" 2

export PGCONNECT_TIMEOUT="${PGCONNECT_TIMEOUT:-5}" PGAPPNAME=booeluo-db-provision
i=0
until PGPASSWORD="$ADMIN_PW" pg_isready -q -h "$HOST" -p "$PORT" -d "$DB" -U "$ADMIN"; do
	i=$((i + 1))
	[ "$i" -lt "$WAIT" ] || fail "PostgreSQL at $HOST:$PORT is not accepting connections after ${WAIT}s"
	sleep 1
done

say "$MODE: database $DB at $HOST:$PORT, schema $SCHEMA, migration role $MIG, runtime role $APP${ADOPT:+, adopting objects of $ADOPT}"
[ "$SCHEMA" = public ] && PUB=true || PUB=false
[ "$MODE" = apply ] && APPLY=true || APPLY=false
# Role passwords are sent as SCRAM-SHA-256 verifiers computed here (perl,
# Digest::SHA), so the plaintext never reaches the server (statement logs,
# pg_stat_activity, whatever the server's logging settings). The verifiers
# reach psql on standard input only (psql variables), never argv.
scram_verifier() {
	[ -n "$1" ] || { printf ''; return 0; }
	printf '%s' "$1" | perl -MDigest::SHA=hmac_sha256,sha256 -MMIME::Base64 -e '
	  local $/; my $pw = <STDIN>;
	  die "password must be printable ASCII\n" unless $pw =~ /\A[\x21-\x7e]+\z/;
	  open(my $r, "<:raw", "/dev/urandom") or die "urandom: $!\n";
	  read($r, my $salt, 16) == 16 or die "urandom: short read\n";
	  my $it = 4096; my $u = hmac_sha256($salt . pack("N", 1), $pw); my $k = $u;
	  for (2 .. $it) { $u = hmac_sha256($u, $pw); $k ^= $u; }
	  my $ck = hmac_sha256("Client Key", $k); my $sk = hmac_sha256("Server Key", $k);
	  my $e = sub { encode_base64($_[0], "") };
	  print "SCRAM-SHA-256\$$it:" . $e->($salt) . "\$" . $e->(sha256($ck)) . ":" . $e->($sk);'
}
MIG_VER="$(scram_verifier "$MIG_PW")" || fail "cannot compute the migration role verifier" 2
APP_VER="$(scram_verifier "$APP_PW")" || fail "cannot compute the runtime role verifier" 2
set +e
{
	printf '\\set migrator_pw %s\n' "$(psql_quote "$MIG_VER")"
	printf '\\set app_pw %s\n' "$(psql_quote "$APP_VER")"
	cat "$SQL"
} | PGPASSWORD="$ADMIN_PW" psql -X -q --no-psqlrc --single-transaction -v ON_ERROR_STOP=1 \
	-h "$HOST" -p "$PORT" -U "$ADMIN" -d "$DB" \
	-v db="$DB" -v schema="$SCHEMA" -v migrator="$MIG" -v app="$APP" -v adopt="$ADOPT" \
	-v apply="$APPLY" -v schema_is_public="$PUB" -v lock_key="$LOCK_KEY" -f -
rc=$?
set -e
if [ "$rc" -ne 0 ]; then
	if [ "$MODE" = apply ]; then
		fail "apply failed or was refused (exit $rc); the transaction was rolled back, nothing was changed" 3
	fi
	fail "check failed (exit $rc): the privilege model is not satisfied" 3
fi

# Both roles must log in with their secret files. Provisioning never changes
# an existing role's password, so a mismatch means the secret file is not the
# one the role was created with.
login() { # role password label
	if [ -z "$2" ]; then say "skipped login test of $1 (no secret file)"; return 0; fi
	got="$(PGPASSWORD="$2" psql -X -At --no-psqlrc -h "$HOST" -p "$PORT" -U "$1" -d "$DB" \
		-c 'SELECT current_user, rolsuper FROM pg_roles WHERE rolname = current_user' 2>&1)" || {
		echo "$got" | sed 's/^/  /' >&2
		fail "$1 cannot log in with $3: the role existed before with another password (provisioning never rotates passwords); restore the original secret file or rotate explicitly (docs/operations.md#rotating-database-passwords)" 4
	}
	[ "$got" = "$1|f" ] || fail "login test of $1 returned '$got' (expected a non-superuser session)" 3
	say "login ok: $1"
}
login "$MIG" "$MIG_PW" "$MIG_PW_FILE"
login "$APP" "$APP_PW" "$APP_PW_FILE"
say "$MODE complete"
