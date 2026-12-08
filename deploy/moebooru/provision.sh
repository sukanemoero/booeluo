#!/bin/sh
# booeluo Moebooru database provisioning (P1 B2): `moebooru-entrypoint provision`.
#
# Explicit one-shot step with the PostgreSQL server's administrative
# credential (postgres-booru: booru_admin; shared bundled postgres: its
# bundled administrator). Creates, when missing, the owner role (native
# migrations), the runtime role and the database, and grants the runtime
# role DML-only privileges (provision.sql). Idempotent; never drops, never
# resets a password, never changes an existing role or database owner.
#
# Targets come from the mounted booeluo configuration through booru-config:
# host, port, database, sslmode, CA and the runtime user from booru.postgres,
# the owner user from booru.migration.postgres. Afterwards both roles must
# log in with their configured secrets and the runtime role must be unable
# to create objects; a mismatch fails (it is reported, never fixed).
#
# Environment:
#   MB_PROVISION_ADMIN_USER           administrative role (required)
#   MB_PROVISION_ADMIN_PASSWORD_FILE  its password (default /run/secrets/booru_db_admin_password)
#   MB_PROVISION_ADMIN_DATABASE       maintenance database (default postgres)
#   MB_OWNER_PASSWORD_FILE            owner password (default /run/secrets/moebooru_owner_password)
#   MB_APP_PASSWORD_FILE              runtime password (default /run/secrets/moebooru_app_password)
# The passwords must be the files booru.migration.postgres.password_file and
# booru.postgres.password_file point to (checked by the login test).
set -eu

die() { echo "provision: $*" >&2; exit 1; }

: "${MB_PROVISION_ADMIN_USER:?MB_PROVISION_ADMIN_USER is required}"
admin_pw_file="${MB_PROVISION_ADMIN_PASSWORD_FILE:-/run/secrets/booru_db_admin_password}"
owner_pw_file="${MB_OWNER_PASSWORD_FILE:-/run/secrets/moebooru_owner_password}"
app_pw_file="${MB_APP_PASSWORD_FILE:-/run/secrets/moebooru_app_password}"
for f in "$admin_pw_file" "$owner_pw_file" "$app_pw_file"; do
	[ -r "$f" ] && [ -s "$f" ] || die "secret file $f is missing or empty"
done

# field <line> <key>: value of key=value in a booru-config check line.
field() { printf '%s\n' "$1" | tr ' ' '\n' | sed -n "s/^$2=//p" | head -n1; }

rt="$(booru-config check | head -n1)" || die "booru-config check failed"
mig="$(booru-config check -migration | head -n1)" || die "booru-config check -migration failed"
host="$(field "$rt" host)"; port="$(field "$rt" port)"; db="$(field "$rt" database)"
app="$(field "$rt" user)"; owner="$(field "$mig" user)"
sslmode="$(field "$rt" sslmode)"; ca="$(field "$rt" ca_file | tr -d '"')"
[ -n "$host" ] && [ -n "$port" ] && [ -n "$db" ] && [ -n "$app" ] && [ -n "$owner" ] || die "incomplete booru configuration: $rt / $mig"
[ "$owner" != "$app" ] || die "owner and runtime roles must differ"
[ "$owner" != "$MB_PROVISION_ADMIN_USER" ] && [ "$app" != "$MB_PROVISION_ADMIN_USER" ] ||
	die "the Moebooru roles must not be the administrative role $MB_PROVISION_ADMIN_USER"
echo "provision: server $host:$port (sslmode $sslmode) as $MB_PROVISION_ADMIN_USER: database $db, owner $owner, runtime $app"

# SCRAM-SHA-256 verifiers are computed here so plaintext passwords never
# reach the server (statement logs, pg_stat_activity).
verifier() {
	ruby -ropenssl -rbase64 -rsecurerandom -e '
	  pw = File.read(ARGV[0]).strip
	  abort "provision: password in #{ARGV[0]} must be printable ASCII" unless pw.match?(/\A[\x21-\x7e]+\z/)
	  salt = SecureRandom.random_bytes(16); it = 4096
	  salted = OpenSSL::KDF.pbkdf2_hmac(pw, salt: salt, iterations: it, length: 32, hash: "SHA256")
	  ck = OpenSSL::HMAC.digest("SHA256", salted, "Client Key")
	  sk = OpenSSL::HMAC.digest("SHA256", salted, "Server Key")
	  e = ->(b) { Base64.strict_encode64(b) }
	  print "SCRAM-SHA-256$#{it}:#{e[salt]}$#{e[OpenSSL::Digest::SHA256.digest(ck)]}:#{e[sk]}"' "$1"
}
MB_PROVISION_OWNER_VERIFIER="$(verifier "$owner_pw_file")" || die "cannot read $owner_pw_file"
MB_PROVISION_APP_VERIFIER="$(verifier "$app_pw_file")" || die "cannot read $app_pw_file"
export MB_PROVISION_OWNER_VERIFIER MB_PROVISION_APP_VERIFIER

PGHOST="$host" PGPORT="$port" PGUSER="$MB_PROVISION_ADMIN_USER" PGDATABASE="${MB_PROVISION_ADMIN_DATABASE:-postgres}" \
PGSSLMODE="$sslmode" PGSSLROOTCERT="${ca:-}" PGPASSWORD="$(cat "$admin_pw_file")" PGAPPNAME=booeluo-moebooru-provision \
	psql -X -q -v db="$db" -v owner="$owner" -v app="$app" -f /opt/booeluo-moebooru/provision.sql ||
	die "provisioning failed (nothing was dropped or reset)"
unset MB_PROVISION_OWNER_VERIFIER MB_PROVISION_APP_VERIFIER

# Both roles log in with the configured secrets; the runtime role cannot
# create objects in the database.
check_login() {
	label="$1"; shift
	# shellcheck disable=SC2016
	(cd /app && booru-config exec "$@" -- bundle exec ruby -rpg -e '
	  c = PG.connect(ENV.fetch("MB_DATABASE_URL"), application_name: "booeluo-moebooru-provision-check")
	  u = c.exec_params("SELECT current_user, current_database(), has_database_privilege(current_user, current_database(), $1) AS dbc, has_schema_privilege(current_user, $2, $1) AS sc", ["CREATE", "public"]).first
	  puts "provision: login ok: #{u["current_user"]}@#{u["current_database"]} database-create=#{u["dbc"]} public-create=#{u["sc"]}"
	  exit(ARGV[0] == "runtime" && (u["dbc"] == "t" || u["sc"] == "t") ? 4 : 0)' "$label")
}
check_login owner -migration || die "the owner role cannot log in with booru.migration.postgres (existing role password differs? not changed)"
check_login runtime || die "the runtime role cannot log in with booru.postgres, or can create objects (not changed)"
echo "provision: done"
