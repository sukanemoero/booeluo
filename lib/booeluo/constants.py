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

# Built-in pinned infrastructure defaults (overridable directly in booeluo.yaml; no lockfile required)
DEFAULT_INFRA_IMAGES = {
    "postgres-17": "docker.io/library/postgres@sha256:c971265bf9c7e0a53d124a8d1d08ec8ced4d51476eba8ae119301a925f8b83f5",
    "postgres-18": "docker.io/library/postgres@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328",
    "postgres-18-pgvector": "docker.io/pgvector/pgvector:0.8.7-pg18-bookworm@sha256:38681dc6eaf55308e2a4c6de392d131652dcfac70e1263e35cd9b5ea3fe39782",
    "nats": "docker.io/library/nats:2.15.3-alpine3.22@sha256:558394a23dd3c36f2d3a64b51865fd09908010e80a542cea5e75c2af543ed62a",
    "clamav": "docker.io/clamav/clamav@sha256:ca5bf3e02432df21b3896d62117c6fe1458bc40a509bed8ef82c6e308a2144c4",
    "openbao": "docker.io/openbao/openbao@sha256:e4041d79e8d97bb94101afcaf3aee114717f4173ca2c68576ef6c815aaa5475f",
    "caddy": "docker.io/library/caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0",
    "spiffe-helper": "ghcr.io/spiffe/spiffe-helper@sha256:3102c3c6c6800be9efe104c1a928323245f04ee4ebbdb2c96cee633bae821ee9",
}

