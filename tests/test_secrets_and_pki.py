import base64
import hashlib
import hmac
import inspect
import os
import re
import shutil
import subprocess
import unittest

from support import CF_DNS, HTTPS, KUMA, ROOT, TUNNEL, PlatformCase, merge

from booeluo import lifecycle, security
from booeluo.paths import PathError, read_env_value
from booeluo.pki import PKIError, days_left, init_pki, required_leaves
from booeluo.schema import ConfigError, load_and_validate_config
from booeluo.secret_store import SecretError, ensure_secrets
from booeluo.stage import stage


def fresh(_name: str) -> bool:
    return False


def existing(_name: str) -> bool:
    return True


class TestSecrets(PlatformCase):
    def test_generated_once_with_private_modes(self):
        cfg = self.load()
        paths = ensure_secrets(cfg, volume_exists=fresh)
        self.assertEqual(
            {"pg-processing.password", "pg-processing-migrator.password", "core_session_key", "jetstream.key",
             "keycloak-truststore.password", "keycloak-bootstrap-admin.password",
             "keycloak-realm-sync-client.secret", "frontend-oidc-client-secret"}, set(paths))
        self.assertEqual(cfg.paths.secrets_dir.stat().st_mode & 0o777, 0o700)
        before = {n: p.read_bytes() for n, p in paths.items()}
        self.assertTrue(all(p.stat().st_mode & 0o777 == 0o600 for p in paths.values()))
        ensure_secrets(cfg, volume_exists=existing)
        self.assertEqual(before, {n: p.read_bytes() for n, p in paths.items()})

    def test_missing_secret_over_existing_data_fails_closed(self):
        for name in ("jetstream.key", "core_session_key", "pg-processing.password", "frontend-oidc-client-secret"):
            with self.subTest(name):
                cfg = self.load()
                paths = ensure_secrets(cfg, volume_exists=fresh)
                paths[name].unlink()
                with self.assertRaisesRegex(SecretError, "Restore the file from backup"):
                    ensure_secrets(cfg, volume_exists=existing)
                self.assertFalse(paths[name].exists())
                ensure_secrets(cfg, volume_exists=fresh)

    def test_nothing_is_written_when_any_secret_is_a_problem(self):
        cfg = self.load(KUMA)  # the Kuma token can only come from the operator
        with self.assertRaisesRegex(SecretError, "kuma-dp.token is missing"):
            ensure_secrets(cfg, volume_exists=fresh)
        self.assertEqual(list(cfg.paths.secrets_dir.iterdir()), [])

    def test_rejects_unsafe_files_and_directories(self):
        cfg = self.load()
        key = ensure_secrets(cfg, volume_exists=fresh)["jetstream.key"]
        key.chmod(0o644)
        with self.assertRaisesRegex(PathError, "0600"):
            ensure_secrets(cfg, volume_exists=fresh)
        key.unlink()
        key.symlink_to(cfg.paths.secrets_dir / "core_session_key")
        with self.assertRaisesRegex(PathError, "symlink"):
            ensure_secrets(cfg, volume_exists=fresh)
        key.unlink()
        root = cfg.paths.secrets_dir
        root.chmod(0o750)
        with self.assertRaisesRegex(PathError, "0700"):
            ensure_secrets(cfg, volume_exists=fresh)
        root.chmod(0o700)
        moved = root.rename(root.parent / "elsewhere")
        root.symlink_to(moved)
        with self.assertRaisesRegex(PathError, "symlink"):
            ensure_secrets(cfg, volume_exists=fresh)

    def test_secrets_dir_location(self):
        with self.assertRaisesRegex(PathError, "outside the Git working tree"):
            cfg = self.load()
            cfg.paths.secrets_dir = ROOT / "secrets"
            ensure_secrets(cfg, volume_exists=fresh)
        for paths in ({"secrets_dir": "${XDG_RUNTIME_DIR}/booeluo/secrets"}, {"data_dir": str(ROOT / "state")}):
            config = self.tmp / "bad.yaml"
            text = (ROOT / "booeluo.yaml.example").read_text(encoding="utf-8")
            for key, value in paths.items():
                text = re.sub(rf"^  {key}: .*$", f"  {key}: {value}", text, flags=re.MULTILINE)
            config.write_text(text, encoding="utf-8")
            with self.assertRaises(ConfigError):
                load_and_validate_config(config, ROOT)

    def test_env_file_values(self):
        env = self.tmp / ".env"
        env.write_text("# x\nCF_API_TOKEN='abc'\nTUNNEL_TOKEN=\n", encoding="utf-8")
        env.chmod(0o600)
        self.assertEqual(read_env_value(env, ("CF_API_TOKEN",), "env"), "abc")
        with self.assertRaisesRegex(PathError, "missing or empty"):
            read_env_value(env, ("TUNNEL_TOKEN",), "env")
        env.chmod(0o644)
        with self.assertRaisesRegex(PathError, "0600"):
            read_env_value(env, ("CF_API_TOKEN",), "env")

    def test_scram_verifier(self):
        # RFC 7677 test vector
        text = lifecycle.scram_verifier("pencil", salt=base64.b64decode("W22ZaJ0SNY7soEsUEjb6gQ=="))
        scheme, params, keys = text.split("$")
        stored, server = (base64.b64decode(k) for k in keys.split(":"))
        self.assertEqual((scheme, params), ("SCRAM-SHA-256", "4096:W22ZaJ0SNY7soEsUEjb6gQ=="))
        message = (b"n=user,r=rOprNGfwEbeRWgbNEkqO,r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0,"
                   b"s=W22ZaJ0SNY7soEsUEjb6gQ==,i=4096,c=biws,r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0")
        self.assertEqual(hmac.new(server, message, hashlib.sha256).digest(),
                         base64.b64decode("6rriTRBi23WpRR/wtup+mMhUZUn/dB5nLTJRsjl95G4="))
        self.assertEqual(len(stored), 32)


