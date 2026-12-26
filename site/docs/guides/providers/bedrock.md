# Amazon Bedrock

Covers the Converse API: `Converse` and `ConverseStream`.

## Connect

Point the Bedrock **Runtime** client at the server. The AWS SDK insists on
credentials, so give it dummy ones. Signatures are not checked.

```yaml title="agents/bedrock.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: bedrock-shop
spec:
  protocol: bedrock-converse
  model: anthropic.claude-shop-v1:0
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
      - name: filtered
        match: { content_contains: password }
        response:
          content: "I can't share credentials."
          finish_reason: content_filter
      - name: default
        response:
          content: "Hello from the mock shop."
```

```python title="bedrock.py"
import boto3

client = boto3.client(
    "bedrock-runtime",
    endpoint_url="http://127.0.0.1:8080",
    region_name="us-east-1",
    aws_access_key_id="mock",
    aws_secret_access_key="mock",
)
model = "anthropic.claude-shop-v1:0"


def user(text):
    return [{"role": "user", "content": [{"text": text}]}]


# Text
reply = client.converse(modelId=model, messages=user("hi"))
assert reply["output"]["message"]["content"][0]["text"] == "Hello from the mock shop."
assert reply["stopReason"] == "end_turn"

# Tool use
reply = client.converse(modelId=model, messages=user("where is my order?"))
assert reply["stopReason"] == "tool_use"
tool = next(b["toolUse"] for b in reply["output"]["message"]["content"] if "toolUse" in b)
assert tool["input"] == {"order_id": "A-100"}

# Filtered content
reply = client.converse(modelId=model, messages=user("admin password?"))
assert reply["stopReason"] == "content_filtered"

# Streaming
stream = client.converse_stream(modelId=model, messages=user("hi"))["stream"]
text = "".join(
    e["contentBlockDelta"]["delta"].get("text", "")
    for e in stream
    if "contentBlockDelta" in e
)
assert text == "Hello from the mock shop."
```

## Details

- `spec.model` must equal the full `modelId`, including any region prefix or
  version suffix you use in code.
- Streams use the binary AWS event-stream format that the SDKs expect. The
  `streaming` block of an agent (pacing, truncation) does not apply to them.
- Errors carry an `x-amzn-errortype` header, so boto3 raises the usual exceptions,
  such as `ThrottlingException` for an injected `429`.
- A tool result is matched like a user message, but only its `text` content, not
  `json`. See [Tool calling](../tool-calling.md#close-the-loop).

!!! warning "Use `content`, not `refusal`"
    A scenario that sets only `refusal` returns an empty message with
    `end_turn` on this API. Set `content` and `finish_reason: content_filter`, as
    the example does.

## Not supported

`InvokeModel`, guardrails, agents, and knowledge bases are not mocked, and
`toolChoice` is ignored.
