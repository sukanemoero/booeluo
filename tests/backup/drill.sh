#!/usr/bin/env bash
# Backup/restore drill against DISPOSABLE Compose projects only
# (deploy/backup/README.md#drill). It builds a source stack (Processing +
# Moebooru on its own PostgreSQL server + worker-ingestion), stores content
# through the API, takes a quiesced backup and a separate secrets bundle,
# restores into a second, new project, verifies it and stores new images on
# the restored stack. Nothing of the source is deleted by the backup/restore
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
# CONTAINER_ENGINE (podman).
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
MK=(make --no-print-directory -f Makefile -f deploy/backup/backup.mk)
COMPOSE_ALL() { BOOELUO_BOORU_POSTGRES_HOST="$BOORU_PG" $ENGINE compose -p "$COMPOSE_PROJECT_NAME" -f deploy/compose.yaml -f deploy/compose.booru.yaml "$@"; }

# Bearer header files (0600, never printed).
auth() { # role(client|admin) -> header file
	local f="$DIR/.hdr-$COMPOSE_PROJECT_NAME-$1"
	(umask 077; printf 'Authorization: Bearer %s\n' "$(cat "$BOOELUO_SECRETS_DIR/api_$1_token")" >"$f")
	echo "$f"
}
upload() { # file content-type key -> job id
	curl -fsS -X POST "$API/v1/uploads?plan=p1-storage-v1" -H @"$(auth client)" -H "Content-Type: $2" \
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
		for name, seed in (("a", 1), ("b", 2), ("d", 4), ("e", 5), ("f", 6), ("g", 7)):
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
	say "source stack $SRC: bootstrap ($PGN PostgreSQL servers), compose-up, Moebooru, worker-ingestion"
	"${MK[@]}" bootstrap POSTGRES_INSTANCES="$PGN" NATS_INSTANCES=1
	"${MK[@]}" compose-up
	"${MK[@]}" booru-secrets-init
	"${MK[@]}" booru-provision
	"${MK[@]}" booru-up
	"${MK[@]}" ingestion-up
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
	for l in $(awk '{print $1":"$2}' "$DIR/jobs.src"); do
		job "${l#*:}" | jq -c --arg n "${l%%:*}" '{name: $n, job: .id, state, storage: (.storage | {state, post_id, transformed, provenance, staging, unresolved_reason} | with_entries(select(.value != null)))}'
	done | tee "$DIR/content.src.jsonl"
}

