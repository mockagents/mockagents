# Agent Definition Reference

Complete reference for all fields in a MockAgents agent definition YAML file
(`kind: Agent`). The authoritative machine-readable schema is
[`schema/mockagents-v1-agent.json`](https://github.com/mockagents/mockagents/blob/main/schema/mockagents-v1-agent.json).

See the [YAML Schema Guide](../guides/yaml-schema.md) for practical usage
examples. It also lists the six other document kinds, which have their own
schemas.

## Required Fields

| Path | Type | Description |
|------|------|-------------|
| `apiVersion` | string | Must be `mockagents/v1` |
| `kind` | string | Must be `Agent` |
| `metadata.name` | string | Kebab-case, 1-63 characters |
| `spec.protocol` | string | `openai-chat-completions`, `anthropic-messages`, `google-gemini`, `ollama-chat`, or `bedrock-converse` |
| `spec.behavior.scenarios` | array | At least one scenario required |

## Full Field Reference

| Path | Type | Default | Description |
|------|------|---------|-------------|
| `metadata.description` | string | `""` | Human-readable description |
| `metadata.tags` | string[] | `[]` | Categorization labels |
| `metadata.tenant_id` | string | | Written by the server in multi-tenant mode; omit it from your own files |
| `spec.model` | string | `mock-agent` | Model name that requests are routed by, on every provider endpoint. Keep it distinct per agent |
| `spec.systemPrompt` | string | `""` | Descriptive only; does not affect matching or responses |
| `spec.tools[].name` | string | | Snake_case tool name, max 64 characters (unique per agent) |
| `spec.tools[].description` | string | `""` | Tool description |
| `spec.tools[].parameters` | object | | JSON Schema for tool inputs |
| `spec.tools[].validate` | boolean | `false` | Validate the arguments of simulated calls against `parameters`; a mismatch resolves to an `INVALID_PARAMETERS` tool error |
| `spec.tools[].error_rate` | float | `0.0` | Random error injection rate (0.0-1.0) |
| `spec.tools[].responses[].match` | object | | Argument values that must all be equal for the rule to apply |
| `spec.tools[].responses[].default` | boolean | `false` | Use this rule when no `match` applies |
| `spec.tools[].responses[].response` | any | | Successful tool result |
| `spec.tools[].responses[].error` | object | | Failed tool result: `code` and `message`, both required |

Tool `responses`, `validate`, and `error_rate` drive `mockagents test` assertions
and the `X-Mockagents-Tool-Errors` header. They never appear in a provider
response body — see the [YAML guide](../guides/yaml-schema.md#spectools).

### Scenarios

| Path | Type | Default | Description |
|------|------|---------|-------------|
| `scenarios[].name` | string | | Scenario identifier (unique per agent). Required |
| `scenarios[].match` | object | | Match conditions (omit for default scenario) |
| `scenarios[].match.content_contains` | string | | Case-insensitive substring match |
| `scenarios[].match.content_regex` | string | | Regex pattern match, case-sensitive unless it starts with `(?i)` |
| `scenarios[].match.turn_number` | int | | Session turn (1-indexed). HTTP clients must send `X-Session-Id`, or every request is turn 1 |
| `scenarios[].match.has_image` | boolean | | Match when the latest user turn has (or lacks) an image part |
| `scenarios[].response.content` | string | | Response text (supports Go templates). At least one of content / refusal / tool_calls is required |
| `scenarios[].response.refusal` | string | | Emit an assistant refusal instead of content. Not supported on Ollama or Bedrock |
| `scenarios[].response.finish_reason` | string | | Override the finish/stop reason (e.g. `length`, `content_filter`) |
| `scenarios[].response.tool_calls` | array | | Tool calls to simulate (`name`, `arguments`) |
| `scenarios[].response.tool_calls[].raw_arguments` | string | | Emit verbatim as the tool-call arguments (e.g. malformed JSON). OpenAI only |
| `scenarios[].response.hallucination` | object | | Mark the response as a planted hallucination fixture (`type`, `ground_truth`, `note`) — see [Hallucination Testing](../guides/hallucination-testing.md) |
| `scenarios[].response.metadata` | object | | Custom key-value notes; not sent to clients |

Paths above are relative to `spec.behavior.`.

### Streaming

The client decides whether a response is streamed; this block only paces and
breaks streams. Millisecond fields accept 0–60000. OpenAI Responses uses only
`chunk_size` and `chunk_delay_ms`, and Ollama and Bedrock ignore the block — see
the [endpoint table](../guides/yaml-schema.md#specbehaviorstreaming).

| Path | Type | Default | Description |
|------|------|---------|-------------|
| `streaming.enabled` | boolean | `false` | Informational; does not turn streaming on or off |
| `streaming.chunk_size` | int | `4` | Words per SSE chunk |
| `streaming.chunk_delay_ms` | int | `50` | Delay between chunks (ms); an explicit `0` means no delay |
| `streaming.ttft_ms` | int | | Time-to-first-token delay |
| `streaming.tokens_per_sec` | number | | Paced output rate (overrides `chunk_delay_ms`) |
| `streaming.jitter_ms` | int | | Deterministic ± jitter per inter-chunk delay |
| `streaming.ttft_p50_ms` / `ttft_p95_ms` | int | | TTFT percentiles — lognormal sampling; replace `ttft_ms` ([load testing](../guides/load-testing.md)) |
| `streaming.itl_p50_ms` / `itl_p95_ms` | int | | Inter-token latency percentiles; replace `tokens_per_sec`, `chunk_delay_ms`, and `jitter_ms` |
| `streaming.truncate_after_chunks` | int | | End the stream after N content chunks, no finish frame / `[DONE]`. No effect on shorter answers |
| `streaming.malformed` | boolean | `false` | Send the content, then one invalid-JSON SSE frame instead of the finish frame / `[DONE]` |

### Chaos

| Path | Type | Description |
|------|------|-------------|
| `chaos.enabled` | boolean | Optional and has no practical effect: a preset or any sub-section below is active even with `enabled: false`. Remove the block to turn chaos off |
| `chaos.preset` | string | `server-down`, `rate-limited`, `access-denied`, `unauthorized`, `flaky`, `slow`, `connection-reset` |
| `chaos.latency.distribution` | string | `fixed`, `uniform`, or `normal`. Default: `uniform` when `max_ms` > `min_ms`, otherwise `fixed` |
| `chaos.latency.min_ms` / `max_ms` | int | The delay for `fixed` (`min_ms`), or the range for `uniform` |
| `chaos.latency.mean_ms` / `stddev_ms` | int | Parameters for `normal` |
| `chaos.errors.rate` | float | Probability of an error, 0.0-1.0 |
| `chaos.errors.fail_first` | int | Fail the first N requests, then recover. Takes precedence over `rate` |
| `chaos.errors.status_code` | int | Status to return, 400-599. Default: 500 |
| `chaos.errors.status_codes` | int[] | Pick one of these at random; takes precedence over `status_code` |
| `chaos.errors.message` | string | Error message. Default: the standard text for the status |
| `chaos.errors.timeout` / `timeout_ms` | boolean / int | Hold the request for `timeout_ms`, then return 504. `status_code` and `message` are ignored |
| `chaos.rate_limit.requests` / `window_ms` | int | Allow this many requests per fixed window, then 429 + `Retry-After` until it ends. Both at least 1 |
| `chaos.connection.mode` | string | `reset` (alias `peer-reset`), `empty`, or `random` (aliases `random-then-close`, `garbage`) — TCP-level faults. Required in this section |
| `chaos.connection.rate` / `fail_first` | float / int | Trigger, as for `errors`, with a separate counter |

Millisecond fields accept 0–60000. See the [Chaos guide](../guides/chaos.md).

### Strict tools

| Path | Type | Description |
|------|------|-------------|
| `strict_tools.level` | string | `off` (default) / `warn` / `strict` |
| `strict_tools.ids` | boolean | Round-trip tool-id validation |
| `strict_tools.tool_choice` | boolean | `required`/named forcing + parallel-call cap |
| `strict_tools.schemas` | boolean | `strict: true` function-schema validation |

Fleet default via `MOCKAGENTS_STRICT_TOOLS`; the agent block overrides it. See
the [Strict Tools guide](../guides/strict-tools.md).

## Validation Rules

- Unknown fields are rejected, at every level
- `metadata.name`: Must match `^[a-z0-9]+(-[a-z0-9]+)*$`, max 63 chars
- `spec.tools[].name`: Must match `^[a-z][a-z0-9_]*$`, max 64 chars, unique within agent
- `spec.behavior.scenarios`: At least one required; names must be unique
- `match.content_contains` and `match.content_regex` are mutually exclusive
- `match.content_regex` must compile (Go RE2 syntax: no lookaheads or backreferences)
- `match.turn_number` must be at least 1
- Tool parameter schemas must include a `type` field
- Each tool response rule needs exactly one of `response` or `error`
- Scenario `response.tool_calls` must reference defined tools
- A response needs at least one of `content`, `refusal`, or `tool_calls`
- `response.content` templates must parse and use only [known functions](../guides/yaml-schema.md#template-expressions)
- `response.hallucination.type`, if set, must be a [known type](../guides/hallucination-testing.md#fixture-types)
- Percentile fields must be set in pairs, with p95 at least p50
- `chaos.latency.max_ms` must be at least `min_ms`
- `chaos.connection` needs a `mode` and either `rate` or `fail_first`

`mockagents validate` applies these rules, plus two non-fatal warnings that
`--strict` upgrades to errors: two agents claiming the same `spec.model`, and
`raw_arguments` on an agent whose protocol isn't OpenAI. The server-side
`POST /api/v1/config/validate` runs the same validator on one document.
