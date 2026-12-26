# Mocking A2A Agents

The [Agent2Agent (A2A) protocol](https://a2a-protocol.org) lets agents from
different vendors discover and call each other: a public **Agent Card**, a
JSON-RPC endpoint for `message/send`, and a **Task** lifecycle with streaming
updates. If your system *calls* remote A2A agents, testing it means standing up
a real peer agent, which is slow, stateful, and often not yours to run.

MockAgents mocks the A2A **server** side (protocol version 0.3, JSON-RPC
transport). A `kind: A2AServer` document declares the agent card and canned,
match-based replies, and `mockagents a2a` serves the card, `message/send`,
`message/stream` (SSE), `tasks/get`, and `tasks/cancel`.

`mockagents a2a` is its own process, separate from `mockagents start`.

## Quickstart

Save this as `agents/a2a-server.yaml`. The same document ships as
[`examples/a2a-server.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/a2a-server.yaml):

```yaml
apiVersion: mockagents/v1
kind: A2AServer
metadata:
  name: weather-a2a
spec:
  card:
    name: Weather Agent
    description: A mock A2A agent that answers weather questions.
    version: 1.0.0
    defaultInputModes: [text/plain]
    defaultOutputModes: [text/plain]
    skills:
      - id: forecast
        name: Get forecast
        description: Returns a canned weather forecast.
        tags: [weather]
        examples: ["What's the weather in Paris?"]
  responses:
    - match: weather
      text: "It's sunny and 22°C."
      data:                       # optional structured `data` Part next to the text
        temperature_c: 22
        condition: sunny
    - match: rain
      text: "Light rain is expected this afternoon."
    - default: true
      text: "I can only help with the weather."
```

Check it and serve it on the default port, **8083**:

```bash
mockagents validate agents/a2a-server.yaml
mockagents a2a --agents-dir agents
```

`--server <name>` is only needed when more than one `A2AServer` document is
loaded. The server listens on `127.0.0.1`; pass `--bind 0.0.0.0` to reach it
from another host or from outside a container.

Fetch the Agent Card:

```bash
curl http://127.0.0.1:8083/.well-known/agent-card.json
```

Send a message (JSON-RPC 2.0 on `POST /`):

```bash
curl -X POST http://127.0.0.1:8083/ -H 'Content-Type: application/json' -d '{
  "jsonrpc": "2.0", "id": 1, "method": "message/send",
  "params": {"message": {"role": "user", "messageId": "m1",
    "parts": [{"kind": "text", "text": "what is the weather in Paris?"}]}}}'
```

The result is a **Task**: `status.state: "completed"`, one artifact named
`response` whose parts are the matched text (plus the structured `data` part,
because the `weather` response declares one), and a `history` of the user and
agent messages. Read it back with the `result.id` from the send:

```bash
curl -X POST http://127.0.0.1:8083/ -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":2,"method":"tasks/get","params":{"id":"<result.id>"}}'
```

Point your own A2A client at `http://127.0.0.1:8083` and it discovers the card
from there.

## The Agent Card

The card is served at the current well-known path **and** the older
`/.well-known/agent.json` alias. Whatever you leave out of `spec.card` is
filled in so the card has every field the spec requires:

| Field | Default |
|---|---|
| `protocolVersion` | `0.3.0` |
| `preferredTransport` | `JSONRPC` |
| `url` | The request's origin (`Host`, and `X-Forwarded-Proto` behind a proxy) |
| `description` | `Mock A2A agent.` |
| `version` | `0.0.0` |
| `defaultInputModes`, `defaultOutputModes` | `[text/plain]` |
| `capabilities.streaming` | `true` (the mock always serves `message/stream`) |

## How matching works

Responses are evaluated in order. The first entry whose `match` string is a
**substring** of the incoming message's text wins; if none matches, the
`default: true` entry answers, wherever it is in the list. Matching is
case-sensitive and reads only the `text` parts of the message (`file` and `data`
parts are kept in history but not matched).

With no match and no default, the reply is the text `(no response configured)`.

Per-response options:

| Field | Effect |
|---|---|
| `text` | The reply. Becomes the artifact and the final status message. |
| `state` | Task state to report. Default `completed`; also `failed`, `rejected`, `canceled`, or the non-terminal `submitted`, `working`, `input-required`. |
| `as_message: true` | `message/send` returns a bare `Message` instead of a Task (nothing stored). `message/stream` still yields a Task, and so does a message that continues one. |
| `data` | Adds a structured `data` part next to the text part. |

## Multi-turn tasks

Give a response a non-terminal `state` to test an agent that asks for more:

```yaml
responses:
  - match: book
    text: "Which city?"
    state: input-required
  - match: Paris
    text: "Booked for Paris."
```

Send the first message, then continue the same task by putting its id in
`message.taskId`:

```bash
curl -X POST http://127.0.0.1:8083/ -H 'Content-Type: application/json' -d '{
  "jsonrpc": "2.0", "id": 2, "method": "message/send",
  "params": {"message": {"role": "user", "messageId": "m2", "taskId": "<result.id>",
    "parts": [{"kind": "text", "text": "Paris"}]}}}'
```

The task keeps its id, its history and artifacts grow, and its state becomes the
new response's `state`. This works with `message/stream` too.

You can't continue a task that already ended (completed, canceled, failed or
rejected), and a `contextId` that doesn't belong to the task is refused; both
are `-32602`. A task that is unknown or has expired is `-32001`.

