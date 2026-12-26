# Ollama

Covers the chat endpoint, `POST /api/chat`.

```yaml title="agents/ollama.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: local-llama
spec:
  protocol: ollama-chat
  model: llama-shop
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
      - name: default
        response:
          content: "Hello from the mock shop."
```

```python title="local.py"
from ollama import Client

client = Client(host="http://127.0.0.1:8080")


def user(text):
    return [{"role": "user", "content": text}]


# Text
reply = client.chat(model="llama-shop", messages=user("hi"))
assert reply.message.content == "Hello from the mock shop."

# Tool calls
reply = client.chat(model="llama-shop", messages=user("where is my order?"))
assert reply.message.tool_calls[0].function.arguments == {"order_id": "A-100"}

# Streaming
chunks = client.chat(model="llama-shop", messages=user("hi"), stream=True)
assert "".join(chunk.message.content for chunk in chunks) == "Hello from the mock shop."
```

You can also set `OLLAMA_HOST=http://127.0.0.1:8080` and leave your code alone.

## Details

- The raw API streams unless you send `"stream": false`, as real Ollama does. The
  Python client sends `false` for you.
- A stream has two lines: one with the whole answer and a final one with
  `"done": true`. The agent's `streaming` block does not change this.
- A scenario that sets only `refusal` gives an empty message. Use `content`.

## Not supported

`/api/generate`, `/api/embed`, `/api/tags`, and model management are not mocked.
Ollama's OpenAI-compatible endpoint is: use the [OpenAI guide](openai.md) with
`base_url="http://127.0.0.1:8080/v1"`.

The `format` option (structured output) is accepted and ignored.
