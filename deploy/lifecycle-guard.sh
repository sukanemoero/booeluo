#!/usr/bin/env bash
# Inspect a private Compose model; never print its environment/secret values.
set -euo pipefail
fail() { echo "library: $*" >&2; exit 1; }
[[ $# == 6 ]] || fail 'internal guard usage: mode engine state secrets pg model'
mode=$1 engine=$2 state=$3 secrets=$4 pg=$5 model=$6
command -v jq >/dev/null || fail 'jq is required (install the host jq package)'
project=$(jq -er '.name | select(type == "string" and test("^[a-z0-9][a-z0-9_-]*$"))' "$model") || fail 'cannot determine the effective Compose project'
state_get() { sed -n "s/^$1=//p" "$state"; }
if [[ -e $state || -L $state ]]; then
  [[ -f $state && ! -L $state && -r $state && $(state_get version) == 1 ]] || fail 'invalid or unreadable bootstrap state'
  [[ $(state_get project) == "$project" ]] || fail 'selected Compose project differs from the recorded project'
  [[ $(state_get secrets_dir) == "${secrets%/}" ]] || fail 'selected secrets directory differs from recorded state'
elif [[ $mode == existing || $mode == resume ]]; then
  fail 'recorded bootstrap state required'
fi
printf 'library: project=%s state=%s secrets=%s\n' "$project" "$state" "$secrets"
case $mode in
  scope) exit 0 ;;
  fresh|resume)
    if [[ $mode == fresh ]]; then
      [[ ! -e $state && ! -L $state ]] || fail 'installation already recorded; use make up or documented recovery'
    fi
    # Do not implicitly provision any external/native DB or use a custom
    # volume/config in the convenience installer. Advanced paths stay explicit.
    [[ $pg == 1 || $pg == 2 ]] || fail 'fresh install requires one or two local PostgreSQL servers'
    expected=postgres; admin=booeluo_processing; admin_secret=postgres_password
    if [[ $pg == 2 ]]; then expected=postgres-booru; admin=booru_admin; admin_secret=booru_postgres_password; fi
    jq -e --arg root "$(pwd -P)" --arg host "$expected" --arg admin "$admin" --arg secret "$secrets/$admin_secret" '
      . as $m | .services["moebooru-provision"] as $p |
      ($p.volumes | any(.target == "/etc/booeluo/config.yaml" and .source == ($root + "/deploy/moebooru/booeluo.booru.compose.yaml"))) and
      (($p.environment.BOOELUO_BOORU_POSTGRES_HOST // "postgres") == $host) and
      (($p.environment.BOOELUO_BOORU_POSTGRES_PORT // "5432" | tostring) == "5432") and
      (($p.environment.BOOELUO_BOORU_POSTGRES_DATABASE // "moebooru") == "moebooru") and
      ($p.environment.MB_PROVISION_ADMIN_USER == $admin) and
      (($p.environment.MB_PROVISION_ADMIN_DATABASE // "postgres") == "postgres") and
      ($m.services["db-provision"].environment | .PROVISION_HOST == "postgres" and (.PROVISION_PORT | tostring) == "5432" and .PROVISION_DATABASE == "booeluo_processing" and .PROVISION_ADMIN_USER == "booeluo_processing" and (.PROVISION_ADOPT_OWNER // "") == "") and
      ($m.secrets.booru_db_admin_password.file == $secret) and
      ([.volumes | to_entries[] | select(.value.external == true or (.value.name // ($m.name + "_" + .key)) != ($m.name + "_" + .key))] | length == 0)
    ' "$model" >/dev/null || fail 'fresh installer requires the standard local Moebooru database and project-owned volumes (use granular steps for custom configurations)'
    # A resume has its own journal, bootstrap identity and phase-volume checks.
    [[ $mode == fresh ]] || exit 0
    # Query the engine, not a name guess or grep of human-formatted error
    # messages. A failed inspection must never be mistaken for a fresh stack.
    for kind in ps volume network; do
      case $kind in
        ps) found=$("$engine" ps -a -q --filter "label=com.docker.compose.project=$project") || fail 'cannot inspect project containers' ;;
        *) found=$("$engine" "$kind" ls -q --filter "label=com.docker.compose.project=$project") || fail "cannot inspect project $kind resources" ;;
      esac
      [[ -z $found ]] || fail 'project already contains resources; do not reinstall over it'
    done
    names=$("$engine" volume ls --format '{{.Name}}') || fail 'cannot list volumes'
    if grep -q "^${project}_" <<<"$names"; then
      fail 'project-prefixed volumes already exist (including unlabeled volumes); use documented recovery'
    fi
    ;;
  existing)
    # The topology guard covers PostgreSQL/NATS; the library guard covers
    # originals and staged inputs. Never create an empty replacement volume.
    for key in staging moebooru-data; do
      name=$(jq -er --arg key "$key" '. as $m | .volumes[$key] | select(type == "object") | .name // ($m.name + "_" + $key)' "$model") || fail "volume $key is not configured"
      "$engine" volume inspect "$name" >/dev/null || fail "volume $name missing or inaccessible; restore it, do not initialize a blank library"
    done
    ;;
  *) fail 'unknown guard mode' ;;
esac
