#!/usr/bin/env bash
# Print a reviewed-capability candidate from OpenRouter's public endpoint catalog.
# No private data, API key, inference request or config mutation.
set -euo pipefail

if (( $# < 2 || $# > 5 )); then
  echo 'Usage: bash deploy/resolve-vision-max-tokens.sh AUTHOR/MODEL ROUTE [ROUTE ...]' >&2
  exit 2
fi
model=$1
shift
if [[ ! $model =~ ^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9][A-Za-z0-9._-]*(:[A-Za-z0-9][A-Za-z0-9._-]*)?$ ]]; then
  echo 'Invalid model ID.' >&2
  exit 2
fi
for route in "$@"; do
  if [[ ! $route =~ ^[a-z0-9][a-z0-9._-]*(/[a-z0-9][a-z0-9._-]*){0,3}$ ]]; then
    echo 'Invalid approved provider slug.' >&2
    exit 2
  fi
done
routes=$(printf '%s\n' "$@" | jq -R . | jq -sc .)

# Use the least advertised limit across ALL matching endpoint variants,
# not the top provider or the largest context. A bare provider slug also
# matches its variants. Unknown capabilities fail rather than guess.
# ZDR, availability, actual schema support and prices still need separate
# review; this helper cannot change the application's routing policy.
curl --disable --fail --silent --show-error --proto '=https' \
  --connect-timeout 5 --max-time 20 --max-filesize 4194304 \
  "https://openrouter.ai/api/v1/models/$model/endpoints" |
  jq -er --arg model "$model" --argjson routes "$routes" '
    def matches($r): (.tag == $r) or ((.tag // "") | startswith($r + "/"));
    def positive_int: type == "number" and . >= 16 and floor == . and . <= 2147483647;
    .data as $d
    | if $d.id != $model or ($d.endpoints | type) != "array" then
        error("unexpected endpoint catalog identity or shape")
      else . end
    | if all($routes[]; . as $r | any($d.endpoints[]; matches($r))) then .
      else error("one or more requested routes are absent") end
    | [$d.endpoints[] | . as $e | select(any($routes[]; . as $r | $e | matches($r)))] as $eligible
    | if ($eligible | length) == 0 or
        (all($eligible[]; (.max_completion_tokens | positive_int) and (.context_length | positive_int)) | not) then
        error("missing or invalid completion/context limit for an approved route")
      else
        "max_tokens: auto\nprovider_max_tokens: \($eligible | map(.max_completion_tokens) | min)\nprovider_context_tokens: \($eligible | map(.context_length) | min)"
      end'
