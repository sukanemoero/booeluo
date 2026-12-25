#!/usr/bin/env bash
# Build Caddy with DNS plugins and print the value for ingress.caddy_image_override.
# CADDY_PLUGINS="module@version ..." replaces the default plugin list.
set -euo pipefail

cd "$(dirname "$0")/.."
IMAGE="localhost/booeluo-caddy"
args=()
[[ -z "${CADDY_PLUGINS:-}" ]] || args+=(--build-arg "CADDY_PLUGINS=$CADDY_PLUGINS")

podman build --quiet "${args[@]}" --tag "$IMAGE:plugins" --file templates/caddy/Containerfile.plugins templates/caddy >/dev/null
echo "DNS plugins: $(podman run --rm --network=none --cap-drop=ALL "$IMAGE:plugins" caddy list-modules | grep '^dns\.' | tr '\n' ' ')"
echo "Set in booeluo.yaml:"
echo "  ingress.caddy_image_override: $IMAGE@$(podman image inspect --format '{{.Digest}}' "$IMAGE:plugins")"