# Built-in v0.2.0 stable service defaults (so booeluo.yaml works with zero lockfile)
STABLE_SERVICE_IMAGES = {
    "security-keycloak": {
        "repository": "sukanemoero/booeluo-security",
        "commit": "58f1a93560130e46ca4ace7d650b624b47224d4f",
        "tag": "v0.2.0",
        "digest": "sha256:94561f54216a955c46a202e59d8de49e32141604bf49303b4b2abbc873299266",
        "reference": "ghcr.io/sukanemoero/booeluo-security-keycloak:v0.2.0@sha256:94561f54216a955c46a202e59d8de49e32141604bf49303b4b2abbc873299266",
    },
    "security-step-ca": {
        "repository": "sukanemoero/booeluo-security",
        "commit": "58f1a93560130e46ca4ace7d650b624b47224d4f",
        "tag": "v0.2.0",
        "digest": "sha256:1af0d9c6b10751893b1acb982788ce3481aa13b457854353c8d6abbe35012d16",
        "reference": "ghcr.io/sukanemoero/booeluo-security-step-ca:v0.2.0@sha256:1af0d9c6b10751893b1acb982788ce3481aa13b457854353c8d6abbe35012d16",
    },
    "core": {
        "repository": "sukanemoero/booeluo-core",
        "commit": "9275d259c48e67074d35109002104d186f208cbb",
        "tag": "v0.2.0",
        "digest": "sha256:12b39a7248a49256ec4b1358613079d64b8dc048de128d3db6073158c8618401",
        "reference": "ghcr.io/sukanemoero/booeluo-core:v0.2.0@sha256:12b39a7248a49256ec4b1358613079d64b8dc048de128d3db6073158c8618401",
    },
    "core-ingestion": {
        "repository": "sukanemoero/booeluo-core",
        "commit": "9275d259c48e67074d35109002104d186f208cbb",
        "tag": "v0.2.0",
        "digest": "sha256:0f9ab765cabb57937260d84b7d1a3567ea441812bb379e0dee78bf4b251c640f",
        "reference": "ghcr.io/sukanemoero/booeluo-core-ingestion:v0.2.0@sha256:0f9ab765cabb57937260d84b7d1a3567ea441812bb379e0dee78bf4b251c640f",
    },
    "backend-api": {
        "repository": "sukanemoero/booeluo-backend",
        "commit": "846d8f665c6baa905a2eec1df43556400bed16354b3cfa3e7703725961a2648e",
        "tag": "v0.2.0",
        "digest": "sha256:6f6f4d2ff31071c42ef5c482a81ddc52d679cf4ed1bd543fe41dcdcd90cce8cc",
        "reference": "ghcr.io/sukanemoero/booeluo-backend/processing-api:v0.2.0@sha256:6f6f4d2ff31071c42ef5c482a81ddc52d679cf4ed1bd543fe41dcdcd90cce8cc",
    },
    "backend-coordinator": {
        "repository": "sukanemoero/booeluo-backend",
        "commit": "846d8f665c6baa905a2eec1df43556400bed16354b3cfa3e7703725961a2648e",
        "tag": "v0.2.0",
        "digest": "sha256:79e8bd23c0336b75d34ab8e8ff2aeead1327daac92a1df3903535f4b3807d7a4",
        "reference": "ghcr.io/sukanemoero/booeluo-backend/processing-coordinator:v0.2.0@sha256:79e8bd23c0336b75d34ab8e8ff2aeead1327daac92a1df3903535f4b3807d7a4",
    },
    "backend-outbox": {
        "repository": "sukanemoero/booeluo-backend",
        "commit": "846d8f665c6baa905a2eec1df43556400bed16354b3cfa3e7703725961a2648e",
        "tag": "v0.2.0",
        "digest": "sha256:48582df548eedaa451b479ceedc4f4a6434557811ee8e79d81ae2211cb5d7dcf",
        "reference": "ghcr.io/sukanemoero/booeluo-backend/processing-outbox:v0.2.0@sha256:48582df548eedaa451b479ceedc4f4a6434557811ee8e79d81ae2211cb5d7dcf",
    },
    "backend-migrate": {
        "repository": "sukanemoero/booeluo-backend",
        "commit": "846d8f665c6baa905a2eec1df43556400bed16354b3cfa3e7703725961a2648e",
        "tag": "v0.2.0",
        "digest": "sha256:891ecaec034d3e48059550e9af7b95ea56b7dba995b2529bab212f014a6eeb60",
        "reference": "ghcr.io/sukanemoero/booeluo-backend/processing-migrate:v0.2.0@sha256:891ecaec034d3e48059550e9af7b95ea56b7dba995b2529bab212f014a6eeb60",
    },
    "backend-worker-ingestion": {
        "repository": "sukanemoero/booeluo-backend",
        "commit": "846d8f665c6baa905a2eec1df43556400bed16354b3cfa3e7703725961a2648e",
        "tag": "v0.2.0",
        "digest": "sha256:12c6ac51a184763c41efe18c6b29856c19ccd534919c452fdfe0f661c1c0fd97",
        "reference": "ghcr.io/sukanemoero/booeluo-backend/processing-worker-ingestion:v0.2.0@sha256:12c6ac51a184763c41efe18c6b29856c19ccd534919c452fdfe0f661c1c0fd97",
    },
    "backend-worker-metadata": {
        "repository": "sukanemoero/booeluo-backend",
        "commit": "846d8f665c6baa905a2eec1df43556400bed16354b3cfa3e7703725961a2648e",
        "tag": "v0.2.0",
        "digest": "sha256:46f4eaab220593c9e6b1e6345a36687f0b1d87199caca2015c4545472a4cf5ec",
        "reference": "ghcr.io/sukanemoero/booeluo-backend/processing-worker-metadata:v0.2.0@sha256:46f4eaab220593c9e6b1e6345a36687f0b1d87199caca2015c4545472a4cf5ec",
    },
    "backend-worker-attributes": {
        "repository": "sukanemoero/booeluo-backend",
        "commit": "846d8f665c6baa905a2eec1df43556400bed16354b3cfa3e7703725961a2648e",
        "tag": "v0.2.0",
        "digest": "sha256:98fc34aa48d7e4395c3f83cb012faf54a00b7082f9c65f297ecf8da49d210443",
        "reference": "ghcr.io/sukanemoero/booeluo-backend/processing-worker-attributes:v0.2.0@sha256:98fc34aa48d7e4395c3f83cb012faf54a00b7082f9c65f297ecf8da49d210443",
    },
    "backend-worker-embedding": {
        "repository": "sukanemoero/booeluo-backend",
        "commit": "846d8f665c6baa905a2eec1df43556400bed16354b3cfa3e7703725961a2648e",
        "tag": "v0.2.0",
        "digest": "sha256:6d3cee16ebc194e6126a4c07fd086b28072545b0cc4b92f3f5e2181bea52b2da",
        "reference": "ghcr.io/sukanemoero/booeluo-backend/processing-worker-embedding:v0.2.0@sha256:6d3cee16ebc194e6126a4c07fd086b28072545b0cc4b92f3f5e2181bea52b2da",
    },
    "backend-worker-vision": {
        "repository": "sukanemoero/booeluo-backend",
        "commit": "846d8f665c6baa905a2eec1df43556400bed16354b3cfa3e7703725961a2648e",
        "tag": "v0.2.0",
        "digest": "sha256:b61e5b53dbbf2aad5cb07f11a1cdd71ac229544d8b91a4ce0b578720649aff72",
        "reference": "ghcr.io/sukanemoero/booeluo-backend/processing-worker-vision:v0.2.0@sha256:b61e5b53dbbf2aad5cb07f11a1cdd71ac229544d8b91a4ce0b578720649aff72",
    },
    "frontend": {
        "repository": "sukanemoero/booeluo-frontend",
        "commit": "cb44ed774a47fc9e34e3e26c431c415b8ce4e4d33bdfffc02aac4305b5448adb",
        "tag": "v0.2.0",
        "digest": "sha256:e2e9f3633292338c9a92fefd7190fa5c4345c2ca0a32ccf5d71bd5928bac60d3",
        "reference": "ghcr.io/sukanemoero/booeluo-frontend-frontend:v0.2.0@sha256:e2e9f3633292338c9a92fefd7190fa5c4345c2ca0a32ccf5d71bd5928bac60d3",
    },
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
