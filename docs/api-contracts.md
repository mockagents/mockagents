# API contract scope and verification

[`api-spec.yaml`](api-spec.yaml) describes the HTTP surface, including the
standalone MCP and A2A listeners. Keep the following schema files beside it
when resolving references. [Provider resources](api-resources.json),
[vector databases](api-vectors.json) and [transports](api-transports.json)
are reviewed against the handlers. The [core schemas](api-models.json) are generated
from Go types plus reviewed validation overlays in `tools/contractcheck`.
`go run ./tools/contractcheck -write` regenerates them; the command without `-write`
and its tests reject stale schemas. JSON Schema does not express every semantic
rule (Go regular-expression validity, tenant ownership, cross-document references,
model-specific dimensions, or dates relative to the current clock); runtime
validators remain authoritative for those rules.

`go run ./tools/handoffcatalog -check` compares source mounts with OpenAPI methods
and the **exact** entries in [api-exclusions.json](api-exclusions.json). It rejects
new unmapped mounts, stale exclusions, duplicate operation IDs, and spec-only
routes. It also rejects a committed catalog in
[handoff/reference/](handoff/reference/routes.md) that differs from the generated
output. Run without `-check` to regenerate the catalog.

All 119 source mounts are represented by 120 HTTP operations. The 65 former
exclusions now have 66 operations. The standalone MCP mount at `/mcp` serves
GET, POST and DELETE, while both listeners share one GET `/healthz` operation.
The exclusion list is empty. Coverage measures the HTTP interface. Use the
transport descriptions for SSE frames, JSONL records and WebSocket events.
MCP stdio has no HTTP route.

Run `go test ./tools/contractcheck ./tools/handoffcatalog` to compile the
schemas, validate examples, exercise live handlers and check route coverage.

| Profile | Contract and executable evidence |
| --- | --- |
| Conversations | [Provider integration guide](handoff/integrations.md), [handler](../internal/adapter/conversations.go), [tests](../internal/adapter/conversations_test.go). Tenant-scoped items; polymorphic message/function items; process-local lifetime. |
| Files and OpenAI batches | [Files](../internal/adapter/files.go), [batches](../internal/adapter/batches.go), [integration guide](handoff/integrations.md). Multipart upload and JSONL input/output; synchronous mock job execution. |
| Anthropic batches and token count | [Batch handler](../internal/adapter/anthropic_batches.go), [Anthropic handler](../internal/adapter/anthropic.go). Inline batch request arrays, JSONL results, estimated counts. |
| Realtime | [Realtime implementation](../internal/adapter/realtime.go), [integration guide](handoff/integrations.md). WebSocket upgrade, bootstrap endpoints and deterministic text and audio sessions. |
| Qdrant, Pinecone, Chroma | [Vector guide](handoff/integrations.md), [Qdrant](../internal/adapter/qdrant.go), [Pinecone](../internal/adapter/pinecone.go), [Chroma](../internal/adapter/chroma.go). SDK fixture profiles and filter validation, not exhaustive upstream products. |
| MCP | [MCP guide](handoff/tools.md), [listener](../cmd/mockagents/mcp.go). Separate JSON-RPC transport, HTTP/SSE helpers and stdio. |
| A2A | [A2A guide](handoff/integrations.md), [listener](../cmd/mockagents/a2a.go). Separate card discovery and JSON-RPC message/task lifecycle. |
| Live interaction logs | [Handler and SSE framing](../internal/server/log_handlers.go), [route tests](../internal/server/stream_route_test.go). Events carry annotated interactions or dropped counts. |
| Internal engine diagnostic | [API guide](handoff/api.md), [server](../internal/server/server.go). Optional engine-native endpoint; not a stable provider API. |

Authentication is conditional on deployment mode. Management routes use the
principal and role floor from `internal/server/route_authz.go`; provider endpoints
generally allow anonymous SDK traffic and attach tenant scope only for valid credentials. The Anthropic token-count helper requires a provider credential header.
The standalone MCP/A2A listeners do not inherit that policy. Request body bounds
on the main server also apply to provider requests; intentional chaos may violate
normal response schemas or terminate the connection.

Gemini is served by one handler under two paths, `/v1/models/{modelmethod}` (the
default of Google's Gen AI SDKs from 3.0) and `/v1beta/models/{modelmethod}`. Both
are documented operations with the same auth, quota, logging and tenant rules;
`:countTokens` is excluded from all metering. The `/v1` route is POST-only, so it
does not affect `GET /v1/models`; other methods on `/v1/models/{name}` return 405.

Ollama and Bedrock share the normal LLM quota/log/metric classifier. Anonymous
requests bypass tenant quotas. SSE, NDJSON, and AWS eventstream responses are
marked streaming and their bodies are never buffered for logging. Adapters
supply the model and estimated input and output counts once per generated
response. OpenAI's `include_usage` changes only the wire format. Gemini JSON
arrays are charged once even though they also carry usage in the body.
Non-streaming Ollama uses `prompt_eval_count` and `eval_count`. Bedrock
uses camel-case usage fields and takes the model from the request path.

Authenticated requests accrue spend at configured prices when the handler
returns after a successful generation. This includes the generated response
if delivery is interrupted. Errors before streaming incur no generation charge.
Charging works without a log database and before queue submission. When logging
is enabled, SQLite stores the model and counts separately for streams, even
under `MOCKAGENTS_LOG_BODIES=none`. Logs and cost reports apply the current
price table to saved counts. Historical streams without usage cannot be
reconstructed. See [stream spend tests](../internal/server/stream_spend_test.go).