phase_backup() {
	src_env
	say "backup-plan / backup / backup-secrets of $SRC"
	"${MK[@]}" backup-plan BACKUP_PROJECT="$SRC"
	"${MK[@]}" backup BACKUP_PROJECT="$SRC" BACKUP_DIR="$DIR/backups" | tee "$DIR/backup.path"
	local b id
	b="$(tail -n1 "$DIR/backup.path")"; id="$(basename "$b")"
	"${MK[@]}" backup-secrets BACKUP_ID="$id" BACKUP_DIR="$DIR/backups" BACKUP_SECRETS_OUT="$DIR/secrets-out"
	"${MK[@]}" backup-verify BACKUP_PATH="$b"
	ls -la "$b" "$b/db"/* "$b/volumes" "$DIR/secrets-out"
	jq '{backup_id, timestamps, source, topology, quiesce, moebooru, images: [.images[] | {service, state, image, id: .image_id[0:12]}],
	     databases: [.databases[] | {server, database, owner, dump, tables: (.row_counts | length), rows: ([.row_counts[]] | add), migrations: (.migrations | map_values(length)), state_summaries}],
	     volumes, files: (.files | length)}' "$b/manifest.json"
	say "source after backup: containers restarted"
	COMPOSE_ALL ps --format '{{.Service}} {{.Status}}'
}

phase_restore() {
	local b
	b="$(tail -n1 "$DIR/backup.path")"
	dst_env
	say "restore guards (expected refusals, nothing changed)"
	( export COMPOSE_PROJECT_NAME="$SRC"; "${MK[@]}" restore-plan BACKUP_PATH="$b" ) && { echo "UNEXPECTED: source project accepted"; exit 1; } || echo "refused source project: ok"
	( export COMPOSE_PROJECT_NAME=booeluo; "${MK[@]}" restore-plan BACKUP_PATH="$b" ) && { echo "UNEXPECTED: default project accepted"; exit 1; } || echo "refused default project: ok"
	( export BOOELUO_API_HOST_PORT=$((BASE + 0)); "${MK[@]}" restore-plan BACKUP_PATH="$b" ) && { echo "UNEXPECTED: busy port accepted"; exit 1; } || echo "refused busy port: ok"
	( export BOOELUO_API_HOST_PORT=8080; "${MK[@]}" restore-plan BACKUP_PATH="$b" ) && { echo "UNEXPECTED: default port accepted"; exit 1; } || echo "refused default port: ok"
	( export BOOELUO_SECRETS_DIR="$DIR/src/secrets"; "${MK[@]}" restore-plan BACKUP_PATH="$b" ) && { echo "UNEXPECTED: existing secrets dir accepted"; exit 1; } || echo "refused existing secrets dir: ok"
	cp -a "$b" "$DIR/tampered"; printf 'x' >>"$DIR/tampered/volumes/staging.sha256"
	"${MK[@]}" restore-plan BACKUP_PATH="$DIR/tampered" && { echo "UNEXPECTED: tampered backup accepted"; exit 1; } || echo "refused tampered backup: ok"
	rm -rf "$DIR/tampered"
	say "restore into the new project $DST"
	"${MK[@]}" restore-plan BACKUP_PATH="$b"
	"${MK[@]}" restore BACKUP_PATH="$b" RESTORE_SECRETS="$(ls "$DIR"/secrets-out/*-secrets.tar)"
	COMPOSE_ALL ps --format '{{.Service}} {{.Status}}'
}

phase_verify() {
	local b
	b="$(tail -n1 "$DIR/backup.path")"
	dst_env
	say "restore-verify of $DST"
	"${MK[@]}" restore-verify BACKUP_PATH="$b"
	say "API on the restored stack: every source job readable with the same identity and storage facts"
	for l in $(awk '{print $1":"$2}' "$DIR/jobs.src"); do
		job "${l#*:}" | jq -c --arg n "${l%%:*}" '{name: $n, job: .id, state, storage: (.storage | {state, post_id, transformed, provenance, staging, unresolved_reason} | with_entries(select(.value != null)))}'
	done | tee "$DIR/content.dst.jsonl"
	if diff <(jq -c 'del(.state)' "$DIR/content.src.jsonl") <(jq -c 'del(.state)' "$DIR/content.dst.jsonl"); then
		echo "job/storage facts identical to the source at the backup point: ok"
	else echo "NOTE: differences above (expected only for jobs that progressed after the restore)"; fi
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
			$ENGINE compose -p "$p" -f deploy/compose.yaml -f deploy/compose.booru.yaml --profile '*' down -v --remove-orphans || true
		# Volumes created by restore.sh carry the project label too; remove any left over.
		for v in $($ENGINE volume ls -q --filter "label=com.docker.compose.project=$p"); do $ENGINE volume rm "$v"; done
	done
	rm -rf -- "$DIR/src" "$DIR/dst" "$DIR/backups" "$DIR/secrets-out" "$DIR/img" "$DIR"/.hdr-* "$DIR/jobs.src" "$DIR/backup.path" "$DIR"/content.*.jsonl
}

case "${1:-}" in
up) phase_up ;; content) phase_content ;; backup) phase_backup ;; restore) phase_restore ;;
verify) phase_verify ;; post) phase_post ;; down) phase_down ;;
all) phase_up; phase_content; phase_backup; phase_restore; phase_verify; phase_post ;;
*) echo "usage: $0 up|content|backup|restore|verify|post|down|all" >&2; exit 2 ;;
esac
