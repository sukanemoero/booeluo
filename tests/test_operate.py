import io
import os
import json
import shutil
import socket
import subprocess
import sys
import unittest
from unittest import mock

from support import CF_DNS, ROOT, PlatformCase, merge

from booeluo import lifecycle, operate, security
from booeluo.constants import DEFAULT_RELEASE
from booeluo.schema import load_and_validate_config
from booeluo.yaml_lite import load_config_file


def quiet(cmd, **_kwargs):
    """Podman and systemd that know nothing."""
    return subprocess.CompletedProcess(cmd, 1 if "inspect" in cmd or "exists" in cmd else 0, "", "")


class OperateCase(PlatformCase):
    def setUp(self) -> None:
        super().setUp()
        for target in ("booeluo.operate._default_run", "booeluo.lifecycle._default_run"):
            patcher = mock.patch(target, side_effect=quiet)
            patcher.start()
            self.addCleanup(patcher.stop)
        patcher = mock.patch("booeluo.operate.podman_volume_exists", return_value=False)
        self.volume_exists = patcher.start()
        self.addCleanup(patcher.stop)

    def free_ports(self, extra=None):
        """Ports that are free now, so that a platform running on this host does not matter."""
        with socket.socket() as probe:
            probe.bind(("127.0.0.1", 0))
            free = probe.getsockname()[1]
        cfg = self.load(extra)
        cfg.ports = {free: "core"}
        return cfg


class TestFirstConfiguration(OperateCase):
    def test_created_once_and_valid(self):
        path = self.tmp / "new.yaml"
        with mock.patch("booeluo.operate.on_dev_branch", return_value=False):
            self.assertTrue(operate.create_config(path, ROOT))
        self.assertEqual(path.stat().st_mode & 0o777, 0o600)
        cfg = load_and_validate_config(path, ROOT)
        self.assertEqual(cfg.frontend_origin, "https://127.0.0.1:8443")
        self.assertTrue(security.managed_gpg(cfg) and security.managed_repo(cfg))
        path.write_text("mine", encoding="utf-8")
        self.assertFalse(operate.create_config(path, ROOT))
        self.assertEqual(path.read_text(encoding="utf-8"), "mine")

    def test_new_config_follows_the_branch(self):
        repo = self.tmp / "clone"
        repo.mkdir()
        (repo / "booeluo.yaml.example").write_text((ROOT / "booeluo.yaml.example").read_text(encoding="utf-8"), encoding="utf-8")
        subprocess.run(["git", "init", "--quiet", str(repo)], check=True)
        for branch, channel, release in (("main", "stable", DEFAULT_RELEASE), ("dev", "dev", "dev")):
            subprocess.run(["git", "-C", str(repo), "symbolic-ref", "HEAD", f"refs/heads/{branch}"], check=True)
            path = self.tmp / f"{branch}.yaml"
            self.assertTrue(operate.create_config(path, repo))
            platform = load_config_file(path)["platform"]
            self.assertEqual((platform["channel"], platform["release"]), (channel, release))


