# Migrating from ad hoc AI mocks

Ad hoc mocks often begin as a patched SDK method, a fake HTTP response, or a
handwritten test server. They are quick to create, but each test then owns part
of the provider protocol. MockAgents moves that behavior into validated,
declarative fixtures while your application continues to use the real SDK.

Migrate only AI-provider behavior. Keep small in-process fakes for application
interfaces that do not cross an AI protocol boundary.

## Before: patching the OpenAI client

This Python test bypasses request serialization and response parsing entirely:

```python
from types import SimpleNamespace
from unittest.mock import AsyncMock

async def test_refund_answer(monkeypatch, openai_client):
    create = AsyncMock(return_value=SimpleNamespace(
        choices=[SimpleNamespace(
            message=SimpleNamespace(content="Refunds take 5 days.")
        )]
    ))
    monkeypatch.setattr(openai_client.chat.completions, "create", create)

    answer = await answer_customer(openai_client, "When is my refund?")

    assert answer == "Refunds take 5 days."
    create.assert_awaited_once()
```

The test cannot catch an incorrect endpoint, malformed request, SDK upgrade,
stream parser bug, or retry triggered by a provider-shaped error.

## After: run the real SDK against MockAgents

Create `agents/support.yaml`:

```yaml
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: support
spec:
  protocol: openai-chat-completions
  model: gpt-4o
  behavior:
    scenarios:
      - name: refund-policy
        match:
          content_contains: refund
        response:
          content: Refunds take 5 days.
```

Validate the fixture before using it:

```bash
mockagents validate agents/support.yaml
```

The pytest plugin comes with the [Python SDK](framework-testing.md). It starts
one server per session when a test first requests the `mockagents` fixture. The
fixture redirects the provider environment variables for that test and restores
them afterwards:

```python
import os
import pytest
from openai import AsyncOpenAI

@pytest.mark.asyncio
async def test_refund_answer(mockagents):
    client = AsyncOpenAI(
        api_key="mock",
        base_url=os.environ["OPENAI_BASE_URL"],
    )

    answer = await answer_customer(client, "When is my refund?")

    assert answer == "Refunds take 5 days."
```

```bash
pip install pytest-asyncio          # pytest needs a plugin to run async tests
MOCKAGENTS_AGENTS_DIR=agents pytest
```

Set `MOCKAGENTS_BINARY` too if the plugin can't find the `mockagents` binary. The
application still uses the official OpenAI client, so the test exercises its
normal transport and response model.

!!! warning "An unmatched prompt succeeds by default"
    When no scenario matches, MockAgents answers 200 with the text
    `Mock response from support`. Assert on the exact answer, or add a last
    scenario without a `match` whose text makes the mistake obvious.

## Translate behavior, not implementation

| Ad hoc mock technique | MockAgents representation |
|---|---|
| Branch on prompt text | `match.content_contains` or `content_regex` |
| Return a different value on the nth call | `match.turn_number`, which counts requests per `X-Session-Id` header |
| Return a tool/function call | `spec.tools` and `response.tool_calls` |
| Raise a rate-limit/server exception | `behavior.chaos.errors` or a [named chaos preset](yaml-schema.md#named-presets) |
| Sleep before returning | `behavior.chaos.latency` |
| Yield hand-built stream chunks | [`behavior.streaming`](yaml-schema.md#specbehaviorstreaming), with optional stream faults |
| Inspect mock call arguments | [Trajectory assertions](testing-agents.md), or the [interaction logs](management-api.md) |
| Reset global mock state | A different `X-Session-Id` per test, or a server per test directory |

Do not copy implementation details such as `MagicMock` response trees into
YAML. Describe the request condition and wire-visible response that the
application depends on.

## Tools, retries, and streams

A mock method frequently hides the most failure-prone application paths. Port
those paths explicitly:

```yaml
spec:
  protocol: openai-chat-completions
  model: gpt-4o
  tools:
    - name: lookup_order
      parameters:
        type: object
        properties:
          order_id: { type: string }
        required: [order_id]
  behavior:
    scenarios:
      - name: request-order-tool
        match: { content_contains: order }
        response:
          tool_calls:
            - name: lookup_order
              arguments: { order_id: ORD-123 }
```

For retry tests, `errors.fail_first` replaces a mock method that throws the first
few times. This agent fails twice with a 503 and then answers:

```yaml
behavior:
  chaos:
    errors:
      fail_first: 2
      status_code: 503
      message: Temporarily unavailable
```

The counter belongs to the agent and goes back to zero when the server restarts or
the agent is reloaded, not between tests. Give each retry test its own agent (with
its own `model`) or its own server. Avoid a `rate` between 0 and 1 in these tests: it picks failing calls at
random. Check the number of attempts in the
[interaction logs](management-api.md).

For streaming tests, let MockAgents emit the provider's actual SSE shape. Test
the application-level output and selected trajectory rather than asserting a
private list of chunks owned by the old fake.

## Migrate incrementally

1. Inventory every patched SDK method and handwritten provider endpoint.
2. Group cases by user-visible scenario rather than by test function.
3. Create and validate one Agent file for the first group.
4. Point only those tests at MockAgents and remove their patches.
5. Add explicit fixtures for error, tool, multi-turn, and streaming paths.
6. Run the suite with provider egress blocked before deleting the old helper.

Test-specific behavior belongs in a small [scenario pack](scenario-packs.md) or a
test-only agents directory. Give reusable failures their own agent with a stable
name such as `rate-limited`; avoid one fixture copy per test when the behavior is
the same.

## What should remain an in-process fake

Keep an ad hoc fake when it models a narrow application-owned interface, such
as a clock, UUID source, feature flag, repository, or pure business rule. Also
keep a temporary fake for an unsupported provider route until MockAgents has
wire-compatible coverage.

MockAgents is not a replacement for every test double. It is the boundary for
AI protocols where exercising the real SDK, deterministic faults, and
inspectable interactions provide value.

## Completion checklist

1. Every migrated fixture passes `mockagents validate`.
2. Tests construct the real SDK client with a MockAgents base URL.
3. No migrated test patches provider SDK methods or constructs provider
   response objects by hand.
4. Tool, retry, streaming, and multi-turn paths use explicit scenarios.
5. Provider network egress is blocked in CI and the suite remains green.
6. Application-owned unit-test fakes remain local and focused.
