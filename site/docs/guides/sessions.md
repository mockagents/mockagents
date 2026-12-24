# Sessions and parallel tests

A session is how the server knows that two requests belong to the same conversation. You
need one when a scenario uses `turn_number`, and when several tests share a server.

## Send a session id

Add the `X-Session-Id` header. It works the same on every provider endpoint, and any
text will do:

=== "OpenAI"

    ```python
    client.chat.completions.create(..., extra_headers={"X-Session-Id": "test-42"})
    ```

=== "Anthropic"

    ```python
    client.messages.create(..., extra_headers={"X-Session-Id": "test-42"})
    ```

=== "Whole client"

    ```python
    client = OpenAI(
        base_url="http://localhost:8080/v1",
        api_key="mock",
        default_headers={"X-Session-Id": "test-42"},
    )
    ```

=== "Gemini"

    ```python
    client = genai.Client(api_key="mock", http_options={
        "base_url": "http://localhost:8080",
        "api_version": "v1beta",
        "headers": {"X-Session-Id": "test-42"},
    })
    ```

=== "Ollama"

    ```python
    client = Client(host="http://localhost:8080", headers={"X-Session-Id": "test-42"})
    ```

=== "Bedrock"

    ```python
    def add_session(params, **kwargs):
        params["headers"]["X-Session-Id"] = "test-42"

    client.meta.events.register("before-call.bedrock-runtime", add_session)
    ```

## The rules

- **No header, no memory.** Each request is turn 1.
- Turns count **requests**, not messages in the `messages` array. Sending a tool result
  back is a new request, so it is the next turn.
- The count is kept for each agent. The same id used with two agents gives two separate
  counts.
- A failed request does not count, so a retry sees the same turn.
- A session ends after 30 minutes without a request, and when the server restarts.
- The OpenAI Responses API also counts turns through `previous_response_id` and
  `conversation`, without the header.

The server keeps up to 100,000 sessions and drops the least recently used first. See
`MOCKAGENTS_SESSION_MAX` in [Configuration](../reference/configuration.md).

## Run tests in parallel

Tests that share a server can disturb each other. Sessions solve most of that:

```python title="conftest.py"
import uuid

import pytest
from openai import OpenAI


@pytest.fixture
def client():
    return OpenAI(
        base_url="http://localhost:8080/v1",
        api_key="mock",
        default_headers={"X-Session-Id": f"test-{uuid.uuid4()}"},
    )
```

What a session does **not** separate:

| Shared between all clients | What to do |
|---|---|
| `chaos.errors.fail_first` and `chaos.rate_limit` counters | Give each test its own agent, with its own `model` |
| Files, batches, and vector collections | Use unique names |
| The interaction log | Filter by session id |
| Realtime connections: 6 at once without a tenant key | Limit the number of workers |

If you need full isolation, start one server per test worker on its own port. A server
starts in well under a second. The [Python](../sdk/python-sdk.md) and
[TypeScript](../sdk/typescript-sdk.md) helpers do this for you.
