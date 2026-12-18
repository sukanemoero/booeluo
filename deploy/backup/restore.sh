#!/usr/bin/env bash
# Restore a booeluo backup (deploy/backup/backup.sh) into a NEW, disposable
# Compose project, and verify it (deploy/backup/README.md). Normally run
# through deploy/backup/backup.mk.
#
#   deploy/backup/restore.sh plan     verify the backup and every guard; print the plan (changes nothing)
#   deploy/backup/restore.sh restore  guards, then: secrets -> bootstrap -> Booru provisioning ->
#                                     pg_restore of every database -> volume copies -> data
#                                     verification (row counts, table content fingerprints,
#                                     migrations, file hashes) -> start
#   deploy/backup/restore.sh verify   semantic verification of a restored, running project (read-only)
#
# A restore NEVER targets an existing project: it refuses (exit 3, nothing
# changed) when the target project has any container, volume or network,
# is the source project or the default project `booeluo`, when the secrets
# directory or bootstrap state file already exist, or when a host port is a
# default port or already in use. It never deletes anything; a failed
# restore leaves the disposable project behind for inspection (remove it
# with `compose -p <project> down -v`).
#
# Environment:
#   BACKUP_PATH                  backup directory (…/bk-<id>) (required)
#   RESTORE_SECRETS              secrets bundle (backup.sh secrets) (required for restore:
#                                Moebooru's password salt and service API key must match the dump)
#   COMPOSE_PROJECT_NAME         target project (required; new)
#   BOOELUO_SECRETS_DIR          target secrets directory, absolute, must not exist (or be empty)
#   BOOELUO_BOOTSTRAP_STATE      target bootstrap state file, absolute, must not exist
#   BOOELUO_API_HOST_PORT, BOOELUO_POSTGRES_HOST_PORT, BOOELUO_NATS_HOST_PORT,
#   BOOELUO_BOORU_POSTGRES_HOST_PORT (two-server backups)   target loopback ports (required, free,
#                                not the defaults 8080/5432/5433/4222)
#   BACKUP_EXPECT_SHA256         the backup digest printed by `backup` (sha256 of its SHA256SUMS,
#                                which covers manifest.json and every dump and archive), kept
#                                out of band; the restore refuses on a mismatch. Without it the
#                                backup directory is trusted as it is (its checksums only detect
#                                accidental damage, not a deliberate rewrite of the directory).
#   RESTORE_START                0: stop after the data verification (default 1: start the roles)
#   RESTORE_WAIT_TIMEOUT         seconds for `up --wait` (default 300)
#   CONTAINER_ENGINE             podman (default) or docker
# The restore never inherits the source checkout's local Compose context:
# deploy/compose.override.yaml and the root .env are NOT used (Compose runs with
# an explicit, empty env file and only deploy/compose.yaml +
# deploy/compose.booru.yaml); pass settings explicitly as BOOELUO_* variables.
# pg_restore runs as the superuser of the NEW project's own server only.
# Every other BOOELUO_* variable (e.g. BOOELUO_CONFIG_FILE,
# BOOELUO_COORDINATOR_STALE_DISPATCH_AFTER) reaches Compose unchanged.
#
# Exit status: 0 ok, 1 failure, 2 usage, 3 refused (nothing changed).
set -euo pipefail

BK_TOOL=restore
# shellcheck source=deploy/backup/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
ROOT="$(repo_root)"
cd "$ROOT"

ACTION="${1:-plan}"
case "$ACTION" in plan | restore | verify) ;; *) echo "usage: $0 plan|restore|verify" >&2; exit 2 ;; esac
require_tools jq sha256sum tar realpath ss make mktemp

B="${BACKUP_PATH:-}"
[ -n "$B" ] || refuse "BACKUP_PATH (a backup directory) is required"
[ -f "$B/manifest.json" ] || refuse "$B has no manifest.json"
M="$B/manifest.json"
P="${COMPOSE_PROJECT_NAME:-}"
[ -n "$P" ] || refuse "COMPOSE_PROJECT_NAME (the NEW target project) is required"
valid_project_name "$P" || refuse "invalid project name '$P'"
# A private, empty env file: Compose would otherwise read the root .env of this
# checkout, and the Makefile would add deploy/compose.override.yaml.
ENV_STAGE="$(mktemp -d "${TMPDIR:-/tmp}/booeluo-restore-env.XXXXXX")"
trap 'rm -rf -- "$ENV_STAGE" "${RESTORE_STAGE:-}"' EXIT
: >"$ENV_STAGE/empty.env"
COMPOSE_CORE="bash deploy/compose-compat.sh $ENGINE compose --env-file $ENV_STAGE/empty.env -f deploy/compose.yaml"
COMPOSE_BASE="$COMPOSE_CORE -f deploy/compose.booru.yaml"
for f in .env deploy/compose.override.yaml; do
	[ ! -e "$ROOT/$f" ] || log "note: $f exists in this checkout and is NOT used by the restore (pass settings as BOOELUO_* variables)"
done

