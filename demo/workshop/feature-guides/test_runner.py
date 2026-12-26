"""Focused text-consumer and retrieval-oracle checks; no server dependencies."""
import json
import unittest

from run import (Reply, complete_anthropic_stream, complete_chat_stream,
                 complete_ollama_stream, require_raw_support, select_authorized)

SSE = {"content-type": "text/event-stream; charset=utf-8"}
NDJSON = {"content-type": "application/x-ndjson"}


def chat_chunk(delta, finish=None, index=0, ident="id", model="lab-advice"):
    return "data: " + json.dumps({"id": ident, "model": model, "object": "chat.completion.chunk",
                                 "choices": [{"index": index, "delta": delta, "finish_reason": finish}]}) + "\n\n"


class ChatOracleTests(unittest.TestCase):
    CHUNK = chat_chunk({"content": "HOLD"})
    STOP = chat_chunk({}, "stop")
    DONE = "data: [DONE]\n\n"

    def check(self, body, expected=None, status=200, headers=SSE):
        self.assertEqual(complete_chat_stream(Reply(status, headers, body)), expected)

    def test_complete(self):
        self.check(self.CHUNK + self.STOP + self.DONE, "HOLD")

    def test_complete_crlf_multiline_and_usage(self):
        usage = 'data: {"id":"id","model":"lab-advice","object":"chat.completion.chunk",\n' \
                'data: "choices":[],"usage":{"completion_tokens":1}}\n\n'
        self.check((self.CHUNK + self.STOP + usage + self.DONE).replace("\n", "\r\n"), "HOLD")

    def test_no_done(self):
        self.check(self.CHUNK + self.STOP)

    def test_no_finish(self):
        self.check(self.CHUNK + self.DONE)

    def test_incomplete_final_frame(self):
        self.check(self.CHUNK + self.STOP + self.DONE.rstrip())

    def test_malformed_json(self):
        self.check("data: {oops\n\n" + self.DONE)

    def test_non_success(self):
        self.check(self.CHUNK + self.STOP + self.DONE, status=503)

    def test_content_after_finish(self):
        self.check(self.CHUNK + self.STOP + chat_chunk({"content": " EXTRA"}) + self.DONE)

    def test_incomplete_trailing_bytes_after_done(self):
        self.check(self.CHUNK + self.STOP + self.DONE + "data: {broken")

    def test_cross_choice_stop(self):
        self.check(self.CHUNK + chat_chunk({}, "stop", index=1) + self.DONE)

    def test_duplicate_terminal_and_non_success_stop(self):
        self.check(self.CHUNK + self.STOP + self.STOP + self.DONE)
        self.check(self.CHUNK + self.STOP + self.DONE + self.DONE)
        self.check(self.CHUNK + chat_chunk({}, "length") + self.DONE)

    def test_identity_type_and_media_type(self):
        self.check(self.CHUNK + chat_chunk({}, "stop", ident="different") + self.DONE)
        self.check(chat_chunk({"content": 123}) + self.STOP + self.DONE)
        self.check(self.CHUNK + self.STOP + self.DONE, headers={"content-type": "application/json"})
        self.check({"choices": []})

    def test_unsupported_tool_delta(self):
        self.check(chat_chunk({"tool_calls": []}) + self.STOP + self.DONE)


def event(kind, **rest):
    return f"event: {kind}\ndata: " + json.dumps({"type": kind, **rest}) + "\n\n"