class TestConflicts(OperateCase):
    def test_clean_host(self):
        self.assertEqual(operate.conflicts(self.free_ports()), [])

    def test_foreign_port(self):
        cfg = self.free_ports()
        with socket.socket() as other:
            other.bind(("127.0.0.1", next(iter(cfg.ports))))
            other.listen()
            self.assertIn("is used by another program", operate.conflicts(cfg)[0])

    def test_foreign_units_and_missing_image(self):
        cfg = self.free_ports(CF_DNS)
        lifecycle._quadlet_dest(cfg).mkdir(parents=True)
        text = "\n".join(operate.conflicts(cfg))
        self.assertIn("was not installed by this platform", text)
        self.assertIn("make build-caddy", text)

    def test_all_lost_keys_are_reported_together_and_nothing_is_written(self):
        cfg = self.free_ports()
        unseal = cfg.paths.data_dir / "security/openbao/unseal"
        unseal.mkdir(parents=True)
        (unseal / "share-1.gpg").touch()
        with mock.patch("booeluo.operate.check_secrets", side_effect=lambda c, **_: ([], ["jetstream.key is missing"])):
            text = "\n".join([*lifecycle.preflight(cfg, will_prepare=True), *operate.conflicts(cfg)])
        for part in ("GPG key is not in", "already trusts one", "jetstream.key is missing"):
            self.assertIn(part, text)
        self.assertFalse(security.gpg_dir(cfg).exists() or cfg.paths.pki_dir.exists() or cfg.paths.secrets_dir.exists())
        with self.assertRaisesRegex(security.SecurityError, "Put backup.asc and passphrase back"):
            security.ensure_gpg(cfg)

    def test_postgres_major_change_over_data(self):
        cfg = self.free_ports({"infrastructure": {"postgres": {"instances": {"core": {"version": "17"}}}}})
        cfg.paths.data_dir.mkdir(parents=True)
        operate._state_file(cfg).write_text(json.dumps({"postgres": {"core": "18"}}), encoding="utf-8")
        self.volume_exists.return_value = True
        self.assertIn("holds data of version 18", "\n".join(operate.conflicts(cfg)))


class TestSync(OperateCase):
    def test_needs_an_installation(self):
        with self.assertRaisesRegex(RuntimeError, "run `make install`"):
            operate.apply(self.load(), first=False)

    def test_changes_are_listed_without_writing(self):
        cfg = self.load()
        lifecycle.render_all(cfg)
        self.assertEqual([line for line in operate.changes(cfg) if not line.startswith("+ image ")], [])
        changed = self.load({"services": {"backend": {"workers": [], "rate_limit_rpm": 5}}})
        self.assertEqual(
            [line for line in operate.changes(changed) if not line.startswith("+ image ")],
            [
                "- quadlet/booeluo-backend-worker-embedding.container",
                "~ configs/backend/api.yaml",
                "~ configs/backend/booeluo.yaml",
                "~ configs/backend/migrate.yaml",
                "~ configs/frontend/frontend.env",
            ],
        )
        self.assertEqual([line for line in operate.changes(cfg) if not line.startswith("+ image ")], [])


class TestSecurityProviderPolicy(PlatformCase):
    def test_explicit_namespace_enables_only_managed_path_migration(self):
        for paths, enabled in ((["providers/+"], True), (["providers/default"], False),
                               (["providers/another"], False)):
            with self.subTest(paths=paths):
                cfg = self.load({"services": {"security": {"provider_secret_paths": paths}}})
                with mock.patch.dict(os.environ, {"SECURITY_RECONCILE_PROVIDER_PATHS": "inherited"}):
                    env = security._environment(cfg)
                self.assertEqual(env.get("SECURITY_RECONCILE_PROVIDER_PATHS"), "1" if enabled else None)
                self.assertEqual(cfg.services["security"]["provider_secret_paths"], paths)


