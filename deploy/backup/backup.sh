#!/usr/bin/env bash
# Coordinated, quiesced backup of one booeluo Compose project
# (deploy/backup/README.md). Normally run through deploy/backup/backup.mk.
#
#   deploy/backup/backup.sh plan      what would be backed up (read-only; nothing is stopped)
#   deploy/backup/backup.sh backup    quiesce, dump, archive, write the manifest, restart
#   deploy/backup/backup.sh secrets   SEPARATE bundle of secret files and local configuration
#   deploy/backup/backup.sh verify    check a backup directory against its SHA256SUMS/manifest
#
# Scope of `backup` (bundled servers of the project only):
#   - every non-template database (except "postgres") on the project's bundled
#     PostgreSQL servers (`postgres`, `postgres-booru`): the Processing
#     database and the Moebooru database `moebooru`, whole databases, pg_dump
#     custom format, as the server's administrator over the local socket;
#   - every named volume of the project except database server data (dumped
#     logically) and broker state (not backed up: reconstructed from
#     PostgreSQL, see README.md): the Moebooru image volume `moebooru-data`,
#     the staging volume `staging`, and any volume added later;
#   - a manifest (identity, versions, image ids, migrations, row counts and
#     content fingerprints of every table, state summaries, source metadata
#     summary, per-file sha256, volume file hashes).
# Not included: secrets and configuration (use `secrets`, stored apart), the
# JetStream volume, external servers.
#
# Quiesce order: stop `api` (no new uploads, no staging writes) -> wait until
# no step is running and no outbox row is pending (BACKUP_DRAIN_TIMEOUT) ->
# stop every other long-running booeluo role (generic: any service that is not
# infrastructure, Booru or one-shot, e.g. worker-ingestion and worker-metadata
# of the opt-in profiles) -> stop `moebooru` -> dump and copy ->
# start exactly the containers that were stopped (unless BACKUP_RESTART=0).
# PostgreSQL and NATS keep running. The containers are stopped and started
# with the engine (no recreation, no image build, no compose up).
#
# Environment:
#   BACKUP_PROJECT          Compose project to back up (required)
#   BACKUP_DIR              parent directory of the backup (required; outside the repository)
#   BACKUP_SECRETS_OUT      parent directory of the secrets bundle (`secrets`; required;
#                           outside the repository and not inside BACKUP_DIR)
#   BACKUP_ID               backup id for `secrets` (to pair it with a data backup)
#   BACKUP_PATH             backup directory for `verify`
#   BACKUP_EXPECT_SHA256    `verify`: the backup digest printed by `backup` (sha256 of SHA256SUMS,
#                           which covers manifest.json and every dump and archive); refused on mismatch
#   BACKUP_DRAIN_TIMEOUT    seconds to wait for running steps / pending outbox rows (default 120)
#   BACKUP_REQUIRE_DRAINED  1: abort (and restart) if not drained in time (default 0: record and continue)
#   BACKUP_RESTART          0: leave the stopped containers stopped (default 1)
#   BACKUP_STOP_TIMEOUT     seconds per container stop (default 60, above every stop_grace_period)
#   BACKUP_PROCESSING_DB    Processing database name (default booeluo_processing)
#   BOOELUO_SECRETS_DIR / BOOELUO_BOOTSTRAP_STATE / BOOELUO_CONFIG_FILE /
#   BOOELUO_BOORU_CONFIG_FILE   inputs of `secrets` (defaults as in the Makefile)
#   CONTAINER_ENGINE        podman (default) or docker
#
# Exit status: 0 ok, 1 failure, 2 usage, 3 refused (nothing changed).
set -euo pipefail

BK_TOOL=backup
# shellcheck source=deploy/backup/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
ROOT="$(repo_root)"

ACTION="${1:-plan}"
case "$ACTION" in plan | backup | secrets | verify) ;; *) echo "usage: $0 plan|backup|secrets|verify" >&2; exit 2 ;; esac