class TestPki(PlatformCase):
    def x509(self, path, *args) -> str:
        return subprocess.check_output(["openssl", "x509", "-in", str(path), "-noout", *args], text=True)

    def test_certificates(self):
        cfg = self.load()
        result = init_pki(cfg)
        pki = cfg.paths.pki_dir
        self.assertEqual(len(result["issued"]), len(required_leaves(cfg)))
        self.assertEqual((pki / "ca/root.key").stat().st_mode & 0o777, 0o600)
        workload = self.x509(pki / "backend/workload.crt", "-subject", "-nameopt", "RFC2253", "-ext", "subjectAltName,extendedKeyUsage")
        self.assertRegex(workload, r"subject=\s*CN=core-backend-execution\n")  # Keycloak compares the whole subject
        self.assertIn("URI:spiffe://security.example.internal/workload/backend", workload)
        self.assertNotIn("Server Authentication", workload)
        self.assertRegex(self.x509(pki / "nats-clients/nats_outbox.crt", "-subject", "-nameopt", "RFC2253"), "CN=nats_outbox,O=booeluo-local")
        self.assertEqual((pki / "security/keycloak-db.der").stat().st_mode & 0o777, 0o600)

    def test_direct_ingestion_client_cert_has_rails_san(self):
        cfg = self.load({"services": {"core": {"direct_ingestion": True}}})
        init_pki(cfg)
        cert = self.x509(cfg.paths.pki_dir / "core/ingestion-client.crt", "-ext", "subjectAltName,extendedKeyUsage")
        self.assertIn("DNS:rails.core.internal", cert)
        self.assertIn("TLS Web Client Authentication", cert)
        self.assertNotIn("Server Authentication", cert)

    def test_reissues_only_what_changed(self):
        cfg = self.load()
        init_pki(cfg)
        self.assertEqual(init_pki(cfg)["issued"], [])
        changed = init_pki(self.load({"services": {"core": {"allowed_hosts": ["core.example.com"]}}}))
        self.assertEqual(changed["issued"], ["core/server"])
        # leaf_days shorter than a third of the new lifetime counts as close to expiry; the operator
        # certificate is stored inside OpenBao and must stay.
        short = self.load({"pki": {"leaf_days": 1}, "services": {"core": {"allowed_hosts": ["core.example.com"]}}})
        shutil.rmtree(short.paths.pki_dir)
        init_pki(short)
        renewed = init_pki(self.load({"services": {"core": {"allowed_hosts": ["core.example.com"]}}}))
        self.assertIn("backend/workload", renewed["issued"])
        self.assertEqual(renewed["reused"], ["security/operator"])

    def test_ca_is_never_replaced_silently(self):
        cfg = self.load()
        init_pki(cfg)
        key = cfg.paths.pki_dir / "ca/root.key"
        before = key.read_bytes()
        (cfg.paths.pki_dir / "ca/root.crt").unlink()
        with self.assertRaisesRegex(PKIError, "partial CA state"):
            init_pki(cfg)
        self.assertEqual(key.read_bytes(), before)

    def test_lost_ca_is_not_replaced_while_openbao_trusts_it(self):
        cfg = self.load()
        raft = cfg.paths.data_dir / "security/openbao/raft"
        raft.mkdir(parents=True)
        (raft / "vault.db").touch()
        with self.assertRaisesRegex(PKIError, "already trusts one"):
            init_pki(cfg)
        self.assertFalse((cfg.paths.pki_dir / "ca/root.key").exists())
        self.assertTrue(init_pki(cfg, force=True)["issued"])

    def test_leftover_lock_file_is_not_openbao_data(self):
        cfg = self.load()
        unseal = cfg.paths.data_dir / "security/openbao/unseal"
        unseal.mkdir(parents=True)
        (unseal / ".lock").touch()
        self.assertTrue(init_pki(cfg)["issued"])

    def test_interrupted_renewal_is_repaired(self):
        cfg = self.load()
        init_pki(cfg)
        pki = cfg.paths.pki_dir
        shutil.copyfile(pki / "core/server.key", pki / "backend/workload.key")
        self.assertEqual(init_pki(cfg)["issued"], ["backend/workload"])

    def test_leaf_never_outlives_the_ca(self):
        cfg = self.load({"pki": {"ca_days": 30}})
        init_pki(cfg)
        self.assertLessEqual(days_left(cfg.paths.pki_dir / "core/server.crt"), days_left(cfg.paths.pki_dir / "ca.crt"))
        self.assertEqual(init_pki(cfg)["issued"], [])

    def test_external_provider_lists_missing_files(self):
        cfg = self.load({"pki": {"provider": "external"}})
        with self.assertRaisesRegex(PKIError, r"backend/workload\.key"):
            init_pki(cfg)
        self.assertFalse(cfg.paths.pki_dir.exists())