# ---- manifest validation: every value that reaches SQL, a path or a shell
# string is checked before use (the backup directory is input, not code).
NAME_RE='^[a-z_][a-z0-9_]{0,62}$'
validate_manifest() {
	local bad
	jq -e 'type == "object" and (.databases | type == "array" and length > 0) and (.volumes | type == "array") and (.images | type == "array")' "$M" >/dev/null ||
		refuse "manifest $M is malformed"
	bad="$(jq -r --arg re "$NAME_RE" '.databases[] | select(
		(.server | test("^(postgres|postgres-booru)$") | not) or (.database | test($re) | not) or (.owner | test($re) | not) or
		(.dump != "db/\(.server)/\(.database).pgdump")) | "\(.server)/\(.database) owner \(.owner) dump \(.dump)"' "$M")"
	[ -z "$bad" ] || refuse "manifest names invalid databases, owners or dump paths: $(tr '\n' ' ' <<<"$bad")"
	bad="$(jq -r '.volumes[] | select((.volume | test("^[a-z0-9][a-z0-9_.-]{0,62}$") | not) or
		(.archive != "volumes/\(.volume).tar") or (.file_list_sha256 | test("^[0-9a-f]{64}$") | not)) | .volume' "$M")"
	[ -z "$bad" ] || refuse "manifest names invalid volumes or archive paths: $(tr '\n' ' ' <<<"$bad")"
	jq -e --arg re "$NAME_RE" '(.topology.processing.database | test($re)) and (.topology.processing.schema | test($re))' "$M" >/dev/null ||
		refuse "manifest names an invalid Processing database or schema"
	bad="$(jq -r '.images[] | select((.service | test("^[a-z0-9][a-z0-9_-]{0,62}$") | not) or (.image | test("^[A-Za-z0-9./:@_-]{1,255}$") | not)) | .service' "$M")"
	[ -z "$bad" ] || refuse "manifest names invalid services or images: $(tr '\n' ' ' <<<"$bad")"
	# Nothing but regular files and directories in the backup directory.
	bad="$(find "$B" ! -type f ! -type d -printf '%P ' 2>/dev/null)"
	[ -z "$bad" ] || refuse "backup directory contains entries that are not regular files: $bad"
}
validate_manifest
SRC_PROJECT="$(jq -r .project "$M")"
TWO_SERVERS="$(jq -r '[.databases[].server] | index("postgres-booru") != null' "$M")"
PG_COUNT=1; [ "$TWO_SERVERS" = true ] && PG_COUNT=2
# As deploy/moebooru/booru.mk: the committed Booru configuration targets
# `postgres`; with a separate Booru server the Moebooru containers use
# postgres-booru unless the caller chose a host.
if [ "$PG_COUNT" = 2 ] && [ -z "${BOOELUO_BOORU_POSTGRES_HOST:-}" ]; then export BOOELUO_BOORU_POSTGRES_HOST=postgres-booru; fi

# Image tags from the manifest (the restored stack runs the images the
# backup was taken with; they must exist locally, nothing is built or pulled).
tag_of() { jq -r --arg re "$1" '[.images[] | select(.image | test($re)) | .image | sub(".*:"; "")] | first // empty' "$M"; }
PROC_TAG="$(tag_of '/booeluo/processing-')"
MB_TAG="$(tag_of '/booeluo/moebooru:')"
HAS_BOORU="$(jq -r '([.databases[].database] | index("moebooru") != null) or ([.images[].service] | index("moebooru") != null)' "$M")"

compose() { COMPOSE_PROJECT_NAME="$P" BOOELUO_IMAGE_TAG="$PROC_TAG" BOOELUO_MOEBOORU_IMAGE_TAG="${MB_TAG:-none}" $COMPOSE_BASE -p "$P" "$@"; }
mk() { COMPOSE_PROJECT_NAME="$P" make --no-print-directory -C "$ROOT" "$@" ${MB_TAG:+BOOELUO_MOEBOORU_IMAGE_TAG="$MB_TAG"} DOTENV_FILE="$ENV_STAGE/empty.env" CONTAINER_ENGINE="$ENGINE" COMPOSE_OVERRIDE= COMPOSE="$COMPOSE_CORE"; }

