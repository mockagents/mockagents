# File checks

Each row describes the invariant checked in the first pass. The [action register](2026-12-26-openapi-streaming-action-register.md) records status and verification by finding.

| File | Finding | Review |
| --- | --- | --- |
| [CHANGELOG.md](../../CHANGELOG.md) | S1, C1 | Describe both user-visible changes under Unreleased. |
| [docs/api-spec.yaml](../../docs/api-spec.yaml) | C1 | Compare 66 additional operations with the route inventory and handler methods. |
| [docs/api-exclusions.json](../../docs/api-exclusions.json) | C1 | Remove all 65 entries. Retain an empty JSON list for the coverage gate. |
| [docs/api-resources.json](../../docs/api-resources.json) | C1 | Separate multipart upload, JSONL records, conversation items and token estimates. |
| [docs/api-vectors.json](../../docs/api-vectors.json) | C2 | Check vector dimensions, namespaces, partial results and error envelopes. |
| [docs/api-transports.json](../../docs/api-transports.json) | C1 | Check RPC envelopes, bootstrap objects and engine diagnostics. |
| [tools/contractcheck/profiles_test.go](../../tools/contractcheck/profiles_test.go) | C1 | Compile supplemental definitions and references. Validate named media examples. |
| [tools/contractcheck/resources_test.go](../../tools/contractcheck/resources_test.go) | C1 | Use returned resource IDs in dependent calls and validate real JSONL records. |
| [tools/contractcheck/transports_test.go](../../tools/contractcheck/transports_test.go) | C1 | Check MCP sessions, A2A calls and Realtime bootstrap errors. |
| [tools/contractcheck/vectors_test.go](../../tools/contractcheck/vectors_test.go) | C2 | Exercise registered vector routes with actual examples and independent tenant scopes. |
| [tools/handoffcatalog/coverage.go](../../tools/handoffcatalog/coverage.go) | C1 | Expand only known methodless registrations from the standalone MCP command. |
| [tools/handoffcatalog/coverage_test.go](../../tools/handoffcatalog/coverage_test.go) | C1 | Reject unknown, wrong-method and wrong-source mounts. |
| [internal/adapter/openai.go](../../internal/adapter/openai.go) | S1 | Reuse the same counts in JSON and optional usage frames. Azure uses this handler. |
| [internal/adapter/anthropic.go](../../internal/adapter/anthropic.go) | S1 | Use input after cache accounting and output including thinking. |
| [internal/adapter/responses.go](../../internal/adapter/responses.go) | S1 | Use the completed response usage after retention succeeds. |
| [internal/adapter/gemini.go](../../internal/adapter/gemini.go) | S1 | Share model and counts between SSE and JSON-array modes. |
| [internal/adapter/ollama.go](../../internal/adapter/ollama.go) | S1 | Honor the default stream mode and the final NDJSON counters. |
| [internal/adapter/bedrock.go](../../internal/adapter/bedrock.go) | S1 | Read the path model and successful Converse usage before binary framing. |
| [internal/engine/reqmeta.go](../../internal/engine/reqmeta.go) | S1 | Keep the optional annotation request-local and safe without capture middleware. |
| [internal/pricing/extract.go](../../internal/pricing/extract.go) | S1 | Describe both origins of usage while preserving the JSON decoder. |
| [internal/server/metering.go](../../internal/server/metering.go) | S1 | Receive typed usage and keep non-streaming batch extraction separate. |
| [internal/server/log_handlers.go](../../internal/server/log_handlers.go) | S1 | Ignore unsuccessful status codes. Charge before optional persistence. Do not buffer stream frames. |
| [internal/server/costs_handler.go](../../internal/server/costs_handler.go) | S2 | Use the same usage selection as the live feed and listing. |
| [internal/server/metering_test.go](../../internal/server/metering_test.go) | S1 | Allow the fixture to exercise the real server with or without a log store. |
| [internal/server/provider_accounting_test.go](../../internal/server/provider_accounting_test.go) | S1 | Require positive Ollama and Bedrock usage with empty streaming bodies. |
| [internal/server/stream_spend_test.go](../../internal/server/stream_spend_test.go) | S1 | Check spend parity, failures, disconnects, cap enforcement and body-free costs. |
| [internal/storage/models.go](../../internal/storage/models.go) | S2 | Keep internal usage out of direct JSON serialization. |
| [internal/storage/sqlite.go](../../internal/storage/sqlite.go) | S2 | Match insert, list and detail column ordering and migrate with neutral defaults. |
| [internal/storage/sqlite_test.go](../../internal/storage/sqlite_test.go) | S2 | Preserve a pre-migration stream with no recorded usage. |
| [docs/README.md](../../docs/README.md) | C1 | Describe the expanded HTTP scope. |
| [docs/api-contracts.md](../../docs/api-contracts.md) | C1 | Identify schema dependencies and distinguish route counts from methods. |
| [docs/guides/multi-tenant.md](../../docs/guides/multi-tenant.md) | S1 | Correct tenant budget guidance. |
| [docs/handoff/README.md](../../docs/handoff/README.md) | C1 | Point readers to the current review. |
| [docs/handoff/api.md](../../docs/handoff/api.md) | C1 | Reconcile method counts and provider accounting. |
| [docs/handoff/data-models.md](../../docs/handoff/data-models.md) | S2 | Document the three internal log columns. |
| [docs/handoff/design-tradeoffs.md](../../docs/handoff/design-tradeoffs.md) | C1 | Describe the boundary between HTTP handshakes and event protocols. |
| [docs/handoff/testing.md](../../docs/handoff/testing.md) | C1 | Explain example and live response checks. |
| [site/docs/guides/costs-and-quotas.md](../../site/docs/guides/costs-and-quotas.md) | S2 | Distinguish current estimates from missing historical data. |
| [site/docs/guides/management-api.md](../../site/docs/guides/management-api.md) | S2 | Align listing, reports and quota behavior. |
| [site/docs/reference/configuration.md](../../site/docs/reference/configuration.md) | S2 | Explain body privacy and separate stream accounting. |
| [docs/handoff/reference/dependencies.md](../../docs/handoff/reference/dependencies.md) | S2 | Regenerate direct package dependencies. |
| [docs/handoff/reference/model-fields.md](../../docs/handoff/reference/model-fields.md) | S2 | Check the internal field remains excluded from JSON. |
| [docs/handoff/reference/source-inventory.md](../../docs/handoff/reference/source-inventory.md) | C1 | Regenerate from tracked paths. |