class TestStaging(PlatformCase):
    def test_each_container_gets_only_its_own_material(self):
        cfg = self.load(merge(HTTPS, {"services": {"core": {"direct_ingestion": True}}}))
        stage(cfg, volume_exists=fresh)
        rt = cfg.paths.runtime_dir
        files = {str(p.relative_to(rt)) for p in rt.rglob("*") if p.is_file()}
        self.assertFalse([f for f in files if "root.key" in f])
        self.assertTrue(all((rt / f).stat().st_mode & 0o777 == 0o600 for f in files))
        self.assertEqual({f for f in files if f.startswith("backend/nats/")}, {
            f"backend/nats/{cn}/tls.{s}" for s in ("crt", "key")
            for cn in ("nats_provision", "nats_outbox", "nats_coordinator", "nats_worker_embedding")})
        self.assertIn("core_runtime@core-db", (rt / "core/app/core_database_url").read_text(encoding="utf-8"))
        self.assertIn("core_migrator@core-db", (rt / "core/migrator/core_database_url").read_text(encoding="utf-8"))
        self.assertTrue((rt / "core/app/scan").is_dir())
        stamps = {f: (rt / f).stat().st_mtime_ns for f in files}
        stage(cfg, volume_exists=existing)
        self.assertEqual(stamps, {f: (rt / f).stat().st_mtime_ns for f in files}, "restaging must not touch unchanged files")

    def test_tokens_are_split_between_containers(self):
        env = self.tmp / ".env"
        env.write_text("CF_API_TOKEN=dns-token\nTUNNEL_TOKEN=tunnel-token\n", encoding="utf-8")
        env.chmod(0o600)
        cfg = self.load(merge(CF_DNS, {"edge": TUNNEL["edge"]}))
        stage(cfg, volume_exists=fresh)
        rt = cfg.paths.runtime_dir
        self.assertEqual((rt / "ingress/dns/token").read_text(encoding="utf-8"), "dns-token")
        self.assertEqual((rt / "cloudflared/token").read_text(encoding="utf-8"), "tunnel-token")

    def test_provider_keys_reach_only_api_and_workers(self):
        cfg = self.load()
        ensure_secrets(cfg, volume_exists=fresh)
        extra = cfg.paths.secrets_dir / "backend"
        extra.mkdir(mode=0o700)
        (extra / "provider_key").write_text("k", encoding="utf-8")
        (extra / "provider_key").chmod(0o600)
        stage(cfg, volume_exists=fresh)
        rt = cfg.paths.runtime_dir / "backend"
        self.assertFalse((rt / "secrets/provider_key").exists())
        self.assertTrue((rt / "overlay-secrets/provider_key").is_file())
        units = self.render()
        self.assertIn("/backend/secrets:/run/secrets", units["booeluo-backend-outbox.container"])
        self.assertIn("/backend/overlay-secrets:/run/secrets", units["booeluo-backend-api.container"])


