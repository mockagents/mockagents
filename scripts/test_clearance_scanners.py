import importlib.util
import json
import pathlib
import subprocess
import tempfile
import unittest
import zipfile
from unittest.mock import patch


def load(name):
    spec = importlib.util.spec_from_file_location(name, pathlib.Path(__file__).with_name(name + ".py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


images = load("scan-candidate-images")
python_audit = load("python-audit-requirements")


class ImageScannerTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = pathlib.Path(self.tmp.name)
        self.out = self.root / "out"
        for platform in images.PLATFORMS:
            (self.root / f"{platform}.tar").write_bytes(b"fixture")
        self.scanned = []
        self.inventoried = []

    def fake_run(self, cmd, **kwargs):
        tool = pathlib.Path(cmd[0]).name
        if tool == "syft" and cmd[1].startswith("docker-archive:"):
            self.inventoried.append(cmd[1])
            for arg in cmd:
                if arg.startswith("syft-json="):
                    pathlib.Path(arg.split("=", 1)[1]).write_text(json.dumps({"artifacts": [{"name": "fixture"}]}))
                if arg.startswith("cyclonedx-json="):
                    pathlib.Path(arg.split("=", 1)[1]).write_text(json.dumps({"bomFormat": "CycloneDX", "components": [{"name": "fixture"}]}))
        if tool == "grype" and cmd[1].startswith("sbom:"):
            self.scanned.append(cmd[1])
            self.assertIn("--fail-on", cmd)
            self.assertEqual(cmd[cmd.index("--fail-on") + 1], "high")
            self.assertEqual(kwargs["env"]["GRYPE_DB_VALIDATE_AGE"], "true")
            self.assertTrue(kwargs["check"])
            kwargs["stdout"].write('{"matches": []}')

    def test_both_archives_scanned_and_sboms_retained(self):
        with patch.object(images.subprocess, "run", side_effect=self.fake_run):
            images.scan(self.root, self.out, self.root)
        self.assertEqual(len(self.scanned), 2)
        self.assertEqual(len(self.inventoried), 2)
        for platform in images.PLATFORMS:
            self.assertTrue((self.out / f"{platform}.cdx.json").exists())

    def test_missing_image_rejected(self):
        (self.root / "linux-arm64.tar").unlink()
        with patch.object(images.subprocess, "run", side_effect=self.fake_run):
            with self.assertRaises(ValueError):
                images.scan(self.root, self.out, self.root)
        self.assertEqual(len(self.scanned), 1)

    def test_vulnerability_or_scanner_error_blocks(self):
        def fail(cmd, **kwargs):
            if len(cmd) > 1 and cmd[1].startswith("sbom:"):
                raise subprocess.CalledProcessError(2, cmd)
            self.fake_run(cmd, **kwargs)
        with patch.object(images.subprocess, "run", side_effect=fail):
            with self.assertRaises(subprocess.CalledProcessError):
                images.scan(self.root, self.out, self.root)

    def test_kev_blocks_even_medium_findings(self):
        catalog = self.root / "kev.json"
        catalog.write_text(json.dumps({"catalogVersion": "test", "count": 1,
                                       "vulnerabilities": [{"cveID": "CVE-2024-1234"}]}))
        def match(cmd, **kwargs):
            if len(cmd) > 1 and cmd[1].startswith("sbom:"):
                kwargs["stdout"].write(json.dumps({"matches": [{"vulnerability":
                    {"id": "CVE-2024-1234", "severity": "Medium"}}]}))
            else:
                self.fake_run(cmd, **kwargs)
        with patch.object(images.subprocess, "run", side_effect=match):
            with self.assertRaisesRegex(ValueError, "known-exploited"):
                images.scan(self.root, self.out, self.root, catalog)
        self.assertEqual(json.loads((self.out / "linux-amd64.kev.json").read_text())["matches"],
                         ["CVE-2024-1234"])

    def test_invalid_kev_catalog_fails_closed(self):
        path = self.root / "kev.json"
        path.write_text('{"catalogVersion":"test", "count":1,"vulnerabilities":[]}')
        with patch.object(images.subprocess, "run") as run:
            with self.assertRaises(ValueError):
                images.scan(self.root, self.out, self.root, path)
            run.assert_not_called()

    def test_empty_sbom_rejected(self):
        def empty(cmd, **kwargs):
            self.fake_run(cmd, **kwargs)
            for arg in cmd:
                if arg.startswith("syft-json="):
                    pathlib.Path(arg.split("=", 1)[1]).write_text('{"artifacts":[]}')
        with patch.object(images.subprocess, "run", side_effect=empty):
            with self.assertRaises(ValueError):
                images.scan(self.root, self.out, self.root)
        self.assertEqual(self.scanned, [])


class PythonResolutionTests(unittest.TestCase):
    @staticmethod
    def package(name, version, root=False, direct=False):
        return {"metadata": {"name": name, "version": version}, "requested": root, "is_direct": direct}

    def report(self):
        return {"install": [self.package("mockagents", "0.6.0rc3", True, True),
                            self.package("Requests", "2.34.2"), self.package("PyYAML", "6.0.5"),
                            self.package("urllib3", "2.8.1")]}

    def test_freezes_runtime_and_excludes_own_wheel(self):
        self.assertEqual(python_audit.requirements(self.report()), "pyyaml==6.0.5\nrequests==2.34.2\nurllib3==2.8.1\n")

    def test_incomplete_resolution_fails(self):
        report = self.report()
        report["install"].pop(2)
        with self.assertRaises(ValueError):
            python_audit.requirements(report)

    def test_direct_third_party_rejected(self):
        report = self.report()
        report["install"][1]["is_direct"] = True
        with self.assertRaises(ValueError):
            python_audit.requirements(report)

    def test_duplicate_normalized_dependency_rejected(self):
        report = self.report()
        report["install"].append(self.package("requests", "2.34.2"))
        with self.assertRaises(ValueError):
            python_audit.requirements(report)

    def test_wheel_minimums_exclude_optional_dependencies(self):
        with tempfile.TemporaryDirectory() as tmp:
            wheel = pathlib.Path(tmp) / "test.whl"
            with zipfile.ZipFile(wheel, "w") as archive:
                archive.writestr("mockagents.dist-info/METADATA",
                                 'Name: mockagents\nProvides-Extra: dev\nRequires-Dist: requests>=2.33.0\n'
                                 'Requires-Dist: pyyaml>=6.0\nRequires-Dist: pytest>=7; extra == "dev"\n')
            self.assertEqual(python_audit.minimums(wheel), "pyyaml==6.0\nrequests==2.33.0\n")
            self.assertEqual(python_audit.minimums(wheel, "dev"), "pytest==7\npyyaml==6.0\nrequests==2.33.0\n")

    def test_optional_minimums_include_both_provider_packages(self):
        with tempfile.TemporaryDirectory() as tmp:
            wheel = pathlib.Path(tmp) / "test.whl"
            with zipfile.ZipFile(wheel, "w") as archive:
                archive.writestr("mockagents.dist-info/METADATA",
                                 'Name: mockagents\nProvides-Extra: langchain\n'
                                 'Requires-Dist: requests>=2.33.0\nRequires-Dist: pyyaml>=6.0\n'
                                 'Requires-Dist: langchain-openai>=1.1.14,<2; extra == "langchain"\n'
                                 'Requires-Dist: langchain-anthropic>=1.4.6,<2; extra == "langchain"\n')
            self.assertEqual(python_audit.minimums(wheel, "langchain"),
                             "langchain-anthropic==1.4.6\nlangchain-openai==1.1.14\n"
                             "pyyaml==6.0\nrequests==2.33.0\n")

    def test_missing_or_empty_extra_cannot_pass_as_runtime_only(self):
        for declared in (False, True):
            with self.subTest(declared=declared), tempfile.TemporaryDirectory() as tmp:
                wheel = pathlib.Path(tmp) / "test.whl"
                with zipfile.ZipFile(wheel, "w") as archive:
                    metadata = 'Name: mockagents\nRequires-Dist: requests>=2.33.0\nRequires-Dist: pyyaml>=6.0\n'
                    if declared:
                        metadata += 'Provides-Extra: langchain\n'
                    archive.writestr("mockagents.dist-info/METADATA", metadata)
                with self.assertRaisesRegex(ValueError, "extra"):
                    python_audit.minimums(wheel, "langchain")

    def test_injection_rejected(self):
        report = self.report()
        report["install"][1]["metadata"]["version"] = "1\n--index-url=http://invalid"
        with self.assertRaises(ValueError):
            python_audit.requirements(report)


if __name__ == "__main__":
    unittest.main()
