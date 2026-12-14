#!/usr/bin/env bash
# Host-only regression: exercise bootstrap against normalized JSON fixtures,
# with no real engine, secrets, state, ports or network access.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/project/deploy/config" "$work/project/other/config" "$work/project/overlays"
cp "$root/deploy/bootstrap.sh" "$root/deploy/compose-model.sh" "$work/project/deploy/"
cd "$work/project"
cat > deploy/config/default.yaml <<'YAML'
postgres:
  host: postgres
  port: 5432
  user: booeluo_app
nats:
  url: nats://nats:4222
YAML
cp deploy/config/default.yaml other/config/default.yaml
cat > "$work/engine" <<'FAKE'
#!/bin/sh
case "$*" in
  *'config --format json')
    case "$FAKE_MODE" in
      unsupported) echo 'private-fixture-value' >&2; exit 2;;
      invalid) echo 'private-fixture-value'; exit 0;;
      *) cat "$FAKE_MODEL";;
    esac;;
  'volume inspect '*) echo 'Error: no such volume' >&2; exit 1;;
  *) echo 'unexpected engine action' >&2; exit 99;;
esac
FAKE
chmod +x "$work/engine"
jq -n '
 def port($n): {target:$n,published:($n|tostring),host_ip:"127.0.0.1"};
 {name:"booeluo-model-test",services:{
  postgres:{image:"postgres",ports:[port(5432)]},
  nats:{image:"nats",ports:[port(4222)]},
  api:{image:"api",ports:[port(8080)],volumes:[
   {type:"volume",source:"staging",target:"/var/lib/staging"},
   {type:"bind",source:"./config/default.yaml",target:"/etc/booeluo/config.yaml"}
  ]},
  migrate:{image:"migrate",environment:{BOOELUO_POSTGRES_USER:"booeluo_migrator"}},
  coordinator:{image:"coordinator"},outbox:{image:"outbox"},
  "worker-embedding":{image:"embedding"}
 }}' > "$work/good.json"
run() {
  env -i PATH="$PATH" HOME="$HOME" FAKE_MODE="${FAKE_MODE:-ok}" FAKE_MODEL="$work/model.json" \
    CONTAINER_ENGINE="$work/engine" \
    COMPOSE="$work/engine compose -f deploy/compose.yaml -f overlays/compose.yaml ${EXTRA_COMPOSE:-}" \
    POSTGRES_INSTANCES=1 NATS_INSTANCES=1 \
    BOOELUO_BOOTSTRAP_STATE="$work/state" BOOELUO_SECRETS_DIR="$work/secrets" \
    bash deploy/bootstrap.sh plan
}
bad() {
  if run >"$work/error" 2>&1; then echo "unexpected bootstrap success" >&2; exit 1; fi
  grep -Fq "$1" "$work/error"
  if grep -Fq private-fixture-value "$work/error"; then echo "private model leaked" >&2; exit 1; fi
}
cp "$work/good.json" "$work/model.json"
run >"$work/relative"
grep -Fq 'api: postgres:5432 [config postgres.host]' "$work/relative"
grep -Fq 'migrate: nats://nats:4222 [config nats.url]' "$work/relative"
grep -Fq '127.0.0.1:5432' "$work/relative"
grep -Fq '127.0.0.1:4222' "$work/relative"
jq --arg absolute "$PWD/deploy/config/default.yaml" '.services.api.volumes[1].source=$absolute' "$work/good.json" >"$work/model.json"
run >"$work/absolute"
cmp "$work/relative" "$work/absolute"
cp "$work/good.json" "$work/model.json"
EXTRA_COMPOSE='--project-directory other' run >"$work/explicit"
cmp "$work/relative" "$work/explicit"
jq '.services.api.volumes[1].source="./config/missing.yaml"' "$work/good.json" >"$work/model.json"
bad 'bind file for api:/etc/booeluo/config.yaml is missing'
jq '.services.api.volumes[1].type="volume"' "$work/good.json" >"$work/model.json"
bad 'expected one bind mount'
jq '.services.api.volumes += [.services.api.volumes[1]]' "$work/good.json" >"$work/model.json"
bad 'expected one bind mount'
cp "$work/good.json" "$work/model.json"
FAKE_MODE=unsupported bad 'config --format json failed'
FAKE_MODE=invalid bad 'valid Compose JSON model'
jq '.services.postgres.ports += [{target:5432,published:"9999",host_ip:"0.0.0.0"}]' "$work/good.json" >"$work/model.json"
bad "not on 127.0.0.1"
jq '.services.postgres.ports=["127.0.0.1:5432:5432"]' "$work/good.json" >"$work/model.json"
bad 'cannot inspect published ports'
jq '.services.nats.ports[0].published="5432"' "$work/good.json" >"$work/model.json"
bad 'would both publish'
[[ ! -e "$work/state" && ! -e "$work/secrets" ]]
printf '%s\n' 'compose-model: bootstrap JSON and bind path regressions passed'