PROJECT="${BACKUP_PROJECT:-}"
DRAIN_TIMEOUT="${BACKUP_DRAIN_TIMEOUT:-120}"
STOP_TIMEOUT="${BACKUP_STOP_TIMEOUT:-60}"
PROC_DB="${BACKUP_PROCESSING_DB:-booeluo_processing}"
require_tools jq sha256sum tar realpath

# --------------------------------------------------------------- verify
verify_backup() { # DIR
	local d="$1"
	[ -f "$d/manifest.json" ] && [ -f "$d/SHA256SUMS" ] || die "$d is not a backup directory (manifest.json/SHA256SUMS missing)"
	(cd "$d" && sha256sum --quiet --strict -c SHA256SUMS) || die "checksum verification FAILED for $d"
	# Every artifact named in the manifest is covered by SHA256SUMS with the same hash.
	jq -r '.files[] | "\(.sha256)  \(.path)"' "$d/manifest.json" | while read -r h p; do
		grep -qxF "$h  $p" "$d/SHA256SUMS" || die "manifest entry $p does not match SHA256SUMS"
	done
	[ "$(jq -r '.complete' "$d/manifest.json")" = true ] || die "manifest of $d is not marked complete"
	if [ -n "${BACKUP_EXPECT_SHA256:-}" ]; then
		[ "$(sha256_file "$d/SHA256SUMS")" = "$BACKUP_EXPECT_SHA256" ] || die "backup digest mismatch for $d (BACKUP_EXPECT_SHA256)"
		log "verify: backup digest matches BACKUP_EXPECT_SHA256"
	fi
	log "verify: $d ok ($(jq '.files | length' "$d/manifest.json") files, backup $(jq -r .backup_id "$d/manifest.json"), digest $(sha256_file "$d/SHA256SUMS"))"
}

if [ "$ACTION" = verify ]; then
	[ -n "${BACKUP_PATH:-}" ] || die "BACKUP_PATH (a backup directory) is required"
	verify_backup "$BACKUP_PATH"
	exit 0
fi

