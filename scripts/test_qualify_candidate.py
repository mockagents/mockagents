"""Negative bundle tests without any remote registry or binary execution."""
import importlib.util
from pathlib import Path
import tempfile
import unittest

spec = importlib.util.spec_from_file_location("qualify_candidate", Path(__file__).with_name("qualify-candidate.py"))
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)


class BundleTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name) / "candidate"
        self.root.mkdir()
        self.file = self.root / "payload"
        self.file.write_text("prepared bytes")
        self.manifest = self.root / "candidate-manifest.txt"
        self.manifest.write_text("tag=v0.6.0-rc.2\nversion=0.6.0-rc.2\ncommit=" + "a" * 40 + "\n")
        self.sums = self.root / "SHA256SUMS"
        self.sums.write_text(f"{mod.q.digest(self.file)}  candidate/payload\n")
        self.rehash()

    def rehash(self):
        (self.root / "SHA256SUMS.root").write_text(
            f"{mod.q.digest(self.sums)}  candidate/SHA256SUMS\n"
            f"{mod.q.digest(self.manifest)}  candidate/candidate-manifest.txt\n")

    def check(self):
        return mod.verify_bundle(self.root, "v0.6.0-rc.2", "0.6.0-rc.2", "a" * 40)

    def test_valid(self):
        self.assertIn("candidate/payload", self.check())

    def test_tampered(self):
        self.file.write_text("different")
        with self.assertRaises(ValueError):
            self.check()

    def test_unlisted(self):
        (self.root / "extra").touch()
        with self.assertRaises(ValueError):
            self.check()

    def test_stale_manifest(self):
        self.manifest.write_text(self.manifest.read_text().replace("rc.2", "rc.1"))
        self.rehash()
        with self.assertRaises(ValueError):
            self.check()

    def test_duplicate_identity(self):
        with self.manifest.open("a") as f:
            f.write("tag=v0.6.0-rc.2\n")
        self.rehash()
        with self.assertRaises(ValueError):
            self.check()

    def test_traversal(self):
        self.sums.write_text(f"{mod.q.digest(self.file)}  candidate/../payload\n")
        self.rehash()
        with self.assertRaises(ValueError):
            self.check()
