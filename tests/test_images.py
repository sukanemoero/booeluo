"""Tests for declarative image config, pull policies, provenance, consistency, and atomic state."""

from __future__ import annotations

import json
import subprocess
import unittest
from pathlib import Path
from unittest import mock

from support import PlatformCase, merge

from booeluo import lifecycle, operate
from booeluo.constants import DEV_SERVICE_IMAGES
from booeluo.images import (
    ImageResolutionError,
    build_image_specs,
    compare_requested_vs_deployed,
    deployment_state_path,
    load_deployed_resolved_images,
    resolve_images,
    resolved_state_path,
    save_deployment_state,
)
from booeluo.schema import ConfigError, load_and_validate_config
from booeluo.verify import verify_rendered_dir

ROOT = Path(__file__).resolve().parents[1]
CORE_SHA = "a" * 40
BE_SHA = "b" * 64
FE_SHA = "c" * 64
SEC_SHA = "d" * 40
DIGEST_1 = "sha256:" + "1" * 64
DIGEST_2 = "sha256:" + "2" * 64
LOCAL_ID = "sha256:" + "3" * 64


def make_inspect_payload(ref: str, *, image_id: str = DIGEST_1, repo_digest: str | None = None, labels: dict[str, str] | None = None) -> str:
    if "@sha256:" in ref:
        base_repo, pinned = ref.split("@", 1)
        return json.dumps([
            {
                "Id": image_id,
                "Digest": pinned,
                "RepoDigests": [f"{base_repo}@{pinned}"],
                "Config": {"Labels": labels or {}},
            }
        ])
    base_repo = ref.rsplit(":", 1)[0] if ":" in ref.split("/")[-1] else ref
    rds = [f"{base_repo}@{repo_digest}"] if repo_digest else []
    return json.dumps([
        {
            "Id": image_id,
            "Digest": repo_digest or "",
            "RepoDigests": rds,
            "Config": {"Labels": labels or {}},
        }
    ])


def default_labels(key: str, *, commit_override: str | None = None) -> dict[str, str]:
    if key in ("core", "core-ingestion"):
        return {"org.opencontainers.image.source": "https://github.com/sukanemoero/booeluo-core", "org.opencontainers.image.revision": commit_override or CORE_SHA}
    if key.startswith("backend-"):
        return {"org.opencontainers.image.source": "https://github.com/sukanemoero/booeluo-backend", "org.opencontainers.image.revision": commit_override or BE_SHA}
    if key == "frontend":
        return {"org.opencontainers.image.source": "https://github.com/sukanemoero/booeluo-frontend", "org.opencontainers.image.revision": commit_override or FE_SHA}
    if key.startswith("security-"):
        return {"org.opencontainers.image.source": "https://github.com/sukanemoero/booeluo-security", "org.opencontainers.image.revision": commit_override or SEC_SHA}
    return {}


