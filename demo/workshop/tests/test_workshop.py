"""Unit checks for the lab runner, local boundary and accounting invariants."""
import http.client
import os
from pathlib import Path
import sys
import threading
import unittest
from unittest.mock import Mock, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import workshop
from invoices.app import reconcile


def invoice(key, cents):
    content = workshop.json.dumps({"invoice": key, "cents": cents})
    choice = {"message": {"content": content}, "finish_reason": "stop"}
    return {"custom_id": key, "response": {"status_code": 200, "body": {"choices": [choice]}}}


class Reconciliation(unittest.TestCase):
    def test_reordered_rows(self):
        keys = ["INV-101", "INV-102"]
        self.assertEqual(reconcile(keys, [invoice(keys[1], 2850), invoice(keys[0], 6400)]),
                         dict.fromkeys(keys, "matched"))

    def test_incomplete_or_unexpected_rows(self):
        good = invoice("INV-101", 6400)
        for rows in ([], [good, good], [invoice("INV-102", 2850)]):
            with self.subTest(rows=rows), self.assertRaises(ValueError):
                reconcile(["INV-101"], rows)

    def test_schema_and_finish_checks(self):
        for value in (True, "6400", 6400.0, None):
            row = invoice("INV-101", value)
            self.assertEqual(reconcile(["INV-101"], [row])["INV-101"], "invalid-output")
        row = invoice("INV-101", 6400)
        row["response"]["body"]["choices"][0]["finish_reason"] = "length"
        self.assertEqual(reconcile(["INV-101"], [row])["INV-101"], "invalid-output")


class LocalBoundary(unittest.TestCase):
    def test_environment(self):
        with patch.dict(os.environ, {"OPENAI_API_KEY": "dummy", "MOCKAGENTS_MULTI_TENANT": "1",
                                    "HTTP_PROXY": "dummy", "NODE_OPTIONS": "dummy"}, clear=True):
            self.assertEqual(workshop.runtime_env(), {})

    def test_catalog(self):
        self.assertEqual(len(workshop.CASES), 12)
        for (app, _), case in workshop.CASES.items():
            self.assertTrue((workshop.HERE / app / "fixtures" / (case["fixture"] + ".yaml")).is_file())
            self.assertTrue(all(case.values()))

    def test_only_local_explicit_requests_can_start_known_cases(self):
        runner = Mock(lock=threading.Lock())
        runner.run.return_value = {"passed": True}
        handler = workshop.partial(workshop.Handler, workshop=runner)
        with workshop.ThreadingHTTPServer((workshop.HOST, 0), handler) as srv:
            thread = threading.Thread(target=srv.serve_forever, daemon=True)
            thread.start()

            def post(path="/run/invoices/clean", **kwargs):
                conn = http.client.HTTPConnection(*srv.server_address, timeout=3)
                try:
                    headers = {"Origin": f"http://127.0.0.1:{srv.server_port}", "X-Workshop": "run"}
                    conn.request("POST", path, headers={**headers, **kwargs})
                    return conn.getresponse().status
                finally:
                    conn.close()

            try:
                self.assertEqual(post(Host="other.test"), 403)
                self.assertEqual(post(Origin="https://other.test"), 403)
                self.assertEqual(post(**{"X-Workshop": ""}), 403)
                self.assertEqual(post("/run/../clean"), 404)
                with runner.lock:
                    self.assertEqual(post(), 409)
                runner.run.assert_not_called()
                self.assertEqual(post(), 200)
                runner.run.assert_called_once_with("invoices", "clean")
            finally:
                srv.shutdown()
                thread.join()



class Dashboard(unittest.TestCase):
    def test_read_only_projection(self):
        monitor = workshop.Monitor(1, Mock(), False)
        monitor.call = Mock(side_effect=[
            {"status": "ready"}, [{"name": "agent", "config": "private"}],
            [{"name": "route", "config": "private"}],
            [{"agent_name": "agent", "request_body": "private", "response_body": "private"}],
        ])
        snapshot = monitor.snapshot()
        self.assertEqual(snapshot["logs"], [{"agent_name": "agent"}])
        self.assertNotIn("private", workshop.json.dumps(snapshot))
        monitor.call.assert_called_with("logs?limit=100&fields=meta")

    def test_process_lost(self):
        monitor = workshop.Monitor(1, Mock(), False)
        monitor.process.poll.return_value = 1
        with self.assertRaisesRegex(RuntimeError, "stopped"):
            monitor.snapshot()

    def test_history_is_bounded(self):
        monitor = workshop.Monitor(1, Mock(), False)
        for index in range(55):
            monitor.record("dispatch", "orphan", {
                "decision": "rejected", "passed": True, "elapsed": index,
                "events": [{"data": {"status": 400, "json": {"error": "private"}}}],
            })
        self.assertEqual(len(monitor.history), 50)
        self.assertEqual(monitor.history[0]["elapsed"], 54)
        self.assertEqual(monitor.history[0]["statuses"], [400])
        self.assertNotIn("private", str(monitor.history))