# --------------------------------------------------------------- secrets
if [ "$ACTION" = secrets ]; then
	OUT="${BACKUP_SECRETS_OUT:-}"
	[ -n "$OUT" ] || refuse "BACKUP_SECRETS_OUT (a private directory outside the repository) is required"
	refuse_inside_repo "$OUT" BACKUP_SECRETS_OUT
	if [ -n "${BACKUP_DIR:-}" ]; then
		a="$(realpath -m -- "$OUT")"; b="$(realpath -m -- "$BACKUP_DIR")"
		case "$a/" in "$b"/*) refuse "BACKUP_SECRETS_OUT must not be inside BACKUP_DIR (secrets are kept apart from data)" ;; esac
		case "$b/" in "$a"/*) refuse "BACKUP_DIR must not be inside BACKUP_SECRETS_OUT" ;; esac
	fi
	SECRETS_DIR="${BOOELUO_SECRETS_DIR:-$ROOT/deploy/secrets}"
	[ -d "$SECRETS_DIR" ] || refuse "secrets directory $SECRETS_DIR does not exist"
	ID="${BACKUP_ID:-sec-$(date -u +%Y%m%dT%H%M%SZ)-$(od -An -N3 -tx1 /dev/urandom | tr -d ' \n')}"
	[[ "$ID" =~ ^[A-Za-z0-9._-]{1,128}$ ]] || refuse "invalid BACKUP_ID"
	umask 077
	# A directory created here is private (umask 077); an existing one is
	# never chmod-ed (it may be a shared parent such as $HOME): the bundle
	# itself is mode 0600.
	[ -d "$OUT" ] || mkdir -p -- "$OUT"
	DEST="$OUT/$ID-secrets.tar"
	[ ! -e "$DEST" ] || refuse "$DEST already exists"
	STAGE="$(mktemp -d "${TMPDIR:-/tmp}/booeluo-secrets.XXXXXX")"
	trap 'rm -rf -- "$STAGE"' EXIT
	mkdir -p "$STAGE/secrets" "$STAGE/config"
	n=0
	for f in "$SECRETS_DIR"/*; do
		[ -f "$f" ] || continue
		case "$f" in *.example | *.tmp.*) continue ;; esac
		cp -p -- "$f" "$STAGE/secrets/" && n=$((n + 1))
	done
	[ "$n" -gt 0 ] || refuse "no secret files in $SECRETS_DIR"
	state="${BOOELUO_BOOTSTRAP_STATE:-deploy/.bootstrap-state}"
	case "$state" in /*) ;; *) state="$ROOT/$state" ;; esac
	[ ! -f "$state" ] || cp -p -- "$state" "$STAGE/config/bootstrap-state"
	# Back up the selected dotenv under its canonical archive name. The
	# /dev/null isolation file and missing files are not configuration.
	env_file="${BACKUP_DEPLOY_ENV_FILE:-$ROOT/.env}"
	case "$env_file" in /*) ;; *) env_file="$ROOT/$env_file" ;; esac
	[ ! -f "$env_file" ] || cp -p -- "$env_file" "$STAGE/config/.env"
	for f in "$ROOT/deploy/compose.override.yaml" "$ROOT/deploy/config/booeluo.local.yaml" \
		"${BOOELUO_CONFIG_FILE:-}" "${BOOELUO_BOORU_CONFIG_FILE:-}"; do
		[ -n "$f" ] && [ -f "$f" ] || continue
		cp -p -- "$f" "$STAGE/config/$(basename -- "$f")"
	done
	(cd "$STAGE" && find . -type f ! -name SHA256SUMS -print0 | LC_ALL=C sort -z | xargs -0 sha256sum > SHA256SUMS)
	tar --numeric-owner -C "$STAGE" -cf "$DEST" .
	chmod 600 "$DEST"
	# Names only, never values.
	log "secrets bundle written: $DEST (mode 0600; $n secret files: $(cd "$STAGE/secrets" && ls | tr '\n' ' '); config: $(cd "$STAGE/config" && ls | tr '\n' ' '))"
	log "store it apart from the data backup (other media, encrypted); it is NOT encrypted by this tool"
	exit 0
fi

# --------------------------------------------------------------- plan / backup
[ -n "$PROJECT" ] || refuse "BACKUP_PROJECT is required"
valid_project_name "$PROJECT" || refuse "invalid project name '$PROJECT'"

CONTAINERS="$(project_containers "$PROJECT")"
[ -n "$CONTAINERS" ] || refuse "Compose project '$PROJECT' has no containers"
PG_MAIN="$(container_of "$PROJECT" postgres running)"
PG_BOORU="$(container_of "$PROJECT" postgres-booru running)"
[ -n "$PG_MAIN" ] || refuse "the bundled 'postgres' service of project '$PROJECT' is not running (external servers are not supported by this tool; README.md)"
HELPER_IMAGE="$("$ENGINE" inspect --format '{{.Image}}' "$PG_MAIN")"

# Classification of running containers.
# A container that is restarting (crash loop) is stopped like a running one,
# so it cannot come back during the copy; other states (created, exited,
# stopped, paused) are recorded and left as they are.
STOP_INGRESS=() STOP_ROLES=() STOP_BOORU=() NOT_RUNNING=()
while IFS=$'\t' read -r id svc status _ _; do
	if in_list "$svc" "$BK_INFRA_SERVICES" || in_list "$svc" "$BK_ONESHOT_SERVICES"; then continue; fi
	case "$status" in running | restarting) ;; *) NOT_RUNNING+=("$id:$svc($status)"); continue ;; esac
	if in_list "$svc" "$BK_INGRESS_SERVICES"; then STOP_INGRESS+=("$id:$svc")
	elif in_list "$svc" "$BK_BOORU_SERVICES"; then STOP_BOORU+=("$id:$svc")
	else STOP_ROLES+=("$id:$svc"); fi
done <<<"$CONTAINERS"

VOLUMES=()
volume_rows=$(project_volumes "$PROJECT") || die "cannot enumerate project volumes safely"
while IFS=$'\t' read -r vname vkey; do
	[ -n "$vname" ] || continue
	in_list "$vkey" "$BK_SKIP_VOLUMES" && continue
	VOLUMES+=("$vname:$vkey")
done <<< "$volume_rows"

SERVERS=("postgres:$PG_MAIN")
[ -z "$PG_BOORU" ] || SERVERS+=("postgres-booru:$PG_BOORU")

names() { local x; for x in "$@"; do printf '%s ' "${x#*:}"; done; }

if [ "$ACTION" = plan ]; then
	echo "backup plan for Compose project '$PROJECT' (nothing is changed)"
	echo "  stop first (ingress):   $(names "${STOP_INGRESS[@]}")"
	echo "  then (roles):           $(names "${STOP_ROLES[@]}")"
	echo "  then (Booru):           $(names "${STOP_BOORU[@]}")"
	echo "  not running (left):     $(names "${NOT_RUNNING[@]}")"
	for s in "${SERVERS[@]}"; do
		echo "  databases on ${s%%:*}:  $(pg_query "${s#*:}" postgres "$SQL_DATABASES" | cut -f1 | tr '\n' ' ')"
	done
	echo "  volumes (file copy):    $(names "${VOLUMES[@]}")"
	echo "  not backed up:          $(echo "$BK_SKIP_VOLUMES" | sed 's/nats-data/nats-data (JetStream; reconstructed)/'), secrets/config (separate: \`secrets\`)"
	echo "  destination:            ${BACKUP_DIR:-<BACKUP_DIR required>}/<backup-id>/"
	exit 0
fi

# --------------------------------------------------------------- backup
OUTP="${BACKUP_DIR:-}"
[ -n "$OUTP" ] || refuse "BACKUP_DIR (a private directory outside the repository) is required"
refuse_inside_repo "$OUTP" BACKUP_DIR
[[ "$DRAIN_TIMEOUT" =~ ^[0-9]+$ ]] || refuse "BACKUP_DRAIN_TIMEOUT must be a number of seconds"
ID="bk-$(date -u +%Y%m%dT%H%M%SZ)-$(od -An -N3 -tx1 /dev/urandom | tr -d ' \n')"
umask 077
# Only directories this script creates are private by construction (umask
# 077); an existing BACKUP_DIR is never chmod-ed. The backup itself is a new
# per-backup subdirectory (mode 0700).
[ -d "$OUTP" ] || mkdir -p -- "$OUTP"
B="$OUTP/$ID"
mkdir -m 700 -- "$B"
mkdir -p "$B/db" "$B/volumes"
W="$B/.work"
mkdir -p "$W"
log "backup $ID of project '$PROJECT' into $B"

STARTED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
GIT_SHA="$(git -C "$ROOT" rev-parse HEAD 2>/dev/null || echo unknown)"
GIT_DIRTY="$( [ -z "$(git -C "$ROOT" status --porcelain 2>/dev/null)" ] && echo false || echo true)"

# Images of every container of the project (before anything is stopped).
: >"$W/images.jsonl"
while IFS=$'\t' read -r id svc status imgid imgref; do
	digests="$("$ENGINE" image inspect --format '{{json .RepoDigests}}' "$imgid" 2>/dev/null || echo '[]')"
	jq -nc --arg s "$svc" --arg st "$status" --arg i "$imgid" --arg r "$imgref" --argjson d "${digests:-[]}" \
		'{service:$s, state:$st, image:$r, image_id:$i, repo_digests:($d // [])}' >>"$W/images.jsonl"
done <<<"$CONTAINERS"
MOEBOORU_PINS='{}'
mb_image="$(jq -rs 'map(select(.service=="moebooru") | .image_id) | first // empty' "$W/images.jsonl")"
if [ -n "$mb_image" ]; then
	MOEBOORU_PINS="$("$ENGINE" run --rm --pull=never --network none --entrypoint cat "$mb_image" /usr/share/doc/booeluo-moebooru/pins.txt 2>/dev/null |
		jq -Rn '[inputs | select(contains("=")) | {key: (split("=")[0]), value: (split("=")[1:] | join("="))}] | from_entries' || echo '{}')"
fi

# ---- quiesce, with a guaranteed restart of what was stopped
STOPPED=()
restart_stopped() {
	[ "${BACKUP_RESTART:-1}" = 1 ] || { [ ${#STOPPED[@]} -eq 0 ] || log "BACKUP_RESTART=0: left stopped: $(names "${STOPPED[@]}")"; return 0; }
	[ ${#STOPPED[@]} -gt 0 ] || return 0
	local i x
	# Reverse order: Booru, roles, api last.
	for ((i = ${#STOPPED[@]} - 1; i >= 0; i--)); do
		x="${STOPPED[$i]}"
		"$ENGINE" start "${x%%:*}" >/dev/null && log "started ${x#*:}" || log "WARNING: could not start ${x#*:} (${x:0:12})"
	done
	STOPPED=()
}
DUMP_TMP=""   # "<container>:<path>" of an in-container dump being written
on_exit() {
	local rc=$?
	if [ -n "$DUMP_TMP" ]; then "$ENGINE" exec -u postgres "${DUMP_TMP%%:*}" rm -f -- "${DUMP_TMP#*:}" 2>/dev/null || true; fi
	restart_stopped || true
	if [ $rc -ne 0 ] && [ -d "$B" ]; then
		mv -- "$B" "$B.incomplete" 2>/dev/null && log "backup FAILED; partial data kept in $B.incomplete (not a usable backup)"
	fi
	exit $rc
}
trap on_exit EXIT
trap 'exit 130' INT TERM

stop_group() { # label entries...
	local label="$1" x ids=()
	shift
	[ $# -gt 0 ] || return 0
	for x in "$@"; do ids+=("${x%%:*}"); STOPPED+=("$x"); done
	log "stopping $label: $(names "$@")"
	"$ENGINE" stop -t "$STOP_TIMEOUT" "${ids[@]}" >/dev/null
}

[[ "$PROC_DB" =~ ^[a-z_][a-z0-9_]{0,62}$ ]] || refuse "invalid BACKUP_PROCESSING_DB '$PROC_DB'"
SCHEMA="$(pg_query "$PG_MAIN" "$PROC_DB" "SELECT n.nspname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.relname = 'job_steps' AND c.relkind = 'r' ORDER BY 1 LIMIT 1")" ||
	die "cannot read the Processing database '$PROC_DB'"
[ -n "$SCHEMA" ] || die "no Processing schema (table job_steps) in database '$PROC_DB'"
[[ "$SCHEMA" =~ ^[a-z_][a-z0-9_]{0,62}$ ]] || die "unsupported Processing schema name '$SCHEMA'"

stop_group "ingress (no new uploads)" "${STOP_INGRESS[@]}"

DRAINED=false
drain_sql="SELECT (SELECT count(*) FROM \"$SCHEMA\".job_steps WHERE state IN ('running', 'cancel_requested')) || ' ' || (SELECT count(*) FROM \"$SCHEMA\".outbox WHERE status = 'pending')"
deadline=$((SECONDS + DRAIN_TIMEOUT)); stable=0
while :; do
	read -r running pending <<<"$(pg_query "$PG_MAIN" "$PROC_DB" "$drain_sql")"
	if [ "$running" = 0 ] && [ "$pending" = 0 ]; then
		stable=$((stable + 1))
		[ $stable -ge 2 ] && { DRAINED=true; break; }
	else stable=0; fi
	[ $SECONDS -lt $deadline ] || break
	sleep 2
done
if [ "$DRAINED" = true ]; then log "drained: no running step, no pending outbox row"
else
	log "WARNING: not drained after ${DRAIN_TIMEOUT}s (running steps: $running, pending outbox rows: $pending); they are recorded and recovered after a restore (lease reclaim, outbox republish)"
	[ "${BACKUP_REQUIRE_DRAINED:-0}" != 1 ] || die "BACKUP_REQUIRE_DRAINED=1 and the stack did not drain"
fi
stop_group "roles" "${STOP_ROLES[@]}"
stop_group "Booru" "${STOP_BOORU[@]}"
QUIESCED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
log "quiesced at $QUIESCED_AT (backup point)"

# ---- state summaries at the backup point (generic: every table with a state/status column)
summaries_json() { # CONTAINER DB
	local c="$1" db="$2" out="{}" tbl col rows
	while IFS=$'\t' read -r tbl col; do
		[ -n "$tbl" ] || continue
		rows="$(pg_query "$c" "$db" "SELECT coalesce(json_object_agg(v, n), '{}'::json) FROM (SELECT coalesce($col::text, '<null>') AS v, count(*) AS n FROM $tbl GROUP BY 1) s")"
		out="$(jq -c --arg k "$tbl.$col" --argjson r "$rows" '. + {($k): $r}' <<<"$out")"
	done < <(pg_query "$c" "$db" "SELECT format('%I.%I', table_schema, table_name), quote_ident(column_name) FROM information_schema.columns c
	  WHERE column_name IN ('state', 'status') AND table_schema NOT IN ('pg_catalog', 'information_schema')
	    AND EXISTS (SELECT 1 FROM information_schema.tables t WHERE t.table_schema = c.table_schema AND t.table_name = c.table_name AND t.table_type = 'BASE TABLE')
	  ORDER BY 1, 2")
	printf '%s\n' "$out"
}

# ---- databases
: >"$W/databases.jsonl"
for s in "${SERVERS[@]}"; do
	svc="${s%%:*}" c="${s#*:}"
	admin="$(pg_admin_of "$c")"
	version="$(pg_query "$c" postgres "SHOW server_version")"
	while IFS=$'\t' read -r db owner; do
		[ -n "$db" ] || continue
		rel="db/$svc/$db.pgdump"
		mkdir -p "$B/db/$svc"
		[[ "$db" =~ ^[a-z_][a-z0-9_]{0,62}$ ]] || die "unsupported database name '$db' on $svc (not backed up by this tool)"
		tmpin="/tmp/booeluo-backup-$ID-$db.pgdump"
		log "dumping database $db on $svc"
		DUMP_TMP="$c:$tmpin"
		# umask 077 inside the container: the temporary dump is readable by postgres only.
		"$ENGINE" exec -u postgres "$c" sh -c 'umask 077 && exec pg_dump -w -U "$1" -d "$2" -Fc -f "$3"' sh "$admin" "$db" "$tmpin"
		"$ENGINE" cp "$c:$tmpin" "$B/$rel"
		"$ENGINE" exec -u postgres "$c" rm -f -- "$tmpin"
		DUMP_TMP=""
		chmod 600 "$B/$rel"
		pgdump_version="$("$ENGINE" exec -u postgres "$c" pg_dump --version)"
		counts="$(pg_query "$c" "$db" "$SQL_TABLE_COUNTS" | jq -Rn '[inputs | split("\t") | {key: .[0], value: (.[1] | tonumber)}] | from_entries')"
		migrations="$(pg_migrations_json "$c" "$db")"
		summaries="$(summaries_json "$c" "$db")"
		log "fingerprinting the tables of $db on $svc"
		hashes="$(pg_table_hashes "$c" "$db" | jq -Rn '[inputs | split("\t") | {key: .[0], value: .[1]}] | from_entries')"
		# Extensions and schema owners (restore needs the roles to exist first).
		extensions="$(pg_query "$c" "$db" "SELECT coalesce(json_object_agg(extname, extversion), '{}'::json) FROM pg_extension")"
		owners="$(pg_query "$c" "$db" "SELECT coalesce(json_agg(DISTINCT pg_get_userbyid(c.relowner)), '[]'::json) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg\_toast%'")"
		jq -nc --arg server "$svc" --arg db "$db" --arg owner "$owner" --arg admin "$admin" --arg version "$version" \
			--arg dumpver "$pgdump_version" --arg file "$rel" --argjson counts "$counts" --argjson mig "$migrations" \
			--argjson sum "$summaries" --argjson ext "$extensions" --argjson owners "$owners" --argjson hashes "$hashes" \
			'{server:$server, database:$db, owner:$owner, server_admin:$admin, server_version:$version, pg_dump:$dumpver,
			  dump:$file, format:"custom", row_counts:$counts, table_sha256:$hashes, migrations:$mig, state_summaries:$sum,
			  extensions:$ext, object_owners:$owners}' >>"$W/databases.jsonl"
	done < <(pg_query "$c" postgres "$SQL_DATABASES")
done

# ---- source metadata summary (B4 tables, when the Processing schema has them)
METADATA_JSON=null
if [ -n "$(pg_query "$PG_MAIN" "$PROC_DB" "SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = '$SCHEMA' AND c.relname = 'booru_post_metadata' AND c.relkind = 'r'")" ]; then
	METADATA_JSON="$(pg_query "$PG_MAIN" "$PROC_DB" "SET search_path TO \"$SCHEMA\"; SELECT json_build_object(
	  'posts_with_metadata', (SELECT count(*) FROM booru_posts WHERE current_metadata_version IS NOT NULL),
	  'snapshot_versions', (SELECT count(*) FROM booru_post_metadata),
	  'max_current_version', (SELECT max(current_metadata_version) FROM booru_posts),
	  'current_versions', (SELECT coalesce(json_object_agg(v, n), '{}'::json) FROM (SELECT current_metadata_version::text AS v, count(*) AS n FROM booru_posts WHERE current_metadata_version IS NOT NULL GROUP BY 1) s),
	  'asset_metadata_states', (SELECT coalesce(json_object_agg(state, n), '{}'::json) FROM (SELECT state, count(*) AS n FROM asset_metadata GROUP BY 1) s))" | sed '/^SET$/d')"
fi

# ---- volumes (file copies through a helper container from the local postgres image)
: >"$W/volumes.jsonl"
for v in "${VOLUMES[@]}"; do
	vname="${v%%:*}" vkey="${v#*:}"
	rel="volumes/$vkey.tar"
	log "archiving volume $vkey ($vname)"
	helper_run "$HELPER_IMAGE" "$vname" ro 'tar --numeric-owner --acls --xattrs -C /vol -cf - .' >"$B/$rel"
	helper_run "$HELPER_IMAGE" "$vname" ro "$VOLUME_LIST_CMD" >"$B/volumes/$vkey.sha256"
	helper_run "$HELPER_IMAGE" "$vname" ro "$VOLUME_OTHER_CMD" >"$B/volumes/$vkey.other"
	files="$(wc -l <"$B/volumes/$vkey.sha256" | tr -d ' ')"
	others="$(wc -l <"$B/volumes/$vkey.other" | tr -d ' ')"
	bytes="$(helper_run "$HELPER_IMAGE" "$vname" ro 'cd /vol && find . -type f -printf "%s\n" | awk "{s+=\$1} END {print s+0}"')"
	jq -nc --arg key "$vkey" --arg name "$vname" --arg archive "$rel" --arg list "volumes/$vkey.sha256" \
		--arg listsha "$(sha256_file "$B/volumes/$vkey.sha256")" --argjson files "$files" --argjson others "$others" --argjson bytes "$bytes" \
		'{volume:$key, source_name:$name, archive:$archive, file_list:$list, file_list_sha256:$listsha,
		  regular_files:$files, other_entries:$others, total_bytes:$bytes}' >>"$W/volumes.jsonl"
done

COPIED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
restart_stopped

# ---- manifest + checksums
FILES_JSON="$(cd "$B" && find db volumes -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum |
	jq -Rn '[inputs | capture("^(?<sha256>[0-9a-f]{64})  (?<path>.+)$")]')"
for p in $(jq -r '.[].path' <<<"$FILES_JSON"); do
	sz="$(stat -c %s "$B/$p")"
	FILES_JSON="$(jq --arg p "$p" --argjson s "$sz" 'map(if .path == $p then . + {bytes: $s} else . end)' <<<"$FILES_JSON")"
done
jq -n \
	--arg id "$ID" --arg project "$PROJECT" --arg started "$STARTED_AT" --arg quiesced "$QUIESCED_AT" --arg copied "$COPIED_AT" \
	--arg finished "$(date -u +%Y-%m-%dT%H:%M:%SZ)" --arg git "$GIT_SHA" --argjson dirty "$GIT_DIRTY" --arg engine "$ENGINE" \
	--arg host "$(uname -sr)" --argjson drained "$DRAINED" --arg schema "$SCHEMA" --arg procdb "$PROC_DB" \
	--argjson pins "$MOEBOORU_PINS" --argjson files "$FILES_JSON" --argjson metadata "$METADATA_JSON" \
	--slurpfile images "$W/images.jsonl" --slurpfile dbs "$W/databases.jsonl" --slurpfile vols "$W/volumes.jsonl" \
	--arg stopped_ingress "$(names "${STOP_INGRESS[@]}")" --arg stopped_roles "$(names "${STOP_ROLES[@]}")" --arg stopped_booru "$(names "${STOP_BOORU[@]}")" \
	--arg skipped "$BK_SKIP_VOLUMES" --arg not_running "$(names "${NOT_RUNNING[@]}")" \
	'{
	  manifest_version: 1, complete: true, backup_id: $id, project: $project,
	  timestamps: {started: $started, quiesced: $quiesced, copied: $copied, finished: $finished},
	  source: {git_sha: $git, git_dirty: $dirty, engine: $engine, host_kernel: $host},
	  topology: {postgres_servers: ([$dbs[].server] | unique), processing: {database: $procdb, schema: $schema}},
	  quiesce: {drained: $drained, stopped: {ingress: ($stopped_ingress | split(" ") | map(select(. != ""))),
	            roles: ($stopped_roles | split(" ") | map(select(. != ""))), booru: ($stopped_booru | split(" ") | map(select(. != "")))},
	            not_running: ($not_running | split(" ") | map(select(. != "")))},
	  images: $images, moebooru: {pins: $pins},
	  databases: $dbs, volumes: $vols, source_metadata: $metadata,
	  not_backed_up: {volumes: ($skipped | split(" ")), reason: {"postgres-data": "logical dumps of every database instead",
	    "postgres-booru-data": "logical dumps of every database instead",
	    "nats-data": "JetStream holds no durable state: streams/consumers are re-provisioned by migrate -provision-nats, pending outbox rows are republished and lost dispatches are redispatched by the coordinator"},
	    secrets_and_config: "separate bundle (backup.sh secrets), never in this directory"},
	  files: $files
	}' >"$B/manifest.json"
chmod 600 "$B/manifest.json"
rm -rf -- "$W"
(cd "$B" && find . -type f ! -name SHA256SUMS -printf '%P\0' | LC_ALL=C sort -z | xargs -0 sha256sum >SHA256SUMS)
chmod 600 "$B/SHA256SUMS"
find "$B" -type d -exec chmod 700 {} +
find "$B" -type f -exec chmod 600 {} +
verify_backup "$B"
log "backup complete: $B"
log "backup digest (sha256 of SHA256SUMS; record it OUT OF BAND and pass it to restore as BACKUP_EXPECT_SHA256): $(sha256_file "$B/SHA256SUMS")"
echo "$B"
