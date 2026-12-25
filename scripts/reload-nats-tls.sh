#!/usr/bin/env bash
# Zero-downtime TLS certificate reload for a managed NATS JetStream container.
set -euo pipefail

CONTAINER="${1:-booeluo-nats-default}"
if [[ ! "$CONTAINER" =~ ^[a-z][a-z0-9-]{0,63}$ ]]; then
  echo "ERROR: invalid container name: $CONTAINER" >&2
  exit 2
fi
echo "==> Sending SIGHUP to $CONTAINER to reload TLS certificates"
podman kill --signal=HUP "$CONTAINER"
echo "OK: reload signal sent to $CONTAINER"
