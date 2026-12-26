"""Builds throwaway configurations; nothing touches the real home directory or Podman."""

from __future__ import annotations

import copy
import os
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "lib"))

from booeluo.lifecycle import render_all  # noqa: E402
from booeluo.schema import LoadedConfig, load_and_validate_config  # noqa: E402
from booeluo.yaml_lite import dump_yaml, load_config_file  # noqa: E402

PIN = "example.com/image@sha256:" + "ab" * 32


def merge(base: dict, extra: dict) -> dict:
    out = copy.deepcopy(base)
    for key, value in extra.items():
        out[key] = merge(out[key], value) if isinstance(value, dict) and isinstance(out.get(key), dict) else copy.deepcopy(value)
    return out


class PlatformCase(unittest.TestCase):
    def setUp(self) -> None:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.tmp = Path(tmp.name)
        # Never look at the units of a platform that is installed on this host.
        env = mock.patch.dict(os.environ, {"XDG_CONFIG_HOME": str(self.tmp / "config")})
        env.start()
        self.addCleanup(env.stop)

    def load(self, extra: dict | None = None, *, example: str = "booeluo.yaml.example") -> LoadedConfig:
        data = merge(load_config_file(self._plain(example)), extra or {})
        data["paths"] = {
            "secrets_dir": str(self.tmp / "data/secrets"), "runtime_dir": str(self.tmp / "run"),
            "data_dir": str(self.tmp / "data"), "rendered_dir": str(self.tmp / "out"),
        }
        path = self.tmp / "booeluo.yaml"
        path.write_text(dump_yaml(data) + "\n", encoding="utf-8")
        return load_and_validate_config(path, ROOT)

    def _plain(self, example: str) -> Path:
        copy_path = self.tmp / "example.yaml"  # load_config_file decides by suffix
        copy_path.write_text((ROOT / example).read_text(encoding="utf-8"), encoding="utf-8")
        return copy_path

    def render(self, extra: dict | None = None, **kwargs) -> dict[str, str]:
        """Rendered files by relative name. render_all also runs the security audit."""
        cfg = self.load(extra, **kwargs)
        render_all(cfg)
        out = cfg.paths.rendered_dir
        return {str(p.relative_to(out)).split("/", 1)[1]: p.read_text(encoding="utf-8")
                for sub in ("quadlet", "configs") for p in (out / sub).rglob("*") if p.is_file()}


HTTPS = {"ingress": {"tls_mode": "internal_ca", "public_origin": "https://127.0.0.1:8443"}}
CF_DNS = {"ingress": {"tls_mode": "cf_dns", "public_origin": "https://booeluo.example.com:8443", "caddy_image_override": PIN}}
TUNNEL = {
    "ingress": {"tls_mode": "http", "public_origin": "https://booeluo.example.com"},
    "edge": {"cloudflared": {"enabled": True, "image_digest": PIN}},
}
NO_CADDY = {"ingress": {"mode": "disabled"}, "services": {"frontend": {"listen_mode": "https"}}}
KUMA = {
    "platform": {"transport_mode": "explicit_proxy", "explicit_proxy_url": "http://booeluo-kuma-dp:15080"},
    "mesh": {"enabled": True, "provider": "kuma", "kuma_image_digest": PIN, "control_plane_url": "https://kuma.example.com:5678"},
}