class TestMigrationNetworks(PlatformCase):
    def test_direct_migration_starts_required_networks_before_podman(self):
        cfg = self.load()
        internal = cfg.platform["network_name"]
        egress = f"{cfg.platform['name']}-egress"
        dest = lifecycle._quadlet_dest(cfg)
        dest.mkdir(parents=True)
        for net in (internal, egress):
            (dest / f"{net}.network").write_text(f"[Network]\nNetworkName={net}\n", encoding="utf-8")
        for use_egress, stale in ((False, False), (True, False), (True, True)):
            with self.subTest(egress=use_egress, stale=stale):
                present = {internal}
                active = {f"{internal}-network.service"}
                if stale:
                    active.add(f"{egress}-network.service")
                calls = []

                def run(cmd, *, check=True, **kwargs):
                    calls.append(cmd)
                    code, stdout = 0, ""
                    if cmd[:3] == ["podman", "network", "exists"]:
                        code = int(cmd[3] not in present)
                    elif cmd[:2] == ["podman", "inspect"]:
                        code = 1
                    elif cmd[:3] == ["systemctl", "--user", "is-active"]:
                        stdout = "active" if cmd[3] in active else "inactive"
                    elif cmd[:3] == ["systemctl", "--user", "stop"]:
                        active.discard(cmd[3])
                    elif cmd[:3] == ["systemctl", "--user", "start"]:
                        active.add(cmd[3])
                        present.add(cmd[3].removesuffix("-network.service"))
                    elif cmd[:2] == ["podman", "run"]:
                        expected = [internal, egress] if use_egress else [internal]
                        self.assertTrue(set(expected) <= present)
                        self.assertIn("--network=" + ",".join(expected), cmd)
                        self.assertTrue(all(["systemctl", "--user", "start", f"{net}-network.service"] in calls for net in expected))
                    if check and code:
                        raise RuntimeError("required network does not exist")
                    return subprocess.CompletedProcess(cmd, code, stdout, "")

                with mock.patch.object(security, "installed_dir", return_value=self.tmp / "security-units"):
                    lifecycle._oneshot(cfg, "fixture/image:dev", [], [], run, egress=use_egress)
                self.assertEqual(calls[-1][:2], ["podman", "run"])
                self.assertEqual(["systemctl", "--user", "start", f"{egress}-network.service"] in calls, use_egress)
                if stale:
                    self.assertLess(calls.index(["systemctl", "--user", "stop", f"{egress}-network.service"]),
                                    calls.index(["systemctl", "--user", "start", f"{egress}-network.service"]))

    def test_missing_network_fails_before_starting_migration(self):
        cfg = self.load()
        calls = []

        def run(cmd, *, check=True, **kwargs):
            calls.append(cmd)
            if cmd[:3] == ["podman", "network", "exists"]:
                if check:
                    raise RuntimeError("required network does not exist")
                return subprocess.CompletedProcess(cmd, 1, "", "")
            return subprocess.CompletedProcess(cmd, 0 if cmd[:2] == ["systemctl", "--user"] else 1, "", "")

        with mock.patch.object(security, "installed_dir", return_value=self.tmp / "security-units"):
            with self.assertRaisesRegex(RuntimeError, "required network"):
                lifecycle._oneshot(cfg, "fixture/image:dev", [], [], run, egress=True)
        self.assertFalse(any(cmd[:2] == ["podman", "run"] for cmd in calls))


class TestAutostart(OperateCase):
    def test_only_when_the_key_survives_a_reboot(self):
        cfg = self.load()
        operate.autostart(cfg)
        unit = operate._autostart_unit(cfg)
        self.assertIn(f'"{cfg.source_path}" "up"', unit.read_text(encoding="utf-8"))
        operate.autostart(self.load({"services": {"security": {"gpg_home": "/run/x", "gpg_recipient": "A" * 40}}}))
        self.assertFalse(unit.exists())
        operate.autostart(self.load({"platform": {"autostart": False}}))
        self.assertFalse(unit.exists())


class TestUninstall(OperateCase):
    def test_purge_needs_the_exact_name(self):
        cfg = self.load()
        cfg.paths.secrets_dir.mkdir(parents=True)
        for answer in ("", "yes\n", "Booeluo\n"):
            with mock.patch("sys.stdin", io.StringIO(answer)), self.assertRaisesRegex(RuntimeError, "cancelled"):
                operate.uninstall(cfg, purge=True)
        self.assertTrue(cfg.paths.secrets_dir.is_dir())

    def test_data_and_backups_survive(self):
        cfg = self.load()
        for folder in (cfg.paths.secrets_dir, cfg.paths.data_dir / "backups"):
            folder.mkdir(parents=True)
        operate.uninstall(cfg, purge=False)
        self.assertTrue(cfg.paths.secrets_dir.is_dir())
        with mock.patch("sys.stdin", io.StringIO("booeluo\n")):
            operate.uninstall(cfg, purge=True)
        self.assertFalse(cfg.paths.secrets_dir.exists())
        self.assertTrue((cfg.paths.data_dir / "backups").is_dir())


