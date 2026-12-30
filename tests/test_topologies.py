import json
import unittest

from support import CF_DNS, HTTPS, KUMA, NO_CADDY, PIN, ROOT, TUNNEL, PlatformCase, merge

from booeluo.constants import BACKEND_CORE_ROLES
from booeluo.lifecycle import build_plan
from booeluo.lockfile import LockfileError, load_lockfile
from booeluo.render_services import backend_config
from booeluo.schema import ConfigError

EXAMPLES = ROOT / "templates/examples"


class TestTopologies(PlatformCase):
    def rejected(self, message: str, extra: dict, **kwargs) -> None:
        with self.assertRaisesRegex(ConfigError, message):
            self.load(extra, **kwargs)

    # --- default: http Caddy, delegated Security ---

    def test_default(self):
        files = self.render()
        caddy = files["caddy/Caddyfile"]
        self.assertIn("http://:8080 {", caddy)
        self.assertIn("admin off", caddy)
        self.assertNotIn("tls", caddy.replace("tls_", ""))
        self.assertIn("PublishPort=127.0.0.1:8080:8080", files["booeluo-caddy.container"])
        # Security owns its own units.
        self.assertFalse([f for f in files if "keycloak" in f or "openbao" in f or "security" in f])
        self.assertFalse([f for f in files if "cloudflared" in f or "kuma" in f or "egress" in f])
        self.assertIn("Internal=true", files["booeluo-internal.network"])
        env = files["frontend/frontend.env"]
        for key in ("AUTH", "TOKEN", "JWKS"):  # all three, or the BFF falls back to discovery
            self.assertIn(f"BOOELUO_SECURITY_{key}_URL=", env)
        self.assertIn("BOOELUO_SECURITY_ISSUER=https://127.0.0.1:18443/realms/booeluo\n", env)
        self.assertTrue(any("tls_mode=http" in w for w in self.load().warnings))

    def test_every_unit_is_hardened_and_starts_only_through_make_up(self):
        for name, text in self.render(CF_DNS).items():
            if name.endswith(".container"):
                for line in ("ReadOnly=true", "DropCapability=ALL", "NoNewPrivileges=true", "Pull=never"):
                    self.assertIn(line + "\n", text, name)
            if name.endswith((".container", ".network", ".volume")):
                self.assertIn("[Quadlet]\nDefaultDependencies=false\n", text, name)
                self.assertNotIn("[Install]", text, name)

    # --- Caddy ---

    def test_internal_ca(self):
        files = self.render(HTTPS)
        self.assertIn("https://:8443 {", files["caddy/Caddyfile"])
        self.assertIn("tls /run/caddy-tls/server.crt /run/caddy-tls/server.key", files["caddy/Caddyfile"])
        self.assertNotIn("/ca.crt {", files["caddy/Caddyfile"])

    def test_cf_dns(self):
        files = self.render(CF_DNS)
        unit = files["booeluo-caddy.container"]
        self.assertIn("dns cloudflare {file./run/caddy-dns/token}", files["caddy/Caddyfile"])
        self.assertIn(f"Image={PIN}\n", unit)
        self.assertIn("Volume=booeluo-caddy-data.volume:/data:rw,U", unit)
        self.assertIn("/ingress/dns:/run/caddy-dns:ro", unit)
        self.assertNotIn("EnvironmentFile", unit)
        self.assertIn("Network=booeluo-egress.network", unit)
        self.assertNotIn("Internal=true", files["booeluo-egress.network"])
        self.assertNotIn("egress", files["booeluo-core-app.container"])

    def test_cf_dns_fails_closed(self):
        self.rejected("build-caddy", merge(CF_DNS, {"ingress": {"caddy_image_override": ""}}))
        self.rejected("pinned by digest", merge(CF_DNS, {"ingress": {"caddy_image_override": "localhost/caddy:latest"}}))
        self.rejected("not an IP address", merge(CF_DNS, {"ingress": {"public_origin": "https://192.0.2.1"}}))

    def test_idle_and_disabled(self):
        idle = self.render({"ingress": {"mode": "idle"}, "services": {"frontend": {"listen_mode": "https"}}})
        self.assertIn("503", idle["caddy/Caddyfile"])
        self.assertNotIn("reverse_proxy", idle["caddy/Caddyfile"])
        files = self.render(NO_CADDY)
        self.assertNotIn("booeluo-caddy.container", files)
        self.assertNotIn("caddy/Caddyfile", files)  # removed on re-render into the same directory
        self.assertIn("PublishPort=127.0.0.1:18446:18446", files["booeluo-frontend.container"])
        self.assertIn("BOOELUO_PUBLIC_ORIGIN=https://127.0.0.1:18446\n", files["frontend/frontend.env"])
        self.rejected("listen_mode must be https", {"ingress": {"mode": "disabled"}})

    def test_oidc_proxy_exposes_only_our_realm(self):
        files = self.render(merge(HTTPS, {"ingress": {"oidc_proxy": True}}))
        self.assertIn("@oidc path /realms/booeluo/* /resources/*", files["caddy/Caddyfile"])
        self.assertIn("header @app {", files["caddy/Caddyfile"])
        self.assertIn("BOOELUO_SECURITY_ISSUER=https://127.0.0.1:8443/realms/booeluo\n", files["frontend/frontend.env"])
        self.assertIn("issuer: https://127.0.0.1:8443/realms/booeluo\n", files["backend/booeluo.yaml"])
        self.rejected("oidc_proxy needs", {"ingress": {"oidc_proxy": True}})

    def test_origin_and_proxy_trust(self):
        self.rejected("only for loopback", {"ingress": {"public_origin": "http://booeluo.example.com"}})
        self.rejected("must use https", {"ingress": {"tls_mode": "internal_ca"}})
        self.rejected("not trust every address", {"ingress": {"cloudflare": {"behind_proxy": True, "trusted_proxies": ["0.0.0.0/0"]}}})
        self.rejected("set together", {"ingress": {"cloudflare": {"behind_proxy": True}}})
        self.assertIn("trusted_proxies static 192.0.2.0/24", self.render(
            {"ingress": {"cloudflare": {"behind_proxy": True, "trusted_proxies": ["192.0.2.0/24"]}}})["caddy/Caddyfile"])

    # --- cloudflared and Kuma ---

    def test_cloudflared(self):
        for base in (TUNNEL, merge(CF_DNS, {"edge": TUNNEL["edge"]})):
            unit = self.render(base)["booeluo-cloudflared.container"]
            self.assertIn("Exec=tunnel --no-autoupdate run --token-file /run/cloudflared/token\n", unit)
            self.assertNotIn("EnvironmentFile", unit)
            self.assertNotIn("PublishPort", unit)
        self.rejected("image_digest", merge(TUNNEL, {"edge": {"cloudflared": {"image_digest": ""}}}))
        self.rejected("https:// hostname", {"edge": TUNNEL["edge"]})
        self.rejected("needs ingress", merge(NO_CADDY, {"edge": TUNNEL["edge"]}))

    def test_kuma_is_a_marked_skeleton(self):
        files = self.render(KUMA)
        for name in ("booeluo-kuma-dp.container", "mesh/dataplane.yaml"):
            self.assertIn("STATUS: UNQUALIFIED", files[name].splitlines()[0])
        self.assertIn("proxy_url: http://booeluo-kuma-dp:15080", files["backend/booeluo.yaml"])
        self.assertTrue(any("UNQUALIFIED" in w for w in self.load(KUMA).warnings))
        self.rejected("kuma_image_digest", merge(KUMA, {"mesh": {"kuma_image_digest": ""}}))
        self.rejected("transport_mode=explicit_proxy", {"mesh": KUMA["mesh"]})
        self.rejected("transparent", {"mesh": {"mode": "transparent"}})

    # --- infrastructure ---

    def test_postgres_cert_and_scram(self):
        files = self.render()
        self.assertIn("hostssl booeluo_core core_runtime 0.0.0.0/0 cert map=booeluo", files["postgres-core/pg_hba.conf"])
        self.assertIn("hostssl booeluo_processing booeluo_app 0.0.0.0/0 scram-sha-256", files["postgres-processing/pg_hba.conf"])
        self.assertIn("password_file: /run/secrets/postgres_password", files["backend/booeluo.yaml"])
        self.assertIn("password_file: /run/migrator/postgres_password", files["backend/migrate.yaml"])
        self.assertIn("user: booeluo_migrator", files["backend/migrate.yaml"])
        for name, text in files.items():
            if name.endswith("pg_hba.conf"):
                self.assertIn("hostnossl all  all  all  reject", text)
        cert = self.render({"infrastructure": {"postgres": {"instances": {"processing": {"auth_mode": "cert"}}}}})
        self.assertIn("sslcert: /run/tls/db-client.crt", cert["backend/booeluo.yaml"])
        self.assertNotIn("password_file", cert["backend/booeluo.yaml"])
        self.rejected("only auth_mode=cert", {"infrastructure": {"postgres": {"instances": {"core": {"auth_mode": "scram"}}}}})

    def test_shared_database(self):
        files = self.render(example="templates/examples/booeluo.shared-pg.yaml.example")
        self.assertEqual([f for f in files if f.endswith(".container") and "-pg-" in f], ["booeluo-pg-shared.container"])
        self.assertIn("hostssl keycloak keycloak 0.0.0.0/0 cert map=booeluo", files["postgres-shared/pg_hba.conf"])

    def test_external_infrastructure_gets_no_units(self):
        name = "templates/examples/booeluo.external-infra.yaml.example"
        files = self.render(example=name)
        self.assertFalse([f for f in files if "-pg-" in f or "-nats-" in f or f.endswith(".volume")])
        self.assertIn("url: tls://nats.example.com:4222", files["backend/booeluo.yaml"])
        plan = build_plan(self.load(example=name))
        self.assertEqual(plan["infrastructure"], [])
        self.assertEqual(plan["external_postgres_excluded"], ["core", "processing"])

    def test_extra_nats_binding(self):
        extra = {
            "infrastructure": {"nats": {"instances": {"ai": {"port": 14223}}}},
            "services": {"backend": {"extra_nats_bindings": {"ai": {"instance": "ai", "steps": ["embed_image"]}}}},
        }
        self.assertIn("\nnats_backends:\n  ai:\n", self.render(extra)["backend/booeluo.yaml"])
        extra["services"]["backend"]["extra_nats_bindings"]["ai"]["steps"] = []
        self.rejected("steps must list", extra)

    def test_direct_ingestion_is_isolated(self):
        files = self.render({"services": {"core": {"direct_ingestion": True}}})
        for role in ("clamd", "scan", "decode"):
            self.assertIn("Network=none\n", files[f"booeluo-core-{role}.container"])
        self.assertIn("/core/app/scan:/run/worker:rw,z", files["booeluo-core-scan.container"])

    def test_upload_limits_reach_all_ingestion_stages(self):
        for limit in (1048576, 16777216, 33554433, 67108864):
            with self.subTest(limit=limit):
                files = self.render({"services": {
                    "core": {"max_upload_bytes": limit},
                    "backend": {"workers": ["worker-embedding", "worker-vision"]},
                }})
                variable = f"CORE_MAX_UPLOAD_BYTES={limit}"
                frontend = files["frontend/frontend.env"].splitlines()
                self.assertIn("BOOELUO_" + variable, frontend)
                roles = next(line for line in frontend if line.startswith("BOOELUO_BACKEND_ROLES="))
                self.assertNotIn("worker-metadata", roles)
                self.assertIn("worker-vision", roles)
                self.assertIn(variable, files["core/core.env"].splitlines())
                for role in ("scan", "decode"):
                    self.assertIn(f"Environment={variable}", files[f"booeluo-core-{role}.container"].splitlines())
                conf = dict(line.split() for line in files["core/clamd.conf"].splitlines() if line)
                self.assertEqual(conf["StreamMaxLength"], str(limit))
                self.assertEqual(conf["MaxFileSize"], str(limit))
                self.assertGreater(int(conf["MaxScanSize"]), limit)
                self.assertEqual(conf["AlertExceedsMax"], "yes")

    def test_invalid_upload_limits_fail_configuration(self):
        for invalid in (True, 0, 1048575, 67108865):
            self.rejected("max_upload_bytes", {"services": {"core": {"max_upload_bytes": invalid}}})

    def test_workers_need_their_overlay(self):
        # Integrated mode allows worker-vision to start idle without a static overlay.
        self.assertIn("booeluo-backend-worker-vision.container",
                      self.render({"services": {"backend": {"workers": ["worker-vision"]}}}))
        # Legacy booru workers still require an explicit overlay_file.
        legacy = {"services": {"backend": {"workers": ["worker-ingestion"]}}}
        self.rejected("overlay_file", legacy)
        workers = {"services": {"backend": {"workers": ["worker-vision"]}}}
        overlay = self.tmp / "overlay.yaml"
        overlay.write_text("providers:\n  main:\n    kind: test\n", encoding="utf-8")
        workers["services"]["backend"]["overlay_file"] = str(overlay)
        self.assertIn("booeluo-backend-worker-vision.container", self.render(workers))
        overlay.write_text("postgres:\n  sslmode: disable\n", encoding="utf-8")
        with self.assertRaisesRegex(ConfigError, "may only contain"):
            self.render(workers)

    def test_native_dev_workers_without_booru_overlay(self):
        workers = ["worker-embedding", "worker-vision", "worker-ingestion", "worker-attributes"]
        cfg = self.load({"platform": {"channel": "dev", "release": "dev"},
                         "services": {"backend": {"workers": workers}}})
        self.assertEqual(cfg.services["backend"]["workers"], workers)
        self.assertFalse(cfg.services["backend"]["uploads_enabled"])
        generated = backend_config(cfg)
        self.assertEqual(generated["providers"]["artifact_root"], "/var/lib/booeluo/artifacts")
        self.assertEqual(generated["providers"]["artifact_root"], generated["attributes"]["artifact_root"])
        self.assertNotIn("config_file", generated["providers"])
        self.assertNotIn("managed", generated["providers"])
        self.rejected("overlay_file", {"platform": {"channel": "dev", "release": "dev"},
                                       "services": {"backend": {"workers": ["worker-metadata"]}}})
        self.rejected("overlay_file", {"platform": {"channel": "dev", "release": "dev"},
                                       "services": {"backend": {"workers": workers, "uploads_enabled": True}}})

    def test_backend_provider_overlay_preserves_derivative_root_default(self):
        overlay = self.tmp / "provider-overlay.yaml"
        overlay.write_text("providers:\n  config_file: /run/secrets/providers.yaml\n", encoding="utf-8")
        cfg = self.load({"services": {"backend": {"overlay_file": str(overlay)}}})
        generated = backend_config(cfg)
        self.assertEqual(generated["providers"], {
            "artifact_root": "/var/lib/booeluo/artifacts",
            "config_file": "/run/secrets/providers.yaml",
        })
        overlay.write_text("providers:\n  artifact_root: /var/lib/booeluo/artifacts\n  enabled: false\n", encoding="utf-8")
        self.assertIs(backend_config(cfg)["providers"]["enabled"], False)

    # --- configuration errors ---

    def test_unknown_and_renamed_keys(self):
        self.rejected("unknown key ingress.tls_modus", {"ingress": {"tls_modus": "http"}})
        self.rejected("moved to paths.runtime_dir", {"platform": {"runtime_dir": "/run/x"}})
        self.rejected("unknown key postgres.core: sslmod", {"infrastructure": {"postgres": {"instances": {"core": {"sslmod": "x"}}}}})

    def test_values_cannot_inject_configuration(self):
        pg = lambda **kv: {"infrastructure": {"postgres": {"instances": {"core": kv}}}}  # noqa: E731
        self.rejected("control character", {"services": {"core": {"oidc_client_id": "x\nCORE_RUNTIME_STRICT=0"}}})
        self.rejected("postgres.core.memory", pg(memory="1g --cap-add=ALL"))
        self.rejected("postgres.core.cpus", pg(cpus="1 --privileged"))
        self.rejected("services.core.alias", {"services": {"core": {"alias": "core --cap-add=ALL"}}})
        self.rejected("max_file_store", {"infrastructure": {"nats": {"instances": {"default": {"max_file_store": "1GB }"}}}}})
        self.rejected("spiffe_trust_domain", {"pki": {"spiffe_trust_domain": "x,DNS:evil"}})
        self.rejected("loopback only", {"ingress": {"bind_host": "0.0.0.0"}})

    def test_cross_service_checks(self):
        self.rejected("port collision", {"services": {"core": {"port": 18445}}})
        self.rejected("needs services.security", {"services": {"security": {"enabled": False}}, "pki": {"provider": "local_bootstrap"}})
        self.rejected("scope drift", {"services": {"frontend": {"oidc_backend_scopes": ["openid", "backend-api-audience"]}}})
        self.rejected("openbao_pki needs", {"services": {"security": {"mode": "external", "ca_file": "ca.crt"}}})

    def test_lockfiles(self):
        stable = json.loads((ROOT / "images.lock.json").read_text(encoding="utf-8"))
        for name, entry in stable["services"].items():  # versions may differ while one repository is being bumped
            self.assertEqual(entry["status"], "verified", name)
            self.assertRegex(entry["tag"], r"^v\d+\.\d+\.\d+$", name)
        self.assertTrue({f"backend-{r}" for r in (*BACKEND_CORE_ROLES, "migrate")} <= set(stable["services"]))
        pending = self.tmp / "images.lock.json"
        next(iter(stable["services"].values()))["status"] = "pending_sync"
        pending.write_text(json.dumps(stable), encoding="utf-8")
        with self.assertRaisesRegex(LockfileError, "pending_sync"):
            load_lockfile(pending)
        builder = (ROOT / "templates/caddy/Containerfile.plugins").read_text(encoding="utf-8")
        self.assertIn(stable["infrastructure"]["caddy"]["reference"].split("@")[1], builder)


if __name__ == "__main__":
    unittest.main()
