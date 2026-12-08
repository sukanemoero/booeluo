#!/usr/bin/env bash
# File-backed local Compose secrets. Keep the host directory private, retain
# every credential, and label only the explicitly named individual files.
# Ordinary bind mounts use shared SELinux labeling in the Compose files.
set -euo pipefail
fail() { printf 'deployment secrets: %s\n' "$*" >&2; exit 1; }
usage() { fail 'usage: secret-files.sh init|prepare|prepare-existing DIRECTORY [NAME ...]'; }
[ "$#" -ge 2 ] || usage
operation=$1; dir=$2; shift 2
case "$operation" in init|prepare|prepare-existing) ;; *) usage ;; esac
[ -n "$dir" ] || fail 'empty secrets directory'
# Never change a system directory or the repository/home directory itself.
# An explicitly configured directory must be dedicated to this deployment.
absolute=$(realpath -m -- "$dir")
case "$absolute" in /|/tmp|/var|/var/tmp|/home|/root|/etc|/usr|/run|/srv|/opt|/var/lib|/var/lib/docker|/var/lib/containers|"$PWD"|"${HOME:-/nonexistent}") fail 'select a dedicated secrets directory' ;; esac
[ ! -L "$dir" ] || fail "secrets directory is a symlink: $dir; use its dedicated real directory"
for name in "$@"; do
  [[ "$name" =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]] || fail 'invalid secret filename'
done
if [ "$operation" = init ]; then
  (umask 077; mkdir -p -- "$dir") || fail "cannot create $dir"
  [ -d "$dir" ] && [ ! -L "$dir" ] || fail "not a regular directory: $dir"
  chmod 700 -- "$dir" || fail "cannot protect $dir"
elif [ "$operation" = prepare-existing ] && [ ! -e "$dir" ]; then
  exit 0
fi
[ -d "$dir" ] && [ ! -L "$dir" ] || fail "missing dedicated secrets directory: $dir"
mode=$(stat -c %a -- "$dir")
(( (8#$mode & 0077) == 0 )) || fail "private directory required (chmod 700): $dir"

selinux=Disabled
if command -v getenforce >/dev/null 2>&1; then
  selinux=$(getenforce) || fail 'cannot determine SELinux state'
elif [ -e /sys/fs/selinux/enforce ]; then
  fail 'SELinux is active but getenforce is unavailable; install the host SELinux utilities'
fi
case "$selinux" in Enforcing|Permissive|Disabled) ;; *) fail 'unrecognized SELinux state' ;; esac
case "${BOOELUO_SELINUX_SUDO:-0}" in 0|1) ;; *) fail 'BOOELUO_SELINUX_SUDO must be 0 or 1' ;; esac
label_cmd=(chcon)
# Explicit opt-in: never run the entire deployment under sudo.
[ "${BOOELUO_SELINUX_SUDO:-0}" != 1 ] || label_cmd=(sudo chcon)

prepare_file() {
  local p=$1 mode label
  [ ! -L "$p" ] && [ -f "$p" ] && [ -s "$p" ] && [ -r "$p" ] || fail "missing, empty, unreadable or non-regular secret: $p (restore the original file; never regenerate a live password)"
  mode=$(stat -c %a -- "$p")
  # Container UIDs differ from the host owner. Do not silently widen an
  # existing file's permissions, and do not print/read its contents.
  (( (8#$mode & 0004) != 0 && (8#$mode & 0133) == 0 && (8#$mode & 07000) == 0 )) || fail "container-readable non-executable file required (normally chmod 644): $p; keep its parent directory mode 700"
  [ "$selinux" != Disabled ] || return 0
  label=$(stat -c %C -- "$p" 2>/dev/null) || fail "cannot read SELinux context: $p"
  case "$label" in *:container_file_t:s0) return 0 ;; esac
  # Refuse to relabel links that can affect another path. No recursive
  # relabel, privilege escalation, SELinux disable, or audit2allow.
  [ "$(stat -c %h -- "$p")" = 1 ] || fail "refusing to relabel a multiply-linked secret: $p"
  if ! "${label_cmd[@]}" -h -t container_file_t -l s0 -- "$p"; then
    printf 'deployment secrets: shared container label required; review and run: sudo chcon -h -t container_file_t -l s0 -- %q\n' "$p" >&2
    fail 'SELinux preparation failed; keep Enforcing. For dedicated local files, retry with BOOELUO_SELINUX_SUDO=1'
  fi
  label=$(stat -c %C -- "$p" 2>/dev/null) || fail "cannot verify SELinux context: $p"
  case "$label" in *:container_file_t:s0) ;; *) fail "unexpected SELinux context after preparation: $p" ;; esac
  printf 'deployment secrets: prepared SELinux label for %s\n' "$p"
}

# Prepare existing files first; a validation failure does not rotate or
# overwrite credentials. For bootstrap, prepare-existing skips absent
# external-server files, which remain the operator's responsibility.
for name in "$@"; do
  p="$dir/$name"
  if [ -e "$p" ] || [ -L "$p" ]; then
    prepare_file "$p"
    [ "$operation" != init ] || printf '%s exists, keeping it\n' "$p"
  elif [ "$operation" = prepare ]; then
    fail "required secret is missing: $p"
  fi
done
[ "$operation" = init ] || exit 0

# Create private temporary files, verify complete length, and publish
# without overwrite even under concurrent make. Label the final path so a
# failed relabel has a stable, recoverable credential.
# The existing names and random formats are retained.
tmp=''
trap 'if [ -n "$tmp" ]; then rm -f -- "$tmp"; fi' EXIT
for name in "$@"; do
  p="$dir/$name"
  if [ -e "$p" ] || [ -L "$p" ]; then continue; fi
  case "$name" in
    moebooru_secret_key_base) count=128; alphabet='a-f0-9'; prefix='' ;;
    moebooru_service_api_key) count=43; alphabet='A-Za-z0-9'; prefix='' ;;
    *) count=47; alphabet='A-Za-z0-9'; prefix=p ;;
  esac
  value=$(set +o pipefail; LC_ALL=C tr -dc "$alphabet" </dev/urandom | head -c "$count")
  [ "${#value}" -eq "$count" ] || fail "random generation failed for $name"
  tmp=$(mktemp "$dir/.secret.XXXXXXXX") || fail 'cannot create temporary secret'
  printf '%s%s\n' "$prefix" "$value" >"$tmp" || fail "cannot write $name"
  unset value
  chmod 644 -- "$tmp" || fail "cannot set permissions for $name"
  if ln -T -- "$tmp" "$p" 2>/dev/null; then
    rm -f -- "$tmp"; tmp=''
    printf 'created %s\n' "$p"
    prepare_file "$p"
  else
    rm -f -- "$tmp"; tmp=''
    prepare_file "$p"
    printf '%s exists, keeping it\n' "$p"
  fi
done
