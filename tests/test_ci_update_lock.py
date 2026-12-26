import json
import shutil
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "lib"))

from booeluo.ci_update_lock import UpdateLockError, detect_channel_from_manifest, update_lock_from_manifest


class TestCiUpdateLock(unittest.TestCase):
    def test_updates_sha256_backend_stable_lock(self):
        with tempfile.TemporaryDirectory() as td:
            lock_copy = Path(td) / "images.lock.json"
            shutil.copy2(ROOT / "images.lock.json", lock_copy)
            new_sha = "b" * 64
            new_digest = "sha256:" + "c" * 64
            manifest = Path(td) / "digests.json"
            manifest.write_text(json.dumps({
                "repository": "sukanemoero/booeluo-backend",
                "commit": new_sha,
                "images": [
                    {
                        "image": "ghcr.io/sukanemoero/booeluo-backend/processing-api",
                        "tag": f"sha-{new_sha[:12]}",
                        "digest": new_digest,
                        "reference": f"ghcr.io/sukanemoero/booeluo-backend/processing-api:sha-{new_sha[:12]}@{new_digest}",
                    },
                    {
                        "image": "ghcr.io/sukanemoero/booeluo-backend/processing-api",
                        "tag": "v0.2.0",
                        "digest": new_digest,
                        "reference": f"ghcr.io/sukanemoero/booeluo-backend/processing-api:v0.2.0@{new_digest}",
                    },
                ],
            }), encoding="utf-8")
            self.assertEqual(detect_channel_from_manifest(manifest), "stable")
            res = update_lock_from_manifest(lock_copy, manifest, expected_repo="sukanemoero/booeluo-backend", source_run_id="999")
            self.assertEqual(res["updated"], ["backend-api"])
            updated = json.loads(lock_copy.read_text(encoding="utf-8"))
            self.assertEqual(updated["services"]["backend-api"]["tag"], "v0.2.0")
            self.assertEqual(updated["services"]["backend-api"]["commit"], new_sha)
            self.assertEqual(updated["services"]["backend-api"]["digest"], new_digest)

    def test_dev_run_updates_dev_lock_and_older_run_is_refused(self):
        repo, image = "sukanemoero/booeluo-frontend", "ghcr.io/sukanemoero/booeluo-frontend-frontend"
        with tempfile.TemporaryDirectory() as td:
            lock_copy = Path(td) / "images.lock.dev.json"
            shutil.copy2(ROOT / "images.lock.dev.json", lock_copy)
            manifest = Path(td) / "digests.json"

            def update(char: str, run_id: str) -> dict:
                digest = "sha256:" + char * 64
                manifest.write_text(json.dumps({"repository": repo, "commit": char * 64, "images": [
                    {"image": image, "tag": tag, "digest": digest, "reference": f"{image}:{tag}@{digest}"}
                    for tag in ("dev", f"sha-{char * 12}")]}), encoding="utf-8")
                update_lock_from_manifest(lock_copy, manifest, expected_repo=repo, source_run_id=run_id)
                return json.loads(lock_copy.read_text(encoding="utf-8"))

            newest = 10 ** 15  # above every real run ID
            lock = update("a", str(newest))
            self.assertEqual((lock["release"], lock["services"]["frontend"]["tag"]), ("dev", "dev"))
            before = lock_copy.read_bytes()
            with self.assertRaisesRegex(UpdateLockError, "stale run"):
                update("b", str(newest - 1))
            self.assertEqual(lock_copy.read_bytes(), before)
            self.assertEqual(update("c", str(newest + 1))["services"]["frontend"]["commit"], "c" * 64)

    def test_rejects_dev_tag_into_stable_lockfile(self):
        with tempfile.TemporaryDirectory() as td:
            lock_copy = Path(td) / "images.lock.json"
            shutil.copy2(ROOT / "images.lock.json", lock_copy)
            sha = "a" * 40
            digest = "sha256:" + "d" * 64
            manifest = Path(td) / "digests.json"
            manifest.write_text(json.dumps({
                "repository": "sukanemoero/booeluo-core",
                "commit": sha,
                "images": [{
                    "image": "ghcr.io/sukanemoero/booeluo-core",
                    "tag": "v0.2.0-dev.1",
                    "digest": digest,
                    "reference": f"ghcr.io/sukanemoero/booeluo-core:v0.2.0-dev.1@{digest}",
                }],
            }), encoding="utf-8")
            self.assertEqual(detect_channel_from_manifest(manifest), "dev")
            with self.assertRaises(UpdateLockError):
                update_lock_from_manifest(lock_copy, manifest, expected_repo="sukanemoero/booeluo-core")

    def test_rejects_repo_mismatch(self):
        with tempfile.TemporaryDirectory() as td:
            lock_copy = Path(td) / "images.lock.json"
            shutil.copy2(ROOT / "images.lock.json", lock_copy)
            manifest = Path(td) / "digests.json"
            manifest.write_text(json.dumps({
                "repository": "sukanemoero/booeluo-core",
                "commit": "a" * 40,
                "images": [{
                    "image": "ghcr.io/sukanemoero/booeluo-core",
                    "tag": "v0.2.0",
                    "digest": "sha256:" + "e" * 64,
                    "reference": "ghcr.io/sukanemoero/booeluo-core:v0.2.0@sha256:" + "e" * 64,
                }],
            }), encoding="utf-8")
            with self.assertRaises(UpdateLockError):
                update_lock_from_manifest(lock_copy, manifest, expected_repo="sukanemoero/booeluo-security")

    def test_rejects_alpha_and_branch_tags_into_stable_lockfile(self):
        for bad_tag in ("v0.2.0-alpha1", "main", "v0.2.0-rc2"):
            with tempfile.TemporaryDirectory() as td:
                lock_copy = Path(td) / "images.lock.json"
                shutil.copy2(ROOT / "images.lock.json", lock_copy)
                sha = "a" * 40
                digest = "sha256:" + "f" * 64
                manifest = Path(td) / "digests.json"
                manifest.write_text(json.dumps({
                    "repository": "sukanemoero/booeluo-core",
                    "commit": sha,
                    "images": [{
                        "image": "ghcr.io/sukanemoero/booeluo-core",
                        "tag": bad_tag,
                        "digest": digest,
                        "reference": f"ghcr.io/sukanemoero/booeluo-core:{bad_tag}@{digest}",
                    }],
                }), encoding="utf-8")
                with self.assertRaises(UpdateLockError, msg=f"expected rejection for {bad_tag}"):
                    update_lock_from_manifest(lock_copy, manifest, expected_repo="sukanemoero/booeluo-core")
