# Core concepts

Read this once and the rest of the documentation gets shorter. It explains what
happens between your SDK call and the response you get back.

## The pieces

| Term | What it is |
|---|---|
| **Agent** | One mock model. A YAML file with `kind: Agent`. |
| **Protocol** | The provider API the agent is written for, such as `openai-chat-completions`. |
| **Model** | The name clients send. It is how a request finds its agent. |
| **Scenario** | One rule: *if the message looks like this, answer with that*. |
| **Tool** | A function the agent can ask your code to call. |
| **Session** | A conversation the server remembers, so it can count turns. |

A server loads every YAML file in its agents directory (`./agents` unless you
change it) and serves all of the agents on one port. If you name no directory and
there is no `./agents`, it serves one built-in example agent and logs a warning.

## How a request finds its agent

Provider requests carry a model name and nothing else that identifies an agent,
so **`spec.model` is the routing key**:

1. An agent whose `spec.model` equals the request's `model` answers.
2. If none matches and exactly one agent is loaded, that agent answers anyway.
   This is why a one-agent project works with any model name. It does not apply to
   requests that carry a [tenant key](team-server.md).
3. Otherwise the request fails with `404` and a message that lists the agents
   that are available.

Two consequences are worth remembering:

- **Give every agent its own `spec.model`.** If two agents claim the same model,
  the one whose name sorts first wins. The server logs a
  `model claimed by multiple agents` warning, and
  `mockagents validate` reports it too.
- **`spec.model` can be any string.** `model: billing-bot` is fine, and it often
  makes tests clearer than reusing a real model name.

An agent answers on every provider endpoint, whatever its `protocol` says. You
can call an `openai-chat-completions` agent through the Anthropic SDK. Set
`protocol` to the API you mean to use, because contract checks, linting, and the
console rely on it.

## How a scenario is chosen

The server takes the **latest user message** and walks the scenarios from top to
bottom. The first one that matches wins.

```yaml title="agents/support.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: support
spec:
  protocol: openai-chat-completions
  model: support-bot
  behavior:
    scenarios:
      - name: refund-followup
        match:
          content_contains: refund
          turn_number: 2
        response:
          content: "Your refund was approved."
      - name: refund
        match:
          content_contains: refund
        response:
          content: "Which order should I refund?"
      - name: order-id
        match:
          content_regex: '(?P<order>[A-Z]-\d+)'
        response:
          content: 'Looking up {{ index .Match "order" }}.'
      - name: default
        response:
          content: "How can I help?"
```

| Rule | Matches when |
|---|---|
| `content_contains` | the message contains this text, ignoring case |
| `content_regex` | the [RE2](https://github.com/google/re2/wiki/Syntax) pattern matches; case matters unless you add `(?i)` |
| `turn_number` | this is the nth turn of the session, starting at 1 |
| `has_image` | the message does (or does not) carry an image |

- Rules inside one `match` are combined with **AND**. You can use
  `content_contains` or `content_regex`, but not both in one scenario.
- **Order matters.** Put narrow scenarios above broad ones. Here
  `refund-followup` must come before `refund`.
- A scenario with no `match` is the **default**. It answers only when nothing
  else matched, wherever it sits in the list.
- With no match and no default, the server answers
  `Mock response from <agent name>` and records the scenario as `_fallback`. If
  you see that text in a test, a scenario did not match.

Only the latest user message is matched. System prompts and earlier messages are
ignored. Anthropic, Gemini, and Bedrock send a tool result *as* a user message, so
there the result's text is what gets matched. See
[Tool calling](../guides/tool-calling.md#close-the-loop).

## Sessions and turns

A mock has no memory between HTTP requests unless you give it a session id:

```bash
curl -s http://127.0.0.1:8080/v1/chat/completions \
  -H 'X-Session-Id: demo-1' \
  -d '{"model":"support-bot","messages":[{"role":"user","content":"I want a refund"}]}'
```

Send the same request twice with the same `X-Session-Id` and the second one is
turn 2, so `refund-followup` answers. **Without the header every request is turn 1.**

The history you send in `messages` does not count as turns. The one exception is
the OpenAI Responses API, where `previous_response_id` and `conversation` carry
the turn count for you.

A turn that fails, for example because of an injected error, does not advance
the counter. Sessions live in memory and are lost when the server restarts.

## Tool calls

A scenario can answer with `tool_calls`. The server sends them to your code in
the provider's own format, your code runs the tool, and you send the result back
as the next message, just as with a real model.

If your tool result makes the *same* scenario match again, a naive mock would
ask for the same tool forever. MockAgents notices an identical call that was just
answered, drops it, and returns only the text, so your loop ends. See
[Tool calling](../guides/tool-calling.md).

## Determinism

The same request in the same session state gives the same content. What varies:

- ids and timestamps, as with a real provider;
- templates that use `uuid`, `now`, or a `random_*` function;
- faults with a rate between 0 and 1. For server-wide faults you can fix the
  sequence with `--chaos-seed`.

## What else can live in the directory

The agents directory can hold seven kinds of document:

| `kind` | Used by | Guide |
|---|---|---|
| `Agent` | `mockagents start`, `mockagents test` | [YAML schema](../guides/yaml-schema.md) |
| `Pipeline` | `mockagents start`, `mockagents test` | [Pipelines](../guides/pipelines.md) |
| `TestSuite` | `mockagents test` | [Test suites](../guides/test-suites.md) |
| `MCPServer` | `mockagents mcp` | [MCP servers](../guides/mcp.md) |
| `A2AServer` | `mockagents a2a` | [A2A agents](../guides/a2a.md) |
| `SearchService` | `mockagents start` | [Search and rerank](../guides/search-rerank.md) |
| `VectorCollection` | `mockagents start` | [VectorMock](../guides/vector-mock.md) |

`mockagents validate` checks all of them, including references between files.

## Next

[Build your first agent](first-agent.md) puts these ideas together in about ten
minutes.
