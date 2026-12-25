"""Load and validate immutable GHCR & upstream infrastructure image lockfiles."""

from __future__ import annotations

import json
from dataclasses import dataclass
from pathlib import Path
from typing import Any

from .constants import ALLOWED_SOURCE_REPOS, COMMIT_SHA1_RE, COMMIT_SHA256_RE, DIGEST_RE, IMAGE_REF_RE


class LockfileError(ValueError):
    """Raised when an image lockfile is invalid or contains unverified digests."""


@dataclass(frozen=True)
class ImageLock:
    path: Path
    channel: str
    release: str
    services: dict[str, dict[str, Any]]
    infrastructure: dict[str, dict[str, Any]]

    def service_ref(self, key: str, *, allow_pending: bool = False) -> str:
        if key not in self.services:
            raise LockfileError(f"missing service image key {key!r} in {self.path}")
        entry = self.services[key]
        status = entry.get("status", "verified")
        ref = entry.get("reference")
        if status != "verified" or not ref:
            if allow_pending:
                return ""
            raise LockfileError(
                f"service image {key!r} in {self.path} is {status!r}; "
                f"run `make sync-digests CHANNEL={self.channel}` before rendering/pulling"
            )
        return str(ref)

    def infra_ref(self, key: str) -> str:
        if key not in self.infrastructure:
            raise LockfileError(f"missing infrastructure image key {key!r} in {self.path}")
        return str(self.infrastructure[key]["reference"])


def _validate_digest_reference(label: str, ref: Any) -> str:
    if not isinstance(ref, str) or not IMAGE_REF_RE.match(ref) or "@sha256:" not in ref:
        raise LockfileError(f"{label}: image reference must be pinned with @sha256:<64 hex>, got {ref!r}")
    digest = ref.rsplit("@", 1)[1]
    if not DIGEST_RE.match(digest):
        raise LockfileError(f"{label}: invalid sha256 digest {digest!r}")
    return digest


def load_lockfile(path: Path, *, allow_pending: bool = False) -> ImageLock:
    if not path.is_file():
        raise LockfileError(f"lockfile not found: {path}")
    data = json.loads(path.read_text(encoding="utf-8"))
    if not isinstance(data, dict) or data.get("schema_version") != 1:
        raise LockfileError(f"{path}: unsupported schema_version (expected 1)")
    channel = str(data.get("channel", ""))
    if channel not in ("stable", "dev"):
        raise LockfileError(f"{path}: channel must be 'stable' or 'dev'")
    services = data.get("services")
    infra = data.get("infrastructure")
    if not isinstance(services, dict) or not isinstance(infra, dict):
        raise LockfileError(f"{path}: 'services' and 'infrastructure' must be objects")

    for key, entry in services.items():
        if not isinstance(entry, dict):
            raise LockfileError(f"{path}: service {key!r} must be an object")
        repo = entry.get("repository", "")
        if repo not in ALLOWED_SOURCE_REPOS:
            raise LockfileError(f"{path}: service {key!r} has unknown repository {repo!r}")
        commit = entry.get("commit", "")
        pat = COMMIT_SHA256_RE if ALLOWED_SOURCE_REPOS[repo] == 64 else COMMIT_SHA1_RE
        if not isinstance(commit, str) or not pat.match(commit):
            raise LockfileError(f"{path}: service {key!r} has invalid commit SHA {commit!r}")
        status = entry.get("status", "verified")
        if status == "pending_sync":
            if not allow_pending:
                raise LockfileError(
                    f"{path}: service {key!r} is pending_sync; "
                    f"run `make sync-digests CHANNEL={channel}` first"
                )
            continue
        if status != "verified":
            raise LockfileError(f"{path}: service {key!r} has unknown status {status!r}")
        ref_digest = _validate_digest_reference(f"services.{key}", entry.get("reference"))
        if entry.get("digest") and entry["digest"] != ref_digest:
            raise LockfileError(f"{path}: service {key!r} digest mismatch against reference")

    for key, entry in infra.items():
        if not isinstance(entry, dict):
            raise LockfileError(f"{path}: infrastructure {key!r} must be an object")
        _validate_digest_reference(f"infrastructure.{key}", entry.get("reference"))

    return ImageLock(
        path=path,
        channel=channel,
        release=str(data.get("release", "")),
        services=services,
        infrastructure=infra,
    )
