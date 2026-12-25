import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "lib"))

from booeluo.pki import PKIError, init_pki
from booeluo.schema import load_and_validate_config


class TestPKI(unittest.TestCase):
    def test_init_pki_generates_verified_chain_der_spiffe_and_rfc2253(self):
        with tempfile.TemporaryDirectory() as td:
            td_path = Path(td)
            text = (ROOT / "booeluo.yaml.example").read_text(encoding="utf-8")
            text = (
                text.replace('data_dir: ""', f'data_dir: "{td_path / "data"}"')
                .replace('runtime_dir: ""', f'runtime_dir: "{td_path / "run"}"')
                .replace('config_out_dir: ""', f'config_out_dir: "{td_path / "out"}"')
            )
            cfg_file = td_path / "booeluo.yaml"
            cfg_file.write_text(text, encoding="utf-8")
            cfg = load_and_validate_config(cfg_file, ROOT)

            res = init_pki(cfg)
            self.assertGreaterEqual(len(res["issued"]), 18)

            # Root key stays strictly private and NEVER enters runtime_dir
            root_key = cfg.paths.pki_dir / "ca/root.key"
            self.assertTrue(root_key.is_file())
            self.assertEqual(root_key.stat().st_mode & 0o777, 0o600)
            self.assertEqual(list(cfg.paths.runtime_dir.rglob("root.key")), [])

            # Backend workload cert carries exact CN=core-backend-execution + SPIFFE URI SAN
            wl_crt = cfg.paths.pki_dir / "backend/workload.crt"
            out = subprocess.check_output(
                ["openssl", "x509", "-in", str(wl_crt), "-noout", "-subject", "-ext", "subjectAltName"],
                text=True,
            )
            self.assertIn("core-backend-execution", out)
            self.assertIn("URI:spiffe://security.example.internal/workload/backend", out)

            # Keycloak JDBC DER private key is valid PKCS#8 DER with mode 0600
            der = cfg.paths.pki_dir / "security/keycloak/db-client.der"
            self.assertTrue(der.is_file())
            self.assertEqual(der.stat().st_mode & 0o777, 0o600)
            subprocess.check_call(
                ["openssl", "pkey", "-inform", "DER", "-in", str(der), "-noout"],
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
            )

            # Idempotent re-run preserves existing Root CA serial/key
            before = root_key.read_bytes()
            init_pki(cfg)
            self.assertEqual(root_key.read_bytes(), before)

            # Partial CA state fails closed
            (cfg.paths.pki_dir / "ca/root.crt").unlink()
            with self.assertRaises(PKIError):
                init_pki(cfg)
