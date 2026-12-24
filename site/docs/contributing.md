# Contributing

## Development Setup

```bash
git clone https://github.com/mockagents/mockagents.git
cd mockagents
make setup
```

## Running Tests

```bash
make test            # Go tests
make test-python     # Python SDK tests
make test-typescript # TypeScript SDK tests
make test-examples   # Fixture-shape tests for examples/
make test-all        # Go + Python + examples + TypeScript
make test-race       # Go tests with the race detector (needs a C compiler)
make gui-build       # GUI build (tsc --strict gate)
make gui-verify      # Full GUI gate: typecheck, build, component and browser tests
```

## Code Quality

```bash
make lint         # go vet
make fmt          # gofmt
make docs-check   # API spec, schema and documentation link checks
```

## Building

```bash
make build     # Local binary
make docker    # Docker image
make release   # GoReleaser snapshot
```

## Project Structure

```
cmd/mockagents/          # Cobra CLI entry points
internal/
  a2a/                   # Mock Agent2Agent (A2A) server
  adapter/               # Protocol adapters (OpenAI, Anthropic, Gemini, Azure, Ollama, Bedrock,
                         #   Realtime bridge, search, rerank, vector databases)
  audit/                 # Append-only audit log
  chaos/                 # Seeded fault decisions shared by the non-agent mocks
  cli/                   # CLI scaffolding and color utilities
  clientip/              # Client address behind trusted proxies
  config/                # YAML loading and validation (all 7 kinds)
  contract/              # Contract extraction + diffing
  conversion/            # Fixture converters (mockagents convert)
  drift/                 # Offline response-shape comparison (mockagents drift)
  engine/                # Core mock engine (matching, generation, tools, chaos, strict-tools)
  engine/state/          # Session state management
  mcp/                   # Mock MCP server (JSON-RPC, Streamable HTTP/stdio/SSE)
  mcpadmin/              # Agent CRUD exposed as MCP tools (mcp --manage)
  metrics/               # Prometheus counters and exposition
  observability/         # OpenTelemetry tracing
  oidcauth/              # OIDC relying-party seam for SSO
  pricing/               # Per-model cost table
  quota/                 # Per-tenant rate + spend enforcement
  realtime/              # OpenAI Realtime WebSocket sessions (server VAD, pacing)
  recording/             # Record / replay cassettes
  retention/             # Memory ceiling for state the adapters keep
  runner/                # TestSuite executor + JUnit
  server/                # HTTP server, middleware, handlers
  storage/               # SQLite interaction logging
  streaming/             # SSE streaming + timing physics
  tenancy/               # Multi-tenant store + RBAC + auth cache
  toolschema/            # JSON-Schema tool-argument + strict-subset validators
  types/                 # Domain types (agent, tool, behavior)
  vector/                # In-memory vector store
sdk/{python,typescript,go}/  # Three language SDKs
sdk/{npx,vitest}/        # npx launcher and Vitest helper
gui/                     # Next.js 16 web console
deploy/                  # Helm chart, CI/CD templates
schema/                  # JSON Schemas for the 7 document kinds
examples/                # Example definitions
demo/                    # Demo apps built on MockAgents
conformance/             # Compatibility fixtures
site/                    # Documentation (MkDocs)
```

## Pull Request Process

1. Fork the repository
2. Create a feature branch from `main`
3. Write tests for new functionality
4. Ensure `make test-all` passes
5. Submit a PR with a clear description

[CONTRIBUTING.md](https://github.com/mockagents/mockagents/blob/main/CONTRIBUTING.md)
has the full process: tool versions, commit sign-off, changelog entries and what
to expect from review.
