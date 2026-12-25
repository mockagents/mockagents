# Feature matrix

What MockAgents supports, and what it does not. ✅ supported · *partly* · – not supported

Try the [hands-on labs](../getting-started/labs/index.md) to see these features in action.
Start by [comparing the same request across providers](../getting-started/labs/providers.md).

## Model APIs

| Feature | OpenAI Chat | OpenAI Responses | Anthropic | Gemini | Bedrock Converse | Ollama chat |
|---|:-:|:-:|:-:|:-:|:-:|:-:|
| Text and templates | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Tool calls, also in parallel | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| `tool_choice: none` | ✅ | ✅ | ✅ | ✅ | – | – |
| Strict tool checks | ✅ | ✅ | ✅ | ✅ | partly | partly |
| Answers that follow a JSON schema | ✅ | – | – | – | – | – |
| Image input (`has_image`) | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Refusals | ✅ | ✅ | ✅ | ✅ | – | – |
| Streaming | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Stream pacing | ✅ | partly | ✅ | ✅ | – | – |
| Truncated and malformed streams | ✅ | – | ✅ | ✅ | – | – |
| Injected errors in native format | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Server-side conversation state | – | ✅ | – | – | – | – |
| Extended thinking | – | – | ✅ | – | – | – |
| Prompt-cache accounting | – | – | ✅ | – | – | – |
| Token-count endpoint | – | – | ✅ | ✅ | – | – |
| Batches | ✅ | ✅ | ✅ | – | – | – |

[Azure OpenAI](../guides/providers/azure-openai.md) matches *OpenAI Chat*, plus embeddings,
without batches.

Where a cell says –, the option is accepted and has no effect. For example, a Gemini request
with `responseSchema` gets the text of the scenario. Write the JSON yourself in `content` if
you need it. The last two rows are endpoints of their own: there, – means `404`.

## Other endpoints

| Service | Supported | Guide |
|---|---|---|
| OpenAI Realtime | WebSocket sessions, audio, voice activity detection, tools | [Realtime](../guides/realtime.md) |
| Embeddings | OpenAI and Azure; deterministic vectors | [OpenAI](../guides/providers/openai.md#embeddings) |
| Moderation | OpenAI; keyword-based | [OpenAI](../guides/providers/openai.md#moderation) |
| Files, Conversations | OpenAI; in memory | [OpenAI](../guides/providers/openai.md#files-and-batches) |
| MCP | HTTP and stdio; tools, resources, prompts, completions | [MCP](../guides/mcp.md) |
| A2A | JSON-RPC; tasks and streaming | [A2A](../guides/a2a.md) |
| Vector databases | Subsets of the Qdrant, Pinecone, and Chroma HTTP APIs. The official `chromadb` client cannot connect, and current `qdrant-client` versions cannot search | [VectorMock](../guides/vector-mock.md) |
| Search and rerank | Tavily search, Cohere rerank | [Search and rerank](../guides/search-rerank.md) |

## Testing

| Feature | Guide |
|---|---|
| YAML test suites with 13 assertion types; text, JSON, JUnit output | [Test suites](../guides/test-suites.md) |
| Contract extraction and comparison | [Contract testing](../guides/contract-testing.md) |
| Fault injection | [Chaos](../guides/chaos.md) |
| Hallucination fixtures | [Hallucination testing](../guides/hallucination-testing.md) |
| Record, replay, and import of cassettes, for OpenAI- and Anthropic-style endpoints only | [Record and replay](../guides/record-replay.md) |
| Comparison with the live provider | [Provider drift](../guides/provider-drift.md) |
| Load testing | [Load testing](../guides/load-testing.md) |
| Python, TypeScript, and Go SDKs; pytest and Vitest integration | [Python](../sdk/python-sdk.md), [TypeScript](../sdk/typescript-sdk.md), [Go](../sdk/go-sdk.md) |
| GitHub Actions and GitLab templates | [CI](../getting-started/ci.md) |

## Running it

| Feature | Guide |
|---|---|
| Hot reload, CLI, and API for managing agents | [Managing agents](../guides/managing-agents.md) |
| Web console | [Web console](../guides/web-console.md) |
| Tenants, roles, API keys, OIDC single sign-on, audit log | [Multi-tenancy](../guides/multi-tenancy.md) |
| Cost estimates, rate limits, spend caps | [Costs and quotas](../guides/costs-and-quotas.md) |
| Request log with live view | [Interaction logs](../guides/interaction-logs.md) |
| Prometheus metrics, OpenTelemetry traces, health checks | [Observability](../guides/observability.md) |
| Docker, Compose, and Helm | [Deployment](../guides/deployment.md) |

## Not available

- Running a real model, or judging answers.
- Image generation, speech, transcription over HTTP, fine-tuning, assistants, and the old
  `/v1/completions`.
- Vertex AI, Bedrock `InvokeModel`, and Ollama `generate` or `embed`.
- Several replicas that share agents, sessions, or logs.
