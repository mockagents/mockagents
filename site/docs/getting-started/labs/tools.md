# Decide whether a tool result belongs to this order

A warehouse system may issue a pick ticket only after a valid stock lookup. Inspect model output, local tool execution and server validation separately. Allow 10 minutes.

Start the [practice server](setup.md). Use Node.js 24+ for the TypeScript client. Run each command in a second terminal from the repository root.

## Compare two legitimate decisions

```sh
node demo/workshop/dispatch/app.mts available --port 8180
node demo/workshop/dispatch/app.mts empty --port 8180
```

Follow the same ID from `tool_calls[0].id` in the first reply through `result.tool_call_id` and the second request. The first assistant message must accompany the tool result. A new run gets a different ID.

| Input | Local lookup | Server scenarios | Expected decision |
| --- | --- | --- | --- |
| Three PACK-7 units | Eight available | `check` then `confirm` | `pick` |
| Three PACK-9 units | Zero available | `empty-bin` then `backorder` | `backorder` |

Open the [client's inventory map](https://github.com/mockagents/mockagents/blob/main/demo/workshop/dispatch/app.mts) and the [stock fixture](https://github.com/mockagents/mockagents/blob/main/demo/workshop/dispatch/fixtures/stock.yaml). MockAgents proposes `check_stock`. The client reads the local quantity.

## Break the exchange at two different points

```sh
node demo/workshop/dispatch/app.mts malformed --port 8180
node demo/workshop/dispatch/app.mts orphan --port 8180
```

1. In `malformed`, the assistant returns incomplete JSON. The client must report `lookups: 0` and `blocked`. A second provider request would be a bug.
2. In `orphan`, the client returns a real quantity under `call_unrelated`. Inspect the second HTTP status, 400, and `invalid_request_error`. The client reports `rejected`.

## Check the server independently

```sh
python -i demo/workshop/labs/client.py
```

```python
rows = request("/api/v1/logs?agent=stock-desk&limit=7&fields=meta").body
print([(r.get("scenario_name"), r["response_status"]) for r in reversed(rows)])
```

Expect seven calls for those four runs. If a row is missing, wait a moment and repeat the log query because writes are asynchronous. The 400 can have a blank scenario because strict validation runs before matching. If every request reaches the same turn, inspect the [session ID](state.md). To repeat the visual exercise use **Stock dispatch** in the [workshop](../workshop.md).

Continue with [strict tools](../../guides/strict-tools.md), [parallel calls](../../guides/tool-calling.md) or [MCP](mcp.md).