class TestDelegation(PlatformCase):
    def delegated(self, **extra):
        return self.load({"services": {"security": {"repo_dir": str(self.tmp / "security-repo"), **extra}}})

    def test_preflight_names_what_is_missing(self):
        text = "\n".join(security.preflight(self.delegated()))
        self.assertIn("booeluo-security not found", text)
        self.assertIn("no GPG key yet", text)
        self.assertIn("neither to let Booeluo manage", "\n".join(security.preflight(self.delegated(gpg_recipient="A" * 40))))
        home = self.tmp / "gpg"
        home.mkdir(mode=0o700)
        text = "\n".join(security.preflight(self.delegated(
            gpg_home=str(home), gpg_recipient="A" * 40, gpg_passphrase_file=str(self.tmp / "absent"), gpg_require_tmpfs=False)))
        self.assertIn("tmpfs is empty after a reboot", text)

    def test_child_environment(self):
        old = dict(os.environ)
        self.addCleanup(lambda: (os.environ.clear(), os.environ.update(old)))
        os.environ.update({"SECURITY_VAULT_URL": "https://attacker.example", "DOCKER_HOST": "unix:///x"})
        cfg = self.delegated()
        security.config_path(cfg).parent.mkdir(parents=True)
        security.config_path(cfg).touch()
        env = security._environment(cfg)
        self.assertEqual({k for k in env if k.startswith("SECURITY_")},
                         {"SECURITY_CONFIG", "SECURITY_RECONCILE_PROVIDER_PATHS"})
        self.assertEqual(env["SECURITY_RECONCILE_PROVIDER_PATHS"], "1")
        self.assertNotIn("DOCKER_HOST", env)
        self.assertEqual(env["PYTHONDONTWRITEBYTECODE"], "1")


class TestLifecycle(PlatformCase):
    def test_down_never_touches_external_instances_and_up_never_migrates(self):
        calls = []

        def run(cmd, **_kwargs):
            calls.append(" ".join(cmd))
            return subprocess.CompletedProcess(cmd, 0, "active", "")

        cfg = self.load(example="templates/examples/booeluo.external-infra.yaml.example")
        result = lifecycle.down(cfg, run=run)
        self.assertFalse([c for c in calls if "-pg-" in c or "-nats-" in c])
        self.assertEqual(result["stopped"][0], "booeluo-caddy")
        self.assertNotIn("migrate(", inspect.getsource(lifecycle.up))

    def test_units_of_disabled_modules_are_stopped(self):
        calls = []

        def run(cmd, **_kwargs):
            calls.append(" ".join(cmd))
            return subprocess.CompletedProcess(cmd, 0, "", "")

        cfg = self.load()
        lifecycle.render_all(cfg)
        lifecycle.install_quadlets(cfg, run=run)
        smaller = self.load({"services": {"backend": {"workers": []}}})
        self.assertIn("booeluo-backend-worker-embedding", lifecycle._orphans(smaller, set(lifecycle.build_plan(smaller)["services"])))
        lifecycle.render_all(smaller)
        calls.clear()
        lifecycle.install_quadlets(smaller, run=run)
        self.assertEqual(calls, ["systemctl --user stop booeluo-backend-worker-embedding.service", "systemctl --user daemon-reload"])

    def test_install_refuses_edited_units(self):
        cfg = self.load()
        lifecycle.render_all(cfg)
        unit = cfg.paths.rendered_dir / "quadlet/booeluo-core-app.container"
        unit.write_text(unit.read_text(encoding="utf-8").replace("ReadOnly=true\n", ""), encoding="utf-8")
        with self.assertRaisesRegex(RuntimeError, "ReadOnly=true required"):
            lifecycle.install_quadlets(cfg)

    def test_render_keeps_unchanged_files_and_removes_leftovers(self):
        cfg = self.load()
        lifecycle.render_all(cfg)
        path = cfg.paths.rendered_dir / "configs/core/core.env"
        before = path.stat()
        leftover = cfg.paths.rendered_dir / "quadlet/old.container"
        leftover.write_text("x", encoding="utf-8")
        lifecycle.render_all(cfg)
        self.assertEqual((path.stat().st_ino, path.stat().st_mtime_ns), (before.st_ino, before.st_mtime_ns))
        self.assertFalse(leftover.exists())


if __name__ == "__main__":
    unittest.main()
