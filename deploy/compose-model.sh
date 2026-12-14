#!/usr/bin/env bash
# Private Compose model reader. Callers must capture stdout, not log the model.
set -euo pipefail
fail() { printf 'compose model: %s\n' "$*" >&2; exit 1; }
command -v jq >/dev/null || fail 'jq is required (see docs/installation.md)'
mode=${1:-}
[[ $# -gt 0 ]] || fail 'expected render or bind-path'
shift
case "$mode" in
  render)
    [[ $# -ge 2 && $1 == -- ]] || fail 'usage: compose-model.sh render -- COMPOSE ...'
    shift
    umask 077
    tmp=$(mktemp)
    trap 'rm -f -- "$tmp"' EXIT
    if ! "$@" config --format json >"$tmp" 2>/dev/null; then
      fail 'config --format json failed. For Podman select Docker Compose as its provider (unset PODMAN_COMPOSE_PROVIDER or set it to the Docker Compose executable). podman-compose without JSON support is unsupported; also check the Compose configuration locally. No model was printed.'
    fi
    jq -es 'length == 1 and (.[0] | type == "object" and (.services | type == "object"))' "$tmp" >/dev/null 2>&1 ||
      fail 'provider did not return a valid Compose JSON model; use a compatible Docker Compose provider. No model was printed.'
    cat "$tmp"
    ;;
  bind-path)
    [[ $# -ge 5 && $4 == -- ]] || fail 'usage: compose-model.sh bind-path MODEL SERVICE TARGET -- COMPOSE ...'
    model=$1 service=$2 target=$3
    shift 4
    path=$(jq -er --arg service "$service" --arg target "$target" '
      [.services[$service].volumes[]? | select(.target == $target)] |
      if length == 1 and .[0].type == "bind" and (.[0].source | type == "string" and length > 0 and ((contains("\n") or contains("\r") or contains("\u0000")) | not))
      then .[0].source else error("expected one file bind") end
    ' "$model" 2>/dev/null) || fail "expected one bind mount for $service:$target in the effective Compose model"
    if [[ $path != /* ]]; then
      # Compose resolves paths against the project directory (the first -f
      # file by default), not the repository root or the last overlay file.
      first_file= project_dir=
      while (( $# )); do
        case "$1" in
          -f|--file)
            [[ $# -ge 2 ]] || fail 'missing Compose file argument'
            [[ -n $first_file ]] || first_file=$2
            shift 2;;
          --file=*) [[ -n $first_file ]] || first_file=${1#*=}; shift;;
          --project-directory)
            [[ $# -ge 2 ]] || fail 'missing Compose project directory argument'
            project_dir=$2; shift 2;;
          --project-directory=*) project_dir=${1#*=}; shift;;
          *) shift;;
        esac
      done
      if [[ -n $project_dir ]]; then base=$project_dir
      elif [[ -n $first_file && $first_file != - ]]; then base=$(dirname -- "$first_file")
      else fail 'relative bind path requires an explicit Compose file or project directory'; fi
      path="$base/$path"
    fi
    # Do not follow links while normalizing the Compose pathname.
    path=$(realpath -ms -- "$path") || fail "cannot resolve bind path for $service:$target"
    [[ -f $path && -r $path ]] || fail "bind file for $service:$target is missing, not a regular file or unreadable: $path"
    printf '%s\n' "$path"
    ;;
  *) fail 'expected render or bind-path';;
esac
