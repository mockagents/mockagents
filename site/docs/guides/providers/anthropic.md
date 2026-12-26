# Anthropic

Covers the Messages API, streaming, tool use, extended thinking, prompt caching,
token counting, and Message Batches.

## Connect

=== "Environment"

    ```bash
    export ANTHROPIC_BASE_URL=http://127.0.0.1:8080
    export ANTHROPIC_API_KEY=mock
    ```

=== "Python"

    ```python
    from anthropic import Anthropic
    client = Anthropic(base_url="http://127.0.0.1:8080", api_key="mock")
    ```

=== "TypeScript"

    ```typescript
    import Anthropic from "@anthropic-ai/sdk";
    const client = new Anthropic({ baseURL: "http://127.0.0.1:8080", apiKey: "mock" });
    ```

Do not add `/v1` to the base URL.

The key can be any text, but it cannot be missing. Like the real API, a request
without `x-api-key` or `Authorization` gets `401 authentication_error`. Remember
that when you test with `curl`:

```bash
curl -s http://127.0.0.1:8080/v1/messages -H 'x-api-key: mock' \
  -d '{"model":"claude-shop","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}'
```

## The mock agent

```yaml title="agents/claude.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: claude-shop
spec:
  protocol: anthropic-messages
  model: claude-shop
  tools:
    - name: get_order
      description: Look up an order
      parameters:
        type: object
        properties:
          order_id: { type: string }
      responses:
        - default: true
          response: { status: shipped }
  behavior:
    scenarios:
      - name: order
        match: { content_contains: order }
        response:
          content: "Let me look that up."
          tool_calls:
            - name: get_order
              arguments: { order_id: A-100 }
      - name: refuse
        match: { content_contains: password }
        response:
          refusal: "I can't share credentials."
      - name: default
        response:
          content: "Hello from the mock shop."
```

## Messages, tools, and streaming

```python title="messages.py"
from anthropic import Anthropic

client = Anthropic(base_url="http://127.0.0.1:8080", api_key="mock")


def ask(messages, **kwargs):
    return client.messages.create(
        model="claude-shop", max_tokens=1024, messages=messages, **kwargs
    )


def user(text):
    return {"role": "user", "content": text}


# Text
assert ask([user("hi")]).content[0].text == "Hello from the mock shop."

# A full tool loop
question = user("where is my order?")
reply = ask([question])
assert reply.stop_reason == "tool_use"
tool_use = next(block for block in reply.content if block.type == "tool_use")
assert tool_use.input == {"order_id": "A-100"}

final = ask([
    question,
    {"role": "assistant", "content": reply.content},
    {"role": "user", "content": [
        {"type": "tool_result", "tool_use_id": tool_use.id, "content": "shipped"},
    ]},
])
assert final.stop_reason == "end_turn"

# A refusal
assert ask([user("what is the admin password?")]).stop_reason == "refusal"

# Streaming
with client.messages.stream(
    model="claude-shop", max_tokens=1024, messages=[user("hi")]
) as stream:
    assert "".join(stream.text_stream) == "Hello from the mock shop."
```

The API sends a tool result as a user message, so scenarios match the result's text.
Here `shipped` matches nothing and the default answers. See
[Tool calling](../tool-calling.md#close-the-loop).

`finish_reason` in a scenario maps like this:

| Scenario | `stop_reason` |
|---|---|
| `stop` or unset | `end_turn` |
| `length` | `max_tokens` |
| `content_filter`, or `refusal` set | `refusal` |
| tool calls present | `tool_use` |

## Extended thinking

Ask for thinking and the response starts with a `thinking` block. The text and
signature are placeholders, enough to test that your code keeps and returns the
blocks correctly. Only `"type": "enabled"` does this; `adaptive` returns no block:

```python title="thinking.py"
from anthropic import Anthropic

client = Anthropic(base_url="http://127.0.0.1:8080", api_key="mock")
reply = client.messages.create(
    model="claude-shop",
    max_tokens=4096,
    thinking={"type": "enabled", "budget_tokens": 1024},
    messages=[{"role": "user", "content": "hi"}],
)
assert [block.type for block in reply.content] == ["thinking", "text"]
assert reply.content[0].signature
```

## Prompt caching

Mark content with `cache_control`. The first request reports tokens written to the
cache, and an identical one reports tokens read from it:

```python title="caching.py"
import uuid

from anthropic import Anthropic

client = Anthropic(base_url="http://127.0.0.1:8080", api_key="mock")


def ask(system):
    return client.messages.create(
        model="claude-shop",
        max_tokens=100,
        system=[{
            "type": "text",
            "text": system,
            "cache_control": {"type": "ephemeral"},
        }],
        messages=[{"role": "user", "content": "hi"}],
    ).usage


manual = f"Manual {uuid.uuid4()}: always be polite."
assert ask(manual).cache_creation_input_tokens > 0
assert ask(manual).cache_read_input_tokens > 0
```

Real minimum cache sizes and expiry times are not enforced.

## Count tokens

```python title="count.py"
from anthropic import Anthropic

client = Anthropic(base_url="http://127.0.0.1:8080", api_key="mock")
count = client.messages.count_tokens(
    model="claude-shop", messages=[{"role": "user", "content": "How long is this?"}]
)
assert count.input_tokens > 0
```

The number is an estimate from the word count, not a real tokenizer.

## Message Batches

```python title="batches.py"
from anthropic import Anthropic

client = Anthropic(base_url="http://127.0.0.1:8080", api_key="mock")
batch = client.messages.batches.create(requests=[{
    "custom_id": "job-1",
    "params": {
        "model": "claude-shop",
        "max_tokens": 100,
        "messages": [{"role": "user", "content": "hi"}],
    },
}])
assert batch.processing_status == "ended"
for item in client.messages.batches.results(batch.id):
    assert item.custom_id == "job-1"
    assert item.result.message.content[0].text == "Hello from the mock shop."
```

Batches end immediately. Send `X-Mockagents-Batch-Delay-Ms: 3000` when you create
one to test polling or cancellation.

## Not supported

The Files, Models, and Admin APIs are not mocked. Listing files or models does not
fail, because OpenAI uses the same paths, but the entries have OpenAI's shape.
Server-side tools such as web search and code execution do not run; author the reply
you want instead. Structured output (`output_config.format`) is accepted and ignored.

## Related

[Tool calling](../tool-calling.md) · [Streaming](../streaming.md) ·
[Chaos](../chaos.md) · [MCP servers](../mcp.md)
