#!/usr/bin/env python3
"""Daemon-free tests of the native Podman inspection/startup contract."""
import importlib.util
import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("compose_native", ROOT / "deploy/compose-native.py")
native = importlib.util.module_from_spec(spec)
spec.loader.exec_module(native)


def model():
    return native.normalize_model({
        "name": "ignored",
        "services": {
            "postgres": {"image": "postgres", "ports": ["127.0.0.1:5432:5432"]},
            "migrate": {"image": "migrate", "depends_on": {
                "postgres": {"condition": "service_healthy"},
                "external": {"condition": "service_healthy", "required": False}}},
            "api": {"image": "api", "environment": ["TEST=value", "UNSET"],
                    "build": {"args": ["SERVICE=api"]},
                    "volumes": ["./config.yaml:/etc/booeluo/config.yaml:ro,z",
                                "staging:/var/lib/booeluo/staging"],
                    "secrets": ["api_token", {"source": "password", "target": "db"}],
                    "depends_on": {"migrate": {"condition": "service_completed_successfully"}}}},
        "volumes": {"staging": None},
        "secrets": {"api_token": {"file": "./secret"}},
    }, "booeluo-test", "/checkout/deploy")


def record(service, status, health="", exit_code=0, project="booeluo-test", native_label=True):
    labels = {"com.docker.compose.project": project, "com.docker.compose.service": service}
    if native_label:
        labels["io.podman.compose.project"] = project
    return {"Id": "a" * 64, "Name": project + "-" + service + "-1",
            "Config": {"Labels": labels}, "State": {"Status": status,
            "Running": status == "running", "ExitCode": exit_code,
            "Health": {"Status": health}}}


class NativeContract(unittest.TestCase):
    def adapter(self):
        a = native.Native.__new__(native.Native)
        a.engine = "podman"
        a.project = "booeluo-test"
        a._model = model()
        a.command = "up"
        a.args = []
        return a

    def test_model_normalization(self):
        m = model()
        self.assertEqual(m["name"], "booeluo-test")
        self.assertEqual(m["services"]["postgres"]["ports"][0],
                         {"host_ip": "127.0.0.1", "published": "5432", "target": 5432, "protocol": "tcp"})
        a = m["services"]["api"]
        self.assertEqual(a["environment"], {"TEST": "value", "UNSET": None})
        self.assertEqual(a["build"]["args"], {"SERVICE": "api"})
        self.assertEqual(a["secrets"][0]["source"], "api_token")
        self.assertEqual(a["volumes"][0]["source"], "/checkout/deploy/config.yaml")
        self.assertTrue(a["volumes"][0]["read_only"])
        self.assertEqual(m["volumes"]["staging"]["name"], "booeluo-test_staging")
        self.assertEqual(m["secrets"]["api_token"]["file"], "/checkout/deploy/secret")

    def test_dependencies_and_optional_profile(self):
        m = model()
        self.assertEqual(native.startup_order(m, ["api"]), ["postgres", "migrate", "api"])
        self.assertEqual(native.startup_order(m, ["api"], True), ["api"])
        m["services"]["migrate"]["depends_on"]["external"]["required"] = True
        with self.assertRaisesRegex(native.Refusal, "missing required"):
            native.startup_order(m, ["api"])

    def test_one_shot_completion_and_error(self):
        a = self.adapter()
        with patch.object(a, "selected", return_value=[record("migrate", "exited")]):
            a.wait("migrate", 0)
        with patch.object(a, "selected", return_value=[record("migrate", "exited", exit_code=3)]):
            with self.assertRaisesRegex(native.Refusal, "exited"):
                a.wait("migrate", 0)
        with patch.object(a, "selected", return_value=[record("api", "exited")]):
            with self.assertRaisesRegex(native.Refusal, "exited"):
                a.wait("api", 0)

    def test_health_timeout_and_foreign_provider(self):
        a = self.adapter()
        with patch.object(a, "selected", return_value=[record("postgres", "running", "starting")]):
            with self.assertRaisesRegex(native.Refusal, "timeout"):
                a.wait("postgres", 0, "service_healthy")
        with self.assertRaisesRegex(native.Refusal, "another Compose provider"):
            a.native_only([record("api", "running", native_label=False)])

    def test_targeted_up_waits_before_dependents(self):
        a = self.adapter()
        with patch.object(a, "inspect", return_value=[]), patch.object(a, "call") as call, \
             patch.object(a, "wait") as wait:
            a.up(["-d", "--wait", "--wait-timeout", "10", "--no-recreate", "api"])
            self.assertEqual([c.args[0] for c in call.call_args_list], [
                ["up", "-d", "--no-deps", "--no-recreate", "postgres"],
                ["up", "-d", "--no-deps", "--no-recreate", "migrate"],
                ["up", "-d", "--no-deps", "--no-recreate", "api"]])
            self.assertEqual(wait.call_args_list[-1].args[0], "api")
        with patch.object(a, "inspect", return_value=[]), patch.object(a, "call") as call, \
             patch.object(a, "wait", side_effect=native.Refusal("failed migration")):
            with self.assertRaises(native.Refusal):
                a.up(["-d", "--wait", "api"])
            self.assertEqual(call.call_count, 1)

    def test_invalid_model_or_port_refuses(self):
        for p in ("abc:5432", "5432-5433", "65536"):
            if p == "abc:5432":
                # Preserve the malformed published value for the bootstrap guard.
                self.assertEqual(native.port(p)["published"], "abc")
            else:
                with self.assertRaises(native.Refusal):
                    native.port(p)
        with self.assertRaises(native.Refusal):
            native.normalize_model({"services": {"api": None}}, "test", "/tmp")

    def test_project_override_and_env_file(self):
        with tempfile.TemporaryDirectory() as tmp:
            base = Path(tmp)
            (base / "compose.yaml").write_text("name: base\nservices: {}\n")
            (base / ".env").write_text("COMPOSE_PROJECT_NAME=dotenv\n")
            with patch.dict(os.environ, {"COMPOSE_PROJECT_NAME": "env"}, clear=True):
                a = native.Native("podman", ["-f", str(base / "compose.yaml"),
                                             "-p", "explicit", "config", "--quiet"])
                self.assertEqual(a.project, "explicit")
                self.assertIn("--in-pod=false", a.prefix)
            with patch.dict(os.environ, {}, clear=True):
                a = native.Native("podman", ["-f", str(base / "compose.yaml"), "config", "--quiet"])
                self.assertEqual(a.project, "dotenv")

    def test_normal_down_never_removes_volumes(self):
        a = self.adapter()
        a.command = "down"
        a.args = ["--timeout", "60"]
        with patch.object(a, "selected", return_value=[record("api", "running")]), \
             patch.object(a, "inspect", return_value=[]), \
             patch.object(a, "engine_call", return_value="") as engine:
            a.control()
            commands = [c.args[0] for c in engine.call_args_list]
            self.assertTrue(any(c[0] == "stop" for c in commands))
            self.assertTrue(any(c[0] == "rm" for c in commands))
            self.assertFalse(any("volume" in c or "-v" in c for c in commands))


if __name__ == "__main__":
    unittest.main()
