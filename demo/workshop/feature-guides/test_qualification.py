import copy
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
import qualification as q


class CandidateEvidenceTests(unittest.TestCase):
    def setUp(self):
        self.identity = ("0.6.0-rc.2", "a" * 64, "b" * 40)
        self.report = {"schema_version": 2, "track": "candidate",
                       "version": "mockagents version 0.6.0-rc.2",
                       "binary_sha256": self.identity[1], "source_sha": self.identity[2],
                       "fixture_sha256": q.fixture_digest(),
                       "results": [{"case": c, "result": "PASS", "seconds": 1.2} for c in q.CASES]}

    def test_valid(self):
        q.validate_report(self.report, *self.identity)

    def test_identity_mismatch(self):
        for key in ("schema_version", "track", "version", "binary_sha256", "source_sha", "fixture_sha256"):
            with self.subTest(key=key), self.assertRaises(ValueError):
                q.validate_report({**self.report, key: "wrong"}, *self.identity)

    def test_invalid_results(self):
        for change in ({"result": "SKIP"}, {"result": "FAIL"}, {"case": "unknown"},
                       {"case": q.CASES[1]}, {"limitations": ["known gap"]},
                       {"seconds": float("nan")}, {"seconds": -1}, {"seconds": True}):
            with self.subTest(change=change), self.assertRaises(ValueError):
                r = copy.deepcopy(self.report)
                r["results"][0].update(change)
                q.validate_report(r, *self.identity)
        with self.assertRaises(ValueError):
            q.validate_report({**self.report, "results": self.report["results"][:-1]}, *self.identity)

    def test_source_versions(self):
        for version in ("dev", "0.0.0-20261226064436-2aceba6ec49d",
                        "0.6.0-rc.2.0.20261226064436-2aceba6ec49d",
                        "0.6.1-0.20261226064436-2aceba6ec49d",
                        "0.0.0-20261226064436-2aceba6ec49d+dirty"):
            with self.subTest(version=version):
                self.assertTrue(q.is_source_version(version))
        for version in ("0.5.0", "0.6.0-rc.2", "unverified", "0.0.0-20261226064436-nohash"):
            with self.subTest(version=version):
                self.assertFalse(q.is_source_version(version))

    def test_checkout_builds(self):
        # On the release tag Go stamps the exact version, which stopped 0.6.0-rc.2.
        package = q.HERE.parents[2] / "sdk/npx/package.json"
        release = json.loads(package.read_text(encoding="utf-8"))["version"]
        for version in ("dev", "0.0.0-20261226064436-2aceba6ec49d", release, release + "+dirty"):
            with self.subTest(version=version):
                self.assertTrue(q.is_checkout_build(version))
        for version in ("0.5.0", release + ".1", "v" + release, "", "unverified"):
            with self.subTest(version=version):
                self.assertFalse(q.is_checkout_build(version))

    def test_invalid_identity(self):
        for identity in (("dev", *self.identity[1:]), ("0.6.0-rc.02", *self.identity[1:]),
                         (self.identity[0], "bad", self.identity[2]), (*self.identity[:2], "")):
            with self.subTest(identity=identity), self.assertRaises(ValueError):
                q.validate_identity(*identity)


class ConsoleEncodingTests(unittest.TestCase):
    def test_candidate_console_encoding_does_not_change_results(self):
        # A redirected Windows console can use cp1252 with strict errors.
        # Exercise main and its report oracle without needing a native binary.
        script = r'''
import sys
from types import SimpleNamespace
from unittest.mock import patch
import run

failure = sys.argv.pop(1) == "fail"

def case(name):
    def check(lab):
        print(name + ": input-required \u2192 completed")
        if failure and name == "a2a":
            raise AssertionError("genuine failure \u2192 rejected")
    return check

run.CASES = {name: case(name) for name in run.CASES}
with patch.object(run.subprocess, "run", return_value=SimpleNamespace(
        stdout="mockagents version 0.6.0-rc.2\n")):
    raise SystemExit(run.main())
'''
        for encoding in ("cp1252", "utf-8"):
            for failure in (False, True):
                with self.subTest(encoding=encoding, failure=failure), tempfile.TemporaryDirectory() as tmp:
                    binary = Path(tmp) / "mockagents"
                    binary.write_bytes(b"synthetic binary for runner test")
                    report = Path(tmp) / "report.json"
                    binary_sha = q.digest(binary)
                    source_sha = "b" * 40
                    result = subprocess.run(
                        [sys.executable, "-c", script, "fail" if failure else "pass", "all",
                         "--bin", str(binary), "--track", "candidate",
                         "--expected-version", "0.6.0-rc.2", "--expected-sha256", binary_sha,
                         "--source-sha", source_sha, "--report", str(report)],
                        cwd=Path(__file__).resolve().parent,
                        env={**os.environ, "PYTHONIOENCODING": encoding + ":strict"},
                        capture_output=True, text=True, encoding=encoding, timeout=30,
                    )
                    self.assertEqual(result.returncode, int(failure), result.stdout + result.stderr)
                    self.assertNotIn("UnicodeEncodeError", result.stdout + result.stderr)
                    arrow = "\u2192" if encoding == "utf-8" else r"\u2192"
                    self.assertIn("input-required " + arrow + " completed", result.stdout)
                    evidence = json.loads(report.read_text(encoding="utf-8"))
                    if failure:
                        self.assertIn("genuine failure " + arrow + " rejected", result.stdout)
                        self.assertEqual([r["case"] for r in evidence["results"] if r["result"] != "PASS"], ["a2a"])
                        with self.assertRaises(ValueError):
                            q.validate_report(evidence, "0.6.0-rc.2", binary_sha, source_sha)
                    else:
                        q.validate_report(evidence, "0.6.0-rc.2", binary_sha, source_sha)
