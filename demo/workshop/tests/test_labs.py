"""Regression checks for the getting-started fixtures and loopback client."""
from contextlib import redirect_stdout
import io
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from labs import client, prepare


class PracticeFiles(unittest.TestCase):
    def test_incomplete_checkout_does_not_leave_a_partial_directory(self):
        with tempfile.TemporaryDirectory() as tmp:
            target = Path(tmp) / "new"
            with patch.object(prepare, "TARGET", target), patch.object(prepare, "EXAMPLES", Path(tmp)):
                with self.assertRaisesRegex(FileNotFoundError, "Missing practice fixture"):
                    prepare.prepare()
                self.assertFalse(target.exists())

    def test_copy_only_the_guide_fixtures_and_preserve_local_edits(self):
        with tempfile.TemporaryDirectory() as tmp, redirect_stdout(io.StringIO()):
            target = Path(tmp) / "new"
            with patch.object(prepare, "TARGET", target):
                prepare.prepare()
                self.assertEqual(len(list((target / "agents").glob("*.yaml"))), 22)
                self.assertFalse((target / "agents" / "suite.yaml").exists())
                self.assertTrue((target / "mcp" / "weather-mcp.yaml").is_file())
                self.assertTrue((target / "a2a" / "a2a-server.yaml").is_file())
                self.assertTrue((target / "data").is_dir())
                parcel = target / "agents" / "parcel.yaml"
                original = prepare.HERE / parcel.name
                self.assertEqual(parcel.read_bytes(), original.read_bytes())
                self.assertFalse(parcel.samefile(original))
                parcel.write_text("local edits", encoding="utf-8")
                with self.assertRaises(FileExistsError):
                    prepare.prepare()
                self.assertEqual(parcel.read_text(encoding="utf-8"), "local edits")


class PracticeClient(unittest.TestCase):
    def test_only_practice_ports_and_relative_paths(self):
        with patch.object(client.http.client, "HTTPConnection") as connect:
            with self.assertRaises(ValueError):
                client.request("/v1/models", port=7071)
            with self.assertRaises(ValueError):
                client.request("https://example.test/")
            connect.assert_not_called()

    def test_chat_sends_the_requested_model_session_and_message_once(self):
        with patch.object(client.http.client, "HTTPConnection") as connect:
            conn = connect.return_value
            reply = conn.getresponse.return_value
            reply.status = 200
            reply.read.return_value = b'{"choices":[{"message":{"content":"OK"}}]}'
            with redirect_stdout(io.StringIO()):
                result = client.chat("track PK-42", session="practice")
            self.assertEqual(client.answer(result), "OK")
            connect.assert_called_once_with("127.0.0.1", 8180, timeout=10)
            conn.request.assert_called_once()
            method, path, body, headers = conn.request.call_args.args
            self.assertEqual((method, path), ("POST", "/v1/chat/completions"))
            self.assertEqual(headers["X-Session-Id"], "practice")
            self.assertEqual(json.loads(body), {
                "model": "parcel", "messages": [{"role": "user", "content": "track PK-42"}]
            })
            conn.close.assert_called_once()

    def test_error_status_and_incomplete_stream_are_observable(self):
        with patch.object(client.http.client, "HTTPConnection") as connect:
            reply = connect.return_value.getresponse.return_value
            reply.read.side_effect = [b'{"error":"retry"}', b'data: {}\n\n']
            with redirect_stdout(io.StringIO()):
                reply.status = 503
                failed = client.chat("status")
                self.assertEqual(failed.body["error"], "retry")
                with self.assertRaises(ValueError):
                    client.answer(failed)
                reply.status = 200
                self.assertEqual(client.chat("Draft", stream=True).body, "data: {}\n\n")
            self.assertEqual(connect.call_count, 2)