@unittest.skipUnless(shutil.which("gpg"), "needs gpg")
class TestManagedGpg(PlatformCase):
    def test_created_once_with_encryption_and_export(self):
        cfg = self.load()
        self.addCleanup(subprocess.run, ["gpgconf", "--homedir", str(security.gpg_dir(cfg) / "home"), "--kill", "all"], check=False)
        self.assertTrue(security.ensure_gpg(cfg))
        base = security.gpg_dir(cfg)
        for name in ("passphrase", "fingerprint", "backup.asc"):
            self.assertEqual((base / name).stat().st_mode & 0o777, 0o600)
        self.assertIn("PRIVATE KEY", (base / "backup.asc").read_text(encoding="utf-8"))
        before = (base / "fingerprint").read_text(encoding="utf-8")
        self.assertFalse(security.ensure_gpg(cfg))
        self.assertEqual(before, (base / "fingerprint").read_text(encoding="utf-8"))
        self.assertFalse([p for p in security.preflight(cfg, will_prepare=True) if "GPG" in p])

        # Lost folder, old agent still running: the two backed up files are enough.
        base.rename(base.with_name("away"))
        base.mkdir(mode=0o700)
        for name in ("backup.asc", "passphrase"):
            shutil.copy2(base.with_name("away") / name, base / name)
        self.assertTrue(security.ensure_gpg(cfg))
        self.assertEqual(before, (base / "fingerprint").read_text(encoding="utf-8"))
        self.assertFalse([p for p in security.preflight(cfg) if "GPG" in p or "gpg" in p])
        secret = subprocess.run(["gpg", "--homedir", str(base / "home"), "--batch", "--pinentry-mode", "loopback", "--passphrase-file",
                                 str(base / "passphrase"), "--export-secret-keys"], capture_output=True, check=False)
        self.assertTrue(secret.returncode == 0 and secret.stdout)


class TestBootstrapApplication(OperateCase):
    def test_bootstrap_idempotent_after_active(self):
        cfg = self.load()
        secret_path = cfg.paths.secrets_dir / "keycloak-realm-sync-client.secret"
        secret_path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        secret_path.write_text("dummy-sync-secret\n", encoding="utf-8")
        secret_path.chmod(0o600)
        calls = []

        def fake_run(argv, **kwargs):
            calls.append(list(argv))
            if "provision-admin" in argv:
                return subprocess.CompletedProcess(argv, 0, stdout='{"subject":"11111111-2222-3333-4444-555555555555","created":true}\n', stderr="")
            if "core:account:provision_admin" in argv:
                return subprocess.CompletedProcess(argv, 0, stdout="user_id=1 state=active\n", stderr="")
            raise AssertionError(f"unexpected command: {argv}")

        first = operate.bootstrap_application(cfg, run=fake_run)
        self.assertEqual(first["state"], "active")
        self.assertEqual(len(calls), 2)
        at = calls[1].index("booeluo-core-app")  # the ContainerName of the rendered unit
        self.assertEqual(calls[1][at + 1:at + 3], ["/app/script/core/runtime", "bundle"])
        # Repeat run must NOT re-invoke Keycloak or Core!
        second = operate.bootstrap_application(cfg, run=fake_run)
        self.assertEqual(second["state"], "active")
        self.assertEqual(len(calls), 2)


class TestDefaultRunEnv(unittest.TestCase):
    def test_default_run_accepts_env(self):
        proc = lifecycle._default_run(
            [sys.executable, "-c", "import os; print(os.environ['BOOELUO_TEST_ENV'])"],
            env={"BOOELUO_TEST_ENV": "env-passed-ok"},
        )
        self.assertEqual(proc.stdout.strip(), "env-passed-ok")


if __name__ == "__main__":
    unittest.main()
