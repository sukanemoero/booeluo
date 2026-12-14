#!/usr/bin/env bash
# Host-side check of the standard managed credential authority bind.
# Do not print the key or mutate an existing credential.
set -euo pipefail
set +x
export LC_ALL=C
fail() { printf 'ai: managed master key: %s\n' "$*" >&2; exit 1; }
[[ $# == 2 ]] || fail 'expected host key directory and configured container key path'
dir=$1
configured=$2
# Keyless empty-registry startup remains valid.
[[ -n "$configured" ]] || exit 0
case "$configured" in
  /run/secrets/ai-managed/*) name=${configured#/run/secrets/ai-managed/};;
  *)
    echo 'ai: custom managed key path; operator must verify the custom mount and runtime readability' >&2
    exit 0;;
esac
# The built-in initializer and mount use a single regular file in this
# dedicated directory. Do not traverse links or arbitrary host paths.
[[ "$name" =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]] || fail 'expected a single filename under /run/secrets/ai-managed'
key="$dir/$name"
[[ -d "$dir" && ! -L "$dir" ]] || fail 'missing or symlinked managed key directory; run make ai-managed-key-init for a new registry'
[[ -f "$key" && ! -L "$key" && -s "$key" && -r "$key" ]] ||
  fail 'missing, empty, unreadable or non-regular file; restore the original key or run make ai-managed-key-init for a new registry'
mode=$(stat -c %a -- "$dir")
(( (8#$mode & 0001) != 0 )) || fail 'key directory must be traversable by the container user (normally mode 755)'
mode=$(stat -c %a -- "$key")
(( (8#$mode & 0004) != 0 && (8#$mode & 0133) == 0 && (8#$mode & 07000) == 0 )) ||
  fail 'container-readable non-executable key required (normally mode 444); keep the enclosing secrets directory private'
size=$(stat -c %s -- "$key")
(( size >= 44 && size <= 46 )) || fail 'expected a base64-encoded 32-byte key'
# Match the runtime's strict base64 decoder and optional CR/LF suffix.
# Compare the complete bytes to reject extra lines and embedded NULs.
IFS= read -r encoded < "$key" || :
if ! cmp -s -- "$key" <(printf '%s' "$encoded") &&
   ! cmp -s -- "$key" <(printf '%s\n' "$encoded"); then
  fail 'invalid base64 key file'
fi
encoded=${encoded%$'\r'}
[[ "$encoded" =~ ^[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]=$ ]] ||
  fail 'expected a canonical base64-encoded 32-byte key'
unset encoded
echo 'ai: managed master key host file validated (runtime mount/readability not proven)'
