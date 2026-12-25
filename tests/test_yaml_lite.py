import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "lib"))

from booeluo.yaml_lite import YAMLError, dump_yaml, load_yaml


class TestYamlLite(unittest.TestCase):
    def test_roundtrip_examples(self):
        for rel in (
            "booeluo.yaml.example",
            "templates/examples/booeluo.shared-pg.yaml.example",
            "templates/examples/booeluo.external-infra.yaml.example",
        ):
            text = (ROOT / rel).read_text(encoding="utf-8")
            parsed = load_yaml(text)
            self.assertEqual(parsed["schema_version"], 1, rel)
            dumped = dump_yaml(parsed)
            reparsed = load_yaml(dumped)
            self.assertEqual(parsed, reparsed, f"roundtrip mismatch in {rel}")

    def test_rejects_tabs(self):
        with self.assertRaises(YAMLError):
            load_yaml("a:\n\tb: 1\n")

    def test_rejects_duplicate_keys(self):
        with self.assertRaises(YAMLError):
            load_yaml("a: 1\na: 2\n")

    def test_rejects_anchors(self):
        with self.assertRaises(YAMLError):
            load_yaml("a: &anchor 1\nb: *anchor\n")

    def test_quotes_colons_and_comments(self):
        data = load_yaml('url: "https://127.0.0.1:8443" # inline comment\nempty: {}\nlist: [a, "b: c"]\nflag: true\n')
        self.assertEqual(data["url"], "https://127.0.0.1:8443")
        self.assertEqual(data["empty"], {})
        self.assertEqual(data["list"], ["a", "b: c"])
        self.assertIs(data["flag"], True)
