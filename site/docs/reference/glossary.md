# Glossary

**A2A**
:   Agent2Agent, a protocol that lets agents call each other. [Guide](../guides/a2a.md)

**Agent**
:   One mock model, defined in a YAML file with `kind: Agent`.

**Assertion**
:   One check in a test suite, such as "the reply contains this text".

**Cassette**
:   A file with recorded provider traffic that can be replayed offline.
    [Guide](../guides/record-replay.md)

**Chaos**
:   Faults that you inject on purpose: errors, latency, rate limits, broken connections.
    [Guide](../guides/chaos.md)

**Contract**
:   The parts of an agent that your code depends on: name, protocol, tools, and scenario
    names. [Guide](../guides/contract-testing.md)

**Default scenario**
:   A scenario without `match`. It answers when no other scenario does.

**Drift**
:   A difference between a mock and what the real provider now returns.
    [Guide](../guides/provider-drift.md)

**Fallback**
:   The built-in answer `Mock response from <agent>` when nothing matched. It is logged as
    `_fallback`.

**Management API**
:   The endpoints under `/api/v1`, for managing the server.
    [Guide](../guides/management-api.md)

**MCP**
:   Model Context Protocol, through which models reach tools and data.
    [Guide](../guides/mcp.md)

**Model endpoint**
:   An endpoint that imitates a provider, such as `/v1/chat/completions`.

**Pipeline**
:   Several agents that run as one flow. [Guide](../guides/pipelines.md)

**Platform key**
:   The one key that can manage tenants and quotas on a multi-tenant server.

**Protocol**
:   The provider API an agent is written for, set in `spec.protocol`.

**Scenario**
:   A rule in an agent: when a message looks like this, answer with that.

**Session**
:   A conversation that the server remembers, chosen with `X-Session-Id`.
    [Guide](../guides/sessions.md)

**Strict tools**
:   Optional checks that your code follows the provider's tool-calling rules.
    [Guide](../guides/strict-tools.md)

**Tenant**
:   A team on a shared server, with its own agents, keys, and limits.
    [Guide](../guides/multi-tenancy.md)

**TTFT**
:   Time to first token: the pause before a stream starts.

**Turn**
:   One request in a session, counted from 1.
