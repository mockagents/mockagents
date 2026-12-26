# MockAgents documentation

Visit the [documentation website](https://mockagents.github.io/mockagents/) or open the
[quickstart](../site/docs/getting-started/quickstart.md), [FAQ](../site/docs/faq.md)
and [troubleshooting guide](../site/docs/guides/troubleshooting.md) on GitHub.
Local API and demo addresses in the examples work after you launch the corresponding
process on your machine.

Start the [developer workshop](../demo/workshop/README.md) to practice with a live local server.
[Trace the three clients](../demo/workshop/HOW_MOCKAGENTS_WORKS.md) or review the
[sample application roadmap](design/sample-application-roadmap.md).

Start with the [developer handoff](handoff/README.md) for a connected explanation of the product, implementation, contracts, and operating model. The [user documentation](../site/docs/index.md) has the getting-started guides, a guide for each feature and provider, and the reference pages; the [OpenAPI document](api-spec.yaml) covers management, provider and standalone HTTP routes. See [contract scope](api-contracts.md) for transport details and companion schemas.

| Directory / document | Purpose |
| --- | --- |
| [handoff/](handoff/README.md) | Product, architecture, behavior, API, data, tooling, design decisions, onboarding, and operations |
| [handoff/reference/](handoff/reference/routes.md) | Regenerable route, model, source, and dependency inventories |
| [reviews/](reviews/2026-09-18-documentation-review-summary.md) | Latest documentation re-review, claim-to-source evidence, probes and remaining application/coverage actions |
| [guides/](guides/multi-tenant.md) | Existing control-plane guide |
| [design/](design/realtime-server-vad.md) | Detailed subsystem designs |
| [benchmarks/](benchmarks/README.md) | Measured performance reports and reproduction instructions |
| [RELEASING.md](RELEASING.md) | Release procedure and exact-candidate verification requirements |

This structure preserves existing guides, epics, reports, and release material. Historical plans describe intent; current code and tests determine shipped behavior.

The [application action closure](reviews/2026-09-18-application-actions.md) records fixes from the documentation review. [API contract scope](api-contracts.md) describes generated schemas, source coverage checks, and explicit compatibility exclusions.
