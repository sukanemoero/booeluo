#!/usr/bin/env python3
"""Standalone updater for images.lock*.json from upstream digests.json artifacts."""

import argparse
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "lib"))
from booeluo.ci_update_lock import UpdateLockError, detect_channel_from_manifest, update_lock_from_manifest


def main() -> int:
    p = argparse.ArgumentParser(description="Update Booeluo image lockfile from verified digests.json")
    p.add_argument("--manifest", required=True, help="Path to downloaded digests.json")
    p.add_argument("--lock-file", default=None, help="Explicit lockfile path (auto-detects stable vs dev if omitted)")
    p.add_argument("--expected-repo", default=None, help="Enforce manifest repository matches this owner/repo")
    p.add_argument("--source-run-id", default=None, help="GitHub Actions run ID for provenance")
    args = p.parse_args()

    repo_root = Path(__file__).resolve().parents[1]
    manifest_path = Path(args.manifest)
    if args.lock_file:
        lock_path = Path(args.lock_file)
    else:
        channel = detect_channel_from_manifest(manifest_path)
        lock_path = repo_root / ("images.lock.json" if channel == "stable" else "images.lock.dev.json")

    try:
        res = update_lock_from_manifest(
            lock_path,
            manifest_path,
            expected_repo=args.expected_repo,
            source_run_id=args.source_run_id,
        )
    except (UpdateLockError, FileNotFoundError, json.JSONDecodeError) as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 1
    print(json.dumps(res, indent=2))
    return 0


raise SystemExit(main())
