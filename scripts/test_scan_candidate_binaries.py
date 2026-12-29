import importlib.util
import io
import json
import pathlib
import subprocess
import tarfile
import tempfile
import unittest
import zipfile
from unittest.mock import patch

spec = importlib.util.spec_from_file_location(
    "scan_candidate_binaries",
    pathlib.Path(__file__).with_name("scan-candidate-binaries.py"),
)
scanner = importlib.util.module_from_spec(spec)
spec.loader.exec_module(scanner)


class BinaryClearanceTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = pathlib.Path(self.tmp.name)
        self.report = self.root / "report.txt"
        for os_name, arch in scanner.PLATFORMS:
            self.archive(os_name, arch)

    def archive(self, os_name, arch, payload=b"fixture"):
        prefix = self.root / f"mockagents_1.2.3_{os_name}_{arch}"
        if os_name == "windows":
            with zipfile.ZipFile(f"{prefix}.zip", "w") as out:
                out.writestr("mockagents.exe", payload)
        else:
            with tarfile.open(f"{prefix}.tar.gz", "w:gz") as out:
                member = tarfile.TarInfo("mockagents")
                member.size = len(payload)
                out.addfile(member, io.BytesIO(payload))

    def test_all_five_binaries(self):
        with patch.object(scanner.subprocess, "run") as run:
            scanner.scan(self.root, "1.2.3", self.report)
        self.assertEqual(run.call_count, 5)
        self.assertTrue(all(c.kwargs["check"] for c in run.call_args_list))
        for os_name, arch in scanner.PLATFORMS:
            self.assertIn(f"{os_name}/{arch}", self.report.read_text())
        self.assertIn("All five", self.report.read_text())

    def test_all_five_binary_sboms_generated(self):
        def run(cmd, **kwargs):
            for arg in cmd:
                if arg.startswith("cyclonedx-json="):
                    path = pathlib.Path(arg.split("=", 1)[1])
                    path.write_text(json.dumps({"bomFormat": "CycloneDX", "components": [{"name": "fixture"}]}))
        directory = self.root / "sboms"
        with patch.object(scanner.subprocess, "run", side_effect=run) as mocked:
            scanner.scan(self.root, "1.2.3", self.report, pathlib.Path("syft"), directory)
        self.assertEqual(mocked.call_count, 10)
        self.assertEqual(len(list(directory.glob("*.cdx.json"))), 5)

    def test_missing_archive_fails_closed(self):
        (self.root / "mockagents_1.2.3_linux_arm64.tar.gz").unlink()
        with patch.object(scanner.subprocess, "run"):
            with self.assertRaises(FileNotFoundError):
                scanner.scan(self.root, "1.2.3", self.report)
        self.assertNotIn("All five", self.report.read_text())

    def test_scanner_failure_fails_closed(self):
        with patch.object(scanner.subprocess, "run", side_effect=[
            None, subprocess.CalledProcessError(3, "govulncheck"),
        ]):
            with self.assertRaises(subprocess.CalledProcessError):
                scanner.scan(self.root, "1.2.3", self.report)
        self.assertNotIn("All five", self.report.read_text())

    def test_empty_binary_fails_closed(self):
        self.archive("windows", "amd64", b"")
        with patch.object(scanner.subprocess, "run"):
            with self.assertRaises(ValueError):
                scanner.scan(self.root, "1.2.3", self.report)
        self.assertNotIn("All five", self.report.read_text())

    def test_duplicate_archive_member_rejected(self):
        path = self.root / "mockagents_1.2.3_linux_amd64.tar.gz"
        with tarfile.open(path, "w:gz") as out:
            for _ in range(2):
                member = tarfile.TarInfo("mockagents")
                member.size = 1
                out.addfile(member, io.BytesIO(b"a"))
        with patch.object(scanner.subprocess, "run") as run:
            with self.assertRaises(ValueError):
                scanner.scan(self.root, "1.2.3", self.report)
            run.assert_not_called()


if __name__ == "__main__":
    unittest.main()
