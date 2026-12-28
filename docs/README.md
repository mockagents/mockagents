# MockAgents documentation

Visit the [documentation website](https://mockagents.github.io/mockagents/) or open the
[quickstart](../site/docs/getting-started/quickstart.md), [FAQ](../site/docs/faq.md)
and [troubleshooting guide](../site/docs/guides/troubleshooting.md) on GitHub.
Local API and demo addresses in the examples work after you launch the corresponding
process on your machine.

Use the [developer workshop](../demo/workshop/README.md) to practice with a live local server.
You can also [trace a stock check](../demo/workshop/HOW_MOCKAGENTS_WORKS.md)
without starting the workshop.

| Guide | What you'll find |
| --- | --- |
| [User guides](../site/docs/index.md) | Installation, configuration, provider examples and SDKs |
| [Deployment](../site/docs/guides/deployment.md) and [multi-tenancy](guides/multi-tenant.md) | Server setup, access control and tenant isolation |
| [Kubernetes](../deploy/helm/mockagents/README.md) and [K3s](../homelabsetup/DEPLOY_MOCKAGENTS.md) | Helm installation and homelab setup |
| [OpenAPI specification](api-spec.yaml) and [API contract scope](api-contracts.md) | HTTP operations, transport details and companion schemas |
| [Route catalog](reference/routes.md) and [model field dictionary](reference/model-fields.md) | Route handlers, required roles and Go field mappings for JSON and YAML |
| [Architecture](../ARCHITECTURE.md) | Component diagrams and request flow |
| [Benchmarks](benchmarks/README.md) | Performance measurements and how to reproduce them |
| [Release qualification](RELEASING.md) | How MockAgents verifies release artifacts |
