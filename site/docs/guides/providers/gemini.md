# Google Gemini

Covers `generateContent`, `streamGenerateContent`, and `countTokens`, under both
`/v1` and `/v1beta`.

## Connect

=== "Environment"

    ```bash
    export GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:8080
    export GEMINI_API_KEY=mock
    ```

=== "Python"

    ```python
    from google import genai
    client = genai.Client(
        api_key="mock",
        http_options={"base_url": "http://127.0.0.1:8080"},
    )
    ```

=== "TypeScript"

    ```typescript
    import { GoogleGenAI } from "@google/genai";
    const client = new GoogleGenAI({
      apiKey: "mock",
      httpOptions: { baseUrl: "http://127.0.0.1:8080" },
    });
    ```

=== "curl"

    ```bash
    curl -s "http://127.0.0.1:8080/v1/models/gemini-shop:generateContent" \
      -d '{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}'
    ```

The base URL is the server root. The SDK adds the API version itself: `/v1` from
release 3.0, `/v1beta` before it. Both give the same answers.

!!! note "MockAgents 0.5.0 and older"
    These serve `/v1beta` only, so version 3 of the Google Gen AI SDK gets `404 page
    not found`. Upgrade, or set `GOOGLE_GENAI_API_VERSION=v1beta`.

## Example

```yaml title="agents/gemini.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: gemini-shop
spec:
  protocol: google-gemini
  model: gemini-shop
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
      - name: blocked
        match: { content_contains: password }
        response:
          refusal: "I can't share credentials."
      - name: default
        response:
          content: "Hello from the mock shop."
```

```python title="gemini.py"
from google import genai

client = genai.Client(
    api_key="mock",
    http_options={"base_url": "http://127.0.0.1:8080"},
)
model = "gemini-shop"

# Text
assert client.models.generate_content(model=model, contents="hi").text == (
    "Hello from the mock shop."
)

# A function call
reply = client.models.generate_content(model=model, contents="where is my order?")
assert reply.function_calls[0].name == "get_order"
assert reply.function_calls[0].args == {"order_id": "A-100"}

# A refusal arrives as finishReason SAFETY
blocked = client.models.generate_content(model=model, contents="admin password?")
assert blocked.candidates[0].finish_reason.name == "SAFETY"

# Streaming
chunks = client.models.generate_content_stream(model=model, contents="hi")
assert "".join(chunk.text or "" for chunk in chunks) == "Hello from the mock shop."

# Token counting (an estimate)
assert client.models.count_tokens(model=model, contents="hello there").total_tokens > 0
```

## Details

| Topic | Behaviour |
|---|---|
| Model name | Taken from the URL: `/v1/models/{model}:generateContent`, or the same under `/v1beta` |
| Finish reasons | `stop` → `STOP`, `length` → `MAX_TOKENS`, `content_filter` or a refusal → `SAFETY` |
| Tool use | `toolConfig.functionCallingConfig.mode: NONE` removes function calls. `ANY` is enforced only with [strict tools](../strict-tools.md) |
| Tool results | Matched like a user message. See [Tool calling](../tool-calling.md#close-the-loop) |
| Images | `inlineData` or `fileData` with an `image/*` type makes `has_image` match |
| Streaming | With `?alt=sse`, which the SDK uses, [pacing and stream faults](../streaming.md) apply. Without it the server returns a JSON array at once |
| Browser apps | `@google/genai` works from a web page whose origin [`--cors-origins`](../cli-reference.md) allows |

## Not supported

Vertex AI paths, embeddings, file upload, context caching, and the Live API are
not mocked. Any other method on a model returns `404`.

JSON mode and response schemas are accepted and ignored. Write the JSON you want as the
scenario's `content`.
