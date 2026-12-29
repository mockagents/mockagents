# Python SDK Guide

## Install

In a virtual environment:

```bash
python -m pip install pytest openai mockagents==0.6.0-rc.3
```

To use the current `main` instead, install from the repository:

```bash
python -m pip install pytest openai "mockagents @ git+https://github.com/mockagents/mockagents.git#subdirectory=sdk/python"
```

Use Python 3.10 or later. The example uses pytest and the OpenAI client.
[Install the CLI and set its path](../getting-started/installation.md#how-the-sdks-find-the-binary)
in the same shell. Automatic downloads require release assets that match the
SDK version. A source checkout can be newer than the published binaries.

Run `mockagents init my-project` in an empty workspace and `cd my-project`
to use the basic starter's greeting in the first test.

## Start here: pytest, zero config

Installing the package registers a pytest plugin (the `pytest11` entry point),
so there is nothing to import and no `conftest.py` to write. Three fixtures
appear in any test session:

| Fixture | Scope | What it gives you |
| --- | --- | --- |
| `mockagents_server` | session | One `MockAgentServer` subprocess for the whole run. |
| `mockagents` | function | The same server, with `OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL`, `GOOGLE_GEMINI_BASE_URL` and dummy API keys patched for the duration of the test — so your *existing* application code is redirected with zero changes. Restored afterwards. |
| `mockagents_client` | function | A `MockAgentClient` bound to that server, for driving the mock directly. |

```python
# test_agent.py — no imports, no conftest
def test_greeting(mockagents):
    from openai import OpenAI            # your real app code, unchanged:
    reply = OpenAI().chat.completions.create(
        model="gpt-4o",
        messages=[{"role": "user", "content": "hello"}],
    )
    assert "How can I help" in reply.choices[0].message.content
```

```console
$ pytest -q
1 passed in 3.23s
```

The agents directory resolves in this order: `--mockagents-agents-dir`,
`$MOCKAGENTS_AGENTS_DIR`, the `mockagents_agents_dir` ini option, then `./agents`.
Point at a specific binary with `--mockagents-binary` or `$MOCKAGENTS_BINARY`.

### What the fixture cannot redirect

The `mockagents` fixture works by setting environment variables for one test. Two
kinds of client do not pick them up.

**Clients created at import time.** A module-level `client = OpenAI()` reads the
environment when the module is first imported, usually during test collection,
before the fixture runs. It keeps calling the real provider. Create clients inside
a function, or pass `base_url=mockagents.url + "/v1"` in the test.

**The legacy `google-generativeai` SDK.** It has no base-URL env var at all —
redirect it explicitly with `genai.configure(client_options={"api_endpoint": url})`,
or the test silently calls the real Google endpoint. Its successor, `google-genai`,
needs nothing extra.

### Assert the trajectory

The reason to use a mock rather than a stub is that you can assert the *shape*
of what the agent did. `run_scenario` drives a multi-turn conversation through
`mockagents_client`:

```python
from mockagents import Scenario, expect, run_scenario

def test_support_flow(mockagents_client):
    result = run_scenario(mockagents_client, Scenario(
        name="support",
        steps=[
            {"role": "user", "content": "what's the weather in London?"},
            {"role": "user", "content": "and where is my order?"},
        ],
    ))
    expect(result).to_have_tool_call_sequence(["get_weather", "search_orders"])
    expect(result).to_have_tool_call_count(2)
    expect(result).to_have_tool_call("get_weather", {"city": "London"})
```

This passes with
[`examples/tool-routing-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/tool-routing-agent.yaml)
as the only file in the agents directory. Wrong tool, wrong order, one call too
many — three bugs a text assertion cannot see. See [Assertions](#assertions) for
the exact semantics.

### Wiring fixtures by hand

Only needed when you want a different lifetime or several servers at once:

```python
import pytest
from mockagents import MockAgentServer

@pytest.fixture(scope="session")
def mock_server():
    with MockAgentServer(agents_dir="./agents") as server:
        yield server

@pytest.fixture
def client(mock_server):
    return mock_server.client()

def test_greeting(client):
    response = client.chat(
        messages=[{"role": "user", "content": "hello"}],
        model="gpt-4o",
    )
    assert "How can I help" in response.content
```

## MockAgentServer

Manages the MockAgents Go binary as a subprocess.

```python
from mockagents import MockAgentServer

# Context manager (recommended)
with MockAgentServer(agents_dir="./agents") as server:
    client = server.client()
    # ... use client

# Manual lifecycle
server = MockAgentServer(agents_dir="./agents", port=9090)
server.start()
client = server.client()
# ... use client
server.stop()
```

**Parameters:**

| Parameter | Default | Description |
|-----------|---------|-------------|
| `agents_dir` | `./agents` | Agent YAML directory |
| `port` | `0` (auto) | Server port. 0 = auto-select free port. |
| `binary_path` | auto-detect | Path to `mockagents` binary (`MOCKAGENTS_BINARY` honored) |
| `log_level` | `warn` | Server log level |
| `config_path` | | **Deprecated, ignored**: `mockagents start` has no project-config option. Passing it emits a `DeprecationWarning`. To serve specific YAML files, use `MockAgentServer.from_config(...)` below. |
| `auto_download` | `False` | Download a matching server binary if none is found (also available as the `mockagents-install` console script) |

Automatic discovery ignores `PATH`, searches fixed platform system and
Homebrew install roots, then checks the versioned cache. Every cache reuse
authenticates the retained release archive against the official checksum and
compares its executable payload with the cached binary; missing or invalid
verification fails closed. Explicit and system binaries work offline, while
verified cache reuse requires checksum access. Set `binary_path` or an env
override for a repository-local or custom installation.

**Class methods:**

```python
# Serve exactly these YAML file(s)
server = MockAgentServer.from_config("agents/my-agent.yaml")
server = MockAgentServer.from_config(["agents/a.yaml", "other/b.yaml"])
```

Each file must hold exactly one YAML document; the server rejects a file with a
second `---` document, and `start()` raises `ServerError`. `from_config` copies the
listed files into a private temporary directory that the server
serves, so neighbouring YAML files are not loaded and files from different
directories work. The directory is removed when the server object is garbage
collected.

`server.client(api_key=...)` returns a client bound to the server's URL.

## MockAgentClient

HTTP client for the mock server, supporting both OpenAI and Anthropic protocols.

### OpenAI Chat Completions

```python
from mockagents import MockAgentClient

client = MockAgentClient(base_url="http://127.0.0.1:8080")

response = client.chat(
    messages=[{"role": "user", "content": "hello"}],
    model="gpt-4o"
)
print(response.content)        # "Hello! I'm your mock assistant. How can I help?"
print(response.model)          # "gpt-4o"
print(response.finish_reason)  # "stop"
print(response.usage.total_tokens)  # 12
print(response.tool_calls)     # []
```

The outputs are from the agent that `mockagents init` creates. `base_url` defaults
to `http://127.0.0.1:8080`, and `timeout` to 30 seconds.

**Credentials.** In multi-tenant mode pass `api_key=`. The client sends it on
every request (chat, messages, every streaming call and the management calls)
as `Authorization: Bearer`, and as `x-api-key` on Anthropic calls:

```python
client = MockAgentClient(base_url="http://127.0.0.1:8080", api_key="mak_...")
```

**Errors.** Any non-2xx status raises `requests.HTTPError`, for streamed calls
too (`chat(stream=True)`, `message(stream=True)` and the stream iterators).

**Tool calls.** Each `ToolCall` has `arguments` (the decoded object),
`raw_arguments` (the string as sent) and `arguments_valid`. Arguments that are
not a JSON object decode to `{}` with `arguments_valid=False`, so a
malformed-arguments fixture stays visible.

**Fixture signals.** `response.tool_errors` lists the simulated tool calls whose
fixture resolved to an error (from the `X-Mockagents-Tool-Errors` header), and
`response.headers` holds the other `X-Mockagents-*` headers.

### Anthropic Messages

```python
response = client.message(
    messages=[{"role": "user", "content": "hello"}],
    model="claude-3-opus",
    system="You are helpful."
)
print(response.content)
```

### Streaming

Raw per-protocol streams, or the protocol-agnostic `iter_stream` that yields
normalized `StreamChunk`s:

```python
# Raw OpenAI chunks
for chunk in client.chat_stream(
    messages=[{"role": "user", "content": "hello"}],
    model="gpt-4o"
):
    delta = chunk["choices"][0]["delta"]
    if "content" in delta:
        print(delta["content"], end="")

# Protocol-agnostic — the same loop works for openai and anthropic
for chunk in client.iter_stream(
    messages=[{"role": "user", "content": "hello"}],
    protocol="anthropic",           # "openai" (default) | "anthropic"
):
    print(chunk.text, end="")
    if chunk.finished:
        print("\nfinish:", chunk.finish_reason)
```

`StreamChunk` fields: `text`, `tool_call_delta` (index, name, arguments
fragment), `finish_reason`, `finished`, `raw`. `message_stream()` is the raw
Anthropic-event equivalent of `chat_stream()`.

Streams are decoded as UTF-8 and parsed by the event-stream rules (multi-line
`data:`, `data:` without a space, CRLF). Injected stream faults are visible:
`chat(stream=True)` / `message(stream=True)` set `response.truncated` when the
stream ended without `[DONE]` / `message_stop`, and count skipped non-JSON
frames in `response.malformed_frames`. With `iter_stream`, a truncated stream
ends without a `finished` chunk. The TypeScript and Go SDKs
expose the same helper as [`iterStream`](typescript-sdk.md#streaming) /
[`IterStream`](go-sdk.md#streaming).

### Management

```python
client.health()                   # {"status": "ok", ...}
client.list_agents()              # [{"name": "...", ...}]
client.get_agent("my-agent")      # Full agent definition
client.reload_agent("my-agent")   # Hot reload from disk
```

## Scenarios

Define multi-turn conversation tests. Each `user` step sends one request
carrying the conversation so far; `system`, `assistant` and `tool` steps are
context for the requests after them, and every reply is appended as an
assistant turn. This is what the TypeScript and Go runners do, so a scenario
makes the same requests in every SDK. `run_scenario` raises `ValueError` for a
scenario with no user step. Leave `model` unset to use the client's default
for the protocol; under `protocol="anthropic"`, system steps are sent as the
`system` parameter.

```python
from mockagents import Scenario, run_scenario

scenario = Scenario(
    name="greeting-flow",
    steps=[
        {"role": "user", "content": "hello"},
        {"role": "user", "content": "help me with billing"},
    ],
    model="gpt-4o"
)

with MockAgentServer(agents_dir="./agents") as server:
    client = server.client()
    result = run_scenario(client, scenario)

    print(result.content)          # All response content
    print(result.latency_ms)       # Total latency
    print(result.tool_calls)       # All tool calls
    print(result.last_response)    # Most recent response
```

## Assertions

Fluent assertion library for expressive tests. The lines below show each form;
they are not one passing test.

```python
from mockagents import expect

# Response content (final turn), or any turn
expect(result).to_have_response_containing("Hello")
expect(result).to_have_any_response_containing("Hello")

# Tool calls — did this call happen at all? (arguments are a PARTIAL match)
expect(result).to_have_tool_call("search")
expect(result).to_have_tool_call("search", {"query": "test"})
expect(result).to_have_tool_call("search", {"filter": None})  # needs an explicit null; an absent key fails
expect(result).to_have_malformed_tool_arguments("search")     # arguments were not a JSON object

# Trajectory — the ordered shape of what the agent did.
# Both read the AGGREGATE across every turn of a ScenarioResult.
expect(result).to_have_tool_call_sequence(["search", "search", "summarize"])  # full equality, not a subsequence
expect(result).to_have_tool_call_count(3)                          # total across all turns
expect(result).to_have_tool_call_count(2, name="search")           # narrowed to one tool

# Simulated tool errors (tools[].responses[].error fixtures), at any turn
expect(result).to_have_tool_error("NOT_FOUND")
expect(result).to_have_tool_error("NOT_FOUND", tool="lookup_order")

# Status and finish reason
expect(result).to_have_status(200)               # a non-2xx reply raises requests.HTTPError before this
expect(result).to_have_finish_reason("stop")     # "tool_calls" when the last turn calls a tool

# Value assertions
expect(result.latency_ms).to_be_less_than(100)
expect(result.latency_ms).to_be_greater_than(0)
expect(response.content).to_contain("hello")     # substring of a string
expect(["a", "b"]).to_contain("b")              # item of a list, tuple, set or dict
expect(response.model).to_equal("gpt-4o")

# Chaining
(
    expect(result)
    .to_have_response_containing("Hello")
    .to_have_tool_call("search")
    .to_have_status(200)
)
```

### Trajectory semantics

`to_have_tool_call_sequence` and `to_have_tool_call_count` are deliberately
identical to the `tool_call_sequence` / `tool_call_count`
assertions in `kind: TestSuite` YAML, so a check moves between your test file
and `mockagents test` without changing meaning:

- They read **every turn**, in invocation order — a multi-turn trajectory is
  every call the agent made, not just the last response's calls.
- The sequence is **full equality**, not a subsequence. An unexpected extra
  call fails it. That is the point: a silent extra retrieval is a bug.
- `to_have_tool_call_count(n, name=...)` counts only the calls to one tool, like
  `tool_call_count` with `tool` set. YAML suites need a release newer than
  v0.5.0 for this: older ones ignore `tool` and count every call.
- Outcome assertions (`to_have_response_containing`, `to_have_status`,
  `to_have_finish_reason`) read the **final** turn, as the YAML runner and the
  TypeScript and Go SDKs do; they fail on a result with no responses.
  `to_have_any_response_containing` checks every turn.
- `to_have_tool_error` reads every turn, like the YAML `tool_error` assertion.

Pipeline trajectories are typed and use the same exact-order rule. This runs the
pipeline in
[`examples/research-pipeline.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/research-pipeline.yaml):

```python
result = client.run_pipeline("research-pipeline", "summarize the evidence")
expect(result).to_have_node_sequence(["researcher", "summarizer"])
```

## Framework adapters & MCP

- `mockagents.adapters` — zero-boilerplate factories for LangChain / LangGraph
  / CrewAI (`chat_openai`, `chat_anthropic`, `crewai_mock_llm`, `patched_env`);
  the `langchain` and `crewai` extras install the frameworks, for example
  `pip install "mockagents[langchain] @ git+https://github.com/mockagents/mockagents.git#subdirectory=sdk/python"`.
  See [Testing with Agent Frameworks](../guides/framework-testing.md).
- `McpClient` — drives the mock MCP server's bidirectional channel
  (`sampling/createMessage`, `roots/list`) — see the
  [MCP guide](../guides/mcp.md). Pass
  `base_url="http://127.0.0.1:8081"`: the client defaults to port 8080, but
  `mockagents mcp` listens on 8081.

The unreleased source `langchain` extra requires Python 3.11+ with
`langchain-openai>=1.1.14,<2`, `langchain-anthropic>=1.4.6,<2`, and
`langsmith>=0.16.12,<1`. This excludes the older Python 3.10 LangSmith graph's
unfixed `orjson` dependency; the base SDK still supports Python 3.10. Existing projects
pinned to the older provider or LangChain core 0.x series must update those
constraints and regenerate their lockfiles. The MockAgents adapter API is
unchanged. See the [Python package compatibility notes](https://github.com/mockagents/mockagents/blob/main/sdk/python/README.md#langchain-compatibility)
for the tested interpreter matrix and upgrade command.
