#!/usr/bin/env bash
# Restore a booeluo backup (deploy/backup/backup.sh) into a NEW, disposable
# Compose project, and verify it (deploy/backup/README.md). Normally run
# through deploy/backup/backup.mk.
#
#   deploy/backup/restore.sh plan     verify the backup and every guard; print the plan (changes nothing)
#   deploy/backup/restore.sh restore  guards, then: secrets -> bootstrap -> Booru provisioning ->
#                                     pg_restore of every database -> volume copies -> data
#                                     verification (row counts, migrations, file hashes) -> start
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
#   RESTORE_START                0: stop after the data verification (default 1: start the roles)
#   RESTORE_WAIT_TIMEOUT         seconds for `up --wait` (default 300)
#   COMPOSE_BASE                 compose command incl. -f files (default: <engine> compose
#                                -f deploy/compose.yaml -f deploy/compose.booru.yaml)
#   CONTAINER_ENGINE             podman (default) or docker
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
require_tools jq sha256sum tar realpath ss make

B="${BACKUP_PATH:-}"
[ -n "$B" ] || refuse "BACKUP_PATH (a backup directory) is required"
[ -f "$B/manifest.json" ] || refuse "$B has no manifest.json"
M="$B/manifest.json"
P="${COMPOSE_PROJECT_NAME:-}"
[ -n "$P" ] || refuse "COMPOSE_PROJECT_NAME (the NEW target project) is required"
valid_project_name "$P" || refuse "invalid project name '$P'"
COMPOSE_BASE="${COMPOSE_BASE:-$ENGINE compose -f deploy/compose.yaml -f deploy/compose.booru.yaml}"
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

compose() { COMPOSE_PROJECT_NAME="$P" BOOELUO_IMAGE_TAG="$PROC_TAG" BOOELUO_MOEBOORU_IMAGE_TAG="$MB_TAG" $COMPOSE_BASE -p "$P" "$@"; }
mk() { COMPOSE_PROJECT_NAME="$P" make --no-print-directory -C "$ROOT" "$@" BOOELUO_MOEBOORU_IMAGE_TAG="$MB_TAG"; }

# --------------------------------------------------------------- guards
guards() {
	local x n ports=() p seen=" "
	BACKUP_PATH="$B" "$ROOT/deploy/backup/backup.sh" verify || refuse "backup $B failed verification"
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
	[ -n "$PROC_TAG" ] && [ -n "$MB_TAG" ] || refuse "the manifest names no processing/moebooru image tags"
	jq -e '[.images[].service] | index("nats") != null' "$M" >/dev/null || refuse "the backup's broker was external; this tool restores bundled topologies only"
	while IFS=$'\t' read -r ref id; do
		"$ENGINE" image inspect "$ref" >/dev/null 2>&1 || refuse "image $ref of the backup is not available locally (build it from git $(jq -r .source.git_sha "$M") first)"
		[ "$("$ENGINE" image inspect --format '{{.Id}}' "$ref")" = "$id" ] || log "WARNING: image $ref differs from the backup's image id ${id:0:12}"
	done < <(jq -r '.images[] | select(.image | startswith("localhost/")) | [.image, .image_id] | @tsv' "$M" | sort -u)
	if [ "$ACTION" = restore ]; then
		[ -n "${RESTORE_SECRETS:-}" ] && [ -f "$RESTORE_SECRETS" ] || refuse "RESTORE_SECRETS (the backup's secrets bundle) is required"
	fi
}

