import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "lib"))

from booeluo import lifecycle, openbao
from booeluo.schema import load_and_validate_config


class TestOpenBaoAndLifecycle(unittest.TestCase):
    def _load_cfg(self, td: Path, rel: str = "booeluo.yaml.example"):
        text = (ROOT / rel).read_text(encoding="utf-8")
        text = text.replace('data_dir: ""', f'data_dir: "{td / "data"}"').replace('runtime_dir: ""', f'runtime_dir: "{td / "run"}"')
        p = td / "booeluo.yaml"
        p.write_text(text, encoding="utf-8")
        return load_and_validate_config(p, ROOT)

    def test_openbao_init_refuses_plaintext_without_gpg_recipient(self):
        with tempfile.TemporaryDirectory() as td:
            cfg = self._load_cfg(Path(td))
            with mock.patch.object(openbao, "status", return_value={"initialized": False, "sealed": True, "http_status": 501}):
                with mock.patch("shutil.which", return_value="/usr/bin/gpg"):
                    with self.assertRaises(openbao.OpenBaoError) as ctx:
                        openbao.init_and_bootstrap(cfg)
                    self.assertIn("plaintext", str(ctx.exception))
            self.assertFalse((cfg.paths.unseal_dir / "shares.json").exists())

    def test_up_never_migrates_and_down_never_touches_external(self):
        with tempfile.TemporaryDirectory() as td:
            cfg = self._load_cfg(Path(td), "templates/examples/booeluo.external-infra.yaml.example")
            calls: list[list[str]] = []

            def fake_run(cmd, **_kwargs):
                calls.append(cmd)
                return subprocess.CompletedProcess(cmd, 0, stdout="active\n", stderr="")

            with mock.patch.object(openbao, "unseal", return_value={"sealed": False}):
                res_up = lifecycle.up(cfg, run=fake_run)
                res_down = lifecycle.down(cfg, run=fake_run)

            self.assertEqual(res_up["external_excluded"], ["core", "identity", "processing", "default", "vision"])
            self.assertEqual(res_down["external_preserved"], ["core", "identity", "processing", "default", "vision"])
            flat = " ".join(" ".join(c) for c in calls)
            self.assertNotIn("migrate", flat)
            self.assertNotIn("-pg-", flat)
            self.assertNotIn("-nats-", flat)
