"""Safe updater for images.lock.json / images.lock.dev.json from upstream digests.json.

Matches the exact dispatch contract emitted by all 4 Booeluo repositories:
  artifact name: digests
  file: digests.json -> {"repository": "...", "commit": "...", "images": [{"image","tag","digest","reference"}]}
"""

from __future__ import annotations

import json
import re
from pathlib import Path
from typing import Any

from .constants import ALLOWED_SOURCE_REPOS, COMMIT_SHA1_RE, COMMIT_SHA256_RE, DIGEST_RE


VERSION_TAG_RE = re.compile(r"^v[0-9]+\.[0-9]+\.[0-9]+")


class UpdateLockError(ValueError):
    """Raised when an upstream digest manifest fails validation."""


def update_lock_from_manifest(
    lock_path: Path,
    manifest_path: Path,
    *,
    expected_repo: str | None = None,
    source_run_id: str | None = None,
) -> dict[str, Any]:
    manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    if not isinstance(manifest, dict):
        raise UpdateLockError("digests.json must be a JSON object")

    repo = manifest.get("repository")
    if repo not in ALLOWED_SOURCE_REPOS:
        raise UpdateLockError(f"repository {repo!r} is not in allowlist")
    if expected_repo and repo != expected_repo:
        raise UpdateLockError(f"manifest repository {repo!r} does not match expected {expected_repo!r}")

    commit = manifest.get("commit", "")
    pat = COMMIT_SHA256_RE if ALLOWED_SOURCE_REPOS[repo] == 64 else COMMIT_SHA1_RE
    if not isinstance(commit, str) or not pat.match(commit):
        raise UpdateLockError(f"invalid commit SHA {commit!r} for {repo}")

    images = manifest.get("images")
    if not isinstance(images, list) or not images:
        raise UpdateLockError("digests.json contains no images")

    # One entry per image, preferring a version tag over dev, and dev over sha-*
    def _tag_rank(t: str) -> int:
        if VERSION_TAG_RE.match(t):
            return 3
        if t == "dev":
            return 2
        return 1

    by_image: dict[str, dict[str, str]] = {}
    for entry in images:
        if not isinstance(entry, dict):
            raise UpdateLockError("image entry must be an object")
        img = str(entry.get("image", ""))
        tag = str(entry.get("tag", ""))
        digest = str(entry.get("digest", ""))
        ref = str(entry.get("reference", ""))
        if not img.startswith("ghcr.io/sukanemoero/"):
            raise UpdateLockError(f"unexpected registry prefix in image {img!r}")
        if not DIGEST_RE.match(digest):
            raise UpdateLockError(f"invalid digest {digest!r} for {img}:{tag}")
        expected_ref = f"{img}:{tag}@{digest}"
        if ref != expected_ref:
            raise UpdateLockError(f"reference {ref!r} does not match canonical {expected_ref!r}")
        if img not in by_image or _tag_rank(tag) > _tag_rank(by_image[img]["tag"]):
            by_image[img] = {"image": img, "tag": tag, "digest": digest, "reference": ref}

    # Fail-closed channel separation: never write dev/prerelease tags into stable lockfile
    lock = json.loads(lock_path.read_text(encoding="utf-8"))
    channel = lock.get("channel")
    for img, meta in by_image.items():
        is_dev_tag = not bool(re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", meta["tag"]))
        if channel == "stable" and is_dev_tag:
            raise UpdateLockError(f"refusing to write non-stable tag {meta['tag']!r} into stable lockfile {lock_path}")

    incoming_run_id = int(source_run_id) if source_run_id and str(source_run_id).isdigit() else None
    updated_keys: list[str] = []
    for key, svc in lock.get("services", {}).items():
        if svc.get("repository") != repo:
            continue
        img_name = svc.get("image")
        if img_name not in by_image:
            continue
        # Every push to dev publishes, so an older run may arrive late. Releases are chosen by their tag.
        if channel == "dev" and incoming_run_id is not None and svc.get("status") == "verified":
            prev_raw = str(svc.get("source_run_id", ""))
            if prev_raw.isdigit() and incoming_run_id < int(prev_raw):
                raise UpdateLockError(
                    f"refusing stale run {incoming_run_id} for {key}: "
                    f"existing verified pin is from newer run {prev_raw}"
                )
        chosen = by_image[img_name]
        svc["commit"] = commit
        svc["tag"] = chosen["tag"]
        svc["digest"] = chosen["digest"]
        svc["reference"] = chosen["reference"]
        svc["status"] = "verified"
        if source_run_id:
            svc["source_run_id"] = str(source_run_id)
        updated_keys.append(key)

    if not updated_keys:
        raise UpdateLockError(f"no matching service entries found in {lock_path} for repository {repo}")

    # Update release field only if all entries in this manifest share a semver release tag or come from dev
    tags = {by_image[lock["services"][k]["image"]]["tag"] for k in updated_keys}
    if len(tags) == 1:
        only_tag = next(iter(tags))
        if VERSION_TAG_RE.match(only_tag) or only_tag == "dev":
            lock["release"] = only_tag

    lock["generated_from"] = "digests.json artifacts of the runs named in source_run_id, applied by scripts/update-images-lock.py"
    tmp = lock_path.with_suffix(".json.tmp")
    tmp.write_text(json.dumps(lock, indent=2) + "\n", encoding="utf-8")
    tmp.replace(lock_path)
    return {"lockfile": str(lock_path), "repository": repo, "commit": commit, "updated": updated_keys}


def detect_channel_from_manifest(manifest_path: Path) -> str:
    manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    for entry in manifest.get("images", []):
        tag = str(entry.get("tag", ""))
        if not VERSION_TAG_RE.match(tag):
            continue
        if re.match(r"^v[0-9]+\.[0-9]+\.[0-9]+$", tag):
            return "stable"
        return "dev"
    return "dev"
