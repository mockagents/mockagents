# Examples and demos

The repository has ready-made agents to copy from and complete applications to run. You need
a checkout:

```bash
git clone https://github.com/mockagents/mockagents.git
cd mockagents
mockagents start --agents-dir examples
```

!!! note
    Six examples use the model `gpt-4o`, and only one of them, `code-assistant.yaml`, answers
    that name. To try another one, copy it to its own folder.

## Example agents

Files are in [`examples/`](https://github.com/mockagents/mockagents/tree/main/examples).

| You want to see | File |
|---|---|
| The smallest useful agent | `minimal-agent.yaml` |
| Tool calls | `weather-agent.yaml`, `customer-support-agent.yaml` |
| Tool routing with a test suite | `tool-routing-agent.yaml`, `tool-routing-suite.yaml` |
| A coding assistant | `code-assistant.yaml` |
| A support flow with a planted false claim | `support-flow-agent.yaml` |
| Image input | `vision-agent.yaml` |
| Structured JSON output | `structured-output-agent.yaml` |
| Strict tool schemas | `strict-tools-agent.yaml` |
| Hallucinations | `hallucination-agent.yaml` |
| Errors and latency | `chaos-agent.yaml`, `access-denied-agent.yaml`, `semantic-errors-agent.yaml` |
| Failing first, then recovering | `flaky-then-healthy-agent.yaml` |
| Dropped connections and broken streams | `connection-fault-agent.yaml`, `stream-faults-agent.yaml` |
| Realistic latency for load tests | `load-target-agent.yaml`, `loadtest/` |
| Gemini | `gemini-agent.yaml` |
| Realtime voice | `realtime-voice-agent.yaml` |
| Retrieval | `rag-agent.yaml`, `rag-vector-collection.yaml` |
| A pipeline with a test suite | `research-pipeline.yaml`, `research-suite.yaml`, `web-researcher.yaml`, `summary-writer.yaml` |
| An MCP server | `weather-mcp.yaml` |
| An A2A agent | `a2a-server.yaml` |

`mockagents init --template <name>` creates a project from one of five starting points:
`basic`, `customer-support`, `rag`, `coding-agent`, or `planner`. See
[Scenario packs](scenario-packs.md).

## Framework recipes

[`examples/frameworks/`](https://github.com/mockagents/mockagents/tree/main/examples/frameworks)
has tests for the OpenAI Agents SDK, LangGraph, CrewAI, and the Vercel AI SDK. They all use
one mock agent and run in the project's CI, so they stay up to date.
[Framework testing](framework-testing.md) explains them.

## Demo applications

Each demo is a small, complete application with its own README. None needs a provider key.

| Demo | Shows |
|---|---|
| [Developer workshop](../getting-started/workshop.md) | 12 local exercises, three standalone clients and a live MockAgents dashboard. Python, TypeScript and Go |
| [`agent-playground`](https://github.com/mockagents/mockagents/tree/main/demo/agent-playground) | 23 agents and 4 workflows with an API, a web UI, and a CLI. Go |
| [`customer-support-agent`](https://github.com/mockagents/mockagents/tree/main/demo/customer-support-agent) | A triage agent with tools. OpenAI Agents SDK, Chat Completions |
| [`customer-support-agent-claude`](https://github.com/mockagents/mockagents/tree/main/demo/customer-support-agent-claude) | The same agent with the Claude Agent SDK |
| [`customer-support-agent-google-adk`](https://github.com/mockagents/mockagents/tree/main/demo/customer-support-agent-google-adk) | The same agent with Google ADK, on Gemini or LiteLLM |
| [`responses-api-agent`](https://github.com/mockagents/mockagents/tree/main/demo/responses-api-agent) | OpenAI Agents SDK over the Responses API |
| [`rag-agent`](https://github.com/mockagents/mockagents/tree/main/demo/rag-agent) | Retrieval with a guardrail that catches a false citation |

Start with `rag-agent` if you want to see *why* people mock a model: its tests cover an empty
index and a made-up citation, which a real model will not produce on demand.
