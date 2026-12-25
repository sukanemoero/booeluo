import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "lib"))

from booeluo.lockfile import LockfileError, load_lockfile
from booeluo.schema import ConfigError, load_and_validate_config


class TestSchemaAndLockfile(unittest.TestCase):
    def test_stable_lockfile_verified_22_digests(self):
        lock = load_lockfile(ROOT / "images.lock.json")
        self.assertEqual(lock.channel, "stable")
        self.assertEqual(lock.release, "v0.1.0")
        self.assertEqual(len(lock.services), 14)
        self.assertEqual(len(lock.infrastructure), 8)
        for key in lock.services:
            self.assertIn("@sha256:", lock.service_ref(key))

    def test_dev_lockfile_fails_closed_when_pending(self):
        with self.assertRaises(LockfileError):
            load_lockfile(ROOT / "images.lock.dev.json")
        lock = load_lockfile(ROOT / "images.lock.dev.json", allow_pending=True)
        self.assertEqual(lock.channel, "dev")

    def test_default_example_valid_with_drift_warning(self):
        cfg = load_and_validate_config(ROOT / "booeluo.yaml.example", ROOT)
        self.assertEqual(len(cfg.managed_pg()), 3)
        self.assertEqual(len(cfg.managed_nats()), 1)
        self.assertTrue(any("scope drift" in w for w in cfg.warnings))

    def test_shared_and_external_examples_valid(self):
        sh_cfg = load_and_validate_config(ROOT / "templates/examples/booeluo.shared-pg.yaml.example", ROOT)
        self.assertEqual(list(sh_cfg.managed_pg().keys()), ["shared"])
        ext_cfg = load_and_validate_config(ROOT / "templates/examples/booeluo.external-infra.yaml.example", ROOT)
        self.assertEqual(ext_cfg.managed_pg(), {})
        self.assertEqual(ext_cfg.managed_nats(), {})

    def test_rejects_port_collision(self):
        text = (ROOT / "booeluo.yaml.example").read_text(encoding="utf-8")
        bad = text.replace("port: 15432", "port: 15431", 1)
        with tempfile.NamedTemporaryFile("w", suffix=".yaml", delete=False) as tf:
            tf.write(bad)
            p = Path(tf.name)
        try:
            with self.assertRaises(ConfigError) as ctx:
                load_and_validate_config(p, ROOT)
            self.assertIn("port collision", str(ctx.exception))
        finally:
            p.unlink(missing_ok=True)

    def test_rejects_same_frontend_audiences(self):
        text = (ROOT / "booeluo.yaml.example").read_text(encoding="utf-8")
        bad = text.replace("oidc_backend_audience: backend-api", "oidc_backend_audience: core-api", 1)
        with tempfile.NamedTemporaryFile("w", suffix=".yaml", delete=False) as tf:
            tf.write(bad)
            p = Path(tf.name)
        try:
            with self.assertRaises(ConfigError):
                load_and_validate_config(p, ROOT)
        finally:
            p.unlink(missing_ok=True)
