# Testing AI Agents

The hardest part of testing an LLM app isn't the model — it's everything *around*
it: did your agent pick the **right tool** with the **right arguments**? Did it
handle the tool result correctly? Did it call the right **MCP server**? A live
model answers differently every run, so those assertions flake.

MockAgents makes the model deterministic so you can test the logic around it —
fast, free, offline. This guide has two runnable cookbooks:

1. [Testing agent tool-calls](#cookbook-1-testing-agent-tool-calls)
2. [Mocking an MCP server](#cookbook-2-mocking-an-mcp-server)

---

## Cookbook 1: Testing agent tool-calls

**Goal:** assert that a given user message makes your agent call a specific tool
with specific arguments — every time.

### The agent

[`examples/tool-routing-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/tool-routing-agent.yaml)
routes "weather" questions to `get_weather` and "order" questions to
`search_orders`, deterministically (tool definitions omitted here):

```yaml
spec:
  protocol: openai-chat-completions
  model: gpt-4o
  behavior:
    scenarios:
      - name: weather-route
        match: { content_contains: "weather" }
        response:
          content: "Checking the weather for you."
          tool_calls:
            - name: get_weather
              arguments: { city: "London" }
      - name: order-route
        match: { content_contains: "order" }
        response:
          content: "Looking up your order."
          tool_calls:
            - name: search_orders
              arguments: { order_id: "ORD-42" }
      - name: default
        response: { content: "How can I help you today?" }
```

### Option A — a declarative TestSuite (no code)

[`examples/tool-routing-suite.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/tool-routing-suite.yaml)
asserts the routing with `tool_call` (tool **and** arguments) and
`scenario_matched` (which code path fired — not just the text):

```yaml
spec:
  target: { agent: tool-router }
  cases:
    - name: weather-question-calls-get_weather
      steps:
        - role: user
          content: "what's the weather in London?"
      assertions:
        - type: tool_call
          tool: get_weather
          arguments: { city: "London" }
        - type: scenario_matched
          value: weather-route
```

Run it (JUnit output drops straight into CI):

```console
$ mockagents test --agents-dir examples examples/tool-routing-suite.yaml
Suite: tool-router-suite (agent:tool-router)
✓   PASS  weather-question-calls-get_weather (28.774µs)
✓   PASS  order-question-calls-search_orders (3.04µs)
✓   PASS  smalltalk-calls-no-tool (1.971µs)
✓   PASS  weather-then-order-calls-each-tool-once (4.039µs)
  4 passed, 0 failed in 43.265µs

Total: 4 passed, 0 failed

# CI:
$ mockagents test --agents-dir examples examples/tool-routing-suite.yaml --format junit > report.xml
```

Your timings will differ. Loading all of `examples/` also prints a few
`model claimed by multiple agents` warnings on stderr; they don't affect this
command (see the [warning below](#option-b-pytest-against-your-real-application-code)).

The exit code is `0` when every case passes, `1` when any fails, and `2` when
nothing could run: a bad path, an invalid file, or no TestSuite found. With no
file argument, `mockagents test` runs every TestSuite under `--agents-dir`; add
`--suites-dir tests` if yours live in a separate folder.

!!! note "This tests the fixture, not your application"
    `mockagents test` runs the agent definition inside the command. It starts no
    server and never calls your code, so use it to prove a fixture does what you
    think. Options B and C drive your own code or an SDK client. The agent's
    [`chaos`](chaos.md) block does apply: an injected fault fails the case.

**Multi-turn cases.** List several `role: user` steps and the runner replays each
as a turn in one session (the engine carries conversation history and turn count
between them). Steps with any other role are skipped: the agent under test writes
the assistant's side. The `tool_call*` and `no_tool_call` assertions then span
the whole conversation, reading the tool calls of every turn in order, and
`node_sequence` aggregates the pipeline nodes across turns — while
`response_contains`, `response_matches`, `scenario_matched`, and `refusal` read
the final turn:

```yaml
cases:
  - name: search-then-book
    steps:
      - role: user
        content: "search for flights to NYC"
      - role: user
        content: "book the first one"
    assertions:
      - type: tool_call_sequence      # spans both turns
        sequence: [search_flights, book_flight]
      - type: response_contains       # the final turn's answer
        value: "booked"
```

**Counting calls to one tool.** `tool_call_count` counts every tool call. Add
`tool` to count only the calls to that tool; `count: 0` then asserts it was never
called:

```yaml
- type: tool_call_count
  count: 2                 # two calls in total
- type: tool_call_count
  tool: search_flights
  count: 1                 # one of them to search_flights
- type: tool_call_count
  tool: cancel_booking
  count: 0                 # never called
```

On a pipeline target both forms count the calls of every node; add `node_id` to
count one node's calls in the final turn. The name must match exactly.

!!! note "Needs a release newer than v0.5.0"
    `mockagents` v0.5.0 and older accept `tool` on `tool_call_count` but ignore
    it and count every call.

**Asserting nested arguments.** Both `tool_call` and `tool_call_args` check only
the arguments you list, and compare numbers by value (a YAML `2` matches `2.0`).
`tool_call` matches whole top-level values; `tool_call_args` can also reach into
nested objects with dotted-path keys. It passes when *some* call to `tool`
matched every entry:

```yaml
- type: tool_call_args
  tool: search_flights
  arguments:
    destination: NYC
    passengers: 2          # numeric, type-tolerant
    filters.class: economy # nested via a dotted path
```

**Testing tool-error handling.** Give a tool a failing fixture
(`tools[].responses[].error`, or `error_rate`), then assert both that the error
fired and that the agent recovered on a later turn. `tool_error` checks a
simulated tool result was an error (optionally for a named `tool`, with `value`
matching the error code or message); `handles_tool_error` checks an error
occurred earlier yet the **final** turn is a clean answer — non-empty, not a
refusal, and not itself ending in an error (optional `value` must appear in the
recovery text):

```yaml
cases:
  - name: order-lookup-fails-then-recovers
    steps:
      - role: user
        content: "look up my order"     # turn 1 calls a tool whose fixture errors
      - role: user
        content: "what now?"            # turn 2 the agent recovers
    assertions:
      - type: tool_error
        tool: lookup_order
        value: UPSTREAM_DOWN            # substring of the error code or message
      - type: handles_tool_error
        value: "manually"               # the recovery answer mentions a fallback
```

`handles_tool_error` is effectively a **multi-turn** check: recovery means a
*later* turn is clean, so a single-turn case (where the only turn both errors and
replies) can never satisfy it — give the case at least two user steps.

> **`node_id`** scopes an assertion to one pipeline node (it reads that node's
> response in the final turn). It only applies to the per-response assertions
> (`response_contains`, `response_matches`, `scenario_matched`, `refusal`,
> `tool_call*`, `no_tool_call`); the whole-run aggregates (`node_sequence`,
> `tool_error`, `handles_tool_error`, `latency_ms_lt`) reject it. The same goes for
> every other field: one that the assertion's type does not use is a validation
> error. [Test suites](test-suites.md#assertions) lists the fields of each type.

### Option B — pytest, against your real application code

The `mockagents` pytest fixture, part of the
[Python SDK](../sdk/python-sdk.md), starts a server for the test session and
points the OpenAI SDK at it with zero changes to your code — no import, no
`conftest.py`. It reads agents from `./agents`:

```console
$ mkdir -p agents && cp examples/tool-routing-agent.yaml agents/
$ export MOCKAGENTS_BINARY="$(command -v mockagents)"
```

The fixture needs the `mockagents` binary and does not search `PATH` for it. The
second line above names it explicitly; a Homebrew or system-wide install is found
without it. Run that line before you install the SDK or activate its environment:
afterwards `command -v` finds the Python package's own `mockagents` command instead.

```python
# test_routing.py
import json


def test_weather_question_routes_to_get_weather(mockagents):
    from openai import OpenAI
    resp = OpenAI().chat.completions.create(
        model="gpt-4o",
        messages=[{"role": "user", "content": "what's the weather in London?"}],
    )
    call = resp.choices[0].message.tool_calls[0]
    assert call.function.name == "get_weather"
    assert json.loads(call.function.arguments) == {"city": "London"}
```

```console
$ pytest -q
.                                                                        [100%]
1 passed in 0.53s
```

!!! warning "Point the fixture at ONE agent, not the whole `examples/` directory"
    Over the provider HTTP surfaces an agent is selected by **`spec.model`** —
    there is no agent-name header. Six agents in `examples/` declare
    `model: gpt-4o`, so loading the whole directory sends this request to the
    one whose name sorts first, `code-assistant`. (`mockagents validate` prints a
    warning that names the winner.) Option A is unaffected because a
    `kind: TestSuite` targets an agent by **name**. Copy the single YAML file
    you are testing into `./agents`, or give each agent a distinct `spec.model`.

### Option C — trajectory assertions, in your own test file

The bugs that survive to production are usually about the *sequence*: the right
tools in the wrong order, or one call too many. A multi-turn suite can assert
that, and so can your own test file. `run_scenario` drives a multi-turn
conversation over HTTP and the trajectory assertions check its shape:

```python
from mockagents import Scenario, expect, run_scenario

def test_support_trajectory(mockagents_client):
    result = run_scenario(mockagents_client, Scenario(
        name="support",
        steps=[
            {"role": "user", "content": "what's the weather in London?"},
            {"role": "user", "content": "and where is my order?"},
        ],
    ))
    expect(result).to_have_tool_call_sequence(["get_weather", "search_orders"])
    expect(result).to_have_tool_call_count(2)
```

TypeScript, via `@mockagents/vitest`:

```ts
import { Scenario, expect as expectAgent, runScenario } from "@mockagents/sdk";
import { setupMockAgents } from "@mockagents/vitest";
import { test } from "vitest";

const mock = setupMockAgents({ agentsDir: "./agents" });

test("support trajectory", async () => {
  const result = await runScenario(mock.client, new Scenario({
    name: "support",
    steps: [
      { role: "user", content: "what's the weather in London?" },
      { role: "user", content: "and where is my order?" },
    ],
  }));
  expectAgent(result)
    .toHaveToolCallSequence(["get_weather", "search_orders"])
    .toHaveToolCallCount(2);
});
```

These are the same `tool_call_sequence` / `tool_call_count` assertions used by
Option A's YAML suite, with the same semantics: read the aggregate across every
turn, and compare the sequence for **full equality** rather than as a
subsequence. A check moves between the two forms unchanged, including the count
for one tool: `to_have_tool_call_count(1, name="get_weather")` and
`toHaveToolCallCount(1, "get_weather")` are `tool_call_count` with
`tool: get_weather`.

`node_sequence` — the pipeline equivalent — is also available from typed HTTP
pipeline results as Python `to_have_node_sequence` and TypeScript
`toHaveNodeSequence`. Both compare the complete ordered node list.

Same agent definition, three ways to assert it — no token cost, no flakiness,
runs offline in milliseconds.

---

## Cookbook 2: Mocking an MCP server

Agents increasingly call **Model Context Protocol (MCP)** servers for tools and
resources. MockAgents mocks the *server* side so you can test your MCP *client*
(or an agent that uses one) without standing up the real thing — something most
mocking tools don't do. (This is the quick tour; the
[MCP guide](mcp.md) is the full reference — transports, `strictArgs`
validation, official-SDK and Claude Desktop wiring, and `--manage`.)

### The MCP server

[`examples/weather-mcp.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/weather-mcp.yaml)
declares a `get_forecast` tool, a resource, and a prompt:

```yaml
apiVersion: mockagents/v1
kind: MCPServer
metadata: { name: weather-mcp }
spec:
  capabilities: { tools: true, resources: true, prompts: true }
  tools:
    - name: get_forecast
      inputSchema:
        type: object
        properties: { city: { type: string } }
        required: [city]
      responses:
        - match: { city: tokyo }
          content: [{ type: text, text: "Tokyo: sunny, 22C" }]
        - default: true
          content: [{ type: text, text: "Unknown city: overcast, 15C (default)" }]
```

### Serve it

```bash
# stdio (clients that spawn the server as a subprocess)
mockagents mcp --transport stdio --agents-dir examples --server weather-mcp

# or HTTP — Streamable HTTP transport on a single /mcp endpoint
mockagents mcp --transport http --port 8081 --agents-dir examples
```

### Drive it (JSON-RPC 2.0)

Piping line-delimited JSON-RPC into the stdio transport — exactly what an MCP
client does — returns deterministic results:

```console
$ printf '%s\n' \
    '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}' \
    '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' \
    '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_forecast","arguments":{"city":"tokyo"}}}' \
  | mockagents mcp --transport stdio --agents-dir examples --server weather-mcp

{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-11-25","serverInfo":{"name":"weather-mcp","version":"mock"},"capabilities":{"completions":{},"prompts":{"listChanged":true},"resources":{"listChanged":true,"subscribe":true},"tools":{"listChanged":true}}}}
{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"get_forecast","description":"Return a canned weather forecast for a city.","inputSchema":{"properties":{"city":{"type":"string"}},"required":["city"],"type":"object"}}]}}
{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"Tokyo: sunny, 22C"}]}}
```

Over HTTP, the `/mcp` endpoint speaks the current MCP **Streamable HTTP**
transport: `POST` your JSON-RPC bodies to `http://127.0.0.1:8081/mcp` (the
server returns `application/json`, or an SSE stream when you send
`Accept: application/json, text/event-stream`), open a `GET` on the same URL for
the resumable server→client event stream (`Last-Event-ID` replays missed
events), and `DELETE` it to end the session. The first `initialize` response
carries an `Mcp-Session-Id` header that subsequent requests must echo; the
`Origin` and `MCP-Protocol-Version` headers are validated. A plain
POST-JSON-only transport (no sessions) also remains at `/mcp/rpc`.

The Python/TypeScript/Go SDKs additionally ship an `McpClient` for the v0.3
bidirectional flow (`sampling/createMessage`, `roots/list`) over the
`GET /mcp/events` + `POST /mcp/response` SSE channel.

---

## Why this is the right layer

Don't test the model — mock it, and deterministically test the agent logic that
surrounds it (tool routing, argument extraction, result handling, MCP calls).
Pair MockAgents with an eval tool (e.g. promptfoo) that grades *output quality*:
MockAgents is the fast, free, offline lower layer of the testing pyramid that
gates your CI; evals are the slower, model-in-the-loop upper layer.
