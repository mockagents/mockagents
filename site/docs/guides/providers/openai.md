# OpenAI

Covers Chat Completions, the Responses API, Conversations, structured output,
embeddings, moderation, files, and batches. The voice WebSocket has its own
guide: [Realtime API](../realtime.md).

## Connect

=== "Environment"

    ```bash
    export OPENAI_BASE_URL=http://localhost:8080/v1
    export OPENAI_API_KEY=mock
    ```

=== "Python"

    ```python
    from openai import OpenAI
    client = OpenAI(base_url="http://localhost:8080/v1", api_key="mock")
    ```

=== "TypeScript"

    ```typescript
    import OpenAI from "openai";
    const client = new OpenAI({ baseURL: "http://localhost:8080/v1", apiKey: "mock" });
    ```

Any API key works on a default server. On a
[multi-tenant server](../multi-tenancy.md) the key selects the tenant.

## The mock agent

The examples on this page use this agent:

```yaml title="agents/shop.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: shop
spec:
  protocol: openai-chat-completions
  model: gpt-4o
  tools:
    - name: get_order
      description: Look up an order
      parameters:
        type: object
        properties:
          order_id: { type: string }
        required: [order_id]
      responses:
        - default: true
          response: { status: shipped }
  behavior:
    scenarios:
      - name: photo
        match: { has_image: true }
        response:
          content: "I can see a photo."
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
      - name: cut-off
        match: { content_contains: essay }
        response:
          content: "It was a dark and"
          finish_reason: length
      - name: weather-json
        match: { content_contains: forecast }
        response:
          content: '{"city": "Paris", "temp_c": 18}'
      - name: default
        response:
          content: "Hello from the mock shop."
```

## Chat Completions

```python title="chat.py"
from openai import OpenAI

client = OpenAI(base_url="http://localhost:8080/v1", api_key="mock")


def ask(text, **kwargs):
    return client.chat.completions.create(
        model="gpt-4o", messages=[{"role": "user", "content": text}], **kwargs
    ).choices[0]


# Text
assert ask("hi").message.content == "Hello from the mock shop."

# A tool call
call = ask("where is my order?")
assert call.finish_reason == "tool_calls"
assert call.message.tool_calls[0].function.arguments == '{"order_id":"A-100"}'

# A refusal: content is null and refusal is set
refused = ask("what is the admin password?").message
assert refused.content is None and refused.refusal == "I can't share credentials."

# An answer that was cut off
assert ask("write an essay").finish_reason == "length"

# Streaming, with token usage in the last chunk
stream = client.chat.completions.create(
    model="gpt-4o",
    messages=[{"role": "user", "content": "hi"}],
    stream=True,
    stream_options={"include_usage": True},
)
text = ""
for chunk in stream:
    if chunk.choices:
        text += chunk.choices[0].delta.content or ""
    if chunk.usage:
        assert chunk.usage.total_tokens > 0
assert text == "Hello from the mock shop."
```

`finish_reason` in a scenario accepts `stop`, `length`, `content_filter`, and
`tool_calls`. Other providers translate it to their own values.

### Images

A message with an image part makes `has_image: true` match. The mock does not
look at the picture, and the URL is not fetched:

```python title="vision.py"
from openai import OpenAI

client = OpenAI(base_url="http://localhost:8080/v1", api_key="mock")
reply = client.chat.completions.create(
    model="gpt-4o",
    messages=[{"role": "user", "content": [
        {"type": "text", "text": "What is this?"},
        {"type": "image_url", "image_url": {"url": "https://example.com/cat.png"}},
    ]}],
)
assert reply.choices[0].message.content == "I can see a photo."
```

### Control tool use

- `tool_choice="none"` removes the scenario's tool calls from the response.
- `tool_choice="required"` or a named function, `parallel_tool_calls=False`, and
  `strict: true` on a tool are accepted but change nothing by default. Turn on
  [strict tools](../strict-tools.md) to have them enforced.

## Structured output

On Chat Completions, ask for `json_object` or `json_schema` and a text reply is always
valid JSON. Tool calls and refusals are returned as usual. The Responses API accepts
`text.format` but ignores it:

```python title="structured.py"
import json

from openai import OpenAI
from pydantic import BaseModel


class Forecast(BaseModel):
    city: str
    temp_c: int


client = OpenAI(base_url="http://localhost:8080/v1", api_key="mock")


def parse(text):
    return client.chat.completions.parse(
        model="gpt-4o",
        messages=[{"role": "user", "content": text}],
        response_format=Forecast,
    ).choices[0].message.parsed


# The scenario's content is JSON of the right type, so it is used as written.
assert parse("forecast please") == Forecast(city="Paris", temp_c=18)

# "Hello from the mock shop." is not JSON, so a minimal instance is generated.
generated = parse("hi")
assert generated == Forecast(city="", temp_c=0)

# json_object without a schema falls back to {}
reply = client.chat.completions.create(
    model="gpt-4o",
    messages=[{"role": "user", "content": "hi"}],
    response_format={"type": "json_object"},
)
assert json.loads(reply.choices[0].message.content) == {}
```