class TestDeclarativeImages(PlatformCase):
    def test_schema_accepts_per_service_overrides_and_rejects_invalid_policy(self):
        cfg = self.load({
            "platform": {"channel": "dev", "release": "dev", "imagePullPolicy": "IfNotPresent"},
            "services": {
                "core": {
                    "image": "ghcr.io/sukanemoero/booeluo-core:dev",
                    "imagePullPolicy": "Always",
                    "ingestion": {"image": "localhost/booeluo/core-ingestion:local", "imagePullPolicy": "Never"},
                },
                "frontend": {"image": "ghcr.io/sukanemoero/booeluo-frontend-frontend:dev"},
                "backend": {
                    "imagePullPolicy": "Always",
                    "images": {
                        "api": "ghcr.io/sukanemoero/booeluo-backend/processing-api:dev",
                        "migrate": {"image": "localhost/booeluo/migrate:local", "imagePullPolicy": "Never"},
                    },
                },
            },
        })
        specs = build_image_specs(cfg)
        self.assertEqual(specs["core"].pull_policy, "Always")
        self.assertEqual(specs["frontend"].pull_policy, "IfNotPresent")
        self.assertEqual(specs["backend-api"].pull_policy, "Always")
        self.assertEqual(specs["backend-migrate"].pull_policy, "Never")
        self.assertEqual(specs["backend-coordinator"].requested, DEV_SERVICE_IMAGES["backend-coordinator"])

        with self.assertRaises(ConfigError):
            self.load({"services": {"core": {"imagePullPolicy": "Sometimes"}}})
        with self.assertRaises(ConfigError):
            self.load({"services": {"backend": {"images": {"not-a-role": "example.com/x:1"}}}})

    def test_pull_policies_always_ifnotpresent_never(self):
        def dev_base(extra_services: dict) -> dict:
            return {
                "platform": {"channel": "dev", "release": "dev"},
                "pki": {"provider": "external"},
                "services": {
                    "security": {"mode": "external", "ca_file": str(self.tmp / "ca.crt"), "keycloak_url": "https://kc.example.test", "openbao_url": "https://bao.example.test"},
                    **extra_services,
                },
            }
        self._dev_base = dev_base
        cfg = self.load(dev_base({
            "core": {"direct_ingestion": False, "image": "ghcr.io/sukanemoero/booeluo-core:dev", "imagePullPolicy": "Always"},
            "frontend": {"image": "ghcr.io/sukanemoero/booeluo-frontend-frontend:dev", "imagePullPolicy": "IfNotPresent"},
            "backend": {"enabled": False},
        }))
        specs = build_image_specs(cfg)
        self.assertEqual(specs["core"].pull_policy, "Always")
        self.assertEqual(specs["frontend"].pull_policy, "IfNotPresent")

        calls: list[list[str]] = []

        def fake_run(cmd: list[str], **_kwargs):
            calls.append(cmd)
            if cmd[:3] == ["podman", "image", "exists"]:
                return subprocess.CompletedProcess(cmd, 0, "", "")
            if cmd[:2] == ["podman", "pull"]:
                return subprocess.CompletedProcess(cmd, 0, "", "")
            if cmd[:3] == ["podman", "image", "inspect"]:
                ref = cmd[3]
                key = next((k for k, s in specs.items() if s.requested == ref), "")
                return subprocess.CompletedProcess(cmd, 0, make_inspect_payload(ref, image_id=DIGEST_1, repo_digest=DIGEST_2, labels=default_labels(key)), "")
            return subprocess.CompletedProcess(cmd, 0, "", "")

        resolved = resolve_images(cfg, run=fake_run, persist=True)
        pulled_refs = [c[3] for c in calls if c[:2] == ["podman", "pull"]]
        self.assertIn(specs["core"].requested, pulled_refs)  # Always pulls even when present
        self.assertNotIn(specs["frontend"].requested, pulled_refs)  # IfNotPresent skips when present
        self.assertEqual(resolved["core"].resolved_reference, f"ghcr.io/sukanemoero/booeluo-core@{DIGEST_2}")
        self.assertTrue(resolved_state_path(cfg).is_file())

    def test_never_policy_local_image_id_and_quadlet_audit(self):
        cfg = self.load({
            "platform": {"channel": "dev", "release": "dev"},
            "pki": {"provider": "external"},
            "services": {
                "security": {"mode": "external", "ca_file": str(self.tmp / "ca.crt"), "keycloak_url": "https://kc.example.test", "openbao_url": "https://bao.example.test"},
                "core": {"direct_ingestion": False, "image": "localhost/booeluo/core:local", "imagePullPolicy": "Never"},
                "frontend": {"enabled": False},
                "backend": {"enabled": False},
            },
            "ingress": {"mode": "disabled"},
        })
        specs = build_image_specs(cfg)
        calls: list[list[str]] = []

        def fake_run(cmd: list[str], **_kwargs):
            calls.append(cmd)
            if cmd[:3] == ["podman", "image", "exists"]:
                return subprocess.CompletedProcess(cmd, 0, "", "")
            if cmd[:3] == ["podman", "image", "inspect"]:
                ref = cmd[3]
                key = next((k for k, s in specs.items() if s.requested == ref), "")
                return subprocess.CompletedProcess(cmd, 0, make_inspect_payload(ref, image_id=LOCAL_ID, repo_digest=None, labels=default_labels(key)), "")
            return subprocess.CompletedProcess(cmd, 0, "", "")

        resolved = resolve_images(cfg, run=fake_run, persist=True)
        self.assertEqual([c for c in calls if c[:2] == ["podman", "pull"]], [])
        self.assertEqual(resolved["core"].resolved_reference, LOCAL_ID)
        out_dir = self.tmp / "rendered-local"
        lifecycle.render_all(cfg, out_dir)
        self.assertEqual(verify_rendered_dir(out_dir), [])
        core_unit = (out_dir / "quadlet" / f"{cfg.platform['name']}-core-app.container").read_text(encoding="utf-8")
        self.assertIn(f"Image={LOCAL_ID}", core_unit)
        self.assertIn("Pull=never", core_unit)

    def test_missing_provenance_and_backend_commit_mismatch_fail_closed(self):
        cfg = self.load({
            "platform": {"channel": "dev", "release": "dev"},
            "pki": {"provider": "external"},
            "services": {
                "security": {"mode": "external", "ca_file": str(self.tmp / "ca.crt"), "keycloak_url": "https://kc.example.test", "openbao_url": "https://bao.example.test"},
                "core": {"direct_ingestion": False, "image": "ghcr.io/sukanemoero/booeluo-core:dev"},
                "frontend": {"enabled": False},
                "backend": {"enabled": True, "workers": ["worker-embedding"]},
            },
            "ingress": {"mode": "disabled"},
        })
        specs = build_image_specs(cfg)

        def missing_labels(cmd: list[str], **_kwargs):
            if cmd[:3] == ["podman", "image", "inspect"]:
                return subprocess.CompletedProcess(cmd, 0, make_inspect_payload(cmd[3], image_id=DIGEST_1, repo_digest=DIGEST_2, labels={}), "")
            return subprocess.CompletedProcess(cmd, 0, "", "")

        with self.assertRaisesRegex(ImageResolutionError, "missing OCI provenance labels"):
            resolve_images(cfg, run=missing_labels, persist=True)
        self.assertFalse(resolved_state_path(cfg).exists())

        def mismatched_backend(cmd: list[str], **_kwargs):
            if cmd[:3] == ["podman", "image", "inspect"]:
                ref = cmd[3]
                key = next((k for k, s in specs.items() if s.requested == ref), "")
                commit = ("e" * 64) if key == "backend-worker-embedding" else None
                return subprocess.CompletedProcess(cmd, 0, make_inspect_payload(ref, image_id=DIGEST_1, repo_digest=DIGEST_2, labels=default_labels(key, commit_override=commit)), "")
            return subprocess.CompletedProcess(cmd, 0, "", "")

        with self.assertRaisesRegex(ImageResolutionError, "consistent source commit"):
            resolve_images(cfg, run=mismatched_backend, persist=True)
        self.assertFalse(resolved_state_path(cfg).exists())

    def test_failed_pull_leaves_existing_deployment_state_untouched(self):
        cfg = self.load({
            "platform": {"channel": "dev", "release": "dev"},
            "pki": {"provider": "external"},
            "services": {
                "security": {"mode": "external", "ca_file": str(self.tmp / "ca.crt"), "keycloak_url": "https://kc.example.test", "openbao_url": "https://bao.example.test"},
                "core": {"direct_ingestion": False, "image": "ghcr.io/sukanemoero/booeluo-core:dev"},
                "frontend": {"enabled": False},
                "backend": {"enabled": False},
            },
            "ingress": {"mode": "disabled"},
        })
        specs = build_image_specs(cfg)

        def ok_run(cmd: list[str], **_kwargs):
            if cmd[:3] == ["podman", "image", "inspect"]:
                key = next((k for k, s in specs.items() if s.requested == cmd[3]), "")
                return subprocess.CompletedProcess(cmd, 0, make_inspect_payload(cmd[3], image_id=DIGEST_1, repo_digest=DIGEST_2, labels=default_labels(key)), "")
            return subprocess.CompletedProcess(cmd, 0, "", "")

        initial = resolve_images(cfg, run=ok_run, persist=True)
        save_deployment_state(cfg, initial, postgres_versions={"core": "18"}, origin=cfg.frontend_origin)
        before_bytes = deployment_state_path(cfg).read_bytes()

        def fail_pull(cmd: list[str], **_kwargs):
            if cmd[:2] == ["podman", "pull"]:
                return subprocess.CompletedProcess(cmd, 1, "", "network unreachable")
            if cmd[:3] == ["podman", "image", "inspect"]:
                key = next((k for k, s in specs.items() if s.requested == cmd[3]), "")
                return subprocess.CompletedProcess(cmd, 0, make_inspect_payload(cmd[3], image_id=DIGEST_1, repo_digest=DIGEST_2, labels=default_labels(key)), "")
            return subprocess.CompletedProcess(cmd, 0, "", "")

        with self.assertRaisesRegex(ImageResolutionError, "failed to pull"):
            resolve_images(cfg, run=fail_pull, persist=True)
        self.assertEqual(deployment_state_path(cfg).read_bytes(), before_bytes)
        self.assertIn("core", load_deployed_resolved_images(cfg))

    def test_channel_dev_does_not_override_existing_config(self):
        cfg_path = self.tmp / "booeluo.yaml"
        self.assertTrue(operate.create_config(cfg_path, ROOT, channel="dev"))
        text = cfg_path.read_text(encoding="utf-8")
        self.assertIn("channel: dev", text)
        self.assertIn("release: dev", text)
        loaded = load_and_validate_config(cfg_path, ROOT)
        self.assertEqual(loaded.platform["channel"], "dev")
        self.assertEqual(set(loaded.services["backend"]["workers"]),
                         {"worker-embedding", "worker-vision", "worker-ingestion", "worker-attributes"})
        # Calling create_config again with channel=stable must NOT touch existing file.
        self.assertFalse(operate.create_config(cfg_path, ROOT, channel="stable"))
        self.assertEqual(cfg_path.read_text(encoding="utf-8"), text)

    def test_plan_and_dry_sync_are_read_only(self):
        cfg = self.load({
            "platform": {"channel": "dev", "release": "dev"},
            "pki": {"provider": "external"},
            "services": {
                "security": {"mode": "external", "ca_file": str(self.tmp / "ca.crt"), "keycloak_url": "https://kc.example.test", "openbao_url": "https://bao.example.test"},
                "core": {"direct_ingestion": False},
                "frontend": {"enabled": False},
                "backend": {"enabled": False},
            },
            "ingress": {"mode": "disabled"},
        })
        plan = lifecycle.build_plan(cfg)
        self.assertIn("image_plan", plan)
        self.assertEqual(plan["image_plan"]["core"]["status"], "not_deployed")
        self.assertFalse(deployment_state_path(cfg).exists())
        self.assertFalse(resolved_state_path(cfg).exists())
        ch = operate.changes(cfg)
        self.assertTrue(any("image core:" in line for line in ch))
        self.assertFalse(deployment_state_path(cfg).exists())

    def test_stable_preset_backward_compatibility(self):
        cfg = self.load()
        self.assertIsNone(cfg.lock)  # booeluo.yaml works with ZERO lockfile
        self.assertEqual(cfg.platform["channel"], "stable")
        specs = build_image_specs(cfg)
        self.assertIn("@sha256:", specs["core"].requested)
        self.assertEqual(specs["core"].pull_policy, "IfNotPresent")
        self.assertEqual(cfg.resolved_ref("core"), specs["core"].requested)
        cmp = compare_requested_vs_deployed(cfg)
        self.assertEqual(cmp["core"]["status"], "not_deployed")
        # Explicit lockfile preset remains supported for backward compatibility
        cfg_with_lock = self.load({"platform": {"lock_file": str(ROOT / "images.lock.json")}})
        self.assertIsNotNone(cfg_with_lock.lock)
        self.assertEqual(cfg_with_lock.resolved_ref("core"), specs["core"].requested)

    def test_apply_saves_deployment_state_before_doctor(self):
        from unittest import mock

        cfg = self.load({
            "platform": {"channel": "dev", "release": "dev"},
            "pki": {"provider": "external"},
            "services": {
                "security": {"mode": "external", "ca_file": str(self.tmp / "ca.crt"), "keycloak_url": "https://kc.example.test", "openbao_url": "https://bao.example.test"},
                "core": {"direct_ingestion": False},
                "frontend": {"enabled": False},
                "backend": {"enabled": False},
            },
            "ingress": {"mode": "disabled"},
        })
        events: list[str] = []

        def fake_save(*_args, **_kwargs):
            events.append("save_deployment_state")
            return deployment_state_path(cfg)

        def fake_doctor(_cfg):
            events.append("doctor")
            return {"ok": True, "checks": []}

        with mock.patch.object(operate, "_state", return_value={"images": {}, "origin": cfg.frontend_origin}), \
             mock.patch.object(operate, "conflicts", return_value=[]), \
             mock.patch.object(operate, "_prepare"), \
             mock.patch.object(operate, "changes", return_value=[]), \
             mock.patch.object(operate, "autostart"), \
             mock.patch.object(operate, "save_deployment_state", side_effect=fake_save), \
             mock.patch.object(lifecycle, "preflight", return_value=[]), \
             mock.patch.object(lifecycle, "pull_images", return_value={}), \
             mock.patch.object(lifecycle, "render_all"), \
             mock.patch.object(lifecycle, "install_quadlets"), \
             mock.patch.object(lifecycle, "provision"), \
             mock.patch.object(lifecycle, "migrate"), \
             mock.patch.object(lifecycle, "up"), \
             mock.patch.object(lifecycle, "doctor", side_effect=fake_doctor):
            operate.apply(cfg, first=False)

        self.assertEqual(events, ["save_deployment_state", "doctor"])


if __name__ == "__main__":
    unittest.main()