# --------------------------------------------------------------- guards
guards() {
	local x n ports=() p seen=" "
	BACKUP_PATH="$B" "$ROOT/deploy/backup/backup.sh" verify || refuse "backup $B failed verification"
	if [ -n "${BACKUP_EXPECT_SHA256:-}" ]; then
		[[ "$BACKUP_EXPECT_SHA256" =~ ^[0-9a-f]{64}$ ]] || refuse "BACKUP_EXPECT_SHA256 must be 64 lowercase hex digits"
		[ "$(sha256_file "$B/SHA256SUMS")" = "$BACKUP_EXPECT_SHA256" ] || refuse "backup digest mismatch: $B is not the backup whose digest was recorded (BACKUP_EXPECT_SHA256)"
		log "backup digest matches BACKUP_EXPECT_SHA256"
	else
		log "WARNING: BACKUP_EXPECT_SHA256 not set: the backup directory $B is trusted as it is"
	fi
	[ "$P" != booeluo ] || refuse "the default project 'booeluo' is never a restore target"
	[ "$P" != "$SRC_PROJECT" ] || refuse "the target project is the backup's source project '$SRC_PROJECT'"
	[ -z "$(project_containers "$P")" ] || refuse "project '$P' already has containers (restore only into a new project)"
	[ -z "$("$ENGINE" volume ls -q --filter "label=com.docker.compose.project=$P")" ] || refuse "project '$P' already has volumes"
	n="$("$ENGINE" volume ls -q | grep -c -- "^${P}_" || true)"
	[ "$n" = 0 ] || refuse "volumes named ${P}_* already exist"
	n="$("$ENGINE" network ls --format '{{.Name}}' | grep -c -- "^${P}_" || true)"
	[ "$n" = 0 ] || refuse "networks named ${P}_* already exist"
	[ -n "${BOOELUO_SECRETS_DIR:-}" ] || refuse "BOOELUO_SECRETS_DIR (new, absolute) is required"
	case "$BOOELUO_SECRETS_DIR" in /*) ;; *) refuse "BOOELUO_SECRETS_DIR must be absolute" ;; esac
	[ "$(realpath -m -- "$BOOELUO_SECRETS_DIR")" != "$(realpath -m -- "$ROOT/deploy/secrets")" ] || refuse "BOOELUO_SECRETS_DIR must not be the repository's deploy/secrets"
	if [ -e "$BOOELUO_SECRETS_DIR" ]; then [ -d "$BOOELUO_SECRETS_DIR" ] && [ -z "$(ls -A -- "$BOOELUO_SECRETS_DIR")" ] || refuse "BOOELUO_SECRETS_DIR $BOOELUO_SECRETS_DIR exists and is not empty"; fi
	[ -n "${BOOELUO_BOOTSTRAP_STATE:-}" ] || refuse "BOOELUO_BOOTSTRAP_STATE (new, absolute) is required"
	case "$BOOELUO_BOOTSTRAP_STATE" in /*) ;; *) refuse "BOOELUO_BOOTSTRAP_STATE must be absolute" ;; esac
	[ ! -e "$BOOELUO_BOOTSTRAP_STATE" ] || refuse "bootstrap state $BOOELUO_BOOTSTRAP_STATE already exists"
	for x in BOOELUO_API_HOST_PORT BOOELUO_POSTGRES_HOST_PORT BOOELUO_NATS_HOST_PORT; do ports+=("$x"); done
	[ "$PG_COUNT" = 1 ] || ports+=(BOOELUO_BOORU_POSTGRES_HOST_PORT)
	[ -z "${BOOELUO_MOEBOORU_HOST_PORT:-}" ] || ports+=(BOOELUO_MOEBOORU_HOST_PORT)
	for x in "${ports[@]}"; do
		p="${!x:-}"
		[[ "$p" =~ ^[0-9]+$ ]] || refuse "$x (an explicit, free loopback port) is required"
		case "$p" in 8080 | 5432 | 5433 | 4222 | 3000) refuse "$x=$p is a default port of the real installation" ;; esac
		case "$seen" in *" $p "*) refuse "$x=$p is used twice" ;; esac
		seen="$seen$p "
		[ -z "$(ss -Htan exclude time-wait "sport = :$p")" ] || refuse "$x=$p is already in use (listening or by a connection; ports in the ephemeral range can collide)"
	done
	[ -n "$PROC_TAG" ] || refuse "the manifest names no processing image tag"
	# A backup without Moebooru (e.g. of a P0 installation, taken before the Booru was enabled) needs no Moebooru image.
	if [ "$HAS_BOORU" = true ]; then [ -n "$MB_TAG" ] || refuse "the manifest has a Moebooru database or service but no moebooru image tag"; fi
	jq -e '[.images[].service] | index("nats") != null' "$M" >/dev/null || refuse "the backup's broker was external; this tool restores bundled topologies only"
	while IFS=$'\t' read -r ref id; do
		"$ENGINE" image inspect "$ref" >/dev/null 2>&1 || refuse "image $ref of the backup is not available locally (build it from git $(jq -r .source.git_sha "$M") first)"
		[ "$("$ENGINE" image inspect --format '{{.Id}}' "$ref")" = "$id" ] || log "WARNING: image $ref differs from the backup's image id ${id:0:12}"
	done < <(jq -r '.images[] | select(.image | startswith("localhost/")) | [.image, .image_id] | @tsv' "$M" | sort -u)
	if [ "$ACTION" = restore ]; then
		[ -n "${RESTORE_SECRETS:-}" ] && [ -f "$RESTORE_SECRETS" ] || refuse "RESTORE_SECRETS (the backup's secrets bundle) is required"
		check_bundle "$RESTORE_SECRETS"
	fi
}

plan() {
	echo "restore plan (nothing is changed)"
	echo "  backup:            $(jq -r .backup_id "$M") of project $SRC_PROJECT, quiesced $(jq -r .timestamps.quiesced "$M"), git $(jq -r .source.git_sha "$M")"
	echo "  target project:    $P (new; independent volumes, network, broker)"
	echo "  topology:          POSTGRES_INSTANCES=$PG_COUNT NATS_INSTANCES=1 (fresh JetStream)"
	echo "  images:            processing $PROC_TAG, moebooru ${MB_TAG:-none (no Booru in the backup)} (local, not built)"
	echo "  databases:         $(jq -r '[.databases[] | "\(.server)/\(.database)"] | join(" ")' "$M")"
	echo "  volumes:           $(jq -r '[.volumes[] | "\(.volume)->'"$P"'_\(.volume)"] | join(" ")' "$M")"
	echo "  secrets dir:       $BOOELUO_SECRETS_DIR (from ${RESTORE_SECRETS:-<RESTORE_SECRETS>})"
	echo "  ports:             api ${BOOELUO_API_HOST_PORT} postgres ${BOOELUO_POSTGRES_HOST_PORT} nats ${BOOELUO_NATS_HOST_PORT}$([ "$PG_COUNT" = 2 ] && echo " postgres-booru ${BOOELUO_BOORU_POSTGRES_HOST_PORT}")"
	echo "  start afterwards:  $([ "${RESTORE_START:-1}" = 1 ] && start_services | tr '\n' ' ' || echo no)"
}

# Long-running services that were running at backup time (generic: covers
# roles added later, e.g. worker-metadata).
start_services() {
	jq -r '.images[] | select(.state == "running") | .service' "$M" | sort -u | while read -r s; do
		in_list "$s" "$BK_INFRA_SERVICES" || in_list "$s" "$BK_ONESHOT_SERVICES" || echo "$s"
	done
}

# Profiles needed for those services, plus the recorded infrastructure profiles.
profiles_for() {
	local cfg infra
	cfg="$(compose --profile '*' config --format json 2>/dev/null)"
	infra="$(sed -n 's/^profiles=//p' "$BOOELUO_BOOTSTRAP_STATE")"
	{
		tr ',' '\n' <<<"$infra"
		for s in "$@"; do jq -r --arg s "$s" '.services[$s].profiles // [] | .[]' <<<"$cfg"; done
	} | sed '/^$/d' | sort -u | paste -sd, -
}

# --------------------------------------------------------------- data verification
verify_data() { # compares the restored databases and volumes with the manifest
	local fail=0 svc db c want got vkey vname listsha
	while IFS=$'\t' read -r svc db; do
		c="$(container_of "$P" "$svc" running)"
		want="$(jq -c --arg s "$svc" --arg d "$db" '.databases[] | select(.server == $s and .database == $d) | .row_counts' "$M")"
		got="$(pg_query "$c" "$db" "$SQL_TABLE_COUNTS" | jq -cRn '[inputs | split("\t") | {key: .[0], value: (.[1] | tonumber)}] | from_entries')"
		if [ "$(jq -S . <<<"$want")" = "$(jq -S . <<<"$got")" ]; then
			log "verify: $svc/$db row counts match ($(jq 'length' <<<"$want") tables, $(jq '[.[]] | add // 0' <<<"$want") rows)"
		else
			log "verify: FAILED $svc/$db row counts differ: $(jq -cn --argjson a "$want" --argjson b "$got" '[($a + $b) | keys[] as $k | select($a[$k] != $b[$k]) | {table: $k, backup: $a[$k], restored: $b[$k]}]')"
			fail=1
		fi
		want="$(jq -cS --arg s "$svc" --arg d "$db" '.databases[] | select(.server == $s and .database == $d) | .table_sha256 // empty' "$M")"
		if [ -n "$want" ]; then
			got="$(pg_table_hashes "$c" "$db" | jq -cSRn '[inputs | split("\t") | {key: .[0], value: .[1]}] | from_entries')"
			if [ "$want" = "$got" ]; then
				log "verify: $svc/$db table contents match ($(jq 'length' <<<"$want") table fingerprints)"
			else
				log "verify: FAILED $svc/$db table contents differ: $(jq -cn --argjson a "$want" --argjson b "$got" '[($a + $b) | keys[] | select($a[.] != $b[.])]')"
				fail=1
			fi
		else
			log "verify: note: the manifest has no table fingerprints (backup taken by an older tool); row counts only"
		fi
		want="$(jq -cS --arg s "$svc" --arg d "$db" '.databases[] | select(.server == $s and .database == $d) | .migrations' "$M")"
		got="$(pg_migrations_json "$c" "$db" | jq -cS .)"
		[ "$want" = "$got" ] && log "verify: $svc/$db migrations match ($(jq '[.[] | length] | add // 0' <<<"$want") rows)" || { log "verify: FAILED $svc/$db migrations differ"; fail=1; }
	done < <(jq -r '.databases[] | [.server, .database] | @tsv' "$M")
	local helper
	helper="$("$ENGINE" inspect --format '{{.Image}}' "$(container_of "$P" postgres running)")"
	while IFS=$'\t' read -r vkey listsha; do
		vname="${P}_$vkey"
		got="$(helper_run "$helper" "$vname" ro "$VOLUME_LIST_CMD" | sha256sum | awk '{print $1}')"
		if [ "$got" = "$listsha" ]; then log "verify: volume $vkey file hashes match ($(jq -r --arg v "$vkey" '.volumes[] | select(.volume == $v) | .regular_files' "$M") files)"
		else log "verify: FAILED volume $vkey file list/hashes differ"; fail=1; fi
	done < <(jq -r '.volumes[] | [.volume, .file_list_sha256] | @tsv' "$M")
	return $fail
}

# Secrets bundle members: regular files and directories only (no symbolic or
# hard links, devices, FIFOs), relative paths without "..", only under
# ./secrets/ and ./config/ plus SHA256SUMS. Checked before extraction.
check_bundle() { # TAR
	local types names i t name
	[ -f "$1" ] && [ ! -L "$1" ] || refuse "secrets bundle $1 is not a regular file"
	mapfile -t types < <(tar -tvf "$1" | cut -c1)
	mapfile -t names < <(tar -tf "$1")
	[ "${#types[@]}" = "${#names[@]}" ] && [ "${#names[@]}" -gt 0 ] || refuse "secrets bundle $1 cannot be listed"
	for i in "${!names[@]}"; do
		t="${types[$i]}" name="${names[$i]}"
		case "$t" in -| d) ;; *) refuse "secrets bundle member '$name' is not a regular file or directory (type $t)" ;; esac
		case "$name" in /* | ../* | */../* | */.. | ..) refuse "secrets bundle member '$name' has an absolute or parent path" ;; esac
		case "$name" in ./ | ./SHA256SUMS | ./secrets/ | ./config/ | ./secrets/* | ./config/*) ;; *) refuse "unexpected secrets bundle member '$name'" ;; esac
		case "$name" in ./secrets/*/?* | ./config/*/?*) refuse "secrets bundle member '$name' is nested too deep" ;; esac
	done
}

# --------------------------------------------------------------- restore
do_restore() {
	local stage n svc db owner c admin dump tmpin vkey vname
	umask 077
	# 1. secrets (bundle checked first; values never printed)
	stage="$(mktemp -d "${TMPDIR:-/tmp}/booeluo-restore.XXXXXX")"
	RESTORE_STAGE="$stage"
	check_bundle "$RESTORE_SECRETS"
	tar -C "$stage" --no-same-owner --same-permissions --no-overwrite-dir -xf "$RESTORE_SECRETS"
	[ -z "$(find "$stage" ! -type f ! -type d)" ] || die "secrets bundle $RESTORE_SECRETS extracted entries that are not regular files"
	(cd "$stage" && sha256sum --quiet --strict -c SHA256SUMS) || die "secrets bundle $RESTORE_SECRETS failed its checksum verification"
	mkdir -p -- "$BOOELUO_SECRETS_DIR"
	chmod 700 -- "$BOOELUO_SECRETS_DIR"
	n=0
	for f in "$stage"/secrets/*; do
		[ -f "$f" ] && [ ! -L "$f" ] || continue
		[[ "$(basename -- "$f")" =~ ^[A-Za-z0-9_.-]{1,128}$ ]] || die "secrets bundle member $(basename -- "$f") has an invalid name"
		cp -P -p -- "$f" "$BOOELUO_SECRETS_DIR/" && n=$((n + 1))
	done
	log "restored $n secret files into $BOOELUO_SECRETS_DIR (names: $(ls "$BOOELUO_SECRETS_DIR" | tr '\n' ' '))"
	[ ! -d "$stage/config" ] || log "configuration files of the backup are in the bundle (config/: $(ls "$stage/config" | tr '\n' ' ')); set BOOELUO_CONFIG_FILE etc. yourself if the source used custom files"
	rm -rf -- "$stage"

	# 2. infrastructure: new volumes, the Processing roles provisioned by bootstrap
	log "bootstrap of project $P (POSTGRES_INSTANCES=$PG_COUNT NATS_INSTANCES=1)"
	mk bootstrap POSTGRES_INSTANCES="$PG_COUNT" NATS_INSTANCES=1
	# 3. Moebooru database and roles (provisioning with the restored secrets)
	if jq -e '[.databases[].database] | index("moebooru") != null' "$M" >/dev/null; then
		log "Booru database provisioning"
		mk booru-provision
	fi
	# 4. every database: create a missing one (generic), then pg_restore
	while IFS=$'\t' read -r svc db owner dump; do
		c="$(container_of "$P" "$svc" running)"
		[ -n "$c" ] || die "server $svc of project $P is not running"
		admin="$(pg_admin_of "$c")"
		if [ -z "$(pg_query "$c" postgres "SELECT 1 FROM pg_database WHERE datname = '$db'")" ]; then
			log "creating database $db (owner $owner) on $svc"
			pg_query "$c" postgres "CREATE DATABASE \"$db\" OWNER \"$owner\" TEMPLATE template0 ENCODING 'UTF8'" >/dev/null
		fi
		tmpin="/tmp/booeluo-restore-$db.pgdump"
		"$ENGINE" cp "$B/$dump" "$c:$tmpin"
		log "pg_restore $svc/$db (single transaction)"
		"$ENGINE" exec -u 0 "$c" chown postgres "$tmpin"
		"$ENGINE" exec -u postgres "$c" pg_restore -w -U "$admin" -d "$db" --single-transaction --exit-on-error "$tmpin"
		"$ENGINE" exec -u 0 "$c" rm -f -- "$tmpin"
	done < <(jq -r '.databases[] | [.server, .database, .owner, .dump] | @tsv' "$M")
	# 5. volumes: created with the project's Compose labels, then filled
	local helper
	helper="$("$ENGINE" inspect --format '{{.Image}}' "$(container_of "$P" postgres running)")"
	while IFS=$'\t' read -r vkey arch; do
		vname="${P}_$vkey"
		log "restoring volume $vkey into $vname"
		"$ENGINE" volume create --label "com.docker.compose.project=$P" --label "com.docker.compose.volume=$vkey" "$vname" >/dev/null
		helper_run_in "$helper" "$vname" rw 'tar --numeric-owner --acls --xattrs --same-permissions -C /vol -xf -' <"$B/$arch"
	done < <(jq -r '.volumes[] | [.volume, .archive] | @tsv' "$M")
	# 6. data verification before anything writes
	verify_data || die "data verification FAILED (the project $P is left as is for inspection)"
	# 7. start
	if [ "${RESTORE_START:-1}" = 1 ]; then
		mapfile -t svcs < <(start_services)
		local prof
		prof="$(profiles_for "${svcs[@]}")"
		log "starting ${svcs[*]} (profiles $prof); migrate re-provisions JetStream"
		COMPOSE_PROFILES="$prof" compose up -d --no-build --wait --wait-timeout "${RESTORE_WAIT_TIMEOUT:-300}" "${svcs[@]}"
	fi
	log "restore of $(jq -r .backup_id "$M") into project $P complete"
}

# --------------------------------------------------------------- semantic verification
do_verify() {
	local fail=0 pgm pgb procdb schema c sum want got
	pgm="$(container_of "$P" postgres running)"
	[ -n "$pgm" ] || refuse "project $P has no running postgres"
	pgb="$(container_of "$P" postgres-booru running)"
	[ -n "$pgb" ] || pgb="$pgm"
	procdb="$(jq -r .topology.processing.database "$M")"
	schema="$(jq -r .topology.processing.schema "$M")"
	q() { pg_query "$pgm" "$procdb" "SET search_path TO \"$schema\", public; $1" | sed '/^SET$/d'; }
	ok() { log "verify: ok   $*"; }
	bad() { log "verify: FAIL $*"; fail=1; }

	# Migrations (schema identity) of every database.
	while IFS=$'\t' read -r svc db; do
		c="$(container_of "$P" "$svc" running)"
		want="$(jq -cS --arg s "$svc" --arg d "$db" '.databases[] | select(.server == $s and .database == $d) | .migrations' "$M")"
		got="$(pg_migrations_json "$c" "$db" | jq -cS .)"
		[ "$want" = "$got" ] && ok "migrations $svc/$db ($(jq -r 'to_entries | map("\(.key): \(.value | length)") | join(", ")' <<<"$want"))" || bad "migrations $svc/$db differ"
	done < <(jq -r '.databases[] | [.server, .database] | @tsv' "$M")

	# Which parts exist: a backup of an installation without the Booru (e.g. P0,
	# before migration 0007) has no Moebooru database/volume and no storage tables.
	local has_storage
	has_storage="$(q "SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = '$schema' AND c.relname = 'asset_storage' AND c.relkind = 'r'")"
	# Moebooru volume listing (live) and staging listing (live).
	local helper mbl="" stl
	helper="$("$ENGINE" inspect --format '{{.Image}}' "$pgm")"
	[ "$HAS_BOORU" != true ] || mbl="$(helper_run "$helper" "${P}_moebooru-data" ro "$VOLUME_LIST_CMD")"
	stl="$(helper_run "$helper" "${P}_staging" ro "$VOLUME_LIST_CMD")"

	if [ "$HAS_BOORU" = true ] && [ -n "$has_storage" ]; then

	# Stored identity: every stored asset revision -> bound post exists in Moebooru, md5 matches,
	# the original file exists and its sha256 equals stored_sha256 (and md5 the post md5).
	local rows posts nstored=0 id md5 sha ext pmd5 pstatus path fsha fmd5
	rows="$(q "SELECT p.external_post_id, s.booru_md5, encode(s.stored_sha256, 'hex'), encode(s.upload_sha256, 'hex'), s.transformed, s.asset_id
	           FROM asset_storage s JOIN booru_posts p ON p.id = s.booru_post_id WHERE s.state = 'stored' ORDER BY 1")"
	posts="$(pg_query "$pgb" moebooru "SELECT id, md5, file_ext, status FROM posts ORDER BY id")"
	while IFS=$'\t' read -r id md5 sha usha transformed aid; do
		[ -n "$id" ] || continue
		nstored=$((nstored + 1))
		read -r pmd5 ext pstatus <<<"$(awk -F'\t' -v i="$id" '$1 == i { print $2, $3, $4 }' <<<"$posts")"
		[ -n "$pmd5" ] || { bad "post $id (asset $aid) missing in Moebooru"; continue; }
		[ "$pmd5" = "$md5" ] || { bad "post $id md5 $pmd5 != recorded $md5"; continue; }
		# Catalog values reach a path and a helper-container shell string: validate them first.
		[[ "$md5" =~ ^[0-9a-f]{32}$ ]] && [[ "$ext" =~ ^[a-z0-9]{1,16}$ ]] || { bad "post $id has an invalid md5 or file extension"; continue; }
		path="./data/image/${md5:0:2}/${md5:2:2}/$md5.$ext"
		fsha="$(awk -v p="$path" '$2 == p { print $1 }' <<<"$mbl")"
		[ -n "$fsha" ] || { bad "original $path of post $id missing"; continue; }
		[ "$fsha" = "$sha" ] || { bad "original of post $id sha256 $fsha != stored_sha256 $sha"; continue; }
		fmd5="$(helper_run "$helper" "${P}_moebooru-data" ro "md5sum /vol/${path#./} | cut -d' ' -f1")"
		[ "$fmd5" = "$md5" ] || { bad "original of post $id md5 $fmd5 != $md5"; continue; }
		ok "post $id ($pstatus, $ext, transformed=$transformed): md5 and original sha256 $sha verified"
	done <<<"$rows"
	ok "stored asset revisions verified: $nstored"

	# Every bound post exists (also bindings that are not 'stored', e.g. unresolved evidence).
	local bp missing=0
	for bp in $(q "SELECT external_post_id FROM booru_posts ORDER BY 1"); do
		awk -F'\t' -v i="$bp" '$1 == i { f = 1 } END { exit !f }' <<<"$posts" || { bad "booru_posts $bp has no Moebooru post"; missing=1; }
	done
	[ $missing = 1 ] || ok "every booru_posts row ($(q "SELECT count(*) FROM booru_posts")) has its Moebooru post"
	else
		log "verify: info no Booru $([ -n "$has_storage" ] && echo "in the backup" || echo "and no storage tables (pre-0007 schema)"): stored-identity checks skipped"
	fi

	# Protected staging content: every staged input that is not released must be present with its hash.
	local nst=0 ref rsha kind state fh
	while IFS=$'\t' read -r aid ref rsha kind state; do
		[ -n "$aid" ] || continue
		nst=$((nst + 1))
		[[ "$ref" =~ ^[A-Za-z0-9/_.-]{1,512}$ ]] && [[ "$ref" != *..* ]] || { bad "staged input of asset $aid has an invalid storage reference"; continue; }
		fh="$(awk -v p="./$ref" '$2 == p { print $1 }' <<<"$stl")"
		if [ "$fh" = "$rsha" ]; then ok "staged $kind input of asset $aid (storage ${state:-none}) present, sha256 verified"
		else bad "staged input $ref of asset $aid (storage ${state:-none}) missing or hash differs"; fi
	done < <(if [ -n "$has_storage" ]; then q "SELECT a.id, r.storage_ref, encode(r.sha256, 'hex'), a.source_type, s.state
	           FROM assets a JOIN asset_revisions r ON r.asset_id = a.id
	           LEFT JOIN asset_storage s ON s.asset_id = r.asset_id AND s.asset_revision = r.revision
	           WHERE a.source_type IN ('staged_upload', 'staged_mock') AND r.lifecycle = 'active' AND coalesce(NOT s.staging_released, true)
	           ORDER BY 1"
	         else q "SELECT a.id, r.storage_ref, encode(r.sha256, 'hex'), a.source_type, ''
	           FROM assets a JOIN asset_revisions r ON r.asset_id = a.id
	           WHERE a.source_type = 'staged_mock' AND r.lifecycle = 'active' ORDER BY 1" | while IFS=$'\t' read -r a b c d e; do
	             # P0 releases a staged input once no job needs it: only files still present are checked.
	             awk -v p="./$b" '$2 == p { f = 1 } END { exit !f }' <<<"$stl" && printf '%s\t%s\t%s\t%s\t%s\n' "$a" "$b" "$c" "$d" "$e"; done
	         fi)
	ok "retained staged inputs verified: $nst"

	# Pending / unresolved records: as at the backup point, and now.
	want="$(jq -c '.databases[] | select(.server == "postgres") | .state_summaries | with_entries(select(.key | test("asset_storage|booru_upload_operations|job_steps|outbox")))' "$M")"
	log "verify: info backup-point states: $want"
	if [ -n "$has_storage" ]; then
		log "verify: info current storage states: $(q "SELECT coalesce(json_object_agg(state, n), '{}') FROM (SELECT state, count(*) n FROM asset_storage GROUP BY 1) s")"
		while IFS= read -r id; do
			[ -z "$id" ] || log "verify: info non-stored storage record $id"
		done < <(q "SELECT asset_id || ' rev ' || asset_revision || ' state=' || state || ' reason=' || coalesce(unresolved_reason, '-') FROM asset_storage WHERE state <> 'stored' ORDER BY 1")
	fi

	# Source metadata (B4 tables, when present): the restored state was compared
	# table by table at restore time (fingerprints); here the live project is
	# checked for internal consistency and against the manifest summary.
	if [ -n "$(q "SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = '$schema' AND c.relname = 'booru_post_metadata' AND c.relkind = 'r'")" ]; then
		local bad_cur bad_am now
		# booru_posts.current_metadata_version is the newest snapshot version of the post.
		bad_cur="$(q "SELECT count(*) FROM booru_posts p WHERE p.current_metadata_version IS DISTINCT FROM (SELECT max(m.metadata_version) FROM booru_post_metadata m WHERE m.booru_post_id = p.id)")"
		[ "$bad_cur" = 0 ] && ok "metadata: every booru_posts.current_metadata_version is its newest snapshot" || bad "metadata: $bad_cur posts whose current_metadata_version is not their newest snapshot"
		# An available asset_metadata row points at an existing snapshot of its post.
		bad_am="$(q "SELECT count(*) FROM asset_metadata a LEFT JOIN booru_post_metadata m ON m.booru_post_id = a.booru_post_id AND m.metadata_version = a.metadata_version
		            WHERE a.state = 'available' AND m.booru_post_id IS NULL")"
		[ "$bad_am" = 0 ] && ok "metadata: every available asset_metadata row has its snapshot" || bad "metadata: $bad_am available asset_metadata rows without their snapshot"
		want="$(jq -cS '.source_metadata // empty' "$M")"
		now="$(q "SELECT json_build_object(
		  'posts_with_metadata', (SELECT count(*) FROM booru_posts WHERE current_metadata_version IS NOT NULL),
		  'snapshot_versions', (SELECT count(*) FROM booru_post_metadata),
		  'max_current_version', (SELECT max(current_metadata_version) FROM booru_posts),
		  'current_versions', (SELECT coalesce(json_object_agg(v, n), '{}'::json) FROM (SELECT current_metadata_version::text AS v, count(*) AS n FROM booru_posts WHERE current_metadata_version IS NOT NULL GROUP BY 1) s),
		  'asset_metadata_states', (SELECT coalesce(json_object_agg(state, n), '{}'::json) FROM (SELECT state, count(*) AS n FROM asset_metadata GROUP BY 1) s))" | jq -cS .)"
		if [ -z "$want" ]; then log "verify: info metadata summary (no summary in the manifest): $now"
		elif [ "$want" = "$now" ]; then ok "metadata summary equals the backup point: $now"
		else log "verify: info metadata changed since the backup point (refreshes or new jobs on the restored stack): backup $want, now $now"; fi
		# Live fingerprints of the metadata tables vs the backup point (informational: a refresh changes them legitimately).
		local t h
		while IFS=$'\t' read -r t h; do
			case "$t" in *.booru_post_metadata | *.asset_metadata | *.booru_posts) ;; *) continue ;; esac
			want="$(jq -r --arg t "$t" '.databases[] | select(.server == "postgres") | .table_sha256[$t] // empty' "$M")"
			[ -n "$want" ] || continue
			[ "$want" = "$h" ] && ok "table $t identical to the backup point" || log "verify: info table $t changed since the backup point"
		done < <(pg_table_hashes "$pgm" "$procdb")
	fi

	# Roles, grants and logins (read-only checks of the existing make targets).
	if mk processing-db-check >/dev/null 2>&1; then ok "processing-db-check (roles, grants, logins)"; else bad "processing-db-check"; fi
	if [ "$HAS_BOORU" = true ]; then
		if mk booru-check >/dev/null 2>&1; then ok "booru-check (Moebooru runtime and migration logins)"; else bad "booru-check"; fi
	fi

	# Broker re-provisioned (fresh JetStream) and roles healthy.
	local nats jsz
	nats="$(container_of "$P" nats running)"
	jsz="$("$ENGINE" exec "$nats" wget -qO- 'http://127.0.0.1:8222/jsz?streams=true&consumers=true')"
	ok "JetStream streams: $(jq -r '[.account_details[]?.stream_detail[]? | "\(.name)(msgs=\(.state.messages),consumers=\([.consumer_detail[]?.name] | join("+")))"] | join(" ")' <<<"$jsz")"
	while IFS=$'\t' read -r cid svc st _ _; do
		in_list "$svc" "$BK_ONESHOT_SERVICES" && continue
		h="$("$ENGINE" inspect --format '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$cid")"
		[ "$st" = running ] && [ "$h" = healthy ] && ok "service $svc running, healthy" || bad "service $svc state $st health $h"
	done < <(project_containers "$P")
	[ $fail = 0 ] && log "verify: ALL CHECKS PASSED for project $P (backup $(jq -r .backup_id "$M"))" || log "verify: FAILURES for project $P"
	return $fail
}

case "$ACTION" in
plan) guards; plan ;;
restore) guards; plan; do_restore ;;
verify) do_verify ;;
esac
