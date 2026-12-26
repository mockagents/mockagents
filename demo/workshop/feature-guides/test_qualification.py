import copy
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

    def test_invalid_identity(self):
        for identity in (("dev", *self.identity[1:]), ("0.6.0-rc.02", *self.identity[1:]),
                         (self.identity[0], "bad", self.identity[2]), (*self.identity[:2], "")):
            with self.subTest(identity=identity), self.assertRaises(ValueError):
                q.validate_identity(*identity)
