#!/usr/bin/env bash
# Prepare only the built-in shared, read-only bind sources of a local stack.
# The effective Compose model is never printed (it may contain credentials).
# User overrides, TLS material and external mounts remain operator-managed.
set -euo pipefail
fail() { printf 'deployment binds: %s\n' "$*" >&2; exit 1; }
services=()
while [[ $# -gt 0 && $1 != -- ]]; do services+=("$1"); shift; done
[[ $# -ge 2 && $1 == -- ]] || fail 'usage: bind-files.sh [SERVICE ...] -- COMPOSE ...'
shift
selinux=Disabled
if command -v getenforce >/dev/null 2>&1; then
  selinux=$(getenforce) || fail 'cannot determine SELinux state'
elif [[ -e /sys/fs/selinux/enforce ]]; then
  fail 'getenforce is required on this SELinux host'
fi
case "$selinux" in Disabled) exit 0;; Enforcing|Permissive) ;; *) fail 'unrecognized SELinux state';; esac
case "${BOOELUO_SELINUX_SUDO:-0}" in 0|1) ;; *) fail 'BOOELUO_SELINUX_SUDO must be 0 or 1';; esac
label_cmd=(chcon)
[[ "${BOOELUO_SELINUX_SUDO:-0}" != 1 ]] || label_cmd=(sudo chcon)
engine=${CONTAINER_ENGINE:-podman}
# A remote daemon's paths are not paths on this host. Do not relabel them.
case "${engine##*/}" in
  docker)
    if [[ -n "${DOCKER_CONTEXT:-}" || -z "${DOCKER_HOST:-}" ]]; then
      endpoint=$("$engine" context inspect --format '{{.Endpoints.docker.Host}}' 2>/dev/null) ||
        fail 'cannot determine Docker context; prepare mounts on the daemon host'
    else endpoint=$DOCKER_HOST; fi
    case "$endpoint" in unix://*) ;; *) fail 'non-local Docker context: prepare mounts on the daemon host';; esac
    ;;
  podman)
    [[ -z "${CONTAINER_HOST:-}${CONTAINER_CONNECTION:-}" ]] ||
      fail 'remote Podman connection: prepare mounts on the daemon host'
    ;;
  *) fail 'SELinux bind preparation requires a local Docker or Podman engine';;
esac
root=$(pwd -P)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
model=$(bash "$(dirname -- "${BASH_SOURCE[0]}")/compose-model.sh" render -- "$@") ||
  fail 'cannot inspect effective Compose bind mounts; check compose config locally'
jq -e '.services | type == "object"' <<<"$model" >/dev/null ||
  fail 'invalid Compose model'
selected=$(printf '%s\n' "${services[@]}" | jq -Rsc 'split("\n") | map(select(length > 0))')
jq -e --argjson selected "$selected" '.services as $services | all($selected[]; $services[.] != null)' <<<"$model" >/dev/null ||
  fail 'selected service missing from effective Compose model'
