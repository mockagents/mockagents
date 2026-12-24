# Migrating from Mock Service Worker

[Mock Service Worker (MSW)](https://mswjs.io/) is a general HTTP and GraphQL
interceptor for browsers and Node.js. MockAgents is a local protocol server for
AI integrations. Move LLM/provider behavior to MockAgents; keep MSW for your
application's ordinary REST and GraphQL dependencies.

This split lets the real OpenAI, Anthropic, Gemini, Ollama, or Bedrock SDK parse
the response. Your test no longer owns provider-specific envelopes, stream
frames, usage fields, tool-call IDs, or error shapes.

## Before: an OpenAI handler in MSW

Modern MSW handlers use `http` and `HttpResponse`:

```ts
import { http, HttpResponse } from "msw";

export const handlers = [
  http.post("https://api.openai.com/v1/chat/completions", async ({ request }) => {
    const body = (await request.json()) as {
      messages: Array<{ role: string; content: string }>;
    };
    const last = body.messages.at(-1)?.content ?? "";

    if (last.includes("refund")) {
      return HttpResponse.json({
        id: "chatcmpl-test",
        object: "chat.completion",
        created: 0,
        model: "gpt-4o",
        choices: [{
          index: 0,
          message: { role: "assistant", content: "Refunds take 5 days." },
          finish_reason: "stop",
        }],
        usage: { prompt_tokens: 4, completion_tokens: 5, total_tokens: 9 },
      });
    }

    return HttpResponse.json({ error: { message: "No handler" } }, { status: 503 });
  }),
];
```

The test is maintaining an OpenAI response implementation. Streaming, tools,
strict request validation, and retries multiply that code.

## After: a declarative MockAgents scenario

Install the `mockagents` binary ([installation](../getting-started/installation.md))
and create `agents/support.yaml`:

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

Start MockAgents and point the existing SDK at it:

```bash
mockagents validate agents/support.yaml
mockagents start --agents-dir agents --port 8080
```

```ts
import OpenAI from "openai";

const client = new OpenAI({
  apiKey: "mock",
  baseURL: "http://127.0.0.1:8080/v1",
});
```

The application still calls the official SDK. Only its base URL changes.

!!! warning "An unmatched prompt succeeds by default"
    The MSW handler above answers 503 when nothing matches. MockAgents answers
    **200** with the text `Mock response from support`, which a loose assertion
    can miss. Assert on the exact answer, or add a last scenario without a
    `match` whose text makes the mistake obvious, such as
    `content: "NO FIXTURE MATCHED"`. An unknown `model` is a 404.

## Test lifecycle

For Vitest or Jest, `setupMockAgents()` starts one server for the test file,
exports the provider base URLs, then stops it and restores the environment after
the suite:

```ts
import OpenAI from "openai";
import { expect, test } from "vitest";
import { setupMockAgents } from "@mockagents/vitest";

setupMockAgents({ agentsDir: "./agents" });

test("answers the refund question", async () => {
  const client = new OpenAI();   // reads OPENAI_BASE_URL and OPENAI_API_KEY
  const reply = await client.chat.completions.create({
    model: "gpt-4o",
    messages: [{ role: "user", content: "When is my refund?" }],
  });
  expect(reply.choices[0].message.content).toBe("Refunds take 5 days.");
});
```

- Create the client inside a test or hook, not at module level. The base URL is
  set only once the server has started.
- The server doesn't look for `mockagents` on your `PATH`. If it isn't in a
  standard system location, pass `binaryPath` or set `MOCKAGENTS_BINARY` to its
  absolute path.
- With Jest, import from `@mockagents/vitest/jest` and run Jest in ESM mode
  (`NODE_OPTIONS=--experimental-vm-modules`).
- If npm can't find `@mockagents/vitest`, build it from
  [`sdk/vitest`](https://github.com/mockagents/mockagents/tree/main/sdk/vitest)
  in the repository, or start `mockagents` yourself and set the base URL as
  shown above.

Keep the MSW server/worker active for non-AI handlers. Remove only provider
handlers whose base URLs now point to MockAgents. This supports incremental
migration instead of a flag day.

## Common handler translations

| MSW behavior | MockAgents representation |
|---|---|
| Inspect the last user message | `match.content_contains` or `content_regex` |
| Branch by conversation step | `match.turn_number`, which counts requests per `X-Session-Id` header |
| Return a tool call | `response.tool_calls` plus `spec.tools` |
| Return HTTP 429/5xx | `behavior.chaos.errors` or a [named chaos preset](yaml-schema.md#named-presets) |
| Delay a response | `behavior.chaos.latency` |
| Stream tokens | `behavior.streaming` (TTFT, pacing, jitter, truncation) |
| Override one test | Use a scenario pack or a test-specific agents directory |
| Assert what was called | [Trajectory assertions](testing-agents.md), or the [interaction logs](management-api.md) |

Tool-call example:

```yaml
spec:
  protocol: openai-chat-completions
  model: gpt-4o
  tools:
    - name: get_order
      parameters:
        type: object
        properties:
          order_id: { type: string }
        required: [order_id]
  behavior:
    scenarios:
      - name: inspect-order
        match: { content_contains: order }
        response:
          tool_calls:
            - name: get_order
              arguments: { order_id: ORD-123 }
```

## Per-test errors and overrides

MSW commonly uses `server.use(...)` inside a test. In MockAgents, put the
variant in a small scenario pack or test-only agents directory and start the
fixture with that path. For failures you reuse, keep one agent per failure with
its own `model` name, and have the test select it by model:

```yaml
spec:
  protocol: openai-chat-completions
  model: gpt-4o-rate-limited
  behavior:
    chaos:
      preset: rate-limited
    scenarios:
      - name: unreachable
        response: { content: never returned }
```

This returns a 429 with `Retry-After: 1` on every call. The presets are
`server-down`, `rate-limited`, `access-denied`, `unauthorized`, `flaky`, `slow`,
and `connection-reset`.

For a repeatable retry test, use a rate of `1.0`, or `errors.fail_first` to fail
the first few calls and then recover; the `flaky` preset does that for two calls.
A `rate` between 0 and 1 picks failing calls at random. See
[flaky then healthy](yaml-schema.md#stateful-flaky-then-healthy-trigger-fail_first).

## What should stay in MSW

Keep MSW when the dependency is ordinary HTTP/GraphQL, when browser-level
service-worker interception is itself under test, or when a handler executes
arbitrary JavaScript side effects. MockAgents intentionally favors bounded,
reviewable, deterministic fixtures over general request-handler code.

For an unsupported AI endpoint, keep that one MSW handler while migrating the
supported routes. Do not replace a precise handler with a broad MockAgents
catch-all merely to finish the migration.

## Completion checklist

1. Validate every generated or handwritten Agent file.
2. Change provider SDK base URLs before constructing the clients.
3. Remove migrated provider handlers from the MSW handler list.
4. Run tests with network egress blocked to prove no real provider is called.
5. Keep MSW for the remaining application REST/GraphQL mocks.