Cancel a task that is still open:

```bash
curl -X POST http://127.0.0.1:8083/ -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":3,"method":"tasks/cancel","params":{"id":"<result.id>"}}'
```

With the quickstart fixture every task is already completed when `message/send`
returns, so cancelling one gives `-32002`.

## Streaming (`message/stream`)

`message/stream` answers over SSE with the standard four-event sequence, each
frame a JSON-RPC `result`:

1. the initial `Task` (`status.state: "working"`),
2. a `status-update` (`working`, `final: false`),
3. an `artifact-update` carrying the reply parts (`lastChunk: true`),
4. the final `status-update` with the response's state and agent message
   (`final: true`).

```bash
curl -N -X POST http://127.0.0.1:8083/ -H 'Content-Type: application/json' -d '{
  "jsonrpc": "2.0", "id": 1, "method": "message/stream",
  "params": {"message": {"role": "user",
    "parts": [{"kind": "text", "text": "weather?"}]}}}'
```

The task is stored, so a later `tasks/get` on its id is consistent with what the
stream reported.

## Fault injection

`spec.faults` makes the JSON-RPC endpoint misbehave on purpose. This one fails
every `message/send` and leaves the other methods healthy:

```yaml
spec:
  faults:
    rate: 0                 # everything else stays healthy
    operation_rates:
      message/send: 1
    status_code: 503
```

A configured fault without a `rate` applies to every JSON-RPC request. Agent
Card discovery and `/healthz` are never faulted.

Configure any of these actions. When several apply to one request, they run in
this order and the first one that ends the request wins:

| Field | What the client sees | Header name |
|---|---|---|
| `latency_ms` (0–60000) | A delay, then the normal answer | `latency` |
| `timeout_ms` (0–60000) | A wait, then JSON-RPC `-32603` "mock A2A timeout" on HTTP 200 | `timeout` |
| `disconnect: true` | The connection closes with no response | `disconnect` |
| `reset: true` | A TCP reset | `reset` |
| `status_code` (400–599) | That HTTP status with a JSON-RPC `-32603` body | `status` |
| `malformed_schema: true` | Valid JSON whose `result` is not a valid A2A result | `malformed-schema` |
| `truncate_after_bytes` (0–1048576) | The response cut off after that many bytes | `truncate` |
| `malformed: true` | A body that isn't valid JSON | `malformed` |
| `error: true` | JSON-RPC `-32603` "mock A2A chaos fault" on HTTP 200, with the request id kept | `error` |

