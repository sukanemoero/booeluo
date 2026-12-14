#!/usr/bin/env bash
# Host-side check of the standard managed credential authority bind.
# Do not print the key or mutate an existing credential.
set -euo pipefail
set +x
export LC_ALL=C
fail() { printf 'ai: managed master key: %s\n' "$*" >&2; exit 1; }
[[ $# == 2 || $# == 3 ]] || fail 'expected host key directory, configured container key path and optional fresh-plan/init-plan'
dir=$1
configured=$2
mode=${3:-check}
case "$mode" in check|fresh-plan|init-plan) ;; *) fail 'invalid validation mode';; esac
# A deliberately keyless empty registry can start, but cannot store keys.
if [[ -z "$configured" ]]; then
  [[ $mode != fresh-plan ]] || echo 'install-plan: Managed AI is keyless; authenticated provider credentials cannot be stored.'
  exit 0
fi
if [[ $mode != check && $configured != /run/secrets/ai-managed/master.key ]]; then
  fail 'guarded fresh install requires the standard master-key path (or explicit keyless mode); use the granular guide for a custom credential authority'
fi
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
parent=$(dirname -- "$dir")
[[ ! -L "$parent" && ! -L "$dir" ]] || fail 'symlinked secrets or managed key directory is not supported'
if [[ -e "$parent" && ! -d "$parent" ]]; then fail 'secrets path is not a directory'; fi
if [[ -e "$dir" && ! -d "$dir" ]]; then fail 'managed key path is not a directory'; fi
if [[ $mode != check && ! -e "$key" && ! -L "$key" ]]; then
  command -v openssl >/dev/null || fail 'openssl is required to initialize a new master key'
  if [[ -d "$dir" ]]; then
    perms=$(stat -c %a -- "$dir")
    (( (8#$perms & 0001) != 0 )) && [[ -w "$dir" && -x "$dir" ]] || fail 'managed key directory must be writable and traversable (normally mode 755)'
  fi
  if [[ $mode == fresh-plan ]]; then
    echo 'install-plan: standard managed master key will be initialized create-only during guarded fresh install.'
  else
    echo 'ai: first-enable plan: missing key can be created only after successful database authority probe.'
  fi
  exit 0
fi
[[ -d "$dir" ]] || fail 'missing managed key directory; restore the original key, or use make ai-up INIT_KEY=1 for a verified empty installed registry'
[[ -f "$key" && ! -L "$key" && -s "$key" && -r "$key" ]] ||
  fail 'missing, empty, unreadable or non-regular file; restore the original key, or use make ai-up INIT_KEY=1 for a verified empty installed registry'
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
