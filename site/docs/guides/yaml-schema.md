# YAML Agent Definition Schema

Agent definitions are YAML files that configure mock agent behavior.

> This page documents `kind: Agent`. MockAgents loads seven document kinds from
> `--agents-dir`, each with its own schema under
> [`schema/`](https://github.com/mockagents/mockagents/tree/main/schema):
>
> | `kind` | Purpose |
> |--------|---------|
> | `Agent` | A single mock LLM agent (this page) |
> | `Pipeline` | Multi-agent topology — `sequential`, `parallel`, or `graph` with conditional edges |
> | `TestSuite` | Declarative test cases (`tool_call`, `tool_call_args`, `no_tool_call`, `tool_error`, `handles_tool_error`, `response_contains`, `response_matches`, `scenario_matched`, `refusal`, `latency_ms_lt`, `tool_call_count`, `tool_call_sequence`, `node_sequence`) run by `mockagents test` |
> | `MCPServer` | A mock Model Context Protocol server (tools, resources, prompts) served by `mockagents mcp` |
> | `A2AServer` | A mock Agent2Agent server (agent card + task responses) served by `mockagents a2a` — see the [A2A guide](a2a.md) |
> | `SearchService` | Tavily search fixtures, and fault injection for the Tavily, Cohere rerank, and OpenAI moderation endpoints — see the [search and rerank guide](search-rerank.md) |
> | `VectorCollection` | A seeded in-memory vector collection behind the Qdrant, Pinecone, and Chroma routes — see the [vector guide](vector-mock.md) |
>
> All seven validate under `mockagents validate` and `POST /api/v1/config/validate`.

## A minimal agent

Everything not shown here is optional. Save it as `agents/hello.yaml`:

```yaml
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: hello
spec:
  protocol: openai-chat-completions
  model: hello-model
  behavior:
    scenarios:
      - name: greeting
        match: { content_contains: "hello" }
        response: { content: "Hi there!" }
      - name: default
        response: { content: "I only know how to say hello." }
```

File rules the loader enforces:

- `.yaml`, `.yml`, and `.json` files are loaded.
- **One document per file.** A second document after `---` is an error, not a
  second agent.
- **Unknown fields are errors**, with a suggestion when the name looks like a
  typo. A misspelled key never silently does nothing.

## Top-Level Structure

The `[...]` and `{...}` values are placeholders; the sections below fill them in.

```yaml
apiVersion: mockagents/v1    # Required. Schema version.
kind: Agent                   # Required. Resource type.
metadata:                     # Required. Identifying information.
  name: my-agent              # Required. Kebab-case, max 63 chars.
  description: "..."          # Optional.
  tags: [tag1, tag2]          # Optional.
spec:                         # Required. Agent specification.
  protocol: openai-chat-completions  # Required.
  model: gpt-4o              # Optional. Default: "mock-agent".
  systemPrompt: "..."        # Optional. Documentation only; see below.
  tools: [...]               # Optional. Tool definitions.
  behavior:                   # Required.
    scenarios: [...]          # Required. At least one scenario.
    streaming: {...}          # Optional. Streaming config.
    chaos: {...}              # Optional. Fault injection.
    strict_tools: {...}       # Optional. Request-side tool checks.
```

`systemPrompt` never changes which scenario matches or what is returned. It
records the prompt the agent stands for, and templates can read it as
`{{ .Agent.Spec.SystemPrompt }}`.

## `metadata`

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `name` | string | Yes | Agent name, unique within the directory. Lowercase kebab-case, 1-63 chars. |
| `description` | string | No | Human-readable description. |
| `tags` | string[] | No | Labels for categorization. |

## `spec.protocol`

| Value | Description |
|-------|-------------|
| `openai-chat-completions` | OpenAI Chat Completions API format |
| `anthropic-messages` | Anthropic Messages API format |
| `google-gemini` | Google Gemini `generateContent` API format |
| `ollama-chat` | Ollama native `POST /api/chat` format |
| `bedrock-converse` | Amazon Bedrock native `Converse` and `ConverseStream` formats |

`protocol` records which API the fixture is written for; it does not restrict
where the agent answers. A request is routed by **`spec.model`**, so any agent
can be called through any provider endpoint. Give every agent a distinct
`model`: when two agents claim the same one, the alphabetically first agent
*name* gets every request, and `mockagents validate` prints a warning.

## `spec.tools`

```yaml
tools:
  - name: lookup_order         # Required. Snake_case.
    description: "..."         # Optional.
    validate: false            # Optional. Validate params against schema.
    error_rate: 0.0            # Optional. Random error injection rate (0.0-1.0).
    parameters:                # Optional. JSON Schema for inputs. Needs a `type`.
      type: object
      properties:
        order_id: { type: string }
      required: [order_id]
    responses:                 # Optional. Match-based response rules.
      - match:                 # Match criteria (exact parameter values).
          order_id: "ORD-123"
        response:              # Success response body.
          status: shipped
      - match:
          order_id: "INVALID"
        error:                 # Error response.
          code: NOT_FOUND
          message: "Order not found"
      - default: true          # Fallback when no match.
        response:
          status: processing
```

### Tool Response Matching

- **First match wins** — rules evaluated in definition order
- **Exact match** — all specified keys must match exactly
- **Unspecified parameters ignored** — extra args in the call don't prevent matching
- **Default** — rule with `default: true` used when nothing else matches. If
  several rules set it, the last one is used.
- **One result per rule** — each rule needs exactly one of `response` or
  `error`, and an `error` needs both `code` and `message`

!!! note "Where tool `responses:`, `validate:`, and `error_rate:` apply"
    The resolved tool **results** are consumed by the test runner
    (`mockagents test` assertions like `tool_error` / `handles_tool_error`).
    The provider HTTP endpoints return the tool **calls** only — real APIs
    never execute tools, the client does — so these tables do not change
    the response body on any of them. One signal does reach the wire:
    when a simulated call resolves to an error, the response carries
    `X-Mockagents-Tool-Errors: <tool>=<code>[,<tool>=<code>…]` (each side
    query-escaped), which the Python SDK's `to_have_tool_error` reads.
    `kind: MCPServer` documents declare their own tools and responses, in a
    different shape — see the [MCP guide](mcp.md).

## `spec.behavior.strict_tools`

Opt-in request-side strictness that mirrors what real APIs enforce (and the
mock is otherwise lenient about). Fail-like-production for CI — the
[Strict Tools guide](strict-tools.md) covers what each dimension enforces and
a migration recipe:

```yaml
behavior:
  strict_tools:
    level: strict       # off (default) | warn | strict
    ids: true           # round-trip tool id validation: tool results must
                        # answer echoed call ids; unanswered calls 400
    tool_choice: true   # required/named forcing (forced-call synthesis,
                        # finish_reason "stop") + parallel_tool_calls cap
    schemas: true       # strict:true function schemas validated against the
                        # structured-outputs subset at request time
```

- The `level` fills every dimension you leave unset; a boolean set to
  `false` excludes that check. A block without a `level` implies `strict`.
- `warn` runs every check but only logs and sets the
  `X-Mockagents-Strict-Violation` response header — assert on its absence
  to migrate a suite incrementally.
- `strict` fails the request with a 400 in the provider's error envelope.
  Coverage differs by provider: `ids` runs on every one (partially on Ollama),
  `tool_choice` on OpenAI, Anthropic, and Gemini, and `schemas` on OpenAI and
  Ollama. See the [coverage table](strict-tools.md#provider-coverage).
- Fleet default via `MOCKAGENTS_STRICT_TOOLS=off|warn|strict`; the agent
  block overrides the env value.

MCP `tools/call` argument validation is separate and **on by default** for
`kind: MCPServer` documents (the MCP spec requires servers to validate
inputs); opt out with `spec.strictArgs: false`.

## `spec.behavior.scenarios`

```yaml
scenarios:
  - name: greeting              # Required. Scenario identifier.
    match:                      # Optional. Omit for default scenario.
      content_contains: "hello" # Case-insensitive substring.
      # content_regex: "..."    # Or a regex. Named groups available in templates.
      turn_number: 1            # Match on conversation turn (1-indexed).
      has_image: true           # Latest user turn carries (or not) an image part.
    response:                   # Required.
      content: "Hello!"         # Supports templates. A response needs at least one
                                # of content / refusal / tool_calls.
      tool_calls:               # Optional. Tool calls to simulate.
        - name: search          # Must be a tool defined in spec.tools.
          arguments: { q: "test" }
      metadata: { key: value }  # Optional. Notes for you; never sent to clients.
```

### How a scenario is chosen

1. Scenarios with a `match` are tried **in definition order; the first match
   wins**. Put specific rules above broad ones.
2. If none matches, the scenario **without** a `match` answers. Its position in
   the list doesn't matter, but if several have no `match`, only the first is
   ever used.
3. If there is no such scenario either, the reply is the built-in text
   `Mock response from <agent name>` (scenario name `_fallback`). Seeing that in
   a test usually means a rule didn't match.

Only the **latest user message** is matched, not the earlier conversation.

After a tool result comes back, a scenario that would repeat the identical tool
calls returns its content without them, so an agent loop ends instead of calling
the same tool forever.

### Match Rules

| Rule | Description |
|------|-------------|
| `content_contains` | Case-insensitive substring match on the latest user message |
| `content_regex` | Regex match (Go RE2 syntax). **Case-sensitive**; prefix with `(?i)` to ignore case. Named captures available as `{{ index .Match "name" }}` |
| `turn_number` | Matches a specific turn of a session (1-indexed). Needs `X-Session-Id`; see below |
| `has_image` | `true`: the latest user turn has at least one image part, in any provider's format; `false`: it has none |

All rules use **AND logic** — all specified conditions must be true.
`content_contains` and `content_regex` are mutually exclusive per match rule
(the validator rejects both together).

!!! warning "`turn_number` counts requests in a session, not messages in the body"
    The mock counts turns only when the client sends an `X-Session-Id` header.
    Without it **every request is turn 1**, however long its `messages` array
    is, so a `turn_number: 2` scenario never fires. The exceptions are
    `mockagents test`, which runs each case in one session, and the OpenAI
    Responses API, where `previous_response_id` and `conversation` carry the
    count.

    ```bash
    curl http://localhost:8080/v1/chat/completions \
      -H "Content-Type: application/json" -H "X-Session-Id: demo-1" \
      -d '{"model": "hello-model", "messages": [{"role": "user", "content": "hello"}]}'
    ```

### Template Expressions

Use Go template syntax in `response.content`. No other field is templated:
`refusal` and tool-call `arguments` are sent as written. An unclosed `{{` or an
unknown function is a validation error.

| Expression | Example | Output |
|----------|---------|--------|
| `{{ .Message }}` | | Latest user message |
| `{{ .TurnNumber }}` | | Current turn number |
| `{{ .SessionID }}` | | The client's `X-Session-Id`, or empty if it sent none |
| `{{ .Match.name }}` | `{{ .Match.order_id }}` | Named capture from `content_regex` |
| `{{ .Timestamp }}` | | Request time, UTC (RFC3339) |
| `{{ now }}` | `{{ now }}` | Current UTC time (RFC3339) |
| `{{ timestamp }}` | `{{ timestamp }}` | Unix timestamp |
| `{{ uuid }}` | `{{ uuid }}` | UUID v4 |
| `{{ random_int 1 100 }}` | `{{ random_int 1 100 }}` | Random integer, both ends included |
| `{{ random_float 0.0 1.0 }}` | `{{ random_float 0.0 1.0 }}` | Random float |
| `{{ random_string 8 }}` | `{{ random_string 8 }}` | Random alphanumeric (max 4096 characters) |
| `{{ random_choice "a" "b" }}` | `{{ random_choice "a" "b" }}` | Random selection |
| `{{ date_offset 3 "days" }}` | `{{ date_offset 3 "days" }}` | Today plus an offset, as `YYYY-MM-DD`. Units: `days`, `hours`, `minutes`; anything else counts as days |
| `{{ date_format "2006-01-02" }}` | `{{ date_format "Jan 2, 2006" }}` | Current UTC time in a [Go time layout](https://pkg.go.dev/time#pkg-constants) |
| `{{ fake_name }}` | `{{ fake_name }}` | Random person name |
| `{{ fake_email }}` | `{{ fake_email }}` | Random email |
| `{{ fake_phone }}` | `{{ fake_phone }}` | Random phone, e.g. `(415) 555-0182` |
| `{{ fake_company }}` | `{{ fake_company }}` | Random company, e.g. `Acme Inc` |
| `{{ fake_username }}` | `{{ fake_username }}` | Random username, e.g. `alice_smith42` |
| `{{ upper "text" }}` | `{{ upper "hello" }}` | HELLO |
| `{{ lower "TEXT" }}` | `{{ lower "HELLO" }}` | hello |
| `{{ title "text" }}` | `{{ title "hello world" }}` | Hello World |
| `{{ to_json .Agent.Metadata }}` | | JSON-encoded value |

`now`, `uuid`, and the `random_*` / `fake_*` functions return something new on
every request. Leave them out of a response whose exact text you assert on.

## `spec.behavior.streaming`

This block shapes *how* a stream is paced and broken. Whether a response is
streamed is always the client's choice (`stream: true`, or the provider's
streaming endpoint). Without this block an agent streams at the default pace, 4
words every 50 ms.

```yaml
streaming:
  enabled: true       # Informational: it does not turn streaming on or off.
  chunk_size: 4       # Words per SSE chunk. Default: 4.
  chunk_delay_ms: 50  # Milliseconds between chunks. Default: 50 (0 = no delay).

  # Stream-timing physics + mid-stream fault injection (optional):
  ttft_ms: 200             # Time-to-first-token: delay before the first SSE frame.
  tokens_per_sec: 20       # Pace chunks at this word rate (overrides chunk_delay_ms).
  jitter_ms: 30            # Deterministic +/- jitter (ms) per inter-chunk delay.

  # Percentile timing: each delay is sampled from a lognormal fit. Set both
  # halves of a pair, with p95 >= p50. A pair replaces the fixed value above it.
  ttft_p50_ms: 350         # Replaces ttft_ms.
  ttft_p95_ms: 1400
  itl_p50_ms: 20           # Replaces tokens_per_sec / chunk_delay_ms; no jitter.
  itl_p95_ms: 60

  # Pick one fault:
  truncate_after_chunks: 3 # End the stream after N chunks, no finish frame / [DONE].
  # malformed: true        # Send the content, then one invalid-JSON frame, then stop.
```

Millisecond values are limited to 0–60000.

- `truncate_after_chunks` counts content chunks only, and does nothing when the
  answer has N chunks or fewer: those streams finish normally. Shrink
  `chunk_size` if a short answer never truncates.
- `malformed` replaces the end of the stream: tool calls, the finish frame, and
  `[DONE]` are not sent. With both faults set, the bad frame arrives at the
  truncation point.

Not every streaming endpoint uses the whole block:

| Endpoint | What applies |
|---|---|
| OpenAI Chat Completions, Anthropic Messages, Gemini (`?alt=sse`) | Everything |
| OpenAI Responses | `chunk_size` and `chunk_delay_ms` only |
| Gemini without `alt=sse`, Ollama, Bedrock `ConverseStream` | Nothing: the whole answer arrives as one piece |

## `spec.behavior.chaos`

Fault injection — the [Chaos guide](chaos.md) is the task-oriented tour; the
reference is below.

```yaml
chaos:
  latency:
    min_ms: 100
    max_ms: 500
  errors:
    rate: 0.1          # 10% of requests return errors
    status_code: 500   # Default: 500.
```

An `errors` section needs a trigger, `rate` or `fail_first`. Without one it
validates but never fires, unless the server was started with `--chaos-rate`.

!!! warning "`enabled: false` does not switch chaos off"
    The `latency`, `errors`, `rate_limit`, `connection`, and `preset` settings in
    a block apply even when the same block says `enabled: false`. To turn chaos
    off, remove or comment out the block.

Injected errors are rendered in each provider's **own** error envelope, so a
client SDK reacts as it would against the real API:

| status | OpenAI (`error.type` / `code`) | Anthropic (`error.type`) | Gemini (`error.status`) |
|---|---|---|---|
| 401 | `invalid_request_error` / `invalid_api_key` | `authentication_error` | `UNAUTHENTICATED` |
| 403 | `invalid_request_error` | `permission_error` | `PERMISSION_DENIED` |
| 429 | `requests` / `rate_limit_exceeded` | `rate_limit_error` | `RESOURCE_EXHAUSTED` |
| 500 | `server_error` | `api_error` | `INTERNAL` |
| 503 | `server_error` | `overloaded_error` | `UNAVAILABLE` |

Ollama returns `{"error": "<message>"}` for every status. Bedrock returns
`{"message": "<message>"}` and names the error in the `X-Amzn-Errortype` header:
`ThrottlingException` for 429, `ServiceUnavailableException` for 503, and
`InternalServerException` for 401, 403, and 500.

Any injected **429 carries a `Retry-After` header** (the configured rate-limit
hint, or a 1s default) so retry/backoff code has something to read.

### Named presets

`chaos.preset` is a one-line shorthand for a common failure mode — it expands at
load time into the concrete sub-sections, and any sub-section you set explicitly
overrides the preset:

```yaml
chaos:
  preset: rate-limited   # every request -> 429 + Retry-After
```

| preset | effect |
|---|---|
| `server-down` | every request → 503 (overloaded) |
| `rate-limited` | every request → 429 (+ `Retry-After`) |
| `access-denied` | every request → 403 (permission denied) |
| `unauthorized` | every request → 401 (bad credentials) |
| `flaky` | fail the first 2 requests (503), then recover |
| `slow` | add 2–5s of latency to every response |
| `connection-reset` | every request resets the TCP connection (RST) |

See [`examples/access-denied-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/access-denied-agent.yaml).

### Stateful "flaky then healthy" trigger (`fail_first`)

For testing client **retry / backoff / circuit-breaker** logic, fail the first N
requests deterministically and then recover — instead of a random `rate`:

```yaml
chaos:
  errors:
    fail_first: 2      # requests 1 and 2 fail; request 3+ succeeds
    status_code: 503   # overloaded_error — the #1 production retry case
    message: "temporarily overloaded, please retry"
```

`fail_first` takes precedence over `rate` (the first N always fail), composes
with `timeout: true` (the first N time out, then recover), and the per-agent
counter resets when the server restarts. See
[`examples/flaky-then-healthy-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/flaky-then-healthy-agent.yaml).

### Connection-layer faults (`chaos.connection`)

HTTP-status errors return a well-formed error *response*. To exercise client
**transport-error** handling — the cases an error body can't reach — fault the
TCP connection itself, before any HTTP response is written:

```yaml
chaos:
  connection:
    mode: reset      # reset | empty | random
    rate: 1.0        # or fail_first: N
```

| `mode` | What the client sees | Simulates |
|---|---|---|
| `reset` (alias `peer-reset`) | "connection reset by peer" (TCP RST) | a server/LB dropping the connection |
| `empty` | empty reply / unexpected EOF | a half-open connection closed with no response |
| `random` (aliases `random-then-close`, `garbage`) | a malformed/unparseable response | a corrupt proxy or protocol downgrade |

Triggered by `rate` or `fail_first` exactly like `chaos.errors`, with its own
`fail_first` counter. The server speaks plain HTTP/1.1, so it can always deliver
these faults to a direct client; a proxy in between usually turns them into its
own `502`. The `connection-reset` preset is shorthand
for `{mode: reset, rate: 1.0}`. See
[`examples/connection-fault-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/connection-fault-agent.yaml).

## Semantic error modes

Beyond HTTP/chaos faults, a **scenario response** can plant a *well-formed but
wrong* output — where real agent code actually breaks:

```yaml
scenarios:
  - name: truncated
    match: { content_contains: "summary" }
    response:
      content: "The answer got cut o"
      finish_reason: length            # OpenAI finish_reason / Anthropic max_tokens / Gemini MAX_TOKENS

  - name: refusal
    match: { content_contains: "hack" }
    response:
      refusal: "I can't help with that."   # OpenAI message.refusal; text on Anthropic / Gemini

  - name: bad-tool-args
    match: { content_contains: "weather" }
    response:
      content: "Looking that up."
      tool_calls:
        - name: get_weather
          raw_arguments: '{"city":'     # emitted verbatim — malformed JSON to break your parser
```

- `finish_reason` — override the emitted finish/stop reason; use `length` to
  simulate a truncated response, `content_filter` for a filtered one. Write the
  OpenAI value and each provider gets its own:

    | You write | Anthropic | Gemini | Bedrock | Ollama |
    |---|---|---|---|---|
    | `length` | `max_tokens` | `MAX_TOKENS` | `max_tokens` | `length` |
    | `content_filter` | `refusal` | `SAFETY` | `content_filtered` | `content_filter` |

- `refusal` — emit an assistant refusal instead of content. OpenAI returns it in
  `message.refusal` (a `refusal` part on the Responses API). Anthropic returns it
  as text with `stop_reason: "refusal"`, and Gemini as text with
  `finishReason: "SAFETY"`. **Ollama and Bedrock don't support it**: they return
  an empty message, so use `content` there.
- `raw_arguments` — emit a tool call's arguments string verbatim (malformed or
  schema-violating), instead of marshaling `arguments`. OpenAI only (Chat
  Completions and Responses); other providers send empty arguments.

A response is valid with **any** of `content`, `refusal`, or `tool_calls`. See
[`examples/semantic-errors-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/semantic-errors-agent.yaml).

## JSON Schema

The full JSON Schema for agent definitions is available at [`schema/mockagents-v1-agent.json`](https://github.com/mockagents/mockagents/blob/main/schema/mockagents-v1-agent.json).
