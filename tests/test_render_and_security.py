import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "lib"))

from booeluo.lifecycle import build_plan, render_all
from booeluo.schema import load_and_validate_config
from booeluo.verify import verify_rendered_dir
from booeluo.yaml_lite import load_yaml


class TestRenderAndSecurity(unittest.TestCase):
    def _render_variant(self, cfg_rel: str, td: Path, mutations: dict[str, str] | None = None):
        text = (ROOT / cfg_rel).read_text(encoding="utf-8")
        if mutations:
            for old, new in mutations.items():
                text = text.replace(old, new)
        cfg_file = td / "booeluo.yaml"
        cfg_file.write_text(text, encoding="utf-8")
        cfg = load_and_validate_config(cfg_file, ROOT)
        out = td / "rendered"
        manifest = render_all(cfg, out_dir=out)
        self.assertEqual(verify_rendered_dir(out), [])
        return cfg, out, manifest

    def test_default_topology_with_direct_ingestion(self):
        with tempfile.TemporaryDirectory() as td:
            _, out, manifest = self._render_variant(
                "booeluo.yaml.example",
                Path(td),
                {"direct_ingestion: false": "direct_ingestion: true"},
            )
            units = set(manifest["units"])
            for expected in (
                "booeluo-internal.network",
                "booeluo-pg-identity.container",
                "booeluo-pg-core.container",
                "booeluo-pg-processing.container",
                "booeluo-nats-default.container",
                "booeluo-security-keycloak.container",
                "booeluo-security-openbao.container",
                "booeluo-core-app.container",
                "booeluo-core-clamd.container",
                "booeluo-core-scan.container",
                "booeluo-core-decode.container",
                "booeluo-backend-api.container",
                "booeluo-backend-coordinator.container",
                "booeluo-backend-outbox.container",
                "booeluo-backend-worker-ingestion.container",
                "booeluo-backend-worker-metadata.container",
                "booeluo-backend-worker-attributes.container",
                "booeluo-backend-worker-embedding.container",
                "booeluo-backend-worker-vision.container",
                "booeluo-frontend.container",
                "booeluo-caddy.container",
            ):
                self.assertIn(expected, units)

            # Confirm generated backend booeluo.yaml is valid YAML subset
            be_yaml = load_yaml((out / "configs/backend/booeluo.yaml").read_text(encoding="utf-8"))
            self.assertEqual(be_yaml["federation"]["mode"], "integrated")
            self.assertEqual(be_yaml["federation"]["oidc"]["audience"], "backend-api")
            self.assertEqual(be_yaml["postgres"]["sslmode"], "verify-full")

            # Confirm PG17 uses default entrypoint (for initdb) and PG18 mounts /var/lib/postgresql
            pg17 = (out / "quadlet/booeluo-pg-identity.container").read_text(encoding="utf-8")
            self.assertNotIn("--entrypoint=postgres", pg17)
            self.assertIn(":/var/lib/postgresql/data:", pg17)
            pg18 = (out / "quadlet/booeluo-pg-processing.container").read_text(encoding="utf-8")
            self.assertIn(":/var/lib/postgresql:", pg18)

            # Confirm no nested bind-mounts inside :ro /run/security
            kc = (out / "quadlet/booeluo-security-keycloak.container").read_text(encoding="utf-8")
            self.assertIn(":/run/security-config/keycloak.conf:ro", kc)

    def test_external_infra_emits_zero_db_or_nats_units(self):
        with tempfile.TemporaryDirectory() as td:
            cfg, _, manifest = self._render_variant("templates/examples/booeluo.external-infra.yaml.example", Path(td))
            units = manifest["units"]
            self.assertFalse(any("-pg-" in u for u in units), units)
            self.assertFalse(any("-nats-" in u for u in units), units)
            plan = build_plan(cfg)
            self.assertEqual(plan["external_postgres_excluded"], ["core", "identity", "processing"])
            self.assertEqual(plan["external_nats_excluded"], ["default", "vision"])

    def test_shared_pg_and_oidc_proxy(self):
        with tempfile.TemporaryDirectory() as td:
            _, out, manifest = self._render_variant("templates/examples/booeluo.shared-pg.yaml.example", Path(td))
            pg_units = [u for u in manifest["units"] if "-pg-" in u and u.endswith(".container")]
            self.assertEqual(pg_units, ["booeluo-shared-pg-shared.container"])
            caddy = (out / "configs/caddy/Caddyfile").read_text(encoding="utf-8")
            self.assertIn("handle @oidc", caddy)
            self.assertIn("reverse_proxy https://security-keycloak:8443", caddy)
            # Ensure all 3 provision SQL scripts generated for shared instance
            for name in ("provision-security.sql", "provision-core.sql", "provision-backend.sql"):
                self.assertTrue((out / f"configs/postgres-shared/{name}").is_file())

    def test_verify_catches_security_regressions(self):
        with tempfile.TemporaryDirectory() as td:
            _, out, _ = self._render_variant("booeluo.yaml.example", Path(td))
            api_unit = out / "quadlet/booeluo-backend-api.container"
            api_unit.write_text(
                api_unit.read_text(encoding="utf-8").replace("ReadOnly=true", "ReadOnly=false") + "\nVolume=/run/user/1000/podman/podman.sock:/podman.sock\n",
                encoding="utf-8",
            )
            errs = verify_rendered_dir(out)
            self.assertTrue(any("ReadOnly=true" in e for e in errs))
            self.assertTrue(any("podman.sock" in e for e in errs))

    def test_pg18_socket_nats_wrapper_and_non_nested_role_configs(self):
        with tempfile.TemporaryDirectory() as td:
            _, out, _ = self._render_variant("booeluo.yaml.example", Path(td))
            # PG18 local peer socket + default entrypoint + /var/lib/postgresql mount
            pg18_conf = (out / "configs/postgres-processing/postgresql.conf").read_text(encoding="utf-8")
            self.assertIn("unix_socket_directories = '/var/run/postgresql'", pg18_conf)
            pg18_unit = (out / "quadlet/booeluo-pg-processing.container").read_text(encoding="utf-8")
            self.assertIn("Tmpfs=/var/run/postgresql:", pg18_unit)
            self.assertNotIn("--entrypoint=postgres", pg18_unit)
            self.assertIn("Exec=postgres -D /var/lib/postgresql/18/docker", pg18_unit)

            # NATS wrapper script executable & secret-free
            wrapper = out / "configs/nats-default/start-nats.sh"
            self.assertTrue(wrapper.is_file())
            self.assertEqual(wrapper.stat().st_mode & 0o777, 0o755)
            wtxt = wrapper.read_text(encoding="utf-8")
            self.assertIn("exec nats-server -c /etc/nats/nats-server.conf", wtxt)
            self.assertIn("/run/secrets/nats/jetstream.key", wtxt)

            # Backend migrate.yaml uses migrator user & non-nested /run/db-migrator path
            mig_yaml = load_yaml((out / "configs/backend/migrate.yaml").read_text(encoding="utf-8"))
            self.assertEqual(mig_yaml["postgres"]["user"], "booeluo_migrator")
            self.assertEqual(mig_yaml["postgres"]["sslcert"], "/run/db-migrator/client.crt")

            # Worker config uses non-nested /run/nats-role path
            emb_yaml = load_yaml((out / "configs/backend/booeluo-worker-embedding.yaml").read_text(encoding="utf-8"))
            self.assertEqual(emb_yaml["nats"]["tls"]["cert_file"], "/run/nats-role/client.crt")
            emb_unit = (out / "quadlet/booeluo-backend-worker-embedding.container").read_text(encoding="utf-8")
            self.assertIn(":/run/nats-role/client.crt:ro", emb_unit)
            self.assertNotIn(":/run/tls/nats-client.crt:", emb_unit)

    def test_verify_catches_nats_monitoring_and_js_admin_regressions(self):
        with tempfile.TemporaryDirectory() as td:
            _, out, _ = self._render_variant("booeluo.yaml.example", Path(td))
            nf = out / "configs/nats-default/nats-server.conf"
            orig = nf.read_text(encoding="utf-8")
            # Non-loopback monitoring port
            nf.write_text(orig.replace("http: 127.0.0.1:8222", "http: 0.0.0.0:8222"), encoding="utf-8")
            errs = verify_rendered_dir(out)
            self.assertTrue(any("monitoring" in e for e in errs), errs)
            # Quoted wildcard monitoring port
            nf.write_text(orig.replace("http: 127.0.0.1:8222", 'http: ":8222"'), encoding="utf-8")
            errs_q = verify_rendered_dir(out)
            self.assertTrue(any("monitoring" in e for e in errs_q), errs_q)
            # Worker gaining $JS.API.> (CVE-2026-33222)
            bad_js = orig.replace(
                '"$JS.API.STREAM.INFO.IMAGEGRAPH_JOBS",\n          "$JS.API.STREAM.INFO.IMAGEGRAPH_EVENTS",\n          "$JS.API.CONSUMER.INFO.IMAGEGRAPH_JOBS.*",\n          "$JS.API.CONSUMER.MSG.NEXT.IMAGEGRAPH_JOBS.worker-embedding"',
                '"$JS.API.>",\n          "$JS.API.CONSUMER.MSG.NEXT.IMAGEGRAPH_JOBS.worker-embedding"',
            )
            nf.write_text(bad_js, encoding="utf-8")
            errs2 = verify_rendered_dir(out)
            self.assertTrue(any("CVE-2026-33222" in e for e in errs2), errs2)

    def test_repo_completeness(self):
        for rel in (
            ".gitignore", ".gitattributes", "LICENSE", "Makefile", "README.md",
            "bin/booeluo-ctl", "booeluo.yaml.example", "images.lock.json", "images.lock.dev.json",
            ".github/workflows/ci.yml", ".github/workflows/update-images-lock.yml",
            "templates/nats/nats-server.conf.tmpl", "templates/caddy/Caddyfile.tmpl",
            "templates/security/keycloak.conf.tmpl", "templates/security/bao.hcl.tmpl",
            "templates/postgres/core-provision.sql.tmpl", "templates/postgres/backend-provision.sql.tmpl",
        ):
            self.assertTrue((ROOT / rel).is_file(), f"missing {rel}")
