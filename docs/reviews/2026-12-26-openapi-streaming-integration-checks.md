# Integration checks

| Flow | Producer and consumer | Verified behavior | Evidence |
| --- | --- | --- | --- |
| Mount to operation | Main server, adapter registry, MCP and A2A to OpenAPI | Source-specific methods, shared health endpoint, no orphan operations or duplicate IDs. | `checkCoverage`, `TestStandaloneMountMethods`, `TestRuntimeProviderPatternsAreInventoried` |
| Resource lifecycles | Conversations, file upload and batch handlers to resource schemas | IDs, pagination, tenant ownership, cancellation and JSONL records use dependent calls. Token counting checks credentials separately. | `TestResourceContracts`, `TestConversation_TenantIsolation` |
| Vector lifecycle | Qdrant, Pinecone and Chroma to vector schemas | All 24 success cases plus invalid requests, missing data and scoped access. No caller-controlled tenant override. | `TestVectorOpenAPIContracts` |
| Other transports | Independent listeners, Realtime bootstrap and log broadcaster to clients | MCP initialization, session handling and deletion, A2A discovery and task RPC, Realtime validation. SSE log and dropped frames match the broadcaster. | `TestTransportContracts`, `internal/server/log_frame_test.go`, `internal/server/stream_route_test.go` |
| Provider output to quota | Adapter counts to request metadata, price table and authenticated tenant | A generated stream accrues spend once. Azure delegates to Chat. Gemini arrays already carry usage. Failed requests never acquire a successful usage record. | `internal/server/stream_spend_test.go`, `internal/server/provider_accounting_test.go` |
| Storage to existing clients | Log worker to SQLite, list, live feed and costs | Additive defaults preserve older rows. Stored counts stay internal. Existing response fields carry estimates and the single-row detail stays unannotated. | `TestStreamSpendCapAndPrivateLogs`, `TestSQLiteStore_MigratesTenantColumn`, `annotate`, `ListCosts` |
| Other charging paths | Batch dispatcher, pipeline meter and Realtime | Batch requests disable streaming. Pipelines and Realtime retain dedicated meters. The optional engine endpoint and token counters remain outside provider quota enforcement. | `disableStreaming`, `subrequestMeter`, `internal/server/realtime_wiring.go`, `isLLMProviderPath` |

## Reproduction

Run `go test ./tools/contractcheck ./tools/handoffcatalog ./internal/storage ./internal/server -count=1 -timeout 5m` and `go run ./tools/handoffcatalog -check` from the repository root. The full Go suite, vet, drift, Liquid, documentation and CLI example checks are the broader regression gate. The Linux CI job runs the race detector.
