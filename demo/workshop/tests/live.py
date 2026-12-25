"""Run from source. Exercise real server state, bounded retries and cleanup."""
from pathlib import Path
import socket
import sys
import tempfile
import time
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import workshop
from invoices.app import request


class LiveWorkshop(unittest.TestCase):
    def test_server_lifetime(self):
        with tempfile.TemporaryDirectory() as tmp:
            runner = workshop.Workshop(Path(tmp), None, False)
            state = Path(tmp) / "state"
            with socket.socket() as busy:
                busy.bind((workshop.HOST, 0))
                busy.listen()
                with self.assertRaises(OSError):
                    with workshop.server(runner.binary, port=busy.getsockname()[1]):
                        self.fail("Accepted another listener")

            with workshop.server(runner.binary, state=state) as (port, process, fixtures):
                runner.monitor = workshop.Monitor(port, process, True)
                self.assertEqual(len(runner.monitor.snapshot()["agents"]), 9)
                for key in [*workshop.CASES, ("incident", "retry")]:
                    with self.subTest(case=key):
                        report = runner.run(*key)
                        self.assertTrue(report["passed"])
                        if key[0] == "invoices":
                            job = report["events"][1]["data"]
                            stored = request(port, "/v1/batches/" + job["id"])
                            counts = stored["request_counts"]
                            failed = int(key[1] == "partial")
                            self.assertEqual(counts, {"total": 2, "completed": 2 - failed, "failed": failed})
                            self.assertEqual(runner.monitor.snapshot()["runs"][0]["batch"], counts)
                            if failed:
                                errors = request(port, "/v1/files/" + stored["error_file_id"] + "/content")
                                self.assertEqual(len(errors), 1)
                                self.assertEqual(errors[0]["custom_id"], "INV-102")
                                self.assertIsNone(errors[0]["response"])
                                self.assertEqual(errors[0]["error"]["code"], "invalid_request")
                for _ in range(100):
                    snapshot = runner.monitor.snapshot()
                    faults = [row for row in snapshot["logs"] if row["response_status"] == 503]
                    if len(faults) == 4:
                        break
                    time.sleep(0.05)
                self.assertEqual(len(faults), 4)
                self.assertEqual(len(snapshot["runs"]), 13)
                retry = snapshot["runs"][0]
                self.assertEqual(retry["statuses"], [503, 503, 200])
                self.assertEqual(retry["nodes"], ["triage", "lead"])
                self.assertGreater(retry["usage"]["completion_tokens"], 0)
                self.assertNotIn("request_body", str(snapshot))
            self.assertIsNotNone(process.poll())
            self.assertFalse(fixtures.exists())
            with workshop.server(runner.binary, state=state) as (port, process, _):
                restored = workshop.Monitor(port, process, True).snapshot()
                self.assertEqual(restored["runs"], [])
                self.assertTrue({r["id"] for r in faults} <= {r["id"] for r in restored["logs"]})


if __name__ == "__main__":
    unittest.main()
