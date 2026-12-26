# Streaming

Any agent can stream. The **client** decides: send `"stream": true` (or call the
streaming method of your SDK) and the scenario's text arrives in chunks. You do
not need to configure anything.

The optional `streaming` block controls the *pace* of the stream and can break it
on purpose.

## Set the pace

```yaml title="agents/paced.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: paced
spec:
  protocol: openai-chat-completions
  model: paced
  behavior:
    streaming:
      enabled: true
      chunk_size: 3
      ttft_ms: 300
      tokens_per_sec: 30
    scenarios:
      - name: default
        response:
          content: "One two three four five six seven eight nine."
```

```python title="paced.py"
import time

from openai import OpenAI

client = OpenAI(base_url="http://127.0.0.1:8080/v1", api_key="mock")
start = time.monotonic()
first, text = None, ""
for chunk in client.chat.completions.create(
    model="paced", messages=[{"role": "user", "content": "hi"}], stream=True
):
    piece = chunk.choices[0].delta.content
    if piece:
        first = first or time.monotonic() - start
        text += piece
assert first >= 0.3
assert text == "One two three four five six seven eight nine."
```

| Field | Default | Meaning |
|---|---|---|
| `chunk_size` | 4 | Words per chunk |
| `chunk_delay_ms` | 50 | Pause between chunks |
| `ttft_ms` | 0 | Pause before the first chunk (time to first token) |
| `tokens_per_sec` | – | Sets the pause from a speed in words per second. Replaces `chunk_delay_ms` |
| `jitter_ms` | 0 | Varies each pause by up to this much, the same way on every run |

`enabled` documents that consumers may stream from this agent, and
[contract checks](contract-testing.md) read it. It does not switch streaming on
or off.

For the fastest tests, set `chunk_delay_ms: 0`.

### Realistic latency for load tests

Real latency has a long tail. Give a median and a 95th percentile, and each pause
is drawn from a matching distribution:

```yaml
streaming:
  ttft_p50_ms: 250
  ttft_p95_ms: 900
  itl_p50_ms: 20      # time per word, so a 4-word chunk waits about 80 ms
  itl_p95_ms: 60
```

Set both values of a pair. These override the fixed settings above, and they are
random by design. See [Load testing](load-testing.md).

## Break the stream

Streams fail halfway in production. These two settings let you test that:

```yaml title="agents/broken.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: truncated
spec:
  protocol: openai-chat-completions
  model: truncated
  behavior:
    streaming:
      chunk_size: 1
      chunk_delay_ms: 0
      truncate_after_chunks: 2
    scenarios:
      - name: default
        response:
          content: "This sentence never reaches its end."
```

```python title="broken.py"
from openai import OpenAI

client = OpenAI(base_url="http://127.0.0.1:8080/v1", api_key="mock")
text, finished = "", False
for chunk in client.chat.completions.create(
    model="truncated", messages=[{"role": "user", "content": "hi"}], stream=True
):
    text += chunk.choices[0].delta.content or ""
    finished = finished or chunk.choices[0].finish_reason is not None

# The SDK raises nothing. A missing finish_reason is the only sign.
assert text == "This sentence "
assert not finished
```

| Field | Effect |
|---|---|
| `truncate_after_chunks: N` | Ends the stream after N content chunks, with no finish reason and no `[DONE]`. An answer of N chunks or fewer is not cut |
| `malformed: true` | Sends the text, then one event with invalid JSON, and ends the stream. Set both fields to break it after N chunks |

This is a useful bug to look for: many applications treat a truncated answer as a
complete one. To drop the TCP connection instead, use
[connection faults](chaos.md).

## What each API does

| API | Format | `streaming` block applies |
|---|---|---|
| OpenAI Chat | Server-sent events | Yes |
| OpenAI Responses | Server-sent events | `chunk_size` and `chunk_delay_ms` only |
| Anthropic | Server-sent events | Yes |
| Gemini with `?alt=sse` (the SDK default) | Server-sent events | Yes |
| Gemini without `alt=sse` | JSON array, sent at once | No |
| Bedrock `ConverseStream` | AWS event stream | No |
| Ollama | Two JSON lines | No |

Tool calls are streamed in each provider's own way, after the text. With OpenAI,
set `stream_options: {"include_usage": true}` to get token counts in a final chunk.

## Related

[Core concepts](../getting-started/core-concepts.md) ·
[Chaos and fault injection](chaos.md) · [Load testing](load-testing.md)
