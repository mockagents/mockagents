# Consume MCP context without stale sessions

**Goal:** build the context-acquisition stage of a travel assistant. Unlike
the [MCP discovery lab](../labs/mcp.md), this project consumes a resource and
parameterized prompt, then proves that the client cannot reuse a closed session.

**Time:** 15 minutes. **Track:** v0.5.0 and main. Complete the
[setup](index.md#setup-once) first. The checked-in
[weather fixture](https://github.com/mockagents/mockagents/blob/main/examples/weather-mcp.yaml)
supplies a static resource and greeting; there is no model call.

## Run it

```sh
python demo/workshop/feature-guides/run.py mcp --bin ./mockagents --track main
```

Expected output:

```text
MCP: resource + expanded prompt; missing resource RPC error; closed session HTTP 404; reinitialized
mcp: PASS
1/1 passed
```

## Follow the client

Open `mcp()` in the runner. It launches the dedicated `mockagents mcp` process,
not the model server. The client negotiates with `initialize`, stores the returned
`Mcp-Session-Id` and negotiated protocol version, and acknowledges initialization.
It includes both headers on later requests.

| Request | Expected | Application action |
| --- | --- | --- |
| `tools/list` without session | 400 | Initialize before use |
| `initialize` | 200, negotiated version, session header | Save session metadata |
| `notifications/initialized` | 202 | Ready |
| `resources/read`, URI `mock://weather/today` | `Global outlook: mostly clear.` | Treat as source text, not instructions |
| `prompts/get`, name `greet`, argument `name=Lee` | `Hello Lee, want a forecast?` | Expand before using the prompt |
| `resources/read`, missing URI | HTTP 200, JSON-RPC error | Do not consume a nonexistent resource |
| DELETE `/mcp`, then `tools/list` with old session | 200 then 404 | Discard old session; initialize anew |
| New initialize + resources/list | New session, resource available | Resume read-only work |

The JSON-RPC request ID is a correlation identifier; it is not a session ID.
A successful HTTP status alone does not prove a successful MCP operation.
The example requests JSON explicitly. Real clients may negotiate SSE instead;
the course is not a complete transport implementation.

## Failure exercise

In a disposable copy, change the resource URI in the first successful read to
`mock://weather/missing`, then run the same command. It must fail, because there
is no successful `result`. Restore the URI. The baseline then starts a new session and calls
`resources/list` to confirm recovery. Try disabling the new initialization
in a disposable copy; the old session cannot serve the resource list.
Never replay a side-effecting tool invocation automatically after a reconnect.

## Acceptance and troubleshooting

The runner checks exact content, RPC error and correlation ID, and the transport
status after session termination. It uses a private temporary copy and never
starts `--manage` (that surface has privileged mutable operations).
If initialization returns text/event-stream, check the Accept negotiation.
If resource names change, check the loaded `MCPServer` fixture. Port mismatch
often means the model server was selected instead of the MCP endpoint.

Next: [MCP server reference](../../guides/mcp.md) for stdio, subscriptions,
completion, server-initiated requests and fault controls. Official client SDK
interop, streaming notification delivery and real tool side effects require
additional tests; this exercise does not verify them.
