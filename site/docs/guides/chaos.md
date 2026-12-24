# Chaos & Fault Injection

Your app's unhappy paths — retries, backoff, timeouts, circuit breakers, SSE
parser recovery — are the code you can't safely test against a real provider:
you can't ask OpenAI for a 429 on demand. MockAgents can inject every one of
those faults on demand, per agent, in the provider's **real error shapes**, so
a client SDK reacts as it would in production.

Two fault surfaces compose:

- **`spec.behavior.chaos`** — request-level faults: latency, HTTP errors, rate
  limits, timeouts, and connection-layer (TCP) faults.
- **`spec.behavior.streaming`** — mid-*stream* faults and timing physics:
  TTFT/inter-token pacing, truncated streams, malformed SSE frames.

The MCP, A2A, search, rerank, moderation, and vector mocks have their own
`spec.faults` block, covered [below](#faults-on-mcp-a2a-search-and-vector-mocks).

Field-by-field reference lives in the
[YAML schema guide](yaml-schema.md#specbehaviorchaos); this page is the
task-oriented tour.

## Quickstart: one-line presets

The fastest way to a failure mode is a named preset:

```yaml
spec:
  behavior:
    chaos:
      preset: rate-limited     # every request -> 429 + Retry-After
    scenarios:
      - name: default
        response: { content: "You won't often see this." }
```

| Preset | Expands to |
|---|---|
| `server-down` | every request → 503 "the server is temporarily unavailable" |
| `rate-limited` | every request → 429 "rate limit exceeded" (+ `Retry-After`) |
| `access-denied` | every request → 403 |
| `unauthorized` | every request → 401 |
| `flaky` | first 2 requests → 503, then recover (`fail_first: 2`) |
| `slow` | 2–5 s uniform latency on every response |
| `connection-reset` | every request → TCP RST before any HTTP response |

A preset only fills the sub-sections you leave unset, so it composes with
explicit overrides — `preset: flaky` plus your own `latency:` block works.
See [`examples/access-denied-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/access-denied-agent.yaml).

## The explicit knobs

[`examples/chaos-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/chaos-agent.yaml)
exercises three at once:

```yaml
chaos:
  latency:
    distribution: uniform     # fixed | uniform | normal
    min_ms: 100
    max_ms: 300
  errors:
    rate: 0.1                 # 10% of requests fail...
    status_codes: [503, 504]  # ...with one of these (or a single status_code)
    message: "Upstream provider temporarily unavailable"
  rate_limit:
    requests: 20              # 20 requests per one-minute window:
    window_ms: 60000          # the 21st in the window -> 429 + Retry-After
```

Every sub-section is active as soon as it is present; there is nothing else to
switch on.

- **`latency`** — `fixed` (min_ms), `uniform` (min_ms–max_ms), or `normal`
  (mean_ms/stddev_ms, clipped at 60 s). The delay comes before the response
  starts, so on a stream it adds to the time-to-first-token. Requests that get
  an injected error are not delayed.
- **`errors`** — probability-gated (`rate`) or deterministic (`fail_first: N`
  fails the first N requests then recovers — the retry/backoff fixture; see
  [`examples/flaky-then-healthy-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/flaky-then-healthy-agent.yaml)).
  Set one of the two: an `errors` block without a trigger never fires on its
  own. `timeout: true` + `timeout_ms` holds the request open, then always
  returns a 504, whatever `status_code` and `message` say. Injected 429s always
  carry a `Retry-After` header.
- **`rate_limit`** — a fixed window per agent. It opens on the first request,
  allows `requests` of them, answers 429 until `window_ms` has passed, and then
  starts over. `Retry-After` is the time left in the window, rounded up to a
  whole second, so well-behaved backoff code recovers on schedule.
- **`connection`** — faults the TCP connection itself, before any HTTP
  response, for the transport errors an error *body* can't simulate:

    ```yaml
    chaos:
      connection:
        mode: reset      # reset | empty | random
        rate: 1.0        # or fail_first: N
    ```

    `reset` = connection reset by peer (RST), `empty` = EOF with no bytes,
    `random` = unparseable garbage bytes. See
    [`examples/connection-fault-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/connection-fault-agent.yaml).

Order per request: rate limit → errors → connection faults → latency → the
normal response. An injected error or connection fault ends the request there.

!!! tip "Which trigger to use in a test"
    `rate` draws a fresh random number for each request and has no seed, so a
    run with `rate: 0.1` differs every time. For a repeatable test use
    `fail_first: N`, `rate: 1.0`, or the seeded server-wide rate below.

### Server-wide connector defaults

`mockagents start` can supply the lowest-precedence deterministic policy for
configured agent, search, rerank, moderation, and VectorMock faults:

```bash
mockagents start --chaos-rate 0.1 --chaos-seed 42
# Equivalent environment variables:
# MOCKAGENTS_CHAOS_RATE=0.1 MOCKAGENTS_CHAOS_SEED=42 mockagents start
```

Use `--chaos-off` (or `MOCKAGENTS_CHAOS_OFF=true`) to make the inherited rate
zero. The global rate only gates fault actions already configured on an agent,
service, or collection; it never invents a status, disconnect, latency, or
partial-result fault. For services and collections, an explicit `rate`—including
zero—wins over the server default, and a response whose fault was inherited
carries `X-Mockagents-Chaos-Source: global-rate`.

For agents, the global rate gates two things: configured `latency` (the `slow`
preset included), and an `errors` block that has neither `rate` nor
`fail_first`. An agent's own trigger stays authoritative, so `--chaos-off` does
**not** silence an agent with a `rate`, a `fail_first`, a `rate_limit`, or any
other preset. Agent responses carry no `X-Mockagents-Chaos-*` headers. With a
fixed `--chaos-seed`, the same sequence of requests to an agent gets the same
faults on every run.

These flags belong to `mockagents start`. The standalone `mockagents mcp` and
`mockagents a2a` servers don't have them.

## Faults on MCP, A2A, search, and vector mocks

These documents take a `spec.faults` block instead of `chaos`:

| Kind | Fault actions |
|---|---|
| `MCPServer`, `A2AServer` | `latency_ms`, `timeout_ms`, `status_code`, `disconnect`, `reset`, `malformed`, `malformed_schema`, `truncate_after_bytes`, `error` |
| `SearchService` | `latency_ms`, `status_code`, `disconnect`, `malformed_json`, `partial_results` |
| `VectorCollection` | `partial_results` |

A configured action fires on **every** request until you add a `rate`. `seed`
and `rate` then decide which requests are hit.

### Force or suppress a fault on one request

Send the `X-Mockagents-Chaos` request header to override every rate for that
request. `off` (or `none`) suppresses faults. An action name forces that one
action and suppresses the others; it must be configured in `faults`:

```bash
curl http://localhost:8081/mcp/rpc \
  -H "Content-Type: application/json" -H "X-Mockagents-Chaos: error" \
  -d '{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}'
```

The values are `latency`, `timeout`, `status`, `disconnect`, `reset`,
`malformed`, `malformed-schema`, `truncate`, `error`, and, for vector
collections, `partial`. Agent `chaos` ignores this header.

When a fault fires, the response names it in `X-Mockagents-Chaos-Action` and
says why in `X-Mockagents-Chaos-Source` (`request-force`, `sequence-rate`,
`fixture-rate`, `operation-rate`, `seeded-rate`, `configured`, or
`global-rate`). A dropped or reset connection has no response to carry them.

!!! warning "Send a distinct `X-Request-Id` when `rate` is between 0 and 1"
    The seeded decision depends on the request's `X-Request-Id`. Without that
    header, repeated calls to the same path (or JSON-RPC method) all get the same
    decision, so `rate: 0.5` hits either all of them or none.

The exception to all of this is `partial_results` on a `SearchService`: it
always applies when configured, whatever the rate or the header says.

### MCP and A2A operation overrides

Protocol mocks can override their service-level `rate` for an exact JSON-RPC
method, a named fixture, or the Nth request:

```yaml
faults:
  seed: 42
  rate: 0.25
  error: true
  operation_rates:
    tools/list: 0       # MCP discovery stays healthy
    tools/call: 1       # every MCP tool invocation faults
  fixture_rates:
    weather: 0          # the named MCP tool stays healthy
  sequence_rates:
    3: 0                # third request stays healthy
```

A2A uses the same fields with method names such as `message/send` and
`message/stream`. A2A fixture keys are response `match` strings (or `default`).
Precedence is request force/off, sequence, fixture, operation, then service
rate.

Tavily, Cohere rerank, and OpenAI moderation services also accept
`operation_rates`, keyed by HTTP path (for example `/search`, `/v2/rerank`, or
`/v1/moderations`). A path override takes precedence over the service `rate`.

Vector collections accept the same path-keyed `operation_rates` for partial
result faults, so Qdrant, Pinecone, and Chroma query routes can be controlled
independently while sharing one deterministic collection policy.

### What each MCP and A2A action does

All of them follow the same precedence and answer to the force header.

| Field | What the client sees |
|---|---|
| `latency_ms` | The normal response, late |
| `timeout_ms` | A wait, then a JSON-RPC error in an HTTP 200 |
| `status_code` (400–599) | That HTTP status, with a JSON-RPC error that keeps the request ID |
| `disconnect: true` | The connection closes with no response |
| `reset: true` | The connection is reset (TCP RST) |
| `malformed: true` | Syntactically invalid JSON |
| `malformed_schema: true` | Valid JSON whose `result` violates the protocol's schema |
| `truncate_after_bytes` (up to 1 MiB) | A JSON body cut off after that many bytes |
| `error: true` | A JSON-RPC error in an HTTP 200 |

MCP over **stdio** supports `latency_ms`, `timeout_ms`, `malformed`, and `error`
only. It has no HTTP headers, so the force value goes in a top-level
`"mockagentsChaos"` field of the JSON-RPC request.

## Provider-faithful error shapes

An injected error is rendered in each protocol's own envelope — an OpenAI
client sees `{"error": {"type": "server_error", ...}}`, an Anthropic client
sees `{"type": "error", "error": {"type": "overloaded_error", ...}}`, a Gemini
client sees `{"error": {"code": 503, "status": "UNAVAILABLE", ...}}` — with
status-appropriate `type`/`code`/`status` values (401 →
`invalid_api_key` / `authentication_error` / `UNAUTHENTICATED`, and so on).
Ollama and Bedrock clients get their native shapes too. The full mapping table
is in the [YAML schema guide](yaml-schema.md#specbehaviorchaos). Your SDK's typed
error classes, retry predicates, and `Retry-After` handling all fire for real.

## Mid-stream faults & timing physics

HTTP errors arrive before the body; the nastier production failures happen
**mid-stream**. Those live in the `streaming` block:

```yaml
streaming:
  chunk_size: 2              # words per chunk
  ttft_ms: 200               # time-to-first-token delay
  tokens_per_sec: 20         # paced output (overrides chunk_delay_ms)
  jitter_ms: 30              # deterministic +/- jitter per chunk
  truncate_after_chunks: 3   # stream dies after 3 chunks - no finish frame, no [DONE]
  # malformed: true          # or: emit one invalid-JSON SSE frame, then end
```

- `truncate_after_chunks` reproduces the dropped-connection-mid-answer case:
  your client gets content, then silence — no `finish_reason`, no `[DONE]`. It
  hits **every** stream that is longer than N chunks; there is no rate. An
  answer of N chunks or fewer finishes normally, so lower `chunk_size` (default:
  4 words) for short fixtures.
  [`examples/stream-faults-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/stream-faults-agent.yaml)
  is one of those: its answer is exactly 3 chunks, so it only truncates once you
  set `chunk_size: 2`.
- `malformed` sends the content, then one invalid-JSON frame in place of the
  finish frame and `[DONE]`.
- These settings apply to OpenAI Chat Completions, Anthropic, and Gemini
  (`?alt=sse`) streams. OpenAI Responses, Ollama, and Bedrock streams always
  complete normally — see the
  [endpoint table](yaml-schema.md#specbehaviorstreaming).
- For **load testing**, replace the fixed timing with latency *percentiles*
  (`ttft_p50_ms`/`ttft_p95_ms`, `itl_p50_ms`/`itl_p95_ms`) and the mock samples
  each request from a lognormal fit — realistic long-tailed LLM latency. That
  workflow (k6/Locust scripts included) has its own guide:
  [Load Testing](load-testing.md).

## Semantic errors: well-formed but wrong

Not every failure is transport-level. A scenario response can plant a
*successful* response that's wrong in the ways real models are wrong —
truncation (`finish_reason: length`), refusals, malformed tool-call argument
JSON (`raw_arguments`), and [hallucination fixtures](hallucination-testing.md).
See [Semantic error modes](yaml-schema.md#semantic-error-modes).

## Composing it all

Because chaos is per-agent YAML, you can dial failure modes into an otherwise
realistic fixture and drive it with your real test suite:

```yaml
# A support agent that rate-limits under load and cuts off its longer streams
chaos:
  rate_limit: { requests: 5, window_ms: 1000 }
streaming:
  truncate_after_chunks: 8   # any answer over 8 chunks (32 words) is cut
```

Pair with [`mockagents test`](testing-agents.md) assertions or your load tool
([guide](load-testing.md)) to make the unhappy path a permanent CI citizen.
`mockagents test` runs the agent's `chaos` too, so an injected error fails the
case with `engine error on turn 1: chaos: injected 503: ...`. Keep chaos in a
separate agent from the one your TestSuite targets.

## Troubleshooting

- **Chaos never fires** — check that `errors` has a trigger (`rate` or
  `fail_first`), and remember `rate` is a probability: use `rate: 1.0` or
  `fail_first` for deterministic tests. Also check that your request reaches the
  agent you edited: requests are routed by `model`.
- **Chaos won't turn off** — `enabled: false` does not disable it. The
  sub-sections and preset in a `chaos:` block apply whatever `enabled` says, so
  remove or comment out the block.
- **The server logs a fault but your code sees a success** — the OpenAI,
  Anthropic and AWS SDKs retry by themselves. Turn retries off to see each fault;
  see [the providers overview](providers/index.md).
- **`fail_first` recovered in one test and never fails again** — the counter is
  per-agent, not per-test. It starts over on a server restart, and also whenever
  the agent is re-registered: a hot reload (`mockagents start --watch`), or a
  create/replace through the write API. For test isolation, reload the agent (or
  use distinct agents) between suites.
- **Two tenants share an agent name** — the fail-first count and the
  rate-limit window are per (tenant, agent), so one tenant's traffic never
  consumes another's allowance. In single-tenant mode there is one namespace
  and nothing changes.
- **Connection faults return 502 instead of resetting** — something between
  your client and the mock, such as a reverse proxy or an ingress, received the
  reset and answered with its own error. Point the client straight at the
  server's `http://` address to exercise real transport faults.
- **My client "recovers" from truncation silently** — assert on completeness
  explicitly (e.g. final frame / `[DONE]` seen); many SDKs surface truncation
  only as a shorter-than-expected message.
