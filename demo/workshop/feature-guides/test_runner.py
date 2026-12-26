"""Focused consumer-oracle checks; no server or external dependencies."""
import unittest

from run import Reply, complete_chat_stream, select_authorized


class ConsumerOracleTests(unittest.TestCase):
    CHUNK = 'data: {"choices":[{"delta":{"content":"HOLD"},"finish_reason":null}]}\n\n'
    STOP = 'data: {"choices":[{"delta":{},"finish_reason":"stop"}]}\n\n'
    DONE = 'data: [DONE]\n\n'

    def test_complete(self):
        self.assertEqual(complete_chat_stream(Reply(200, {}, self.CHUNK + self.STOP + self.DONE)), "HOLD")

    def test_no_done(self):
        self.assertIsNone(complete_chat_stream(Reply(200, {}, self.CHUNK + self.STOP)))

    def test_no_finish(self):
        self.assertIsNone(complete_chat_stream(Reply(200, {}, self.CHUNK + self.DONE)))

    def test_incomplete_final_frame(self):
        self.assertIsNone(complete_chat_stream(Reply(200, {}, self.CHUNK + self.STOP + self.DONE.rstrip())))

    def test_malformed_json(self):
        self.assertIsNone(complete_chat_stream(Reply(200, {}, "data: {oops\n\n" + self.DONE)))

    def test_non_success(self):
        self.assertIsNone(complete_chat_stream(Reply(503, {}, self.CHUNK + self.STOP + self.DONE)))

    def test_authorization_is_fail_closed(self):
        hits = [{"id": "support", "payload": {"audience": "support"}},
                {"id": "finance", "payload": {"audience": "finance"}},
                {"id": "missing"}]
        self.assertEqual([d["id"] for d in select_authorized(hits, "support")], ["support"])


if __name__ == "__main__":
    unittest.main()
