# Scenario Packs

Ready-to-run example agents that cover common AI-app shapes — copy one into your
`agents/` dir and point your app at the mock. Each pack composes the same
primitives: scenario matching, tool calls, streaming, chaos/faults, and
hallucination fixtures.

```bash
mkdir -p agents && cp examples/support-flow-agent.yaml agents/
mockagents start --agents-dir agents
```

In another terminal, configure the OpenAI client before starting your application.

```bash
export OPENAI_BASE_URL=http://127.0.0.1:8080/v1
export OPENAI_API_KEY=mock
```

!!! warning "Load one pack at a time"
    You can start the server on the whole `examples/` directory, but requests are
    routed by `spec.model`, and six example agents share `model: gpt-4o`. Every
    `gpt-4o` request then goes to `code-assistant`, so the support, tool-routing,
    connection-fault, and weather agents are loaded but unreachable. Agents with
    a model of their own (see the [table](#packs)) work either way.

## Scaffold a starter pack

Prefer a fresh project over copy-paste? `mockagents init --template <name>`
scaffolds a ready-to-run project (agent + a matching TestSuite + README) from a
curated pack:

```bash
mockagents init --list-templates                 # see what's available
mockagents init my-bot --template customer-support
cd my-bot
mockagents validate agents
mockagents test --agents-dir agents tests/support-suite.yaml
mockagents start --agents-dir agents
```

| `--template` | Scaffolds |
|---|---|
| `basic` | Minimal single agent: greeting, a tool call, and a default fallback. |
| `customer-support` | First-line support flow — greeting, order-lookup tool, refunds, escalation. |
| `rag` | Retrieval agent with a **grounded** answer and an **ungrounded** hallucination fixture. |
| `coding-agent` | Coding assistant with **multi-step** tool use (read a file, then edit it). |
| `planner` | Multi-step planner that decomposes a goal and runs one step at a time. |

Every template ships a TestSuite that passes out of the box: a working starting
point you edit toward your own assertions. The suites live in `tests/`, so a bare
`mockagents test` reports `no test suites found`; pass the file as above, or use
`mockagents test --suites-dir tests` to run them all.

## Packs

| Pack (`examples/…`) | Demonstrates |
|---|---|
| [`minimal-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/minimal-agent.yaml) | The smallest valid agent; no `spec.model`, so call it as `mock-agent` |
| [`support-flow-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/support-flow-agent.yaml) | **Customer-support flow** — greeting + order-lookup (tool call) + an **ungrounded** policy answer (hallucination fixture) |
| [`tool-routing-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/tool-routing-agent.yaml) + [`-suite.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/tool-routing-suite.yaml) | **Tool-call routing** — assert the right tool with the right args ([guide](testing-agents.md)) |
| [`rag-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/rag-agent.yaml) | **RAG** Q&A agent |
| [`code-assistant.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/code-assistant.yaml) | **Coding agent** |
| [`research-pipeline.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/research-pipeline.yaml) + [`research-suite.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/research-suite.yaml) | **Multi-agent pipeline** (researcher and summarizer) with a TestSuite; run `mockagents test --agents-dir examples examples/research-suite.yaml` or use the [pipeline API](pipelines.md) |
| [`hallucination-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/hallucination-agent.yaml) | **Hallucination fixtures** — `model: gpt-4o-halluc` ([guide](hallucination-testing.md)) |
| [`chaos-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/chaos-agent.yaml) | **Failure injection** — latency, 5xx/429 errors, rate limits; `model: gpt-4o-flaky` ([guide](chaos.md)) |
| [`flaky-then-healthy-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/flaky-then-healthy-agent.yaml) | **Retry/backoff fixture** — `fail_first` fails the first N calls (503), then recovers |
| [`access-denied-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/access-denied-agent.yaml) | **Chaos preset** — `preset: access-denied` (one-liner 403); see also server-down/rate-limited |
| [`semantic-errors-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/semantic-errors-agent.yaml) | **Semantic agent errors** — truncation (`finish_reason: length`), refusal, malformed tool-call args |
| [`load-target-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/load-target-agent.yaml) | **Load-test target** — realistic TTFT/inter-token latency percentiles ([guide](load-testing.md), k6 + Locust scripts) |
| [`stream-faults-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/stream-faults-agent.yaml) | **SSE faults** — TTFT/jitter pacing, plus truncated and malformed streams. Set `chunk_size: 2` to see the truncation: as shipped, the answer is too short to be cut ([guide](chaos.md#mid-stream-faults-timing-physics)) |
| [`connection-fault-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/connection-fault-agent.yaml) | **TCP faults** — reset, empty reply, or garbage bytes ([guide](chaos.md)) |
| [`strict-tools-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/strict-tools-agent.yaml) | **Strict tools** — reject tool round-trips the real APIs reject ([guide](strict-tools.md)) |
| [`structured-output-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/structured-output-agent.yaml) | **Structured output** — JSON responses |
| [`vision-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/vision-agent.yaml) | **Image input** — branches on `has_image` |
| [`realtime-voice-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/realtime-voice-agent.yaml) | **Realtime API** over WebSocket ([guide](realtime.md)) |
| [`rag-vector-collection.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/rag-vector-collection.yaml) | **Vector store** collection for RAG tests ([guide](vector-mock.md)) |
| [`weather-mcp.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/weather-mcp.yaml) | **MCP server** mock; served by `mockagents mcp`, not `start` ([guide](mcp.md)) |
| [`a2a-server.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/a2a-server.yaml) | **Agent2Agent server** mock; served by `mockagents a2a` ([guide](a2a.md)) |
| [`gemini-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/gemini-agent.yaml) | **Gemini** `generateContent` |

## Compose them

The packs are deliberately small so you can mix the modes: add a `chaos:` block
to a support flow to test 429 retries, mark a scenario as a `hallucination`
fixture to test grounding, or add `streaming:` faults to test your SSE parser.
See the [YAML schema](yaml-schema.md), [Testing AI Agents](testing-agents.md),
and [Hallucination Testing](hallucination-testing.md) guides.

Or start from a curated pack with [`mockagents init --template`](#scaffold-a-starter-pack).
