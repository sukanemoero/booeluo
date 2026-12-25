from support import PlatformCase

from booeluo.lifecycle import render_all
from booeluo.verify import verify_rendered_dir


class TestAudit(PlatformCase):
    """Each weakening of a rendered file must be reported."""

    def test_catches_regressions(self):
        cfg = self.load({"services": {"core": {"direct_ingestion": True}}})
        render_all(cfg)
        out = cfg.paths.rendered_dir
        self.assertEqual(verify_rendered_dir(out), [])
        core, pg, scan = (f"quadlet/booeluo-{n}.container" for n in ("core-app", "pg-core", "core-scan"))
        hba, nats = "configs/postgres-core/pg_hba.conf", "configs/nats-default/nats-server.conf"
        cases = [
            (core, "ReadOnly=true\n", ""),
            (core, "DropCapability=ALL\n", ""),
            (core, "NoNewPrivileges=true\n", ""),
            (core, "User=1000:1000", "User=0:0"),
            (core, "PublishPort=127.0.0.1:", "PublishPort=0.0.0.0:"),
            (core, "PodmanArgs=", "PodmanArgs=--privileged "),
            (core, "PodmanArgs=", "PodmanArgs=--cap-add=ALL "),
            (core, "Environment=CORE_RUNTIME_STRICT=1", "EnvironmentFile=/run/user/1000/token.env"),
            (core, "Network=booeluo-internal.network", "Network=host"),
            (core, "Network=booeluo-internal.network", "Network=bridge"),
            (core, "Pull=never", "Pull=always"),
            (core, "Environment=CORE_RUNTIME_STRICT=1", "Environment=DB_PASSWORD=hunter2"),
            (core, "/core/app:/run/core", "/ca/root.key:/run/core"),
            (core, "Tmpfs=/tmp:", "Volume=/run/user/1000/podman/podman.sock:/s\nTmpfs=/tmp:"),
            (pg, ":/var/lib/postgresql:rw", ":/data:rw"),
            (scan, "Network=none", "Network=booeluo-internal.network"),
            (hba, "hostnossl all  all  all  reject", ""),
            (hba, "hostssl", "host"),
            (hba, "cert map=booeluo", "trust"),
            (nats, "verify_and_map: true", "verify: true"),
            (nats, "cipher: aes", ""),
            (nats, "http: 127.0.0.1:8222", "http: 0.0.0.0:8222"),
            (nats, '"$JS.API.STREAM.INFO.IMAGEGRAPH_JOBS"', '"$JS.API.>"'),
        ]
        for rel, old, new in cases:
            path = out / rel
            original = path.read_text(encoding="utf-8")
            with self.subTest(file=rel, change=f"{old!r} -> {new!r}"):
                self.assertIn(old, original)
                path.write_text(original.replace(old, new), encoding="utf-8")
                self.assertTrue(verify_rendered_dir(out))
            path.write_text(original, encoding="utf-8")