class AnthropicOracleTests(unittest.TestCase):
    START = event("message_start", message={"id": "msg", "role": "assistant", "stop_reason": None})
    BLOCK = event("content_block_start", index=0, content_block={"type": "text", "text": ""})
    CHUNK = event("content_block_delta", index=0, delta={"type": "text_delta", "text": "HOLD"})
    BLOCK_STOP = event("content_block_stop", index=0)
    FINISH = event("message_delta", delta={"stop_reason": "end_turn"})
    STOP = event("message_stop")

    def check(self, body, expected=None):
        self.assertEqual(complete_anthropic_stream(Reply(200, SSE, body)), expected)

    def test_complete(self):
        self.check(self.START + self.BLOCK + self.CHUNK + self.BLOCK_STOP + self.FINISH + self.STOP, "HOLD")

    def test_no_start_or_no_finish(self):
        self.check(self.BLOCK + self.CHUNK + self.BLOCK_STOP + self.FINISH + self.STOP)
        self.check(self.START + self.BLOCK + self.CHUNK + self.BLOCK_STOP + self.STOP)

    def test_wrong_index_and_delta_type(self):
        self.check(self.START + self.BLOCK + event("content_block_delta", index=1, delta={"type": "text_delta", "text": "HOLD"}) + self.BLOCK_STOP + self.FINISH + self.STOP)
        self.check(self.START + self.BLOCK + event("content_block_delta", index=0, delta={"type": "input_json_delta", "text": "HOLD"}) + self.BLOCK_STOP + self.FINISH + self.STOP)

    def test_post_terminal_and_bad_stop_reason(self):
        self.check(self.START + self.BLOCK + self.CHUNK + self.BLOCK_STOP + self.FINISH + self.STOP + self.CHUNK)
        self.check(self.START + self.BLOCK + self.CHUNK + self.BLOCK_STOP + event("message_delta", delta={"stop_reason": "max_tokens"}) + self.STOP)


def ollama_chunk(content, done, reason=None, model="lab-advice"):
    chunk = {"model": model, "message": {"role": "assistant", "content": content}, "done": done}
    if reason:
        chunk["done_reason"] = reason
    return json.dumps(chunk) + "\n"


class OllamaOracleTests(unittest.TestCase):
    CHUNK = ollama_chunk("HOLD", False)
    DONE = ollama_chunk("", True, "stop")

    def check(self, body, expected=None):
        self.assertEqual(complete_ollama_stream(Reply(200, NDJSON, body)), expected)

    def test_complete(self):
        self.check(self.CHUNK + self.DONE, "HOLD")

    def test_missing_or_duplicate_done(self):
        self.check(self.CHUNK)
        self.check(self.CHUNK + self.DONE + self.DONE)
        self.check(self.CHUNK + self.DONE + self.CHUNK)

    def test_wrong_type_reason_or_model(self):
        self.check(self.CHUNK + ollama_chunk("", "true", "stop"))
        self.check(self.CHUNK + ollama_chunk("", True, "length"))
        self.check(self.CHUNK + ollama_chunk("", True, "stop", "other"))
        self.check(self.CHUNK + self.DONE.rstrip())


class RetrievalOracleTests(unittest.TestCase):
    PUBLIC = {"id": "public-return", "payload": {"audience": "support", "policy": "30 days"}}
    PRIVATE = {"id": "private-refund", "payload": {"audience": "finance", "policy": "90 days"}}

    def test_authorization_is_fail_closed(self):
        hits = [self.PUBLIC, self.PRIVATE, {"id": "missing"}, {"payload": None},
                {"payload": {"audience": "support"}}, {"payload": {"audience": "support", "policy": 30}}, None]
        self.assertEqual(select_authorized(hits, "support"), [self.PUBLIC])
        self.assertEqual(select_authorized([self.PRIVATE], "support"), [])

    def test_raw_filter_oracle_rejects_mixed_response(self):
        require_raw_support([self.PUBLIC])
        # App filtering alone would conceal this server regression.
        self.assertEqual(select_authorized([self.PRIVATE, self.PUBLIC], "support"), [self.PUBLIC])
        with self.assertRaisesRegex(AssertionError, "raw retrieval scope failure"):
            require_raw_support([self.PRIVATE, self.PUBLIC])
        with self.assertRaises(AssertionError):
            require_raw_support([])


if __name__ == "__main__":
    unittest.main()