plan() {
	echo "restore plan (nothing is changed)"
	echo "  backup:            $(jq -r .backup_id "$M") of project $SRC_PROJECT, quiesced $(jq -r .timestamps.quiesced "$M"), git $(jq -r .source.git_sha "$M")"
	echo "  target project:    $P (new; independent volumes, network, broker)"
	echo "  topology:          POSTGRES_INSTANCES=$PG_COUNT NATS_INSTANCES=1 (fresh JetStream)"
	echo "  images:            processing $PROC_TAG, moebooru $MB_TAG (local, not built)"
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

# --------------------------------------------------------------- restore
do_restore() {
	local stage n svc db owner c admin dump tmpin vkey vname
	umask 077
	# 1. secrets (bundle checked first; values never printed)
	stage="$(mktemp -d "${TMPDIR:-/tmp}/booeluo-restore.XXXXXX")"
	RESTORE_STAGE="$stage"
	trap 'rm -rf -- "${RESTORE_STAGE:-}"' EXIT
	tar -C "$stage" --same-permissions -xf "$RESTORE_SECRETS"
	(cd "$stage" && sha256sum --quiet --strict -c SHA256SUMS) || die "secrets bundle $RESTORE_SECRETS failed its checksum verification"
	mkdir -p -- "$BOOELUO_SECRETS_DIR"
	chmod 700 -- "$BOOELUO_SECRETS_DIR"
	n=0
	for f in "$stage"/secrets/*; do [ -f "$f" ] && cp -p -- "$f" "$BOOELUO_SECRETS_DIR/" && n=$((n + 1)); done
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

	# Moebooru volume listing (live) and staging listing (live).
	local helper mbl stl
	helper="$("$ENGINE" inspect --format '{{.Image}}' "$pgm")"
	mbl="$(helper_run "$helper" "${P}_moebooru-data" ro "$VOLUME_LIST_CMD")"
	stl="$(helper_run "$helper" "${P}_staging" ro "$VOLUME_LIST_CMD")"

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
		path="./data/image/${md5:0:2}/${md5:2:2}/$md5.$ext"
		fsha="$(awk -v p="$path" '$2 == p { print $1 }' <<<"$mbl")"
		[ -n "$fsha" ] || { bad "original $path of post $id missing"; continue; }
		[ "$fsha" = "$sha" ] || { bad "original of post $id sha256 $fsha != stored_sha256 $sha"; continue; }
		fmd5="$(helper_run "$helper" "${P}_moebooru-data" ro "md5sum '/vol/${path#./}' | cut -d' ' -f1")"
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

	# Protected staging content: every staged input that is not released must be present with its hash.
	local nst=0 ref rsha kind state fh
	while IFS=$'\t' read -r aid ref rsha kind state; do
		[ -n "$aid" ] || continue
		nst=$((nst + 1))
		fh="$(awk -v p="./$ref" '$2 == p { print $1 }' <<<"$stl")"
		if [ "$fh" = "$rsha" ]; then ok "staged $kind input of asset $aid (storage ${state:-none}) present, sha256 verified"
		else bad "staged input $ref of asset $aid (storage ${state:-none}) missing or hash differs"; fi
	done < <(q "SELECT a.id, r.storage_ref, encode(r.sha256, 'hex'), a.source_type, s.state
	           FROM assets a JOIN asset_revisions r ON r.asset_id = a.id
	           LEFT JOIN asset_storage s ON s.asset_id = r.asset_id AND s.asset_revision = r.revision
	           WHERE a.source_type IN ('staged_upload', 'staged_mock') AND r.lifecycle = 'active' AND coalesce(NOT s.staging_released, true)
	           ORDER BY 1")
	ok "retained staged inputs verified: $nst"

	# Pending / unresolved records: as at the backup point, and now.
	want="$(jq -c '.databases[] | select(.server == "postgres") | .state_summaries | with_entries(select(.key | test("asset_storage|booru_upload_operations|job_steps|outbox")))' "$M")"
	log "verify: info backup-point states: $want"
	log "verify: info current storage states: $(q "SELECT coalesce(json_object_agg(state, n), '{}') FROM (SELECT state, count(*) n FROM asset_storage GROUP BY 1) s")"
	while IFS= read -r id; do
		[ -z "$id" ] || log "verify: info non-stored storage record $id"
	done < <(q "SELECT asset_id || ' rev ' || asset_revision || ' state=' || state || ' reason=' || coalesce(unresolved_reason, '-') FROM asset_storage WHERE state <> 'stored' ORDER BY 1")

	# Metadata snapshots (B4 tables, when present): restored row counts were checked at restore time;
	# here every table whose name contains "metadata" is listed with its current count.
	for id in $(q "SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = '$schema' AND c.relkind = 'r' AND c.relname LIKE '%metadata%' ORDER BY 1"); do
		log "verify: info metadata table $id: $(q "SELECT count(*) FROM \"$id\"") rows (backup: $(jq -r --arg t "$schema.$id" '.databases[] | select(.server == "postgres") | .row_counts[$t] // "absent"' "$M"))"
	done

	# Roles, grants and logins (read-only checks of the existing make targets).
	if mk processing-db-check >/dev/null 2>&1; then ok "processing-db-check (roles, grants, logins)"; else bad "processing-db-check"; fi
	if mk booru-check >/dev/null 2>&1; then ok "booru-check (Moebooru runtime and migration logins)"; else bad "booru-check"; fi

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
