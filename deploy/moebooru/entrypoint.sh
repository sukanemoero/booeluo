#!/bin/sh
# booeluo Moebooru container entrypoint (P1 B2).
#
#   server     (default) Puma as the runtime role:
#                booru-config exec -- bundle exec puma -C config/puma.rb
#   setup      one-shot: native migrations as the owner role
#                (booru-config exec -migration -- rails db:prepare), then the
#                account task (setup_accounts.rb) as the runtime role
#   migrate    native migrations only (owner role)
#   accounts   account task only (runtime role)
#   provision  one-shot database/role provisioning with the server
#              administrative credential (provision.sh)
#   check      redacted effective native database settings
#              (booru-config check [-migration])
#
# booru-config reads the booeluo configuration ($BOOELUO_CONFIG, mounted
# read-only) and hands the connection to Rails as MB_DATABASE_URL in the
# process environment only; it is never written to a file. BOOELUO_*
# variables are removed from the Rails process environment, so the
# configuration path reaches the account task as MB_BOOELUO_CONFIG.
set -eu
cd /app
: "${BOOELUO_CONFIG:?BOOELUO_CONFIG (the mounted booeluo configuration) is required}"
export MB_BOOELUO_CONFIG="$BOOELUO_CONFIG"

migrate() {
	echo "moebooru-entrypoint: native migrations (booru.migration.postgres)"
	booru-config exec -migration -- bundle exec rails db:prepare
}
accounts() {
	echo "moebooru-entrypoint: account setup (booru.postgres)"
	booru-config exec -- bundle exec rails runner /opt/booeluo-moebooru/setup_accounts.rb
}

cmd="${1:-server}"
[ "$#" -gt 0 ] && shift
case "$cmd" in
server)
	exec booru-config exec -- bundle exec puma -C config/puma.rb "$@" ;;
setup) migrate; accounts ;;
migrate) migrate ;;
accounts) accounts ;;
provision) exec /opt/booeluo-moebooru/provision.sh ;;
check) exec booru-config check "$@" ;;
*) echo "moebooru-entrypoint: unknown command '$cmd' (server|setup|migrate|accounts|provision|check)" >&2; exit 2 ;;
esac
