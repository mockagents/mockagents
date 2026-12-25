# HTTP headers

The headers that MockAgents reads or adds. Provider and protocol headers that the SDKs
handle for you are left out.

## Request headers

| Header | Used by | Effect |
|---|---|---|
| `Authorization: Bearer <key>`, `X-Api-Key`, `api-key`, `x-goog-api-key` | All | In [multi-tenant mode](../guides/multi-tenancy.md), selects the tenant and role. The first one present, in this order, is used; a `?key=` in the URL never is. Otherwise ignored, except that `/v1/messages` requires one of the first two |
| `X-Session-Id` | Model endpoints | Joins requests into one [conversation](../guides/sessions.md) |
| `X-Request-Id` | All | Your id for the request. `mockagents start` returns it, prints it in the server's output, and generates one if it is missing. It also decides a fractional fault `rate` on MCP, A2A, search, and vector mocks, so send a different one each time |
| `X-Mockagents-Batch-Delay-Ms` | Creating a batch | Keeps the batch `in_progress` this long, up to 600000 |
| `X-Mockagents-Chaos` | MCP, A2A, search, vector | `off` suppresses faults for this request. The name of a fault forces it. See [Chaos](../guides/chaos.md) |
| `Accept: application/yaml` | `GET /api/v1/agents/{name}` | Returns the agent as YAML |
| `If-Match` | Writing agents and pipelines | Fails with `412` instead of overwriting [someone else's change](../guides/managing-agents.md#do-not-overwrite-each-other). Optional for agents, required for pipelines (`428` without it) |
| `If-None-Match: *` | Writing agents | Fails with `412` if the agent exists |
| `X-Forwarded-For` | All, with `MOCKAGENTS_TRUSTED_PROXIES` | The real client address [behind a proxy](../guides/deployment.md#a-single-host), for the audit log and the limit on wrong keys |
| `X-Forwarded-Proto` | A2A cards, Anthropic batches | `https` makes the URLs in the answer start with `https` |

## Response headers

| Header | Appears on | Meaning |
|---|---|---|
| `X-Request-Id` | Everything from `mockagents start` | Id of the request |
| `Retry-After` | `429` responses | Seconds to wait |
| `X-Mockagents-Tool-Errors` | Model endpoints | Simulated tool results that failed, as `tool=CODE,tool=CODE` |
| `X-Mockagents-Strict-Violation` | Model endpoints | What [strict tools](../guides/strict-tools.md) found, in `warn` mode |
| `X-Mockagents-Hallucination` | Model endpoints | The scenario is marked as a [hallucination](../guides/hallucination-testing.md); the value is its type |
| `X-Mockagents-Image-Count` | Model endpoints | Number of images in the request, when there are any |
| `X-Mockagents-Chaos-Action`, `X-Mockagents-Chaos-Source` | MCP, A2A, search, vector | Which fault fired, and why. Model endpoints do not send them |
| `X-Mockagents-Chaos-Seed`, `X-Mockagents-Chaos-Rate` | Search, rerank, moderation | The seed and rate behind that fault |
| `X-Mockagents-Vector-Partial` | Vector queries | `true` when results were cut by a fault |
| `X-Mockagents-Replay` | `mockagents replay` | Whether the cassette had an answer: `hit`, `hit-streaming`, `miss`, or `miss-strict` |
| `X-Mockagents-Record-Error` | `mockagents record` | Trailer: the response was passed on but not saved |
| `X-Mockagents-Upstream-Error` | `mockagents record` | Trailer: the provider's stream broke off |
| `ETag` | Agents and pipelines | Version to send back in `If-Match` |
| `X-Mockagents-Revision-Effective` | `GET /api/v1/agents/{name}` | Hash of the agent as it is being served |
| `X-Mockagents-Revision-Source` | `GET /api/v1/agents/{name}` | Hash of its file |

Headers make good assertions. This test fails if a scenario calls a tool that is broken:

```python
raw = client.chat.completions.with_raw_response.create(model="shop", messages=messages)
assert "X-Mockagents-Tool-Errors" not in raw.headers
```

A browser can read only the headers the server exposes through CORS: `ETag`, the two
revision headers, `X-Request-Id`, `X-Mockagents-Strict-Violation`,
`X-Mockagents-Tool-Errors`, and `Retry-After`.
