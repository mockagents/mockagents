# HTTP coverage and streamed spend review

Reviewed on 2026-12-26 against `3dc24e6c` and checked the two unrelated upstream changes through `3d94491f`. The first pass checked the files and the second traced requests through the application. Both reported gaps are addressed.

| Priority | Finding | Disposition | Verification |
| --- | --- | --- | --- |
| P1 | S1. Streamed generation could bypass the monthly spend cap. | Fixed. Each successful generation supplies its model and token counts once. | Compare each stream with its JSON equivalent and confirm the next request returns 402 after crossing the cap. |
| P1 | C1. The HTTP contract omitted 65 source registrations. | Fixed. All 119 mounts map to 120 operations. | The route checker reports zero exclusions. Live tests cover provider resources, vectors and transport examples. |
| P2 | S2. Reports lost costs when there was no stream body. | Fixed for newly generated streams using separate SQLite fields. | Compare log list, cost totals, database detail and tenant spend with body logging disabled. |
| P2 | C2. A named Pinecone namespace was assumed to disappear with the base collection. | Corrected the contract and regression test. | A query to the existing namespace succeeds and a missing namespace returns 404. |

## Scope and limits

The 66 added operations comprise 24 resource operations, 24 vector operations, 17 transport and diagnostic operations and the live log feed. MCP uses three methods on one mount. The two standalone listeners share one health operation. See [contract scope](../api-contracts.md) for the companion schemas. Route coverage describes the MockAgents implementation. SDK fidelity and all possible multi-event sequences require separate compatibility tests.

Model prices are configurable estimates. A zero fallback can still produce zero spend. Once delivery starts, an interrupted stream counts the full generated response. There is no retroactive estimate for a historical stream that lacks usage. Reports cover retained rows only and use the current price table.

See the [file checks](2026-12-26-openapi-streaming-per-file-analysis.md), [integration checks](2026-12-26-openapi-streaming-integration-checks.md) and [action register](2026-12-26-openapi-streaming-action-register.md).