# Only the selected service families and shared read-only binds are eligible.
# A provider may omit the shared-label flag while rendering; the built-in
# path allowlist below still supplies the shared intent (never private Z).
# Deduplicate by source and target; do not use the Compose model as a sudo
# allowlist: the exact paths below must ALSO match.
jq -j --argjson selected "$selected" '
  [.services | to_entries[] |
   select(($selected | length) == 0 or (.key as $k | $selected | index($k) != null)) |
   .value.volumes[]? |
   select(.type == "bind" and .read_only == true and (.bind.selinux // "z") == "z") |
   {source,target}] | unique[] | .source, "\u0000", .target, "\u0000"
' <<<"$model" >"$tmp/mounts" || fail 'cannot enumerate shared bind mounts'
unset model
prepare_path() {
  local p=$1 label
  label=$(stat -c %C -- "$p") || fail "cannot read SELinux context: $p"
  case "$label" in *:container_file_t:s0) return;; esac
  printf 'deployment binds: SELinux context mismatch for %s (found %s; expected container_file_t:s0); preparing\n' "$p" "$label" >&2
  "${label_cmd[@]}" -h -t container_file_t -l s0 -- "$p" ||
    fail "cannot label $p; keep Enforcing and retry with BOOELUO_SELINUX_SUDO=1"
  label=$(stat -c %C -- "$p") || fail "cannot verify SELinux context: $p"
  case "$label" in *:container_file_t:s0) ;; *) fail "unexpected label after preparation: $p";; esac
  printf 'deployment binds: prepared SELinux label for %s\n' "$p"
}
prepare_source() {
  local p=$1 kind=$2 resolved device entry
  resolved=$(realpath -e -- "$p") || fail "missing bind source: $p"
  [[ "$resolved" == "$p" ]] || fail "refusing symlink or non-canonical bind source: $p"
  case "$kind" in
    file) [[ -f "$p" && ! -L "$p" ]] || fail "expected a regular bind file: $p";;
    dir) [[ -d "$p" && ! -L "$p" ]] || fail "expected a bind directory: $p";;
  esac
  device=$(stat -c %d -- "$p") || fail "cannot stat bind source: $p"
  find -P "$p" -xdev -print0 >"$tmp/entries" || fail "cannot inspect bind tree: $p"
  # Validate the entire managed tree before labeling any member. Never follow
  # symlinks, alter hard-linked files, cross devices or label special files.
  while IFS= read -r -d '' entry; do
    [[ ! -L "$entry" && ( -f "$entry" || -d "$entry" ) ]] ||
      fail "refusing symlink or special file: $entry"
    [[ $(stat -c %d -- "$entry") == "$device" ]] || fail "refusing nested filesystem: $entry"
    if [[ -f "$entry" ]]; then
      [[ $(stat -c %h -- "$entry") == 1 ]] || fail "refusing multiply-linked file: $entry"
      [[ -r "$entry" ]] || fail "unreadable bind file: $entry"
    else
      [[ -r "$entry" && -x "$entry" ]] || fail "inaccessible bind directory: $entry"
    fi
  done <"$tmp/entries"
  while IFS= read -r -d '' entry; do prepare_path "$entry"; done <"$tmp/entries"
}
while IFS= read -r -d '' source && IFS= read -r -d '' target; do
  kind=
  case "$target" in
    /etc/nats/booeluo/nats-server.conf)
      [[ "$source" != "$root/deploy/nats/nats-server.conf" ]] || kind=file;;
    /etc/booeluo/config.yaml)
      case "$source" in
        "$root/deploy/config/booeluo.compose.yaml"|"$root/deploy/config/booeluo.local.yaml"|"$root/deploy/moebooru/booeluo.booru.compose.yaml") kind=file;;
      esac;;
    /etc/booeluo/providers.yaml|/etc/booeluo/import/providers.yaml)
      [[ "$source" != "$root/deploy/config/providers.yaml" ]] || kind=file;;
    /etc/clamav/clamd.conf|/etc/clamav/freshclam.conf|/etc/clamav/reload-after-update.sh)
      [[ "$source" != "$root/deploy/clamav/${target##*/}" ]] || kind=file;;
    /opt/booeluo/provision)
      [[ "$source" != "$root/deploy/postgres" ]] || kind=dir;;
    /var/lib/booeluo/fixtures)
      [[ "$source" != "$root/testdata/fixtures" ]] || kind=dir;;
    /run/secrets/ai)
      [[ "$source" != "$root/deploy/secrets/ai" ]] || kind=dir;;
    /run/secrets/ai-managed)
      [[ "$source" != "$root/deploy/secrets/ai-managed" ]] || kind=dir;;
  esac
  if [[ -n "$kind" ]]; then
    prepare_source "$source" "$kind"
  else
    printf 'deployment binds: custom source for %s left unchanged; operator must prepare its labels\n' "$target" >&2
  fi
done <"$tmp/mounts"
