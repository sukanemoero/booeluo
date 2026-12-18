#!/usr/bin/env bash
# Backup/restore drill against DISPOSABLE Compose projects only
# (docs/operations.md#backup-and-restore). It builds a source stack
# (Processing + Moebooru on its own or the shared PostgreSQL server +
# worker-ingestion + worker-metadata), stores content through the API (storage
# plans v1 and v2, source metadata with a second version after a Booru tag
# edit and an explicit refresh), takes a quiesced backup and a separate
# secrets bundle, restores into a second, new project, verifies it (metadata
# versions, digests, asset_metadata states, storage/job/event state, posts and
# files identical) and stores and refreshes on the restored stack. Nothing of the source is deleted by the backup/restore
# steps; `down` removes both disposable projects (containers, volumes,
# networks) and the drill directory.
#
#   tests/backup/drill.sh up|content|backup|restore|verify|post|down|all
#
# Required environment (no defaults that could reach a real installation):
#   DRILL_PREFIX     name prefix; projects <prefix> (source) and <prefix>r (restore),
#                    e.g. booeluo-b5bk; must start with "booeluo-" and not be "booeluo"
#   DRILL_DIR        scratch directory (secrets, state, backups, logs), absolute, outside the repo
#   DRILL_PORT_BASE  first of 20 consecutive loopback ports (source +0..+9, restore +40..+49; keep below 100)
#   DRILL_IMAGE_TAG  tag of the processing images (built by `up`) and the Moebooru image
#                    (must already exist: make booru-image BOOELUO_MOEBOORU_IMAGE_TAG=<tag>)
# Optional: DRILL_POSTGRES_INSTANCES 2 (default: Moebooru on its own server
# postgres-booru) or 1 (Moebooru database on the shared postgres server);
# DRILL_POISON_LOCAL_CONFIG=1: during `restore` only, create a git-ignored
# .env and deploy/compose.override.yaml with detectable values (only
# when neither exists; removed again) to prove the restore does not inherit
# them; CONTAINER_ENGINE (podman).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"
ENGINE="${CONTAINER_ENGINE:-podman}"
PREFIX="${DRILL_PREFIX:?DRILL_PREFIX is required}"
DIR="${DRILL_DIR:?DRILL_DIR is required}"
BASE="${DRILL_PORT_BASE:?DRILL_PORT_BASE is required}"
TAG="${DRILL_IMAGE_TAG:?DRILL_IMAGE_TAG is required}"
case "$PREFIX" in booeluo) echo "refusing the default project" >&2; exit 3 ;; booeluo-*) ;; *) echo "DRILL_PREFIX must start with booeluo-" >&2; exit 3 ;; esac
case "$DIR" in /*) ;; *) echo "DRILL_DIR must be absolute" >&2; exit 3 ;; esac
case "$(realpath -m "$DIR")/" in "$ROOT"/*) echo "DRILL_DIR must be outside the repository" >&2; exit 3 ;; esac
SRC="$PREFIX" DST="${PREFIX}r"
PGN="${DRILL_POSTGRES_INSTANCES:-2}"
case "$PGN" in 1) BOORU_PG=postgres BOORU_ADMIN=booeluo_processing ;; 2) BOORU_PG=postgres-booru BOORU_ADMIN=booru_admin ;; *) echo "DRILL_POSTGRES_INSTANCES must be 1 or 2" >&2; exit 2 ;; esac
mkdir -p "$DIR"; chmod 700 "$DIR"

say() { printf '\n=== drill: %s\n' "$*"; }
src_env() {
	export COMPOSE_PROJECT_NAME="$SRC" BOOELUO_SECRETS_DIR="$DIR/src/secrets" BOOELUO_BOOTSTRAP_STATE="$DIR/src/bootstrap-state" \
		BOOELUO_API_HOST_PORT=$((BASE + 0)) BOOELUO_POSTGRES_HOST_PORT=$((BASE + 1)) BOOELUO_BOORU_POSTGRES_HOST_PORT=$((BASE + 2)) \
		BOOELUO_NATS_HOST_PORT=$((BASE + 3)) BOOELUO_IMAGE_TAG="$TAG" BOOELUO_MOEBOORU_IMAGE_TAG="$TAG" \
		BOOELUO_API_UPLOADS_CLEANUP_RETENTION=1m BOOELUO_API_UPLOADS_CLEANUP_INTERVAL=10s
	API="http://127.0.0.1:$((BASE + 0))"
}
dst_env() {
	export COMPOSE_PROJECT_NAME="$DST" BOOELUO_SECRETS_DIR="$DIR/dst/secrets" BOOELUO_BOOTSTRAP_STATE="$DIR/dst/bootstrap-state" \
		BOOELUO_API_HOST_PORT=$((BASE + 40)) BOOELUO_POSTGRES_HOST_PORT=$((BASE + 41)) BOOELUO_BOORU_POSTGRES_HOST_PORT=$((BASE + 42)) \
		BOOELUO_NATS_HOST_PORT=$((BASE + 43)) BOOELUO_IMAGE_TAG="$TAG" BOOELUO_MOEBOORU_IMAGE_TAG="$TAG" \
		BOOELUO_COORDINATOR_STALE_DISPATCH_AFTER=30s
	unset BOOELUO_API_UPLOADS_CLEANUP_RETENTION BOOELUO_API_UPLOADS_CLEANUP_INTERVAL
	API="http://127.0.0.1:$((BASE + 40))"
}
MK=(make --no-print-directory -f Makefile -f deploy/backup/backup.mk DOTENV_FILE=/dev/null COMPOSE_OVERRIDE=)
COMPOSE_ALL() { BOOELUO_BOORU_POSTGRES_HOST="$BOORU_PG" $ENGINE compose --env-file /dev/null -p "$COMPOSE_PROJECT_NAME" -f deploy/compose.yaml -f deploy/compose.booru.yaml "$@"; }

# The drill refreshes the same revision within seconds of its first
# metadata attempt; the client refresh cooldown (default 1m, P1 B5) is
# disabled for the drill's stacks, source and restored alike.
export BOOELUO_API_METADATA_REFRESH_MIN_INTERVAL=0s

# Bearer header files (0600, never printed).
auth() { # role(client|admin) -> header file
	local f="$DIR/.hdr-$COMPOSE_PROJECT_NAME-$1"
	(umask 077; printf 'Authorization: Bearer %s\n' "$(cat "$BOOELUO_SECRETS_DIR/api_$1_token")" >"$f")
	echo "$f"
}
upload() { # file content-type key [plan] -> job id
	curl -fsS -X POST "$API/v1/uploads?plan=${4:-p1-storage-v1}" -H @"$(auth client)" -H "Content-Type: $2" \
		-H "Idempotency-Key: $3" --data-binary @"$1" | jq -r '.job.id // .id'
}
job() { curl -fsS "$API/v1/jobs/$1" -H @"$(auth client)"; }
wait_storage() { # job-id want-state-regex timeout
	local i s
	for ((i = 0; i < $3; i += 3)); do
		s="$(job "$1" | jq -r '.storage.state // "none"')"
		[[ "$s" =~ ^($2)$ ]] && { echo "$s"; return 0; }
		sleep 3
	done
	echo "timeout(last=$s)"; return 1
}
wait_metadata() { # job-id want-version timeout -> waits until metadata is available with that version
	local i m
	for ((i = 0; i < $3; i += 3)); do
		m="$(job "$1" | jq -r '"\(.metadata.state // "none") \(.metadata.version // "null")"')"
		[ "$m" = "available $2" ] && { echo "$m"; return 0; }
		sleep 3
	done
	echo "timeout(last=$m)"; return 1
}
refresh() { # job-id idempotency-key -> refresh job id
	curl -fsS -X POST "$API/v1/jobs/$1/metadata/refresh" -H @"$(auth client)" -H "Idempotency-Key: $2" | jq -r '.id'
}
svc_container() { $ENGINE ps -q --filter "label=com.docker.compose.project=$COMPOSE_PROJECT_NAME" --filter "label=com.docker.compose.service=$1"; }
# Tag edit through the Moebooru API as the service account (inside the
# moebooru container: it is not published; the API key goes through stdin).
booru_retag() { # post-id tags
	tr -d '\n' <"$BOOELUO_SECRETS_DIR/moebooru_service_api_key" | $ENGINE exec -i "$(svc_container moebooru)" \
		curl -fsS -o /dev/null -w "tag edit of post $1: HTTP %{http_code}\n" -X POST http://127.0.0.1:3000/post/update.json \
		--data-urlencode username=booeluo_service --data-urlencode api_key@- --data-urlencode "id=$1" --data-urlencode "post[tags]=$2"
}
# Metadata, storage, job and event state of the Processing database, one line
# per row, for a byte-wise comparison between source and restore.
proc_state() {
	$ENGINE exec -u postgres "$(svc_container postgres)" psql -X -q -At -F ' | ' -U booeluo_processing -d booeluo_processing -c "SET TimeZone = 'UTC'" -c "
	SELECT 'post', p.external_post_id::text, 'current_metadata_version=' || coalesce(p.current_metadata_version::text, '-'),
	       coalesce((SELECT string_agg('v' || m.metadata_version || ':' || encode(m.digest, 'hex') || ':tags=' || array_to_string(m.tags, ','), ' ' ORDER BY m.metadata_version)
	                 FROM booru_post_metadata m WHERE m.booru_post_id = p.id), 'no metadata')
	  FROM booru_posts p
	UNION ALL SELECT 'asset_metadata', a.asset_id || '/' || a.asset_revision, a.state || ' v=' || coalesce(a.metadata_version::text, '-') || ' err=' || coalesce(a.error_code, '-'),
	       'last_success=' || coalesce(a.last_success_at::text, '-')
	  FROM asset_metadata a
	UNION ALL SELECT 'storage', s.asset_id || '/' || s.asset_revision, s.state, coalesce(s.unresolved_reason, '-') || ' sha=' || coalesce(encode(s.stored_sha256, 'hex'), '-')
	  FROM asset_storage s
	UNION ALL SELECT 'job', j.id::text, j.state, (SELECT string_agg(st.name || '=' || st.state || '#' || st.attempt, ',' ORDER BY st.name) FROM job_steps st WHERE st.job_id = j.id)
	  FROM jobs j
	UNION ALL SELECT 'events', e.job_id::text, count(*)::text, string_agg(e.type, ',' ORDER BY e.seq)
	  FROM job_events e GROUP BY e.job_id
	ORDER BY 1, 2"
}
gen_images() {
	mkdir -p "$DIR/img"
	python3 -I - "$DIR/img" <<-'EOF'
		import io, random, sys, zlib, struct
		from PIL import Image
		d = sys.argv[1]
		def png(path, seed, w=40, h=30):
		    random.seed(seed)
		    img = Image.new("RGB", (w, h))
		    img.putdata([(random.randrange(256), random.randrange(256), random.randrange(256)) for _ in range(w * h)])
		    img.save(path, "PNG")
		for name, seed in (("a", 1), ("b", 2), ("d", 4), ("e", 5), ("f", 6), ("g", 7), ("m", 8), ("n", 9)):
		    png(f"{d}/{name}.png", seed)
		random.seed(3)
		img = Image.new("RGB", (48, 32))
		img.putdata([(random.randrange(256), 80, 160) for _ in range(48 * 32)])
		# A JPEG comment segment: Moebooru (jhead) strips it -> stored bytes differ (transformed).
		img.save(f"{d}/c.jpg", "JPEG", quality=90, comment=b"booeluo b5 backup drill comment")
	EOF
	(cd "$DIR/img" && sha256sum ./* >SHA256SUMS)
}

phase_up() {
	src_env
	say "source stack $SRC: bootstrap ($PGN PostgreSQL servers), compose-up, Moebooru, worker-ingestion, worker-metadata"
	"${MK[@]}" bootstrap POSTGRES_INSTANCES="$PGN" NATS_INSTANCES=1
	"${MK[@]}" compose-up
	"${MK[@]}" booru-secrets-init
	"${MK[@]}" booru-provision
	"${MK[@]}" booru-up
	"${MK[@]}" ingestion-up
	"${MK[@]}" metadata-up
	COMPOSE_ALL ps --format '{{.Service}} {{.Status}}'
}

phase_content() {
	src_env
	gen_images
	local ids=() j
	say "content on $SRC: PNG a, PNG b, JPEG c (transformed, retained), PNG d (stored)"
	for f in a.png:image/png b.png:image/png c.jpg:image/jpeg d.png:image/png; do
		j="$(upload "$DIR/img/${f%%:*}" "${f#*:}" "drill-${f%%.*}-1")"; ids+=("$j")
		echo "${f%%.*} $j" >>"$DIR/jobs.src"
	done
	for j in "${ids[@]}"; do echo "job $j storage $(wait_storage "$j" 'stored|unresolved|failed' 180)"; done
	say "source metadata: PNG m with plan p1-storage-v2 (storage, then metadata v1); Booru tag edit; explicit refresh -> metadata v2"
	j="$(upload "$DIR/img/m.png" image/png drill-m-1 p1-storage-v2)"; echo "m $j" >>"$DIR/jobs.src"
	echo "job $j (v2) storage $(wait_storage "$j" 'stored|unresolved|failed' 180)"
	echo "job $j metadata $(wait_metadata "$j" 1 180)"
	local mpost r
	mpost="$(job "$j" | jq -r '.storage.post_id')"
	booru_retag "$mpost" "drill_m edited_by_drill tagme"
	r="$(refresh "$j" drill-m-refresh-1)"; echo "mr $r" >>"$DIR/jobs.src"
	echo "refresh job $r metadata $(wait_metadata "$r" 2 180)"
	job "$j" | jq -c '{name: "m", metadata: (.metadata | {state, version, digest, tags: .snapshot.tags})}'
	say "unresolved record: mark post of d deleted in Moebooru (SQL, disposable source only), upload d again"
	local dpost pgb
	dpost="$(job "$(awk '$1 == "d" {print $2}' "$DIR/jobs.src")" | jq -r '.storage.post_id // .storage.booru_post_id // empty')"
	pgb="$($ENGINE ps -q --filter "label=com.docker.compose.project=$SRC" --filter label=com.docker.compose.service=$BOORU_PG)"
	$ENGINE exec -u postgres "$pgb" psql -X -At -U "$BOORU_ADMIN" -d moebooru -c "UPDATE posts SET status = 'deleted' WHERE md5 = '$(md5sum "$DIR/img/d.png" | cut -d' ' -f1)' RETURNING id, status"
	j="$(upload "$DIR/img/d.png" image/png drill-d-2)"; echo "d2 $j" >>"$DIR/jobs.src"
	echo "job $j (d re-upload) storage $(wait_storage "$j" 'unresolved|stored|failed' 180) (post of d: ${dpost:-?})"
	say "pending accepted image: stop worker-ingestion, upload e (stays queued; its dispatch is only in the old broker)"
	$ENGINE stop -t 60 "$($ENGINE ps -q --filter "label=com.docker.compose.project=$SRC" --filter label=com.docker.compose.service=worker-ingestion)" >/dev/null
	j="$(upload "$DIR/img/e.png" image/png drill-e-1)"; echo "e $j" >>"$DIR/jobs.src"
	sleep 20
	echo "job $j state $(job "$j" | jq -r '.state') storage $(job "$j" | jq -r '.storage.state // "none"')"
	say "waiting 90s so the cleanup loop (retention 1m) releases the stored, untransformed PNGs"
	sleep 90
	job_facts | tee "$DIR/content.src.jsonl"
}

job_facts() {
	local l
	for l in $(awk '{print $1":"$2}' "$DIR/jobs.src"); do
		job "${l#*:}" | jq -c --arg n "${l%%:*}" '{name: $n, job: .id, state, steps: [.steps[]? | .name],
			storage: (.storage | {state, post_id, transformed, provenance, staging, unresolved_reason} | with_entries(select(.value != null))),
			metadata: (.metadata // null | if . == null then null else {state, version, digest, observed_at, last_success_at, error_code, tags: .snapshot.tags, source: .snapshot.source, change: .snapshot.change} end)}'
	done
}

phase_backup() {
	src_env
	say "backup-plan / backup / backup-secrets of $SRC"
	"${MK[@]}" backup-plan BACKUP_PROJECT="$SRC"
	proc_state >"$DIR/state.src.before"
	"${MK[@]}" backup BACKUP_PROJECT="$SRC" BACKUP_DIR="$DIR/backups" 2>&1 | tee "$DIR/backup.log" | grep -v '^backup: ' >"$DIR/backup.path"
	cat "$DIR/backup.log"
	# The digest printed by the backup, kept out of band (here: a separate file outside the backup directory).
	sed -n 's/^backup: backup digest .*: \([0-9a-f]\{64\}\)$/\1/p' "$DIR/backup.log" >"$DIR/backup.digest"
	[ -s "$DIR/backup.digest" ] && echo "backup digest recorded out of band: $(cat "$DIR/backup.digest")" || { echo "FAIL: no backup digest printed"; exit 1; }
	proc_state >"$DIR/state.src.after"
	# Nothing refreshes or ingests by itself on the source (worker-ingestion is stopped, no refresh is
	# requested), so the backup point equals the state just before and after the backup.
	if diff "$DIR/state.src.before" "$DIR/state.src.after"; then echo "source state unchanged across the backup: ok"; else echo "NOTE: source state changed during the backup window (above)"; fi
	cat "$DIR/state.src.after"
	local b id
	b="$(tail -n1 "$DIR/backup.path")"; id="$(basename "$b")"
	"${MK[@]}" backup-secrets BACKUP_ID="$id" BACKUP_DIR="$DIR/backups" BACKUP_SECRETS_OUT="$DIR/secrets-out"
	"${MK[@]}" backup-verify BACKUP_PATH="$b"
	ls -la "$b" "$b/db"/* "$b/volumes" "$DIR/secrets-out"
	jq '{backup_id, timestamps, source, topology, quiesce, moebooru, images: [.images[] | {service, state, image, id: .image_id[0:12]}],
	     databases: [.databases[] | {server, database, owner, dump, tables: (.row_counts | length), rows: ([.row_counts[]] | add), migrations: (.migrations | map_values(length)), state_summaries}],
	     volumes, source_metadata, files: (.files | length)}' "$b/manifest.json"
	echo "quiesce: $(jq -c .quiesce "$b/manifest.json")"
	jq -e '.quiesce.stopped.roles | index("worker-metadata") != null' "$b/manifest.json" >/dev/null &&
		echo "worker-metadata quiesced and listed in the manifest: ok" || { echo "FAIL: worker-metadata was not quiesced"; exit 1; }
	jq -e '[.databases[] | select(.server == "postgres") | .table_sha256 | keys[] | select(test("[.](booru_post_metadata|asset_metadata|booru_posts)$"))] | length == 3' "$b/manifest.json" >/dev/null &&
		echo "manifest fingerprints the metadata tables: ok" || { echo "FAIL: metadata tables missing from the fingerprints"; exit 1; }
	say "source after backup: containers restarted"
	COMPOSE_ALL ps --format '{{.Service}} {{.Status}}'
}

phase_restore() {
	local b
	b="$(tail -n1 "$DIR/backup.path")"
	dst_env
	say "restore guards (expected refusals, nothing changed)"
	local out
	( export COMPOSE_PROJECT_NAME="$SRC"; "${MK[@]}" restore-plan BACKUP_PATH="$b" ) && { echo "UNEXPECTED: source project accepted"; exit 1; } || echo "refused source project: ok"
	( export COMPOSE_PROJECT_NAME=booeluo; "${MK[@]}" restore-plan BACKUP_PATH="$b" ) && { echo "UNEXPECTED: default project accepted"; exit 1; } || echo "refused default project: ok"
	( export BOOELUO_API_HOST_PORT=$((BASE + 0)); "${MK[@]}" restore-plan BACKUP_PATH="$b" ) && { echo "UNEXPECTED: busy port accepted"; exit 1; } || echo "refused busy port: ok"
	( export BOOELUO_API_HOST_PORT=8080; "${MK[@]}" restore-plan BACKUP_PATH="$b" ) && { echo "UNEXPECTED: default port accepted"; exit 1; } || echo "refused default port: ok"
	( export BOOELUO_SECRETS_DIR="$DIR/src/secrets"; "${MK[@]}" restore-plan BACKUP_PATH="$b" ) && { echo "UNEXPECTED: existing secrets dir accepted"; exit 1; } || echo "refused existing secrets dir: ok"
	cp -a "$b" "$DIR/tampered"; printf 'x' >>"$DIR/tampered/volumes/staging.sha256"
	"${MK[@]}" restore-plan BACKUP_PATH="$DIR/tampered" && { echo "UNEXPECTED: tampered backup accepted"; exit 1; } || echo "refused tampered backup: ok"
	rm -rf "$DIR/tampered"
	# (a) a manifest whose database name would be interpolated into SQL, with consistent checksums
	cp -a "$b" "$DIR/tampered"
	jq '.databases[0].database = "x\"; DROP DATABASE postgres; --"' "$b/manifest.json" >"$DIR/tampered/manifest.json"
	(cd "$DIR/tampered" && find . -type f ! -name SHA256SUMS -printf '%P\0' | LC_ALL=C sort -z | xargs -0 sha256sum >SHA256SUMS)
	out="$("${MK[@]}" restore-plan BACKUP_PATH="$DIR/tampered" 2>&1)" && { echo "UNEXPECTED: tampered manifest name accepted"; exit 1; }
	grep -q 'invalid databases' <<<"$out" && echo "refused tampered manifest name (checksums consistent): ok" || { echo "UNEXPECTED: $out"; exit 1; }
	# (e) the rewritten directory passes its own checksums but not the out-of-band digest
	out="$(BACKUP_EXPECT_SHA256="$(cat "$DIR/backup.digest")" "${MK[@]}" backup-verify BACKUP_PATH="$DIR/tampered" 2>&1)" && { echo "UNEXPECTED: digest mismatch accepted"; exit 1; }
	grep -q 'digest mismatch' <<<"$out" && echo "refused digest mismatch (backup-verify): ok" || { echo "UNEXPECTED: $out"; exit 1; }
	rm -rf "$DIR/tampered"
	out="$(BACKUP_EXPECT_SHA256="$(printf '0%.0s' $(seq 64))" "${MK[@]}" restore-plan BACKUP_PATH="$b" 2>&1)" && { echo "UNEXPECTED: wrong digest accepted"; exit 1; }
	grep -q 'backup digest mismatch' <<<"$out" && echo "refused digest mismatch (restore-plan): ok" || { echo "UNEXPECTED: $out"; exit 1; }
	# (b) secrets bundles with a symbolic link member, a hard link member and a parent path
	local bundle evil
	bundle="$(ls "$DIR"/secrets-out/*-secrets.tar)"
	evil="$DIR/evil"; rm -rf "$evil"; mkdir -p "$evil/x/secrets"; tar -C "$evil/x" -xf "$bundle"
	ln -s /etc/passwd "$evil/x/secrets/link"; tar -C "$evil/x" -cf "$evil/symlink.tar" .; rm "$evil/x/secrets/link"
	ln "$evil/x/secrets/nats_password" "$evil/x/secrets/hard"; tar -C "$evil/x" -cf "$evil/hardlink.tar" .; rm "$evil/x/secrets/hard"
	tar -C "$evil/x" -cf "$evil/parent.tar" . && tar -C "$evil" -rf "$evil/parent.tar" --transform 's,^,./secrets/../../,' symlink.tar
	for t in symlink hardlink parent; do
		out="$("${MK[@]}" restore BACKUP_PATH="$b" RESTORE_SECRETS="$evil/$t.tar" 2>&1)" && { echo "UNEXPECTED: $t bundle accepted"; exit 1; }
		grep -q 'secrets bundle member' <<<"$out" && echo "refused $t member in the secrets bundle: ok ($(grep -m1 -o 'secrets bundle member.*' <<<"$out"))" || { echo "UNEXPECTED: $out"; exit 1; }
	done
	rm -rf "$evil"
	[ -z "$($ENGINE ps -aq --filter "label=com.docker.compose.project=$DST")" ] && [ ! -e "$BOOELUO_SECRETS_DIR" ] && echo "nothing created by the refused restores: ok"
	# (d) local Compose context of the checkout is not inherited (opt-in poison files)
	local poisoned=0
	if [ "${DRILL_POISON_LOCAL_CONFIG:-0}" = 1 ] && [ ! -e .env ] && [ ! -e deploy/compose.override.yaml ]; then
		poisoned=1
		trap 'rm -f .env deploy/compose.override.yaml' EXIT
		printf 'BOOELUO_MOEBOORU_THREADS=2\n' >.env
		printf 'services:\n  api:\n    labels:\n      booeluo.drill.poison: "1"\n' >deploy/compose.override.yaml
		echo "poisoned .env (BOOELUO_MOEBOORU_THREADS=2) and deploy/compose.override.yaml (api label) for the restore"
	fi
	say "restore into the new project $DST"
	"${MK[@]}" restore-plan BACKUP_PATH="$b" BACKUP_EXPECT_SHA256="$(cat "$DIR/backup.digest")"
	"${MK[@]}" restore BACKUP_PATH="$b" RESTORE_SECRETS="$(ls "$DIR"/secrets-out/*-secrets.tar)" BACKUP_EXPECT_SHA256="$(cat "$DIR/backup.digest")"
	if [ "$poisoned" = 1 ]; then
		rm -f .env deploy/compose.override.yaml; trap - EXIT
		local th lab
		th="$($ENGINE inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$(svc_container moebooru)" | sed -n 's/^RAILS_MAX_THREADS=//p')"
		lab="$($ENGINE inspect --format '{{index .Config.Labels "booeluo.drill.poison"}}' "$(svc_container api)")"
		[ "$th" = 3 ] && [ -z "$lab" ] && echo "local .env and compose.override.yaml not inherited by the restore: ok (RAILS_MAX_THREADS=$th, no poison label)" ||
			{ echo "FAIL: restore inherited the local Compose context (RAILS_MAX_THREADS=$th label=$lab)"; exit 1; }
	fi
	COMPOSE_ALL ps --format '{{.Service}} {{.Status}}'
	say "restore guard: the restored project now exists and is refused as a target (nothing changed)"
	if out="$(BOOELUO_SECRETS_DIR="$DIR/dst/secrets2" BOOELUO_BOOTSTRAP_STATE="$DIR/dst/state2" BOOELUO_API_HOST_PORT=$((BASE + 45)) \
		BOOELUO_POSTGRES_HOST_PORT=$((BASE + 46)) BOOELUO_NATS_HOST_PORT=$((BASE + 47)) BOOELUO_BOORU_POSTGRES_HOST_PORT=$((BASE + 48)) \
		"${MK[@]}" restore BACKUP_PATH="$b" RESTORE_SECRETS="$(ls "$DIR"/secrets-out/*-secrets.tar)" 2>&1)"; then
		echo "UNEXPECTED: restore into the existing project $DST accepted"; exit 1
	fi
	grep -q "already has containers" <<<"$out" && echo "refused existing project $DST: ok ($(grep -m1 'refused' <<<"$out"))" || { echo "UNEXPECTED refusal: $out"; exit 1; }
	[ ! -e "$DIR/dst/secrets2" ] && [ ! -e "$DIR/dst/state2" ] && echo "nothing created by the refused restore: ok"
}

phase_verify() {
	local b
	b="$(tail -n1 "$DIR/backup.path")"
	dst_env
	say "restore-verify of $DST"
	"${MK[@]}" restore-verify BACKUP_PATH="$b"
	say "API on the restored stack: every source job readable with the same identity and storage facts"
	job_facts | tee "$DIR/content.dst.jsonl"
	if diff <(jq -c 'del(.state)' "$DIR/content.src.jsonl") <(jq -c 'del(.state)' "$DIR/content.dst.jsonl"); then
		echo "job/storage/metadata facts (API) identical to the source at the backup point: ok"
	else echo "NOTE: differences above (expected only for jobs that progressed after the restore)"; fi
	say "Processing state (metadata versions + digests, asset_metadata, current_metadata_version, storage, jobs/steps, events): source backup point vs restored"
	proc_state >"$DIR/state.dst"
	if diff "$DIR/state.src.after" "$DIR/state.dst"; then echo "Processing state identical: ok ($(wc -l <"$DIR/state.dst") rows)"
	else echo "NOTE: differences above (expected only for the pending job e if it progressed on the restored stack)"; fi
	grep -E '^(post|asset_metadata)' "$DIR/state.dst"
}

phase_post() {
	dst_env
	say "safe job recovery on the fresh broker: start worker-ingestion on $DST (the pending e was dispatched only to the old broker)"
	COMPOSE_PROFILES="$(sed -n 's/^profiles=//p' "$BOOELUO_BOOTSTRAP_STATE"),booru,ingestion" COMPOSE_ALL up -d --no-build --wait worker-ingestion
	local e j
	e="$(awk '$1 == "e" {print $2}' "$DIR/jobs.src")"
	echo "pending job e $e -> storage $(wait_storage "$e" 'stored|unresolved|failed' 300)"
	job "$e" | jq -c '{state, storage: {state: .storage.state, provenance: .storage.provenance}}'
	curl -fsS "$API/v1/jobs/$e/events" -H @"$(auth client)" -H 'Accept: application/json' 2>/dev/null | head -c 0 || true
	say "new uploads on the restored stack: new image f, and a again (duplicate of a restored post)"
	j="$(upload "$DIR/img/f.png" image/png drill-f-restored)"
	echo "new f $j -> $(wait_storage "$j" 'stored|unresolved|failed' 180)"; job "$j" | jq -c '.storage | {state, provenance, transformed}'
	j="$(upload "$DIR/img/a.png" image/png drill-a-restored)"
	echo "re-upload a $j -> $(wait_storage "$j" 'stored|unresolved|failed' 180)"; job "$j" | jq -c '.storage | {state, provenance, transformed}'
	say "metadata on the restored stack: another Booru tag edit of m's post, refresh -> metadata v3; new v2 upload n -> metadata v1"
	local m mpost r
	m="$(awk '$1 == "m" {print $2}' "$DIR/jobs.src")"
	mpost="$(job "$m" | jq -r '.storage.post_id')"
	booru_retag "$mpost" "drill_m edited_by_drill tagme restored_edit"
	r="$(refresh "$m" drill-m-refresh-restored)"
	echo "refresh job $r on the restored stack -> metadata $(wait_metadata "$r" 3 180)"
	job "$m" | jq -c '{name: "m", metadata: (.metadata | {state, version, digest, tags: .snapshot.tags})}'
	j="$(upload "$DIR/img/n.png" image/png drill-n-restored-v2 p1-storage-v2)"
	echo "v2 n $j -> storage $(wait_storage "$j" 'stored|unresolved|failed' 180), metadata $(wait_metadata "$j" 1 180)"
	say "source stack still serves and stores (untouched by the restore): start its worker-ingestion, upload g"
	src_env
	COMPOSE_PROFILES="$(sed -n 's/^profiles=//p' "$BOOELUO_BOOTSTRAP_STATE"),booru,ingestion" COMPOSE_ALL up -d --no-build --wait worker-ingestion
	echo "source pending e -> $(wait_storage "$(awk '$1 == "e" {print $2}' "$DIR/jobs.src")" 'stored|unresolved|failed' 900)"
	j="$(upload "$DIR/img/g.png" image/png drill-g-source)"
	echo "source new g $j -> $(wait_storage "$j" 'stored|unresolved|failed' 180)"
}

phase_down() {
	say "remove both disposable projects (containers, volumes, networks) and the drill directory"
	local p
	for p in "$DST" "$SRC"; do
		COMPOSE_PROJECT_NAME="$p" BOOELUO_SECRETS_DIR=/nonexistent BOOELUO_IMAGE_TAG="$TAG" BOOELUO_MOEBOORU_IMAGE_TAG="$TAG" \
			$ENGINE compose --env-file /dev/null -p "$p" -f deploy/compose.yaml -f deploy/compose.booru.yaml --profile '*' down -v --remove-orphans || true
		# Volumes created by restore.sh carry the project label too; remove any left over.
		for v in $($ENGINE volume ls -q --filter "label=com.docker.compose.project=$p"); do $ENGINE volume rm "$v"; done
	done
	rm -rf -- "$DIR/src" "$DIR/dst" "$DIR/backups" "$DIR/secrets-out" "$DIR/img" "$DIR"/.hdr-* "$DIR/jobs.src" "$DIR/backup.path" "$DIR"/content.*.jsonl "$DIR"/state.* \
		"$DIR/backup.log" "$DIR/backup.digest" "$DIR/tampered" "$DIR/evil"
}

case "${1:-}" in
up) phase_up ;; content) phase_content ;; backup) phase_backup ;; restore) phase_restore ;;
verify) phase_verify ;; post) phase_post ;; down) phase_down ;;
all) phase_up; phase_content; phase_backup; phase_restore; phase_verify; phase_post ;;
*) echo "usage: $0 up|content|backup|restore|verify|post|down|all" >&2; exit 2 ;;
esac
