# HTTP coverage and streamed spend actions

Four actions closed. No open findings in the requested scope.

| ID | Severity | Owner area | Evidence and action | Expected result | Status |
| --- | --- | --- | --- | --- | --- |
| S1 | P1 | Adapters and server | Body capture intentionally skips stream frames. Carry model and counts through request metadata and invoke the spend hook before queuing. | `TestStreamSpendMatchesJSONWithoutLogStore` checks 11 variants, including optional usage and JSON arrays. `TestStreamSpendOnDisconnectAndFailure` checks cancellation, tenant identity and failed responses. | Closed |
| C1 | P1 | HTTP contracts | Map MCP methods explicitly and replace the old exclusions with reviewed operations and schemas. | `go run ./tools/handoffcatalog -check` finds every method and no stale operations. `go test ./tools/contractcheck` validates examples and live replies. | Closed |
| S2 | P2 | Storage and reporting | Extend the existing additive SQLite migration. Read stream usage before falling back to body extraction. Depends on S1. | `TestStreamSpendCapAndPrivateLogs` checks projected totals without bodies. `TestSQLiteStore_MigratesTenantColumn` opens a legacy database. | Closed |
| C2 | P2 | Vector contracts | `PineconeHandler.namespaceKey` resolves existing namespaces independently. Distinguish an empty namespace from a missing one. Depends on C1. | `TestVectorOpenAPIContracts` verifies both responses following deletion. | Closed |

No manual database rewrite or new configuration is required. The existing pricing and tenant settings still apply.
