"""Canonical constants, regexes, and upstream contract specifications."""

from __future__ import annotations

import re

DEFAULT_RELEASE = "v0.2.0"

NAME_RE = re.compile(r"^[a-z][a-z0-9-]{0,47}$")
ALIAS_RE = re.compile(r"^[a-z][a-z0-9.-]{0,62}$")
IDENT_RE = re.compile(r"^[a-z_][a-z0-9_]{0,62}$")
DIGEST_RE = re.compile(r"^sha256:[0-9a-f]{64}$")
COMMIT_SHA1_RE = re.compile(r"^[0-9a-f]{40}$")
COMMIT_SHA256_RE = re.compile(r"^[0-9a-f]{64}$")
LOCAL_IMAGE_ID_RE = re.compile(r"^sha256:[0-9a-f]{64}$")
IMAGE_REF_RE = re.compile(r"^[a-zA-Z0-9._/:@-]{1,320}$")
PULL_POLICIES = ("Always", "IfNotPresent", "Never")
SPIFFE_RE = re.compile(r"^spiffe://[a-zA-Z0-9._-]+/[a-zA-Z0-9._/-]+$")
ORG_RE = re.compile(r"^[a-zA-Z0-9._-]{1,64}$")
HOST_RE = re.compile(r"^[a-zA-Z0-9][a-zA-Z0-9.-]{0,252}$")
SCOPE_RE = re.compile(r"^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$")
PINNED_IMAGE_RE = re.compile(r"^[a-z0-9][a-zA-Z0-9._/:-]{0,255}@sha256:[0-9a-f]{64}$")
RUN_ID_RE = re.compile(r"^[0-9]{1,20}$")

# Upstream repositories allowed to dispatch updates to update-images-lock.yml
ALLOWED_SOURCE_REPOS = {
    "sukanemoero/booeluo-security": 40,
    "sukanemoero/booeluo-core": 40,
    "sukanemoero/booeluo-backend": 64,
    "sukanemoero/booeluo-frontend": 64,
}

# Backend roles: memory, pids, cpus
BACKEND_CORE_ROLES = ("api", "coordinator", "outbox")
BACKEND_WORKERS = ("worker-ingestion", "worker-metadata", "worker-attributes", "worker-embedding", "worker-vision")
BACKEND_ALL_ROLES = ("api", "coordinator", "outbox", "migrate", *BACKEND_WORKERS)

# Default GHCR image references for `channel: dev` (no dev digest lockfile required)
DEV_SERVICE_IMAGES = {
    "security-keycloak": "ghcr.io/sukanemoero/booeluo-security-keycloak:dev",
    "security-step-ca": "ghcr.io/sukanemoero/booeluo-security-step-ca:dev",
    "core": "ghcr.io/sukanemoero/booeluo-core:dev",
    "core-ingestion": "ghcr.io/sukanemoero/booeluo-core-ingestion:dev",
    **{f"backend-{role}": f"ghcr.io/sukanemoero/booeluo-backend/processing-{role}:dev" for role in BACKEND_ALL_ROLES},
    "frontend": "ghcr.io/sukanemoero/booeluo-frontend-frontend:dev",
}

# Expected upstream GitHub repository for OCI provenance label verification
SERVICE_EXPECTED_REPOS = {
    "security-keycloak": "sukanemoero/booeluo-security",
    "security-step-ca": "sukanemoero/booeluo-security",
    "core": "sukanemoero/booeluo-core",
    "core-ingestion": "sukanemoero/booeluo-core",
    **{f"backend-{role}": "sukanemoero/booeluo-backend" for role in BACKEND_ALL_ROLES},
    "frontend": "sukanemoero/booeluo-frontend",
}
BACKEND_ROLE_LIMITS = {
    "api": ("512m", 256, 2),
    "coordinator": ("256m", 128, 1),
    "outbox": ("256m", 128, 1),
    **{worker: ("512m", 256, 2) for worker in BACKEND_WORKERS},
}
WORKERS_NEEDING_BOORU = ("worker-ingestion", "worker-metadata", "worker-attributes")

# Exact 8 NATS JetStream client identities matching booeluo-backend/deploy/nats/nats-server.conf
NATS_CLIENT_CNS = (
    "nats_provision",
    "nats_outbox",
    "nats_coordinator",
    "nats_worker_embedding",
    "nats_worker_vision",
    "nats_worker_ingestion",
    "nats_worker_metadata",
    "nats_worker_attributes",
)

# Role -> NATS client CN mapping
BACKEND_ROLE_TO_NATS_CN = {
    "outbox": "nats_outbox",
    "coordinator": "nats_coordinator",
    "worker-embedding": "nats_worker_embedding",
    "worker-vision": "nats_worker_vision",
    "worker-ingestion": "nats_worker_ingestion",
    "worker-metadata": "nats_worker_metadata",
    "worker-attributes": "nats_worker_attributes",
}

# Hard limits aligned with booeluo-core migration 20261223000002 (64 MiB CHECK)
CORE_MAX_UPLOAD_CEILING = 67108864

# Maximum named NATS backends supported by booeluo-backend
MAX_NATS_BACKENDS = 8

# Prohibited patterns in rendered Quadlets (Rootless Podman security baseline)
FORBIDDEN_QUADLET_SUBSTRINGS = (
    "podman.sock",
    "docker.sock",
    "AutoUpdate=registry",
    "--privileged",
    "Network=host",
    "NetworkAlias=",  # Podman 4.9.3 rejects this; use PodmanArgs=--network-alias=
)
