# Mocking MCP Servers

Agents increasingly get their tools, resources, and prompts from **Model
Context Protocol (MCP)** servers. MockAgents mocks the *server* side of that
protocol, so you can test an MCP **client**, or an agent that uses one,
deterministically and offline, without standing up the real integration.

A `kind: MCPServer` YAML document declares tools (with match-based canned
results), resources, prompts, and completions. `mockagents mcp` serves it over
the MCP **Streamable HTTP** transport or **stdio**. The official MCP SDKs and
Claude Desktop connect to it unchanged.

`mockagents mcp` is its own process. It does not serve the LLM endpoints; run
`mockagents start` next to it if your test needs both.

> For a compact end-to-end walkthrough, see
> [Testing AI Agents → Cookbook 2](testing-agents.md#cookbook-2-mocking-an-mcp-server).
> This page is the full reference.

## Quickstart

Save this as `agents/weather-mcp.yaml`. It is a condensed version of
[`examples/weather-mcp.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/weather-mcp.yaml):

```yaml
apiVersion: mockagents/v1
kind: MCPServer
metadata:
  name: weather-mcp
spec:
  capabilities: { tools: true, resources: true, prompts: true }

  tools:
    - name: get_forecast
      description: Return a canned weather forecast for a city.
      inputSchema:
        type: object
        properties: { city: { type: string } }
        required: [city]
      responses:
        - match: { city: tokyo }
          content: [{ type: text, text: "Tokyo: sunny, 22C" }]
        - match: { city: london }
          content: [{ type: text, text: "London: drizzle, 14C" }]
        - default: true
          content: [{ type: text, text: "Unknown city: overcast, 15C (default)" }]

  resources:
    - uri: mock://weather/today
      name: Today's Forecast
      mimeType: text/plain
      text: "Global outlook: mostly clear."

  prompts:
    - name: greet
      arguments: [{ name: name, required: true }]
      messages:
        - role: user
          content: { type: text, text: "Hello {{name}}, want a forecast?" }
```

Check it and serve it over HTTP:

```bash
mockagents validate agents/weather-mcp.yaml
mockagents mcp --agents-dir agents        # http://127.0.0.1:8081/mcp
```

Call the tool once with the session-less endpoint to see that it works:

```bash
curl -s http://127.0.0.1:8081/mcp/rpc \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_forecast","arguments":{"city":"tokyo"}}}'
# {"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"Tokyo: sunny, 22C"}]}}
```

Then connect a real client.

## Connecting real clients

### Official MCP SDK (Python)

```python
# pip install mcp
import asyncio
from mcp import ClientSession
from mcp.client.streamable_http import streamable_http_client

async def main():
    async with streamable_http_client("http://127.0.0.1:8081/mcp") as (read, write, *_):
        async with ClientSession(read, write) as session:
            await session.initialize()
            result = await session.call_tool("get_forecast", {"city": "tokyo"})
            print(result.content[0].text)   # Tokyo: sunny, 22C

asyncio.run(main())
```

This runs on SDK 1.30 and 2.x. Older 1.x releases call the function
`streamablehttp_client`, a name that 2.x removed. On 2.x there is also a shorter
form:

```python
from mcp import Client

async with Client("http://127.0.0.1:8081/mcp") as client:
    result = await client.call_tool("get_forecast", {"city": "tokyo"})
```

### Claude Desktop (stdio)

```json
{
  "mcpServers": {
    "weather-mcp": {
      "command": "mockagents",
      "args": ["mcp", "--transport", "stdio",
               "--server", "weather-mcp",
               "--agents-dir", "/absolute/path/to/agents"]
    }
  }
}
```

Use an absolute path for `mockagents` if it isn't on `PATH`. `--server` can be
dropped when the directory contains exactly one `MCPServer` document.

## The YAML surface (`kind: MCPServer`)

All fields live under `spec` (schema:
[`schema/mockagents-v1-mcpserver.json`](https://github.com/mockagents/mockagents/blob/main/schema/mockagents-v1-mcpserver.json)).
A server needs at least one tool, resource, or prompt.

| Field | Description |
|---|---|
| `protocolVersion` | Version `initialize` answers with when the client asks for one the mock doesn't support. Default `2025-11-25`. |
| `strictArgs` | Validate `tools/call` arguments against `inputSchema`. **Default `true`**; set `false` to accept anything. |
| `faults` | Deterministic fault injection. See [Fault injection](#fault-injection). |
| `capabilities` | Booleans `tools` / `resources` / `prompts` / `logging` advertised on `initialize`. Sections with content are advertised automatically, and `completions` always is; `logging` only when you set it. |
| `tools[]` | `name` (required), `description`, `inputSchema` (JSON Schema), `responses[]` (at least one). |
| `resources[]` | `uri` (required), `name`, `description`, `mimeType`, and `text` **or** `blob` (base64). |
| `prompts[]` | `name` (required), `description`, `arguments[]`, `messages[]` (role `user` or `assistant`). `{{arg}}` placeholders expand on `prompts/get`. |
| `completions[]` | Autocomplete catalog for `completion/complete`: `argName` + `values` (required), optional `refType` (`ref/prompt` / `ref/resource`) and `refName` filters. |

### Tool responses

Each entry in `responses[]` has either `match` or `default: true`, never both:

- `match` lists argument values the call must contain. Extra arguments in the
  call are fine. Strings compare exactly, so `tokyo` does not match `Tokyo`.
- Matching entries are tried in order and the first match wins. `default: true`
  answers when none matched, wherever it is in the list. One default per tool.
- With no match and no default, the call still succeeds and returns the text
  `(mock) tool get_forecast called with map[...]`. Seeing that in a test means a
  rule didn't match.

`content` is a list of MCP content blocks:

| Block `type` | Needs |
|---|---|
| `text` | `text` |
| `image`, `audio` | `data` (base64) and `mimeType` |
| `resource` | `resource` with a `uri` and exactly one of `text` or `blob` |

`isError: true` on an entry turns it into a tool *execution* error result.

### Argument validation (`strictArgs`)

`tools/call` arguments are validated against the tool's `inputSchema` **by
default**, because the MCP spec requires servers to validate inputs. A violation
comes back the spec-correct way: not a JSON-RPC error, but a result with
`isError: true` and a text block like
`invalid arguments for tool "get_forecast": missing required parameter "city"`.
Structural problems (malformed params, unknown tool name) are JSON-RPC
`-32602` errors. To accept any arguments:

```yaml
spec:
  strictArgs: false
```

## Transports

### Streamable HTTP (`/mcp`)

The single `/mcp` endpoint implements the MCP Streamable HTTP transport. It
supports protocol versions `2025-11-25`, `2025-06-18`, `2025-03-26` and
`2024-11-05`.

- **POST** a JSON-RPC message. Requests are answered with `application/json`,
  or as a short SSE stream when you send `Accept: application/json,
  text/event-stream`. Notifications get `202 Accepted`.
- The `initialize` response mints an **`Mcp-Session-Id`** header that all
  subsequent requests must echo. On POST a missing header is a 400 and an
  unknown one a 404; on GET and DELETE both are a 404. Send
  `MCP-Protocol-Version` on post-initialize requests; an unsupported value is
  a 400.
- **GET** the same URL (with `Accept: text/event-stream`, else 406) for the
  resumable server→client event stream. Reconnect with `Last-Event-ID` to
  replay only what you missed; without it the whole buffer (the last 1,024
  events) is replayed. One GET stream per session: a second concurrent one gets
  **409**.
- **DELETE** ends the session. A session that goes 30 minutes without a request
  (and without a live GET stream keeping it warm) is reclaimed on its own. A
  later request with that id gets the same **404** as an unknown one, so
  reinitialize.

Drive it by hand:

```bash
curl -s -D - http://127.0.0.1:8081/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"curl","version":"0"}}}'
# note the Mcp-Session-Id response header, then:
curl -s http://127.0.0.1:8081/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -H 'Mcp-Session-Id: <id from above>' \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_forecast","arguments":{"city":"tokyo"}}}'
```

A plain POST-JSON transport without sessions is also served at `/mcp/rpc`, and
`GET /healthz` returns `ok`.

!!! note "Bound to 127.0.0.1 by default"
    The HTTP transport binds `127.0.0.1`, per the MCP spec's guidance for local
    servers (it's the primary DNS-rebinding defense). Pass `--bind 0.0.0.0` to
    expose it beyond the host, e.g. inside a container whose port is mapped
    out. Requests with a non-loopback `Origin` header are rejected with a 403;
    the allowlist can't be changed from the CLI.

### stdio

`--transport stdio` speaks newline-delimited JSON-RPC on stdin/stdout, the
transport Claude Desktop and most local MCP clients use to spawn servers.
Nothing but JSON-RPC is ever written to stdout (diagnostics go to stderr), and
an oversized frame (>10 MiB) returns a parse error without killing the
session.

```bash
printf '%s\n' \
    '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}' \
    '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_forecast","arguments":{"city":"tokyo"}}}' \
  | mockagents mcp --transport stdio --agents-dir agents
```

## Server-initiated messages

Two separate HTTP channels let a test harness play the server's side. They
reach different subscribers, so pick the one your client listens on.

**Notifications** go to every live session's `GET /mcp` stream, which is the one
the official SDKs open:

```bash
curl -s http://127.0.0.1:8081/mcp/notify \
  -H 'Content-Type: application/json' \
  -d '{"method":"notifications/tools/list_changed"}'      # 202
```

**Requests** (`sampling/createMessage` and `roots/list`) go only to clients
subscribed to `GET /mcp/events`, an SSE stream specific to MockAgents. The
official SDKs don't open it, so you can't exercise an SDK's sampling or roots
callback this way; you need a client you wrote for it:

1. The client opens `GET /mcp/events`.
2. The test POSTs the request's `params` to `/mcp/sample` or `/mcp/roots`. That
   call blocks until a reply arrives.
3. The client receives an `event: request` frame with the JSON-RPC request and
   POSTs its JSON-RPC response, with the same `id`, to `/mcp/response` (202, or
   404 for an id nobody is waiting on).
4. The blocked call returns that response. It returns 504 when no reply came
   within `X-MCP-Timeout-Ms` (default 5000, at most 60000).

## Fault injection

`spec.faults` makes the server misbehave on purpose. This one breaks tool calls
but leaves the handshake and tool discovery healthy:

```yaml
spec:
  faults:
    rate: 0                 # everything else stays healthy
    operation_rates:
      tools/call: 1         # every tool call fails
    error: true
```

!!! warning "A fault without a `rate` applies to every request"
    That includes `initialize`, so `error: true` on its own stops a client from
    connecting at all. Use `rate: 0` plus `operation_rates`, as above, to reach
    the tool call.

### Fault actions

Configure any of these. When several apply to one request, they run in this
order and the first one that ends the request wins:

| Field | What the client sees | Header name |
|---|---|---|
| `latency_ms` (0–60000) | A delay, then the normal answer | `latency` |
| `timeout_ms` (0–60000) | A wait, then JSON-RPC `-32000` "mock MCP timeout" on HTTP 200 | `timeout` |
| `disconnect: true` | The connection closes with no response | `disconnect` |
| `reset: true` | A TCP reset | `reset` |
| `status_code` (400–599) | That HTTP status with a JSON-RPC `-32000` body | `status` |
| `malformed_schema: true` | Valid JSON whose `result` is not a valid MCP result | `malformed-schema` |
| `truncate_after_bytes` (0–1048576) | The response cut off after that many bytes | `truncate` |
| `malformed: true` | A body that isn't valid JSON | `malformed` |
| `error: true` | JSON-RPC `-32000` "mock MCP chaos fault" on HTTP 200, with the request id kept | `error` |

`latency_ms`, `disconnect` and `reset` also apply to GET and DELETE on `/mcp`;
the others only to POST. Faults cover `/mcp` and `/mcp/rpc`. `/healthz` and the
[server-initiated endpoints](#server-initiated-messages) are never faulted.

### How often a fault fires

| Field | Key | Scope |
|---|---|---|
| `rate` (0–1) | | Every request. Omitted means always. |
| `operation_rates` | JSON-RPC method, e.g. `tools/call` | Overrides `rate` |
| `fixture_rates` | Tool name, for `tools/call` | Overrides `operation_rates` |
| `sequence_rates` | Request number, starting at 1 | Overrides all of the above |

`sequence_rates` counts every request to the endpoint, including `initialize`
and notifications. `/mcp` and `/mcp/rpc` count separately.

Decisions are not random. They come from `seed`, the request key, and the
action name, so a run repeats exactly.

!!! warning "Send a different `X-Request-Id` per request to see a fractional rate"
    The request key is the `X-Request-Id` header. Without it, the key is just
    the HTTP method and path, so every call to a given JSON-RPC method gets the
    same decision: `rate: 0.25` then means always or never, not one in four. MCP
    clients don't normally send that header. For a fixed pattern, use
    `sequence_rates` instead.

### One-request overrides

- `X-Mockagents-Chaos: off` suppresses all configured faults for one request.
- `X-Mockagents-Chaos: status` (or another header name from the table) forces
  that action and suppresses the rest. It can only force an action you
  configured, and an unknown name suppresses everything.

Faulted responses carry `X-Mockagents-Chaos-Action` and
`X-Mockagents-Chaos-Source`. The source is `configured`, `seeded-rate`,
`operation-rate`, `fixture-rate`, `sequence-rate`, or `request-force`.

### Faults over stdio

Only `latency_ms`, `timeout_ms`, `malformed` and `error` work over stdio; the
others are HTTP-only. There are no headers, so force or suppress with a
top-level `"mockagentsChaos": "off"` (or an action name) member in the JSON-RPC
frame. The request key is the method plus the JSON-RPC id, so a fractional
`rate` does vary from call to call here.

## Manage agents over MCP (`--manage`)

`--manage` adds six built-in tools backed by the
[agent write API](management-api.md), so an MCP-capable assistant can create
and edit your mock fixtures conversationally:

| Tool | Argument | Does |
|---|---|---|
| `list_agents` | | List agents (name, model, protocol, scenario count) |
| `get_agent` | `name` | Return an agent's canonical YAML |
| `validate_agent` | `definition` | Validate a definition without saving it |
| `create_agent` | `definition` | Write a new agent file (fails if the name exists) |
| `put_agent` | `definition` | Create or replace |
| `delete_agent` | `name` | Remove the agent and its file |

`definition` is a string of YAML or JSON.

The tools write files into `--agents-dir`. A separate `mockagents start` on that
directory picks the changes up only if it runs with `--watch`:

```bash
mockagents start --agents-dir ./agents --watch     # terminal 1
mockagents mcp --manage --agents-dir ./agents      # terminal 2
```

`--manage` composes with a declarative server's own tools, and also works with
**no** `MCPServer` document at all (it then serves a synthetic
`mockagents-admin` server).

The management tools have no authentication. `--manage` therefore refuses a
non-loopback `--bind` unless you also pass `--allow-remote-manage`. Only do that
on a network where everyone may rewrite your fixtures.

## CLI reference

| Flag | Default | Description |
|---|---|---|
| `--transport` | `http` | `http` or `stdio` |
| `--port`, `-p` | `8081` | HTTP port |
| `--bind` | `127.0.0.1` | Interface to bind (`0.0.0.0` to expose) |
| `--server` | | Name of the `MCPServer` to serve (required when several are loaded) |
| `--agents-dir` | `./agents` | Directory containing definitions (global flag) |
| `--manage` | `false` | Add the agent-management tools |
| `--allow-remote-manage` | `false` | Permit `--manage` on a non-loopback `--bind` |

## Supported methods, errors and limits

`initialize` (with protocol-version negotiation), `notifications/initialized`,
`ping`, `tools/list`, `tools/call`, `resources/list`, `resources/read`,
`resources/subscribe`, `resources/unsubscribe`, `prompts/list`, `prompts/get`,
`completion/complete` (against `spec.completions`, case-insensitive prefix,
capped at 100 values), and `logging/setLevel`.

Lists always come back in one page. The mock never issues a cursor, and it
rejects one sent to it.

| JSON-RPC code | When |
|---|---|
| `-32700` | The body or frame isn't valid JSON |
| `-32600` | A batch array (batching was removed from the MCP spec in 2025-06-18) |
| `-32601` | Unknown method |
| `-32602` | Unknown tool or prompt, missing required prompt argument, any pagination cursor |
| `-32002` | Unknown resource |
| `-32000` | An injected fault |

On `/mcp`, `-32700` and `-32600` also come with HTTP 400.

| Limit | Value |
|---|---|
| Live sessions | 256; one more gets 503 with `Retry-After: 5` |
| Session idle time | 30 minutes |
| Replay buffer per session | 1,024 events |
| HTTP request body | 1 MiB (413 above it) |
| stdio frame | 10 MiB |

Sessions are in memory. They don't survive a restart.

## Troubleshooting

- **400 "missing Mcp-Session-Id" / 404 "no valid session"**: every
  post-`initialize` POST must echo the session header from the `initialize`
  response. If the server restarted, re-initialize.
- **409 on GET /mcp**: the session already has an open event stream; each
  session gets exactly one.
- **403 "origin not allowed"**: your client sent a non-loopback `Origin`. Pages
  served from `localhost` are fine; other browser origins are always refused.
- **Client can't reach the server from another machine or container**: the
  default bind is `127.0.0.1`; start with `--bind 0.0.0.0`.
- **Tool calls fail with `isError: true` "invalid arguments"**: argument
  validation is on by default. Fix the arguments or set
  `spec.strictArgs: false`.
- **The client can't even connect after I added `faults`**: the fault also hits
  `initialize`. Set `rate: 0` and target one method with `operation_rates`.
- **`rate: 0.5` fails every call, or none**: see the
  [`X-Request-Id` note](#how-often-a-fault-fires).
- **An agent I created with `create_agent` isn't served**: start
  `mockagents start` with `--watch`, or restart it.
