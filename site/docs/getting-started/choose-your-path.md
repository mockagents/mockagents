# Choose your path

MockAgents can stand in for a model provider, a tool server, a vector database,
or a whole multi-agent system. You will not need all of it. Find the row that
matches what you are doing and start there.

## I want to…

| Goal | Start here | Then |
|---|---|---|
| Practice a specific feature and check the result | [Hands-on labs](labs/index.md) | [First request](labs/setup.md) |
| Run sample applications locally | [Developer workshop](workshop.md) | [Examples and demos](../guides/examples-and-demos.md) |
| Build application-level acceptance checks | [Integration projects](feature-guides/index.md) | [Test in CI](ci.md) |
| Try it once and see a response | [Quickstart](quickstart.md) | [Core concepts](core-concepts.md) |
| Understand how a request picks a response | [Core concepts](core-concepts.md) | [YAML schema](../guides/yaml-schema.md) |
| Write my own mock agent from scratch | [Build your first agent](first-agent.md) | [Tool calling](../guides/tool-calling.md) |
| Test my application code against a mock model | [Testing AI agents](../guides/testing-agents.md) | [Framework testing](../guides/framework-testing.md) |
| Run it in a container | [Run with Docker](docker.md) | [Deployment](../guides/deployment.md) |
| Run it on every pull request | [Test in CI](ci.md) | [Contract testing](../guides/contract-testing.md) |
| Share one server between teams | [Run a team server](team-server.md) | [Multi-tenancy](../guides/multi-tenancy.md) |
| Replace another mocking tool | [From AIMock](../guides/migrate-aimock.md), [MSW](../guides/migrate-msw.md), or [ad hoc mocks](../guides/migrate-ad-hoc-mocks.md) | [Test suites](../guides/test-suites.md) |

## Which client do you use?

These are **local API addresses**. The documentation website hosts the guides.
To send requests, [start a server](quickstart.md#3-start-the-mock-server) on the
same machine as your client. Use the base URL below, substitute your port if you
changed it and supply dummy credentials for local tests. See the
[Docker networking guide](docker.md) for clients in containers.

| Client | Base URL | Guide |
|---|---|---|
| OpenAI SDK | `http://127.0.0.1:8080/v1` | [OpenAI](../guides/providers/openai.md) |
| Azure OpenAI SDK | `http://127.0.0.1:8080` (as `azure_endpoint`) | [Azure OpenAI](../guides/providers/azure-openai.md) |
| Anthropic SDK | `http://127.0.0.1:8080` | [Anthropic](../guides/providers/anthropic.md) |
| Google Gen AI SDK | `http://127.0.0.1:8080` | [Gemini](../guides/providers/gemini.md) |
| AWS SDK (Bedrock Runtime) | `http://127.0.0.1:8080` (as `endpoint_url`) | [Amazon Bedrock](../guides/providers/bedrock.md) |
| Ollama client | `http://127.0.0.1:8080` (as `host`) | [Ollama](../guides/providers/ollama.md) |
| OpenAI Realtime (WebSocket) | `ws://127.0.0.1:8080/v1/realtime` | [Realtime API](../guides/realtime.md) |
| MCP client | `http://127.0.0.1:8081/mcp` or stdio | [MCP servers](../guides/mcp.md) |
| A2A client | `http://127.0.0.1:8083` | [A2A agents](../guides/a2a.md) |
| Qdrant, Pinecone, Chroma | see guide | [VectorMock](../guides/vector-mock.md) |
| Tavily, Cohere Rerank | see guide | [Search and rerank](../guides/search-rerank.md) |

MCP and A2A mocks are separate commands (`mockagents mcp`, `mockagents a2a`)
with their own ports. Everything else is served by `mockagents start`.

## Write mocks, or record them?

There are two ways to get responses, and they suit different jobs.

**Write YAML** when you want to control the behaviour: a specific tool call, a
refusal, a rate limit, a hallucination. You decide what the model says, and the
file documents the case you are testing. This is what most of these guides cover.

**Record and replay** when you want to pin what a real provider said. You proxy
real traffic once, commit the cassette, and replay it without network access.
See [Record and replay](../guides/record-replay.md).

You can use both in one project.

## What MockAgents does not do

- It does not run a model. Responses come from your YAML, from a cassette, or
  from deterministic generators (embeddings, structured outputs, moderation).
- It does not judge answer quality. It tests how your code *reacts* to an answer.
- Token counts are estimates based on word count, so do not use them for billing.

See the [feature matrix](../reference/feature-matrix.md) for everything that is
supported, provider by provider.