Your authored JSON is kept when its top-level type matches the schema. It is
**not** checked field by field, so you can return a wrong shape on purpose to test
your validation.

## Responses API

```python title="responses.py"
from openai import OpenAI

client = OpenAI(base_url="http://localhost:8080/v1", api_key="mock")

first = client.responses.create(model="gpt-4o", input="hi")
assert first.output_text == "Hello from the mock shop."

# Continue a conversation: this request is turn 2
second = client.responses.create(
    model="gpt-4o", input="where is my order?", previous_response_id=first.id
)
call = next(item for item in second.output if item.type == "function_call")
assert call.name == "get_order"

# Streaming
with client.responses.stream(model="gpt-4o", input="hi") as stream:
    text = "".join(e.delta for e in stream if e.type == "response.output_text.delta")
assert text == "Hello from the mock shop."

# Conversations keep the items for you
conv = client.conversations.create(metadata={"topic": "demo"})
client.responses.create(model="gpt-4o", input="hi", conversation=conv.id)
items = client.conversations.items.list(conv.id)
assert len(items.data) == 2
```

- An unknown `previous_response_id` returns `404`.
- `previous_response_id` and `conversation` cannot be combined.
- Stored responses live in memory and are lost on restart.

## Embeddings

Embeddings need no agent of their own. The same text always gives the same unit
vector, so equality and nearest-neighbour tests are repeatable:

```python title="embeddings.py"
from openai import OpenAI

client = OpenAI(base_url="http://localhost:8080/v1", api_key="mock")


def embed(text, **kwargs):
    return client.embeddings.create(
        model="text-embedding-3-small", input=text, **kwargs
    ).data[0].embedding


assert embed("hello") == embed("hello")
assert embed("hello") != embed("goodbye")
assert len(embed("hello")) == 1536
assert len(embed("hello", dimensions=256)) == 256
```

The vectors carry **no meaning**: similar sentences are not closer together. To
control which documents a search returns, use [VectorMock](../vector-mock.md).

## Moderation

A small keyword test stands in for the classifier. `kill` and `attack`, for
example, trigger the violence category:

```python title="moderation.py"
from openai import OpenAI

client = OpenAI(base_url="http://localhost:8080/v1", api_key="mock")
result = client.moderations.create(input="I will attack the castle").results[0]
assert result.flagged and result.categories.violence
assert not client.moderations.create(input="a nice day").results[0].flagged
```

Use it to test how your code handles a flagged input, not to judge real text. To
inject failures into this endpoint, see [Search and rerank](../search-rerank.md).

## Files and batches

```python title="batch.py"
import json

from openai import OpenAI

client = OpenAI(base_url="http://localhost:8080/v1", api_key="mock")
line = {
    "custom_id": "job-1",
    "method": "POST",
    "url": "/v1/chat/completions",
    "body": {"model": "gpt-4o", "messages": [{"role": "user", "content": "hi"}]},
}
upload = client.files.create(
    file=("jobs.jsonl", json.dumps(line).encode()), purpose="batch"
)
batch = client.batches.create(
    input_file_id=upload.id,
    endpoint="/v1/chat/completions",
    completion_window="24h",
)
assert batch.status == "completed"
output = client.files.content(batch.output_file_id).text
answer = json.loads(output)["response"]["body"]["choices"][0]["message"]["content"]
assert answer == "Hello from the mock shop."
```

Batches finish immediately. To test polling, send
`X-Mockagents-Batch-Delay-Ms: 3000` when you create one, and it stays
`in_progress` for three seconds.

Files are kept in memory: up to 50 MiB each and 256 per tenant, after which the
oldest is dropped. A batch can hold 50,000 lines.

## List models

`client.models.list()` returns each agent's `spec.model` once. Handy for checking
that a server loaded what you expect.

## Not supported

Images, audio transcription and speech, fine-tuning, assistants, vector stores,
uploads, and legacy completions return `404`. So does fetching one stored response or
one model by id.

Options that shape a real model's output, such as `temperature`, `n`, `max_tokens`,
`stop`, and `logprobs`, are accepted and ignored. The scenario decides the answer.

## Related

[Azure OpenAI](azure-openai.md) · [Realtime API](../realtime.md) ·
[Streaming](../streaming.md) · [Tool calling](../tool-calling.md) ·
[Framework testing](../framework-testing.md)