Limit how often they fire with these, each overriding the ones before it:

| Field | Key |
|---|---|
| `rate` (0–1) | Every request |
| `operation_rates` | JSON-RPC method, e.g. `message/send` |
| `fixture_rates` | The `match` string of the response that would answer, or `default` |
| `sequence_rates` | JSON-RPC request number, starting at 1 |

Decisions come from `seed`, the request key, and the action name, so a run
repeats exactly.

!!! warning "Send a different `X-Request-Id` per request to see a fractional rate"
    The request key is the `X-Request-Id` header. Without it, every call to a
    given method gets the same decision, so `rate: 0.25` means always or never
    rather than one in four. For a fixed pattern, use `sequence_rates` instead.

For one request, `X-Mockagents-Chaos: off` suppresses all configured faults, and
a header name from the table forces that action and suppresses the rest. It can
only force an action you configured. Faulted responses carry
`X-Mockagents-Chaos-Action` and `X-Mockagents-Chaos-Source`.

## CLI reference

```bash
mockagents a2a [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--port`, `-p` | `8083` | HTTP port |
| `--bind` | `127.0.0.1` | Interface to bind (`0.0.0.0` to expose) |
| `--server` | | Name of the `A2AServer` to serve (required when multiple are loaded) |
| `--agents-dir` | `./agents` | Directory containing definitions (global flag) |
| `--max-tasks` | `10000` | Maximum number of retained tasks |
| `--max-task-bytes` | `67108864` | Maximum bytes retained across all tasks |
| `--max-task-history` | `256` | Maximum retained messages per task; older ones are dropped |
| `--task-ttl` | `30m` | How long a task is kept after its last update |

`GET /healthz` returns `ok`.

## Error codes

Standard JSON-RPC codes plus the A2A-specific ones. All of them arrive on HTTP
200, except an injected `status_code` fault:

| Code | Meaning |
|---|---|
| `-32700` | The body isn't valid JSON |
| `-32600` | Invalid request, including batch arrays |
| `-32601` | Method not supported (see below) |
| `-32602` | Invalid params, continuing a finished task, or a wrong `contextId` |
| `-32603` | Task storage is full, or an injected fault |
| `-32001` | Task not found: unknown id, or expired |
| `-32002` | Task not cancelable (already in a terminal state) |

## Limits

- **Not implemented:** `tasks/resubscribe`, `tasks/list`, push notification
  configuration, and `agent/getAuthenticatedExtendedCard`. These return
  `-32601`, and the mock never sends push notifications.
- **Tasks live in memory.** They don't survive a restart and aren't shared
  between processes. If you run several replicas behind a load balancer, use
  sticky routing for anything that continues or reads a task.
- **Storage is bounded** by the `--max-*` flags. When a new task doesn't fit, the
  request fails with `-32603` "mock task capacity exceeded"; the mock doesn't
  evict an unexpired task to make room.
- **`--task-ttl` covers every task**, including ones waiting in
  `input-required`. A follow-up message or a cancel restarts the clock.
- Request bodies are capped at 4 MiB.

## Troubleshooting

- **Everything falls through to the default reply**: matching is a
  **case-sensitive substring** on the text parts only. `match: Weather` won't
  match "what's the weather"; use lowercase fragments.
- **`-32002` on cancel**: the task already completed. The mock's tasks complete
  synchronously with `message/send`, so cancel is only meaningful for tasks you
  gave a non-terminal `state` such as `working` or `input-required`.
- **`-32602` "terminal task cannot be continued"**: give the first response
  `state: input-required`.
- **Client rejects the card**: run `mockagents validate`. The A2A spec requires
  `skills[].tags`, which the mock fills with `[]` if you omit it.
- **`rate: 0.5` fails every call, or none**: see the `X-Request-Id` note in
  [Fault injection](#fault-injection).
