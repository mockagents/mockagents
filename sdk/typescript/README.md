# @mockagents/sdk (TypeScript SDK)

TypeScript / JavaScript SDK for [MockAgents](https://github.com/mockagents/mockagents) —
spin up mock AI agents, point your OpenAI / Anthropic / LangChain / Vercel AI
SDK code at them, and write deterministic integration tests without burning
real LLM tokens.

## Install

```bash
npm install -D @mockagents/sdk
```

The first version on npm is 0.6.0-rc.2. To use a build from a checkout instead, keep
the checkout outside your project, pack the SDK and install the tarball:

```bash
git clone https://github.com/mockagents/mockagents.git
(cd mockagents/sdk/typescript && npm ci && npm run build && npm pack)

# in your project
npm install -D /path/to/mockagents/sdk/typescript/mockagents-sdk-*.tgz
```

Requires Node.js **18 or later** (uses the built-in `fetch`). The package is
**ESM-only**: load it with `import` (or `await import()` from CommonJS);
`require("@mockagents/sdk")` is not supported. The
`mockagents` Go binary must be installed in a standard system or Homebrew root,
or pointed to by `binaryPath`, `MOCKAGENTS_BINARY`, or `MOCKAGENTS_BIN`.
`PATH`, repository-local builds, and custom install roots are never selected
implicitly. Download it from
[GitHub Releases](https://github.com/mockagents/mockagents/releases), install it with
`go install github.com/mockagents/mockagents/cmd/mockagents@latest` or build it
from the repo with `make build`, then set `binaryPath` or `MOCKAGENTS_BINARY`.

## Quick start

Define a mock agent:

```yaml
# agents/order-agent.yaml
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: order-agent
spec:
  protocol: openai-chat-completions
  model: gpt-4o
  tools:
    - name: lookup_order
      parameters:
        type: object
        properties:
          order_id: { type: string }
        required: [order_id]
  behavior:
    scenarios:
      - name: order
        match: { content_contains: "order" }
        response:
          content: "Your order has shipped."
          tool_calls:
            - name: lookup_order
              arguments: { order_id: "ORD-1" }
      - name: default
        response:
          content: "Ask me about an order."
```

Then drive it:

```ts
import { MockAgentServer, Scenario, runScenario, expect } from "@mockagents/sdk";

const server = new MockAgentServer({ agentsDir: "./agents" });
await server.start();

try {
  const client = server.client();
  const result = await runScenario(
    client,
    new Scenario({
      name: "order-lookup",
      steps: [{ role: "user", content: "where is my order?" }],
    }),
  );

  expect(result)
    .toHaveResponseContaining("shipped")
    .toHaveToolCall("lookup_order", { order_id: "ORD-1" })
    .toHaveLatencyLessThan(1000);
} finally {
  await server.stop();
}
```

## Trajectory assertions

Assert the *shape* of what the agent did, not just what it said:

```ts
expect(result)
  .toHaveToolCallSequence(["search", "rerank", "summarize"])  // exact order
  .toHaveToolCallCount(3)                                     // total calls
  .toHaveToolCallCount(1, "search");                          // calls to one tool
```

These mirror the `tool_call_sequence` and `tool_call_count` assertions of
`kind: TestSuite` YAML, so a check reads the same whether you run it through
`mockagents test` or from your own suite. Both read the **aggregate across every
turn** of a scenario — a multi-turn trajectory is every call it made, in order.
`toHaveToolCallSequence` is full equality, not a subsequence: an unexpected extra
call fails it.

The two-argument `toHaveToolCallCount(n, name)` narrows to a single tool, like
`tool_call_count` with `tool` set. A YAML suite needs a `mockagents` release newer
than v0.5.0 for that: older ones ignore `tool` and count every call.

Pipeline trajectories use the same entry point. With
[`examples/research-pipeline.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/research-pipeline.yaml):

```ts
const pipeline = await client.runPipeline("research-pipeline", "summarize the evidence");
expect(pipeline).toHaveNodeSequence(["researcher", "summarizer"]);
```

## API surface

`MockAgentServer.stop()` waits for observed child exit, escalates from SIGTERM
to SIGKILL after its grace period, and clears lifecycle timers. Startup errors
include bounded subprocess diagnostics. A release candidate must pass the real
Linux stubborn-child test; mocked signal tests alone are insufficient.

| Export | Purpose |
| --- | --- |
| `MockAgentServer` | Spawns the Go binary, picks a free port, polls `/api/v1/health`. |
| `MockAgentClient` | `fetch`-based client for chat/messages, management APIs, and typed pipeline execution. `apiKey` authenticates every request, streams included; every call accepts an `AbortSignal`. |
| `stream.stats`, `StreamError` | Streams report `truncated` / `malformedFrames` / `completed`; `idleTimeoutMs` and `failOnStreamFault` turn stalls and faults into a typed `StreamError`. |
| `toAssistantMessage(response)` | Builds the assistant turn (with `tool_calls`) for replaying a tool round trip. `ToolCall.rawArguments` / `argumentsValid` expose the exact wire arguments. |
| `Scenario`, `runScenario` | Declarative multi-turn scripts with automatic session scoping. |
| `expect(target)` | Fluent response/tool assertions plus exact tool-call and pipeline-node trajectory assertions. |
| `await adapters.chatOpenAI(server)` | Returns a `@langchain/openai` `ChatOpenAI` pointed at the mock. |
| `await adapters.chatAnthropic(server)` | Returns a `@langchain/anthropic` `ChatAnthropic` pointed at the mock. |
| `adapters.patchEnv(server)` | Temporarily sets `OPENAI_BASE_URL` / `ANTHROPIC_BASE_URL` for LangGraph-style frameworks. |
| `await adapters.mockOpenAIProvider(server)` | Returns a `@ai-sdk/openai` provider pointed at the mock. |

Framework adapters are lazy-imported — installing `@mockagents/sdk` does **not**
pull in LangChain or Vercel AI SDK. They raise a descriptive error on first
use when the optional peer is missing.

## Development

```bash
npm install       # one-time
npm test          # run vitest
npm run build     # tsc -> dist/
npm run typecheck # tsc --noEmit
```

## Known limitations

- `MockAgentServer` has no built-in hot-reload flag yet; use the management
  API (`POST /api/v1/agents/:name/reload`) directly for now.

Streaming **is** wrapped: `iterStream` yields protocol-agnostic `StreamChunk`
objects for both OpenAI and Anthropic SSE — see the
[TypeScript SDK guide](https://mockagents.github.io/mockagents/sdk/typescript-sdk/).
