# Model providers

One MockAgents server speaks five provider APIs at the same time, on one port.
You point the official SDK at it and keep the rest of your code.

| Provider | Point this at the server | Guide |
|---|---|---|
| OpenAI | `base_url="http://localhost:8080/v1"` | [OpenAI](openai.md) |
| Azure OpenAI | `azure_endpoint="http://localhost:8080"` | [Azure OpenAI](azure-openai.md) |
| Anthropic | `base_url="http://localhost:8080"` | [Anthropic](anthropic.md) |
| Google Gemini | `http_options={"base_url": "http://localhost:8080", "api_version": "v1beta"}` | [Gemini](gemini.md) |
| Amazon Bedrock | `endpoint_url="http://localhost:8080"` | [Bedrock](bedrock.md) |
| Ollama | `host="http://localhost:8080"` | [Ollama](ollama.md) |

!!! tip "Mind the `/v1`"
    The OpenAI SDK needs `/v1` in its base URL. The Anthropic, Gemini, Bedrock,
    and Ollama clients add their own path, so they must *not* have it. A wrong
    base URL is the most common reason for a `404`.

## One agent, any API

The agent definition is the same for every provider. Only `spec.protocol` and
`spec.model` change:

```yaml
spec:
  protocol: anthropic-messages   # which API this mock is written for
  model: claude-sonnet-mock      # what clients send as the model name
```

| `protocol` | API |
|---|---|
| `openai-chat-completions` | OpenAI and Azure OpenAI |
| `anthropic-messages` | Anthropic Messages |
| `google-gemini` | Gemini `generateContent` |
| `bedrock-converse` | Amazon Bedrock Converse |
| `ollama-chat` | Ollama chat |

Requests are routed by **model name**, not by protocol. An agent therefore
answers on every endpoint, in that endpoint's wire format. See
[how a request finds its agent](../../getting-started/core-concepts.md#how-a-request-finds-its-agent).

## What each API supports

| | OpenAI Chat | OpenAI Responses | Anthropic | Gemini | Bedrock | Ollama |
|---|:-:|:-:|:-:|:-:|:-:|:-:|
| Text and templates | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Tool calls | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Streaming | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Stream pacing | ✅ | Chunk size and delay | ✅ | ✅ (SSE only) | – | – |
| Broken streams | ✅ | – | ✅ | ✅ (SSE only) | – | – |
| Structured output enforced | ✅ | – | – | – | – | – |
| Image input | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Refusals | ✅ | ✅ | ✅ | ✅ | ⚠️ | ⚠️ |
| Batches | ✅ | ✅ | ✅ | – | – | – |
| Token counting endpoint | – | – | ✅ | ✅ | – | – |

⚠️ A scenario that only sets `refusal` produces an empty reply on Bedrock and
Ollama. Use `content` there, with `finish_reason: content_filter` on Bedrock.

The [feature matrix](../../reference/feature-matrix.md) has the complete list.

## Faults look native

Injected errors use the provider's own error format, so SDK exception types and
retry logic behave as they do in production. A `429` raises
`openai.RateLimitError` from one SDK and `anthropic.RateLimitError` from the
other. See [Chaos and fault injection](../chaos.md).

The OpenAI, Anthropic, and AWS SDKs retry failed requests by themselves, so one injected
fault may never reach your code. To see it, create the OpenAI or Anthropic client with
`max_retries=0`, or the boto3 client with
`config=Config(retries={"total_max_attempts": 1})`.
